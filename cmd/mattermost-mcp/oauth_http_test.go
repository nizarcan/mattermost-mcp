package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/config"
	"github.com/nizarcan/mattermost-mcp/internal/mcpserver"
	"github.com/nizarcan/mattermost-mcp/internal/mmtest"
	"github.com/nizarcan/mattermost-mcp/internal/oauth"
)

const (
	testOAuthPassword = "oauth-login-password"
	testPublicURL     = "https://mcp.example.com/mattermost"
	testBasePath      = "/mattermost"
	testVerifier      = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
)

var testSigningKey = []byte("0123456789abcdef0123456789abcdef")

func pkceChallengeForTest(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func newTestConfig(fake *mmtest.Server, oauthEnabled bool, staticToken string) *config.Config {
	return &config.Config{
		ServerURL:       fake.URL,
		AuthMode:        config.AuthToken,
		Token:           fake.Token,
		Timeout:         5 * time.Second,
		MaxRetries:      0,
		VerifySSL:       true,
		CacheTTL:        0,
		MaxMessageLen:   16383,
		WriteLimit:      20,
		WriteWindow:     10 * time.Minute,
		DownloadsDir:    "/tmp",
		LogLevel:        "error",
		Transport:       "http",
		HTTPHost:        "127.0.0.1",
		HTTPPort:        8732,
		HTTPPath:        "/mcp",
		MCPToken:        staticToken,
		BasePath:        testBasePath,
		PublicURL:       testPublicURL,
		OAuthEnabled:    oauthEnabled,
		OAuthPassword:   testOAuthPassword,
		OAuthSigningKey: testSigningKey,
		OAuthTokenTTL:   time.Hour,
		OAuthRefreshTTL: 30 * 24 * time.Hour,
	}
}

func newTestHTTPServer(t *testing.T, cfg *config.Config) (*httptest.Server, *oauth.Server) {
	t.Helper()
	logger := newLogger("error", io.Discard)
	app, err := mcpserver.NewApp(cfg, logger, "test-version")
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	handler, oauthSrv, err := newHTTPHandler(app, cfg, logger)
	if err != nil {
		t.Fatalf("newHTTPHandler: %v", err)
	}
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return ts, oauthSrv
}

func noRedirectClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       10 * time.Second,
	}
}

func doRequest(t *testing.T, client *http.Client, method, rawURL string, body io.Reader, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, body)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, rawURL, err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, string(data)
}

func registerTestClient(t *testing.T, base, redirectURI, clientName string) string {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"redirect_uris": []string{redirectURI},
		"client_name":   clientName,
	})
	resp, body := doRequest(t, http.DefaultClient, http.MethodPost, base+testBasePath+"/oauth/register", bytes.NewReader(payload), map[string]string{
		"Content-Type": "application/json",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register status = %d body=%s", resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("register JSON: %v (%s)", err, body)
	}
	if _, hasSecret := out["client_secret"]; hasSecret {
		t.Fatalf("registration returned a client_secret: %s", body)
	}
	if out["token_endpoint_auth_method"] != "none" || out["client_id"] == "" {
		t.Fatalf("registration response = %s", body)
	}
	return out["client_id"].(string)
}

var requestTokenRe = regexp.MustCompile(`name="request" value="([^"]+)"`)

func extractRequestToken(t *testing.T, html string) string {
	t.Helper()
	m := requestTokenRe.FindStringSubmatch(html)
	if len(m) != 2 || m[1] == "" {
		t.Fatalf("request token not found in login page:\n%s", html)
	}
	return m[1]
}

type tokenJSON struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

func TestHTTPBasePathRoutingAndMetadata(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	cfg := newTestConfig(fake, true, "")
	ts, _ := newTestHTTPServer(t, cfg)
	client := noRedirectClient()

	// Health at both root and base-prefixed paths, including trailing slash.
	for _, p := range []string{"/health", "/mattermost/health", "/mattermost/health/", "/health/"} {
		resp, body := doRequest(t, client, http.MethodGet, ts.URL+p, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %s", p, resp.StatusCode, body)
		}
		var health map[string]any
		if err := json.Unmarshal([]byte(body), &health); err != nil {
			t.Fatalf("health JSON %s: %v", p, err)
		}
		if health["status"] != "ok" || health["oauth_enabled"] != true || health["base_path"] != testBasePath || health["auth_required"] != true {
			t.Fatalf("health %s = %v", p, health)
		}
	}

	expectedProtected := map[string]any{
		"resource":                 testPublicURL,
		"authorization_servers":    []any{testPublicURL},
		"bearer_methods_supported": []any{"header"},
		"scopes_supported":         []any{"mcp", "offline_access"},
		"resource_name":            "Mattermost MCP Server",
	}
	protectedPaths := []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mattermost",
		"/mattermost/.well-known/oauth-protected-resource",
	}
	for _, p := range protectedPaths {
		resp, body := doRequest(t, client, http.MethodGet, ts.URL+p, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %s", p, resp.StatusCode, body)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatalf("metadata JSON %s: %v", p, err)
		}
		for k, want := range expectedProtected {
			gotJSON, _ := json.Marshal(doc[k])
			wantJSON, _ := json.Marshal(want)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("%s field %s = %s want %s", p, k, gotJSON, wantJSON)
			}
		}
	}

	authServerPaths := []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-authorization-server/mattermost",
		"/mattermost/.well-known/oauth-authorization-server",
	}
	openIDPaths := []string{
		"/.well-known/openid-configuration",
		"/.well-known/openid-configuration/mattermost",
		"/mattermost/.well-known/openid-configuration",
	}
	checkAuthMetadata := func(p string) map[string]any {
		t.Helper()
		resp, body := doRequest(t, client, http.MethodGet, ts.URL+p, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %s", p, resp.StatusCode, body)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatalf("metadata JSON %s: %v", p, err)
		}
		if doc["issuer"] != testPublicURL ||
			doc["authorization_endpoint"] != testPublicURL+"/oauth/authorize" ||
			doc["token_endpoint"] != testPublicURL+"/oauth/token" ||
			doc["registration_endpoint"] != testPublicURL+"/oauth/register" {
			t.Fatalf("auth metadata %s = %v", p, doc)
		}
		return doc
	}
	for _, p := range authServerPaths {
		doc := checkAuthMetadata(p)
		if len(doc["code_challenge_methods_supported"].([]any)) != 1 || doc["code_challenge_methods_supported"].([]any)[0] != "S256" {
			t.Fatalf("PKCE methods = %v", doc["code_challenge_methods_supported"])
		}
		if doc["token_endpoint_auth_methods_supported"].([]any)[0] != "none" {
			t.Fatalf("auth methods = %v", doc["token_endpoint_auth_methods_supported"])
		}
	}
	var openIDDoc map[string]any
	for _, p := range openIDPaths {
		doc := checkAuthMetadata(p)
		if openIDDoc == nil {
			openIDDoc = doc
		} else {
			a, _ := json.Marshal(openIDDoc)
			b, _ := json.Marshal(doc)
			if string(a) != string(b) {
				t.Fatalf("openid alias %s differs from authorization server metadata", p)
			}
		}
	}

	// Metadata, registration, authorize, token, and health are unauthenticated.
	resp, _ := doRequest(t, client, http.MethodGet, ts.URL+"/mattermost/oauth/authorize", nil, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unauthenticated authorize GET = %d, want 400 validation error", resp.StatusCode)
	}
	resp, _ = doRequest(t, client, http.MethodGet, ts.URL+"/mattermost/oauth/token", nil, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET token = %d, want 405", resp.StatusCode)
	}

	// MCP endpoints require auth.
	for _, p := range []string{"/mattermost", "/mattermost/mcp", "/mattermost/", "/mattermost/mcp/"} {
		resp, body := doRequest(t, client, http.MethodPost, ts.URL+p, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`), map[string]string{
			"Content-Type": "application/json",
		})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated POST %s = %d %s, want 401", p, resp.StatusCode, body)
		}
		if strings.Contains(body, "event:") {
			t.Fatalf("401 response for %s looked like SSE: %s", p, body)
		}
	}
}

func TestHTTPOAuthDisabledBehaviorUnchanged(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	cfg := newTestConfig(fake, false, "static-secret")
	ts, _ := newTestHTTPServer(t, cfg)
	client := noRedirectClient()

	resp, body := doRequest(t, client, http.MethodGet, ts.URL+"/health", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"oauth_enabled":false`) || !strings.Contains(body, `"base_path":"/mattermost"`) {
		t.Fatalf("health = %d %s", resp.StatusCode, body)
	}
	for _, p := range []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mattermost",
		"/mattermost/.well-known/oauth-protected-resource",
		"/mattermost/.well-known/oauth-authorization-server",
		"/mattermost/oauth/register",
		"/mattermost/oauth/token",
	} {
		resp, _ := doRequest(t, client, http.MethodGet, ts.URL+p, nil, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("OAuth disabled GET %s = %d, want 404", p, resp.StatusCode)
		}
	}

	// Static token protection keeps the old WWW-Authenticate header.
	resp, body = doRequest(t, client, http.MethodPost, ts.URL+"/mattermost", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`), map[string]string{
		"Content-Type": "application/json",
	})
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != `Bearer realm="mattermost-mcp"` || !strings.Contains(body, "unauthorized") {
		t.Fatalf("static auth 401 = %d header=%q body=%s", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)
	}
	// Both base path forms work with the static token through the MCP SDK.
	for _, endpoint := range []string{ts.URL + "/mattermost", ts.URL + "/mattermost/mcp"} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
		session, err := mcpClient.Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:             endpoint,
			HTTPClient:           &http.Client{Transport: bearerTransport{token: "static-secret"}},
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}, nil)
		if err != nil {
			cancel()
			t.Fatalf("connect %s: %v", endpoint, err)
		}
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_me", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			cancel()
			t.Fatalf("get_me via %s: res=%+v err=%v", endpoint, res, err)
		}
		_ = session.Close()
		cancel()
	}
}

func TestHTTPOAuthFullFlow(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	cfg := newTestConfig(fake, true, "static-secret")
	ts, oauthSrv := newTestHTTPServer(t, cfg)
	client := noRedirectClient()

	redirectURI := "http://localhost:9876/callback"
	clientName := "Claude <Test> & Co"
	clientID := registerTestClient(t, ts.URL, redirectURI, clientName)
	verifier := testVerifier
	challenge := pkceChallengeForTest(verifier)

	authorizeURL := ts.URL + testBasePath + "/oauth/authorize?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"state":                 {"state-123"},
		"scope":                 {"mcp offline_access"},
		"resource":              {testPublicURL + "/"},
	}.Encode()

	// Invalid authorize requests return HTML 400 and never redirect.
	invalidQueries := []url.Values{
		{"response_type": {"token"}, "client_id": {clientID}, "redirect_uri": {redirectURI}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}},
		{"response_type": {"code"}, "client_id": {clientID + "x"}, "redirect_uri": {redirectURI}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}},
		{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"http://localhost:9876/other"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}},
		{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI}, "code_challenge": {challenge}, "code_challenge_method": {"plain"}},
		{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI}, "code_challenge": {"short"}, "code_challenge_method": {"S256"}},
		{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"admin"}},
		{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "resource": {"https://other.example/mcp"}},
	}
	for i, q := range invalidQueries {
		resp, body := doRequest(t, client, http.MethodGet, ts.URL+testBasePath+"/oauth/authorize?"+q.Encode(), nil, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid authorize #%d: status=%d body=%s", i, resp.StatusCode, body)
		}
		if loc := resp.Header.Get("Location"); loc != "" {
			t.Fatalf("invalid authorize #%d redirected to %q", i, loc)
		}
		if !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("invalid authorize #%d content type = %q", i, resp.Header.Get("Content-Type"))
		}
	}

	resp, loginHTML := doRequest(t, client, http.MethodGet, authorizeURL, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize GET = %d %s", resp.StatusCode, loginHTML)
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("authorize headers = %v", resp.Header)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("authorize content type = %q", resp.Header.Get("Content-Type"))
	}
	for _, want := range []string{
		"<title>Mattermost MCP</title>",
		`action="/mattermost/oauth/authorize"`,
		`name="password"`,
		"Claude &lt;Test&gt; &amp; Co",
		"localhost:9876",
	} {
		if !strings.Contains(loginHTML, want) {
			t.Fatalf("login page missing %q:\n%s", want, loginHTML)
		}
	}
	if strings.Contains(loginHTML, "Claude <Test>") {
		t.Fatalf("client name not HTML-escaped:\n%s", loginHTML)
	}
	requestToken := extractRequestToken(t, loginHTML)

	// Wrong password -> 401 login page with error.
	form := url.Values{"request": {requestToken}, "password": {"wrong"}}
	resp, body := doRequest(t, client, http.MethodPost, ts.URL+testBasePath+"/oauth/authorize", strings.NewReader(form.Encode()), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	})
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("Location") != "" {
		t.Fatalf("wrong password = %d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if !strings.Contains(body, "Incorrect password") || !strings.Contains(body, `name="request"`) {
		t.Fatalf("wrong password page missing error/form: %s", body)
	}

	// Correct password -> 302 redirect with code and state.
	form.Set("password", testOAuthPassword)
	resp, body = doRequest(t, client, http.MethodPost, ts.URL+testBasePath+"/oauth/authorize", strings.NewReader(form.Encode()), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	})
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize POST = %d body=%s", resp.StatusCode, body)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, redirectURI+"?") {
		t.Fatalf("redirect location = %q", loc)
	}
	locURL, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	code := locURL.Query().Get("code")
	if code == "" || locURL.Query().Get("state") != "state-123" {
		t.Fatalf("redirect query = %v", locURL.Query())
	}

	// Token exchange with wrong verifier rejected.
	exchange := func(verifierValue string) (*http.Response, string) {
		return doRequest(t, client, http.MethodPost, ts.URL+testBasePath+"/oauth/token", strings.NewReader(url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {code},
			"redirect_uri":  {redirectURI},
			"client_id":     {clientID},
			"code_verifier": {verifierValue},
		}.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	}
	resp, body = exchange("wrong-verifier-value")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"invalid_grant"`) {
		t.Fatalf("wrong verifier = %d %s", resp.StatusCode, body)
	}

	// Correct exchange succeeds.
	resp, body = exchange(verifier)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token exchange = %d %s", resp.StatusCode, body)
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Pragma") != "no-cache" {
		t.Fatalf("token response cache headers = %v", resp.Header)
	}
	var tokens tokenJSON
	if err := json.Unmarshal([]byte(body), &tokens); err != nil {
		t.Fatalf("token JSON: %v (%s)", err, body)
	}
	if tokens.AccessToken == "" || tokens.RefreshToken == "" || tokens.TokenType != "Bearer" ||
		tokens.ExpiresIn != 3600 || tokens.Scope != "mcp offline_access" {
		t.Fatalf("token response = %+v", tokens)
	}
	claims, err := oauthSrv.ValidateAccessToken(tokens.AccessToken)
	if err != nil {
		t.Fatalf("ValidateAccessToken: %v", err)
	}
	if claims.ClientID != clientID || claims.Sub != "mattermost-mcp" || claims.Iss != testPublicURL || claims.Aud != testPublicURL {
		t.Fatalf("access claims = %+v", claims)
	}

	// Replaying the same authorization code fails.
	resp, body = exchange(verifier)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"invalid_grant"`) {
		t.Fatalf("code replay = %d %s", resp.StatusCode, body)
	}

	// MCP endpoint works with the OAuth access token (canonical path, alias, trailing slash).
	for _, endpoint := range []string{ts.URL + testBasePath, ts.URL + testBasePath + "/", ts.URL + testBasePath + "/mcp"} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		mcpClient := mcp.NewClient(&mcp.Implementation{Name: "oauth-test-client", Version: "1.0.0"}, nil)
		session, err := mcpClient.Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:             endpoint,
			HTTPClient:           &http.Client{Transport: bearerTransport{token: tokens.AccessToken}},
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}, nil)
		if err != nil {
			cancel()
			t.Fatalf("MCP connect %s: %v", endpoint, err)
		}
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_me", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			cancel()
			t.Fatalf("MCP get_me via %s: res=%+v err=%v", endpoint, res, err)
		}
		var me map[string]any
		if err := json.Unmarshal([]byte(textOf(res)), &me); err != nil || me["user"].(map[string]any)["username"] != "me" {
			cancel()
			t.Fatalf("MCP get_me via %s output = %s err=%v", endpoint, textOf(res), err)
		}
		_ = session.Close()
		cancel()
	}

	// Refresh grant rotates tokens.
	resp, body = doRequest(t, client, http.MethodPost, ts.URL+testBasePath+"/oauth/token", strings.NewReader(url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokens.RefreshToken},
		"client_id":     {clientID},
	}.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh grant = %d %s", resp.StatusCode, body)
	}
	var refreshed tokenJSON
	if err := json.Unmarshal([]byte(body), &refreshed); err != nil {
		t.Fatalf("refresh JSON: %v (%s)", err, body)
	}
	if refreshed.AccessToken == "" || refreshed.RefreshToken == "" || refreshed.AccessToken == tokens.AccessToken ||
		refreshed.RefreshToken == tokens.RefreshToken || refreshed.TokenType != "Bearer" || refreshed.ExpiresIn != 3600 ||
		refreshed.Scope != "mcp offline_access" {
		t.Fatalf("refresh response = %+v", refreshed)
	}
	if _, err := oauthSrv.ValidateAccessToken(refreshed.AccessToken); err != nil {
		t.Fatalf("refreshed access token invalid: %v", err)
	}
	// Wrong client_id on refresh rejected.
	resp, body = doRequest(t, client, http.MethodPost, ts.URL+testBasePath+"/oauth/token", strings.NewReader(url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshed.RefreshToken},
		"client_id":     {"wrong-client"},
	}.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"invalid_grant"`) {
		t.Fatalf("refresh wrong client = %d %s", resp.StatusCode, body)
	}
	// Unsupported grant type.
	resp, body = doRequest(t, client, http.MethodPost, ts.URL+testBasePath+"/oauth/token", strings.NewReader("grant_type=client_credentials"), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `"unsupported_grant_type"`) {
		t.Fatalf("unsupported grant = %d %s", resp.StatusCode, body)
	}
	// Refresh token cannot be used as an access token, and code cannot either.
	for _, wrongToken := range []string{tokens.RefreshToken, code, tokens.AccessToken + "x"} {
		resp, body = doRequest(t, client, http.MethodPost, ts.URL+testBasePath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`), map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer " + wrongToken,
		})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("wrong token type accepted: %d %s", resp.StatusCode, body)
		}
	}

	// Missing Authorization -> 401 with resource metadata header, no error param.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+testBasePath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	req.Header.Set("Content-Type", "application/json")
	rawResp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rawBody, _ := io.ReadAll(rawResp.Body)
	rawResp.Body.Close()
	wantHeader := `Bearer resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mattermost", scope="mcp"`
	if rawResp.StatusCode != http.StatusUnauthorized || rawResp.Header.Get("WWW-Authenticate") != wantHeader {
		t.Fatalf("no-auth 401 = %d header=%q body=%s", rawResp.StatusCode, rawResp.Header.Get("WWW-Authenticate"), rawBody)
	}

	// Invalid bearer token -> 401 header includes error="invalid_token".
	resp, body = doRequest(t, client, http.MethodPost, ts.URL+testBasePath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer not-a-token",
	})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="invalid_token"`) ||
		!strings.Contains(resp.Header.Get("WWW-Authenticate"), `resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mattermost"`) ||
		!strings.Contains(resp.Header.Get("WWW-Authenticate"), `scope="mcp"`) {
		t.Fatalf("invalid token 401 = %d header=%q body=%s", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)
	}

	// Expired access token rejected.
	past := time.Now().Add(-2 * time.Hour)
	pastSigner, err := oauth.NewSignerWithClock(testSigningKey, func() time.Time { return past })
	if err != nil {
		t.Fatal(err)
	}
	expiredToken, err := pastSigner.Sign(oauth.Claims{
		Iss: testPublicURL, Aud: testPublicURL, Sub: "mattermost-mcp", Type: oauth.TypeAccess,
		ClientID: clientID, Scope: "mcp", Iat: past.Unix(), Exp: past.Add(time.Hour).Unix(), Jti: "expired",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Access token without mcp scope rejected.
	futureSigner, err := oauth.NewSignerWithClock(testSigningKey, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	noScopeToken, _ := futureSigner.Sign(oauth.Claims{
		Iss: testPublicURL, Aud: testPublicURL, Sub: "mattermost-mcp", Type: oauth.TypeAccess,
		ClientID: clientID, Scope: "offline_access", Iat: time.Now().Unix(), Exp: time.Now().Add(time.Hour).Unix(), Jti: "noscope",
	})
	for _, bad := range []string{expiredToken, noScopeToken} {
		resp, body = doRequest(t, client, http.MethodPost, ts.URL+testBasePath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`), map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer " + bad,
		})
		if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="invalid_token"`) {
			t.Fatalf("bad token accepted: %d header=%q body=%s", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)
		}
	}

	// Static MCP token still works when OAuth is also enabled.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "static-test-client", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + testBasePath,
		HTTPClient:           &http.Client{Transport: bearerTransport{token: "static-secret"}},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		t.Fatalf("static token connect with OAuth enabled: %v", err)
	}
	defer session.Close()
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_me", Arguments: map[string]any{}}); err != nil {
		t.Fatalf("static token get_me: %v", err)
	}
}

func TestHTTPOAuthDCRValidation(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	cfg := newTestConfig(fake, true, "")
	ts, _ := newTestHTTPServer(t, cfg)
	client := noRedirectClient()
	post := func(body string) (*http.Response, map[string]any) {
		resp, raw := doRequest(t, client, http.MethodPost, ts.URL+testBasePath+"/oauth/register", strings.NewReader(body), map[string]string{
			"Content-Type": "application/json",
		})
		var out map[string]any
		_ = json.Unmarshal([]byte(raw), &out)
		return resp, out
	}

	resp, out := post(`{"redirect_uris":["https://evil.example/callback"]}`)
	if resp.StatusCode != http.StatusBadRequest || out["error"] != "invalid_redirect_uri" {
		t.Fatalf("invalid redirect = %d %v", resp.StatusCode, out)
	}
	resp, out = post(`{}`)
	if resp.StatusCode != http.StatusBadRequest || out["error"] != "invalid_redirect_uri" {
		t.Fatalf("missing redirect_uris = %d %v", resp.StatusCode, out)
	}
	resp, out = post(`{"redirect_uris":["http://localhost:9999/cb"],"token_endpoint_auth_method":"client_secret_post"}`)
	if resp.StatusCode != http.StatusBadRequest || out["error"] != "invalid_client_metadata" {
		t.Fatalf("non-none auth method = %d %v", resp.StatusCode, out)
	}
	resp, body := doRequest(t, client, http.MethodPost, ts.URL+testBasePath+"/oauth/register", strings.NewReader(`{"redirect_uris":["https://chatgpt.com/connector/oauth/abc"],"client_name":"ChatGPT"}`), map[string]string{
		"Content-Type": "application/json",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("valid DCR = %d %s", resp.StatusCode, body)
	}
	var created map[string]any
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatalf("DCR JSON: %v (%s)", err, body)
	}
	for _, field := range []string{"client_id", "client_id_issued_at", "redirect_uris", "grant_types", "response_types", "token_endpoint_auth_method", "client_name"} {
		if _, ok := created[field]; !ok {
			t.Fatalf("DCR response missing %s: %s", field, body)
		}
	}
	if created["token_endpoint_auth_method"] != "none" || created["client_name"] != "ChatGPT" {
		t.Fatalf("DCR response = %v", created)
	}
	if _, ok := created["client_secret"]; ok {
		t.Fatalf("DCR returned client_secret: %s", body)
	}
}
