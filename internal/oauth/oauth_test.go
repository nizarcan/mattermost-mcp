package oauth

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testKey() []byte {
	return []byte("0123456789abcdef0123456789abcdef")
}

func TestSignerRoundTripAndValidation(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	signer, err := NewSignerWithClock(testKey(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	tok, err := signer.Sign(Claims{
		Iss: "https://mcp.example/mattermost", Aud: "https://mcp.example/mattermost",
		Sub: "mattermost-mcp", Type: TypeAccess, ClientID: "client-1", Scope: "mcp",
		Jti: "j1", Iat: now.Unix(), Exp: now.Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(tok, ".") != 2 {
		t.Fatalf("token is not compact JWT: %q", tok)
	}
	claims, err := signer.Verify(tok)
	if err != nil {
		t.Fatalf("Verify valid token: %v", err)
	}
	if claims.Type != TypeAccess || claims.Sub != "mattermost-mcp" || claims.Scope != "mcp" || claims.ClientID != "client-1" {
		t.Fatalf("claims = %+v", claims)
	}

	// Tampered signature rejected.
	parts := strings.Split(tok, ".")
	parts[2] = parts[2][:len(parts[2])-1] + "A"
	if parts[2] == strings.Split(tok, ".")[2] {
		parts[2] = parts[2][:len(parts[2])-1] + "B"
	}
	if _, err := signer.Verify(strings.Join(parts, ".")); err == nil {
		t.Fatal("tampered signature accepted")
	}

	// Tampered payload rejected.
	parts = strings.Split(tok, ".")
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	payload = bytes.Replace(payload, []byte(`"mcp"`), []byte(`"evil"`), 1)
	parts[1] = base64.RawURLEncoding.EncodeToString(payload)
	if _, err := signer.Verify(strings.Join(parts, ".")); err == nil {
		t.Fatal("tampered payload accepted")
	}

	// alg=none rejected even with a valid-looking signature field.
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	noneTok := header + "." + strings.Split(tok, ".")[1] + "."
	if _, err := signer.Verify(noneTok); err == nil {
		t.Fatal("alg=none accepted")
	}

	// A valid HMAC with HS384 header is still rejected.
	header384 := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS384","typ":"JWT"}`))
	input := header384 + "." + strings.Split(tok, ".")[1]
	mac := hmac.New(sha256.New, testKey())
	mac.Write([]byte(input))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if _, err := signer.Verify(input + "." + sig); err == nil {
		t.Fatal("HS384 accepted")
	}

	// Expired token rejected.
	now = now.Add(2 * time.Minute)
	if _, err := signer.Verify(tok); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired token err = %v", err)
	}

	// Future iat rejected.
	futureTok, _ := signer.Sign(Claims{
		Type: TypeAccess, Iat: now.Add(10 * time.Minute).Unix(), Exp: now.Add(time.Hour).Unix(),
	})
	if _, err := signer.Verify(futureTok); err == nil || !strings.Contains(err.Error(), "future") {
		t.Fatalf("future token err = %v", err)
	}

	// Missing type rejected.
	noType, _ := signer.Sign(Claims{Iat: now.Unix(), Exp: now.Add(time.Minute).Unix()})
	if _, err := signer.Verify(noType); err == nil {
		t.Fatal("token without type accepted")
	}

	// Garbage rejected.
	for _, bad := range []string{"", "a", "a.b", "a.b.c", ".b.c", "a..c", strings.Repeat("x", 100000)} {
		if _, err := signer.Verify(bad); err == nil {
			t.Fatalf("garbage token %q accepted", bad)
		}
	}

	// Short key rejected.
	if _, err := NewSigner([]byte("too-short")); err == nil {
		t.Fatal("short signing key accepted")
	}
}

func TestMatchGlobAndRedirectValidation(t *testing.T) {
	valid := []string{
		"http://localhost:8976/callback",
		"http://localhost:1234",
		"http://127.0.0.1:5555/oauth/callback?x=1",
		"https://claude.ai/api/mcp/auth_callback",
		"https://chatgpt.com/connector/oauth/abc123",
		"https://chatgpt.com/connector_platform_oauth_redirect",
		"https://vscode.dev/redirect",
		"https://insiders.vscode.dev/redirect",
		"https://antigravity.google/oauth-callback",
		"https://www.cursor.com/callback",
		"cursor://anysphere.cursor-mcp/oauth/cb",
		"https://oauth-redirect.googleusercontent.com/r/project-1",
		"https://grok.com/connectors-oauth-exchange-code/",
	}
	srv, err := NewServer(Options{Issuer: "https://mcp.example.com/mattermost", SigningKey: testKey(), Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range valid {
		if !srv.isAllowedRedirectURI(u) {
			t.Errorf("expected redirect URI allowed: %s", u)
		}
	}
	invalid := []string{
		"",
		"https://evil.example/callback",
		"http://localhost.evil.example:1234/cb",
		"https://claude.ai.evil.com/cb",
		"javascript:alert(1)",
		"http://localhost:8080/cb#fragment",
		"http://user:pass@localhost:8080/cb",
		"https://chatgpt.com/connector/oauth/abc with space",
		"https://grok.com/connectors-oauth-exchange-code",
	}
	for _, u := range invalid {
		if srv.isAllowedRedirectURI(u) {
			t.Errorf("expected redirect URI rejected: %s", u)
		}
	}

	// Extra configured patterns are honored and "*" crosses path separators.
	srv2, err := NewServer(Options{
		Issuer: "https://mcp.example.com", SigningKey: testKey(), Password: "pw",
		ExtraRedirectPatterns: []string{"https://example.org/*/callback"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !srv2.isAllowedRedirectURI("https://example.org/a/b/callback") {
		t.Fatal("extra pattern with multi-segment wildcard did not match")
	}
	if srv2.isAllowedRedirectURI("https://example.org/a/b/other") {
		t.Fatal("extra pattern matched wrong path")
	}

	// Direct matcher edge cases.
	cases := []struct {
		pattern, value string
		want           bool
	}{
		{"*", "anything/at/all", true},
		{"a*b*c", "aXXbYYc", true},
		{"a*b*c", "aXXbYY", false},
		{"**", "abc", true},
		{"abc", "abc", true},
		{"abc", "abd", false},
		{"", "", true},
		{"", "x", false},
		{"a?c", "abc", false},
	}
	for _, tc := range cases {
		if got := matchGlob(tc.pattern, tc.value); got != tc.want {
			t.Errorf("matchGlob(%q,%q)=%v want %v", tc.pattern, tc.value, got, tc.want)
		}
	}
}

func TestPKCEAndScopeAndPassword(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !verifyPKCE(verifier, challenge) {
		t.Fatal("valid PKCE rejected")
	}
	if verifyPKCE("wrong-verifier", challenge) {
		t.Fatal("wrong PKCE accepted")
	}
	if verifyPKCE("", challenge) || verifyPKCE(verifier, "") {
		t.Fatal("empty PKCE accepted")
	}
	if !validCodeChallenge(challenge) {
		t.Fatal("valid challenge rejected")
	}
	if validCodeChallenge("short") || validCodeChallenge(strings.Repeat("a", 129)) || validCodeChallenge(strings.Repeat("a", 42)+"!") {
		t.Fatal("invalid challenge accepted")
	}

	for _, raw := range []string{"", "mcp", "mcp offline_access", "offline_access mcp", "mcp mcp", "offline_access", "admin", "mcp admin", "openid profile"} {
		if _, err := normalizeScope(raw); err != nil {
			t.Errorf("normalizeScope(%q) error: %v", raw, err)
		}
	}
	if got, _ := normalizeScope("mcp offline_access mcp"); got != "mcp offline_access" {
		t.Fatalf("normalizeScope dedupe = %q", got)
	}
	if got, _ := normalizeScope("offline_access"); got != "mcp offline_access" {
		t.Fatalf("normalizeScope(offline_access) = %q", got)
	}
	if got, _ := normalizeScope("openid"); got != "mcp" {
		t.Fatalf("normalizeScope(openid) = %q", got)
	}

	srv, _ := NewServer(Options{Issuer: "https://mcp.example.com", SigningKey: testKey(), Password: "s3cret"})
	if !srv.checkPassword("s3cret") || srv.checkPassword("wrong") || srv.checkPassword("") {
		t.Fatal("password comparison wrong")
	}
}

func TestMetadataAndTokenClaims(t *testing.T) {
	srv, err := NewServer(Options{
		Issuer: "https://mcp.example.com/mattermost", BasePath: "/mattermost",
		SigningKey: testKey(), Password: "pw",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := srv.ProtectedResourceMetadataURL(); got != "https://mcp.example.com/.well-known/oauth-protected-resource/mattermost" {
		t.Fatalf("metadata URL = %q", got)
	}
	pm := srv.ProtectedResourceMetadata()
	if pm.Resource != "https://mcp.example.com/mattermost" || len(pm.AuthorizationServers) != 1 || pm.AuthorizationServers[0] != pm.Resource ||
		pm.ResourceName != "Mattermost MCP Server" || len(pm.ScopesSupported) != 2 {
		t.Fatalf("protected resource metadata = %+v", pm)
	}
	am := srv.AuthorizationServerMetadata()
	if am.Issuer != pm.Resource || am.AuthorizationEndpoint != pm.Resource+"/oauth/authorize" ||
		am.TokenEndpoint != pm.Resource+"/oauth/token" || am.RegistrationEndpoint != pm.Resource+"/oauth/register" {
		t.Fatalf("authorization server metadata = %+v", am)
	}
}

func TestRegistrationValidationErrors(t *testing.T) {
	srv, err := NewServer(Options{Issuer: "https://mcp.example.com/mattermost", SigningKey: testKey(), Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://example.com/oauth/register", strings.NewReader(body))
		rec := httptest.NewRecorder()
		srv.HandleRegister(rec, req)
		return rec
	}
	assertErr := func(rec *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if rec.Code != status {
			t.Fatalf("status = %d, want %d (%s)", rec.Code, status, rec.Body.String())
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("bad JSON: %v (%s)", err, rec.Body.String())
		}
		if body["error"] != code {
			t.Fatalf("error = %q, want %q (%s)", body["error"], code, rec.Body.String())
		}
	}
	assertErr(do(http.MethodGet, ""), http.StatusMethodNotAllowed, "invalid_request")
	assertErr(do(http.MethodPost, "not-json"), http.StatusBadRequest, "invalid_client_metadata")
	assertErr(do(http.MethodPost, `{}`), http.StatusBadRequest, "invalid_redirect_uri")
	assertErr(do(http.MethodPost, `{"redirect_uris":["https://evil.example/cb"]}`), http.StatusBadRequest, "invalid_redirect_uri")
	assertErr(do(http.MethodPost, `{"redirect_uris":["http://localhost:9999/cb"],"token_endpoint_auth_method":"client_secret_basic"}`), http.StatusBadRequest, "invalid_client_metadata")
	assertErr(do(http.MethodPost, `{"redirect_uris":["http://localhost:9999/cb"],"grant_types":["client_credentials"]}`), http.StatusBadRequest, "invalid_client_metadata")
	assertErr(do(http.MethodPost, `{"redirect_uris":["http://localhost:9999/cb"],"response_types":["token"]}`), http.StatusBadRequest, "invalid_client_metadata")
}

func TestLoginFailureLimiter(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	srv, err := NewServer(Options{
		Issuer: "https://mcp.example.com", SigningKey: testKey(), Password: "pw",
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < loginFailureLimit; i++ {
		if !srv.allowLoginAttempt("1.2.3.4") {
			t.Fatalf("attempt %d unexpectedly blocked", i)
		}
		srv.recordLoginFailure("1.2.3.4")
	}
	if srv.allowLoginAttempt("1.2.3.4") {
		t.Fatal("attempt after limit allowed")
	}
	if !srv.allowLoginAttempt("5.6.7.8") {
		t.Fatal("different IP blocked")
	}
	now = now.Add(loginFailureWindow + time.Second)
	if !srv.allowLoginAttempt("1.2.3.4") {
		t.Fatal("IP still blocked after window")
	}
}

func TestAllowedRedirectViaDCR(t *testing.T) {
	srv, err := NewServer(Options{
		Issuer: "https://mcp.example.com/mattermost", SigningKey: testKey(), Password: "pw",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"redirect_uris":["http://localhost:1234/callback"],"client_name":"Test Client"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.HandleRegister(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		ClientID     string   `json:"client_id"`
		RedirectURIs []string `json:"redirect_uris"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
		ClientName   string   `json:"client_name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.ClientID == "" || resp.AuthMethod != "none" || resp.ClientName != "Test Client" || len(resp.RedirectURIs) != 1 {
		t.Fatalf("register response = %+v", resp)
	}
	if _, err := srv.verifyClient(resp.ClientID); err != nil {
		t.Fatalf("registered client_id not verifiable: %v", err)
	}
}
