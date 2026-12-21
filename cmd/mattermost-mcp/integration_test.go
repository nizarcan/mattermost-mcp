package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/mmtest"
)

var (
	buildOnce sync.Once
	buildPath string
	buildErr  error
)

func buildBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "mattermost-mcp-it-*")
		if err != nil {
			buildErr = err
			return
		}
		bin := filepath.Join(dir, "mattermost-mcp")
		cmd := exec.Command("go", "build", "-ldflags", "-s -w -X main.version=it-test", "-o", bin, ".")
		out, err := cmd.CombinedOutput()
		if err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
			return
		}
		buildPath = bin
	})
	if buildErr != nil {
		t.Fatalf("build binary: %v", buildErr)
	}
	return buildPath
}

func processEnv(t *testing.T, extra ...string) []string {
	t.Helper()
	skip := map[string]bool{"HOME": true, "XDG_CONFIG_HOME": true}
	for _, k := range envVars {
		skip[k] = true
	}
	env := make([]string, 0, len(os.Environ())+len(extra)+4)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if skip[k] {
			continue
		}
		env = append(env, kv)
	}
	home := t.TempDir()
	env = append(env,
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"MATTERMOST_CONFIG="+filepath.Join(home, "nonexistent-config.json"),
		"MATTERMOST_LOG_LEVEL=error",
	)
	env = append(env, extra...)
	return env
}

func textOf(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			return tc.Text
		}
	}
	return ""
}

func TestBinaryStdioIntegration(t *testing.T) {
	bin := buildBinary(t)
	fake := mmtest.New()
	defer fake.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Read-only default: exec binary with no subcommand, initialize, list, call.
	cmd := exec.Command(bin)
	cmd.Env = processEnv(t, "MATTERMOST_URL="+fake.URL, "MATTERMOST_TOKEN="+fake.Token)
	client := mcp.NewClient(&mcp.Implementation{Name: "it-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("stdio connect: %v", err)
	}
	initInfo := session.InitializeResult()
	if initInfo == nil || initInfo.ServerInfo.Name != "mattermost-mcp" || initInfo.ServerInfo.Version != "it-test" {
		t.Fatalf("initialize result = %+v", initInfo)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	if len(tools.Tools) != 26 {
		t.Fatalf("read-only stdio tools = %d, want 26", len(tools.Tools))
	}
	for _, tool := range tools.Tools {
		if tool.Name == "post_message" || tool.Name == "delete_post" {
			t.Fatalf("write/destructive tool %s exposed in read-only stdio mode", tool.Name)
		}
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_me", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("get_me via stdio: res=%+v err=%v", res, err)
	}
	var me map[string]any
	if err := json.Unmarshal([]byte(textOf(res)), &me); err != nil {
		t.Fatalf("decode get_me: %v (%s)", err, textOf(res))
	}
	if me["auth_mode"] != "token" || me["write_enabled"] != false || me["user"].(map[string]any)["username"] != "me" {
		t.Fatalf("get_me via stdio = %v", me)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("stdio close: %v", err)
	}

	// Fully enabled binary: write + destructive tools visible and callable.
	cmd2 := exec.Command(bin, "serve")
	cmd2.Env = processEnv(t, "MATTERMOST_URL="+fake.URL, "MATTERMOST_TOKEN="+fake.Token, "MATTERMOST_ENABLE_WRITE=1", "MATTERMOST_ALLOW_DESTRUCTIVE=1", "MATTERMOST_WRITE_LIMIT=0")
	client2 := mcp.NewClient(&mcp.Implementation{Name: "it-client2", Version: "1.0.0"}, nil)
	session2, err := client2.Connect(ctx, &mcp.CommandTransport{Command: cmd2}, nil)
	if err != nil {
		t.Fatalf("stdio connect (full mode): %v", err)
	}
	defer session2.Close()
	tools2, err := session2.ListTools(ctx, nil)
	if err != nil || len(tools2.Tools) != 50 {
		t.Fatalf("full stdio tools = %d, err=%v, want 50", len(tools2.Tools), err)
	}
	postRes, err := session2.CallTool(ctx, &mcp.CallToolParams{
		Name:      "post_message",
		Arguments: map[string]any{"team_name": "eng", "channel_name": "general", "message": "stdio integration post"},
	})
	if err != nil || postRes.IsError {
		t.Fatalf("post_message via stdio: res=%+v err=%v", postRes, err)
	}
	var posted map[string]any
	if err := json.Unmarshal([]byte(textOf(postRes)), &posted); err != nil || posted["channel_id"] != "ch-general" {
		t.Fatalf("post_message output = %s err=%v", textOf(postRes), err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(clone)
}

func TestBinaryHTTPOAuthIntegration(t *testing.T) {
	bin := buildBinary(t)
	fake := mmtest.New()
	defer fake.Close()
	port := freePort(t)
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	publicURL := base + "/mattermost"

	dir := t.TempDir()
	pwFile := filepath.Join(dir, "oauth-password")
	keyFile := filepath.Join(dir, "oauth-key")
	if err := os.WriteFile(pwFile, []byte("binary-oauth-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("s", 48)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	cmd := exec.Command(bin, "serve", "--transport", "http", "--host", "127.0.0.1", "--port", strconv.Itoa(port),
		"--base-path", "/mattermost", "--public-url", publicURL, "--oauth-enabled")
	cmd.Env = processEnv(t, "MATTERMOST_URL="+fake.URL, "MATTERMOST_TOKEN="+fake.Token,
		"MATTERMOST_OAUTH_PASSWORD_FILE="+pwFile, "MATTERMOST_OAUTH_SIGNING_KEY_FILE="+keyFile)
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start http oauth binary: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()

	client := noRedirectClient()
	deadline := time.Now().Add(8 * time.Second)
	for {
		resp, err := client.Get(base + "/mattermost/health")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 && strings.Contains(string(body), `"oauth_enabled":true`) {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("oauth http server did not become healthy; stderr:\n%s", stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Root RFC 9728 metadata reflects the dynamic public URL.
	resp, body := doRequest(t, client, http.MethodGet, base+"/.well-known/oauth-protected-resource/mattermost", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"resource":"`+publicURL+`"`) {
		t.Fatalf("metadata = %d %s", resp.StatusCode, body)
	}
	// OAuth endpoints are also served under the base path.
	resp, body = doRequest(t, client, http.MethodGet, base+"/mattermost/oauth/authorize", nil, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("base-prefixed authorize = %d %s", resp.StatusCode, body)
	}

	redirectURI := "http://localhost:9876/callback"
	clientID := registerTestClient(t, base, redirectURI, "Binary Test Client")
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"code_challenge":        {pkceChallengeForTest(testVerifier)},
		"code_challenge_method": {"S256"},
		"state":                 {"bin-state"},
	}
	resp, loginHTML := doRequest(t, client, http.MethodGet, base+"/mattermost/oauth/authorize?"+q.Encode(), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize GET = %d %s", resp.StatusCode, loginHTML)
	}
	form := url.Values{"request": {extractRequestToken(t, loginHTML)}, "password": {"binary-oauth-password"}}
	resp, body = doRequest(t, client, http.MethodPost, base+"/mattermost/oauth/authorize", strings.NewReader(form.Encode()), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize POST = %d %s", resp.StatusCode, body)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	code := loc.Query().Get("code")
	if code == "" || loc.Query().Get("state") != "bin-state" {
		t.Fatalf("redirect query = %v", loc.Query())
	}
	resp, body = doRequest(t, client, http.MethodPost, base+"/mattermost/oauth/token", strings.NewReader(url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {testVerifier},
	}.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token exchange = %d %s", resp.StatusCode, body)
	}
	var tokens tokenJSON
	if err := json.Unmarshal([]byte(body), &tokens); err != nil || tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatalf("token response = %s err=%v", body, err)
	}

	// The OAuth access token works against the path-prefixed MCP endpoint.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "it-oauth-client", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             publicURL,
		HTTPClient:           &http.Client{Transport: bearerTransport{token: tokens.AccessToken}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		t.Fatalf("oauth MCP connect: %v; stderr:\n%s", err, stderr.String())
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_me", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("oauth MCP get_me: res=%+v err=%v", res, err)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("oauth MCP close: %v", err)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal http oauth binary: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("http oauth binary exit: %v\nstderr:\n%s", err, stderr.String())
		}
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("http oauth binary did not shut down gracefully; stderr:\n%s", stderr.String())
	}
}

func TestBinaryHTTPIntegration(t *testing.T) {
	bin := buildBinary(t)
	fake := mmtest.New()
	defer fake.Close()
	port := freePort(t)
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	const mcpToken = "http-bearer-secret"

	var stderr bytes.Buffer
	cmd := exec.Command(bin, "serve", "--transport", "http", "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--path", "/mcp")
	cmd.Env = processEnv(t, "MATTERMOST_URL="+fake.URL, "MATTERMOST_TOKEN="+fake.Token, "MATTERMOST_MCP_TOKEN="+mcpToken)
	// Keep stderr for debugging but only read it after the process exits.
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start http binary: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()

	// Wait for /health.
	var health map[string]any
	deadline := time.Now().Add(8 * time.Second)
	for {
		resp, err := http.Get(base + "/health")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 && json.Unmarshal(body, &health) == nil {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("http server did not become healthy; stderr:\n%s", stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if health["status"] != "ok" || health["name"] != "mattermost-mcp" || health["version"] != "it-test" || health["auth_required"] != true || health["transport"] != "http" {
		t.Fatalf("health = %v", health)
	}

	// MCP endpoint requires the bearer token.
	req, _ := http.NewRequest("POST", base+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("unauthenticated POST /mcp: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), "unauthorized") {
		t.Fatalf("unauthenticated /mcp = HTTP %d %s, want 401", resp.StatusCode, body)
	}
	req, _ = http.NewRequest("POST", base+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer wrong-token")
	resp, _ = http.DefaultClient.Do(req)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong-token /mcp = HTTP %d %s, want 401", resp.StatusCode, body)
	}
	// Unknown paths 404.
	resp, _ = http.Get(base + "/nope")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /nope = HTTP %d, want 404", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "it-http-client", Version: "1.0.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint:             base + "/mcp",
		HTTPClient:           &http.Client{Transport: bearerTransport{token: mcpToken}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("http MCP connect: %v; stderr:\n%s", err, stderr.String())
	}
	if got := session.InitializeResult().ProtocolVersion; got != "2026-07-28" {
		t.Fatalf("HTTP transport negotiated protocol %q, want 2026-07-28", got)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 26 {
		t.Fatalf("http tools/list = %d, err=%v, want 26", len(tools.Tools), err)
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_me", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("http get_me: res=%+v err=%v", res, err)
	}
	var me map[string]any
	if err := json.Unmarshal([]byte(textOf(res)), &me); err != nil || me["user"].(map[string]any)["username"] != "me" {
		t.Fatalf("http get_me output = %s", textOf(res))
	}
	if err := session.Close(); err != nil {
		t.Fatalf("http MCP close: %v", err)
	}

	// Graceful shutdown on SIGINT.
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal http binary: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("http binary exit: %v\nstderr:\n%s", err, stderr.String())
		}
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("http binary did not shut down gracefully; stderr:\n%s", stderr.String())
	}
}
