package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	DefaultTokenTTL   = time.Hour
	DefaultRefreshTTL = 30 * 24 * time.Hour

	authCodeTTL        = 120 * time.Second
	loginRequestTTL    = 10 * time.Minute
	clientTokenTTL     = 365 * 24 * time.Hour
	loginFailureLimit  = 10
	loginFailureWindow = time.Minute
	maxFormBytes       = 128 << 10
	maxRegisterBytes   = 64 << 10
)

// ProtectedResourceMetadata is the RFC 9728 metadata document.
type ProtectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ScopesSupported        []string `json:"scopes_supported"`
	ResourceName           string   `json:"resource_name"`
}

// AuthorizationServerMetadata is the RFC 8414 metadata document.
type AuthorizationServerMetadata struct {
	Issuer                            string   `json:"issuer"`
	AuthorizationEndpoint             string   `json:"authorization_endpoint"`
	TokenEndpoint                     string   `json:"token_endpoint"`
	RegistrationEndpoint              string   `json:"registration_endpoint"`
	ResponseTypesSupported            []string `json:"response_types_supported"`
	GrantTypesSupported               []string `json:"grant_types_supported"`
	CodeChallengeMethodsSupported     []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethodsSupported []string `json:"token_endpoint_auth_methods_supported"`
	ScopesSupported                   []string `json:"scopes_supported"`
}

// Options configures the authorization server.
type Options struct {
	Issuer                string
	BasePath              string
	SigningKey            []byte
	Password              string
	TokenTTL              time.Duration
	RefreshTTL            time.Duration
	ExtraRedirectPatterns []string
	Logger                *slog.Logger
	Now                   func() time.Time
}

// Server is a self-contained OAuth 2.1 authorization server with dynamic
// client registration and PKCE (S256 only). All credentials are stateless
// signed tokens; the only in-memory state is a short-lived authorization code
// replay guard and a crude per-IP login failure limiter.
type Server struct {
	issuer      string
	basePath    string
	signer      *Signer
	passwordSum [32]byte
	tokenTTL    time.Duration
	refreshTTL  time.Duration
	patterns    []string
	logger      *slog.Logger

	now func() time.Time

	mu        sync.Mutex
	usedCodes map[string]int64
	failures  map[string][]time.Time
}

// NewServer validates options and constructs the authorization server.
func NewServer(opts Options) (*Server, error) {
	issuer := strings.TrimRight(strings.TrimSpace(opts.Issuer), "/")
	if issuer == "" {
		return nil, errors.New("OAuth issuer (public URL) is required")
	}
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("invalid OAuth issuer %q", opts.Issuer)
	}
	if opts.Password == "" {
		return nil, errors.New("OAuth password is required")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	signer, err := NewSignerWithClock(opts.SigningKey, now)
	if err != nil {
		return nil, err
	}
	tokenTTL := opts.TokenTTL
	if tokenTTL <= 0 {
		tokenTTL = DefaultTokenTTL
	}
	refreshTTL := opts.RefreshTTL
	if refreshTTL <= 0 {
		refreshTTL = DefaultRefreshTTL
	}
	patterns := make([]string, 0, len(DefaultRedirectPatterns)+len(opts.ExtraRedirectPatterns))
	patterns = append(patterns, DefaultRedirectPatterns...)
	for _, p := range opts.ExtraRedirectPatterns {
		p = strings.TrimSpace(p)
		if p != "" {
			patterns = append(patterns, p)
		}
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	basePath := strings.TrimRight(strings.TrimSpace(opts.BasePath), "/")
	if basePath != "" && !strings.HasPrefix(basePath, "/") {
		basePath = "/" + basePath
	}
	return &Server{
		issuer:      issuer,
		basePath:    basePath,
		signer:      signer,
		passwordSum: sha256.Sum256([]byte(opts.Password)),
		tokenTTL:    tokenTTL,
		refreshTTL:  refreshTTL,
		patterns:    patterns,
		logger:      logger,
		now:         now,
		usedCodes:   make(map[string]int64),
		failures:    make(map[string][]time.Time),
	}, nil
}

// Issuer returns the OAuth issuer / resource identifier.
func (s *Server) Issuer() string { return s.issuer }

// ProtectedResourceMetadataURL returns the RFC 9728 metadata URL derived from
// the issuer: scheme://host/.well-known/oauth-protected-resource<issuer-path>.
func (s *Server) ProtectedResourceMetadataURL() string {
	u, err := url.Parse(s.issuer)
	if err != nil || u.Host == "" {
		return s.issuer + "/.well-known/oauth-protected-resource"
	}
	suffix := strings.TrimRight(u.Path, "/")
	if suffix == "" {
		suffix = s.basePath
	}
	return u.Scheme + "://" + u.Host + "/.well-known/oauth-protected-resource" + suffix
}

// ProtectedResourceMetadata returns the protected resource metadata document.
func (s *Server) ProtectedResourceMetadata() ProtectedResourceMetadata {
	return ProtectedResourceMetadata{
		Resource:               s.issuer,
		AuthorizationServers:   []string{s.issuer},
		BearerMethodsSupported: []string{"header"},
		ScopesSupported:        []string{"mcp", "offline_access"},
		ResourceName:           "Mattermost MCP Server",
	}
}

// AuthorizationServerMetadata returns the authorization server metadata.
func (s *Server) AuthorizationServerMetadata() AuthorizationServerMetadata {
	return AuthorizationServerMetadata{
		Issuer:                            s.issuer,
		AuthorizationEndpoint:             s.issuer + "/oauth/authorize",
		TokenEndpoint:                     s.issuer + "/oauth/token",
		RegistrationEndpoint:              s.issuer + "/oauth/register",
		ResponseTypesSupported:            []string{"code"},
		GrantTypesSupported:               []string{"authorization_code", "refresh_token"},
		CodeChallengeMethodsSupported:     []string{"S256"},
		TokenEndpointAuthMethodsSupported: []string{"none"},
		ScopesSupported:                   []string{"mcp", "offline_access"},
	}
}

// ValidateAccessToken verifies a bearer access token: signature, type, issuer,
// audience, expiration, and the "mcp" scope.
func (s *Server) ValidateAccessToken(raw string) (*Claims, error) {
	c, err := s.signer.Verify(raw)
	if err != nil {
		return nil, err
	}
	if c.Type != TypeAccess {
		return nil, errors.New("not an access token")
	}
	if c.Iss != s.issuer || c.Aud != s.issuer || c.Sub != "mattermost-mcp" {
		return nil, errors.New("invalid token issuer or audience")
	}
	if !scopeContains(c.Scope, "mcp") {
		return nil, errors.New("access token lacks mcp scope")
	}
	return c, nil
}

func (s *Server) validateIssuerAudience(c *Claims) bool {
	return c.Iss == s.issuer && c.Aud == s.issuer
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func scopeContains(scope, want string) bool {
	for _, f := range strings.Fields(scope) {
		if f == want {
			return true
		}
	}
	return false
}

// normalizeScope always grants the single "mcp" scope and preserves a request
// for "offline_access" (refresh tokens). Unknown scopes requested by clients
// (for example openid/profile from generic OAuth libraries) are ignored rather
// than rejected so third-party MCP clients can complete the flow.
func normalizeScope(raw string) (string, error) {
	out := []string{"mcp"}
	for _, f := range strings.Fields(raw) {
		if f == "offline_access" {
			out = append(out, "offline_access")
			break
		}
	}
	return strings.Join(out, " "), nil
}

func validCodeChallenge(c string) bool {
	if len(c) < 43 || len(c) > 128 {
		return false
	}
	for i := 0; i < len(c); i++ {
		ch := c[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			continue
		}
		return false
	}
	return true
}

func verifyPKCE(verifier, challenge string) bool {
	if verifier == "" || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

func (s *Server) isAllowedRedirectURI(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Fragment != "" || u.User != nil {
		return false
	}
	if (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Host == "" {
		return false
	}
	for _, p := range s.patterns {
		if matchGlob(p, raw) {
			return true
		}
	}
	return false
}

func (s *Server) checkPassword(provided string) bool {
	sum := sha256.Sum256([]byte(provided))
	return subtle.ConstantTimeCompare(sum[:], s.passwordSum[:]) == 1
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) allowLoginAttempt(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	cutoff := now.Add(-loginFailureWindow)
	list := s.failures[ip]
	kept := list[:0]
	for _, t := range list {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(s.failures, ip)
	} else {
		s.failures[ip] = kept
	}
	return len(kept) < loginFailureLimit
}

func (s *Server) recordLoginFailure(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.failures[ip] = append(s.failures[ip], now)
}

func (s *Server) clearLoginFailures(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failures, ip)
}

func (s *Server) consumeCode(jti string, exp int64) bool {
	if jti == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().Unix()
	for k, e := range s.usedCodes {
		if e <= now {
			delete(s.usedCodes, k)
		}
	}
	if _, used := s.usedCodes[jti]; used {
		return false
	}
	s.usedCodes[jti] = exp
	return true
}

func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":             code,
		"error_description": description,
	})
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// HandleRegister implements RFC 7591 dynamic client registration for public
// PKCE clients (token_endpoint_auth_method=none).
func (s *Server) HandleRegister(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeOAuthError(w, http.StatusMethodNotAllowed, "invalid_request", "registration endpoint requires POST")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRegisterBytes)
	var req struct {
		RedirectURIs            []string `json:"redirect_uris"`
		ClientName              string   `json:"client_name"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		Scope                   string   `json:"scope"`
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "invalid JSON body")
		return
	}
	if len(req.RedirectURIs) == 0 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris is required and must be non-empty")
		return
	}
	for _, uri := range req.RedirectURIs {
		if !s.isAllowedRedirectURI(uri) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri is not allowed: "+uri)
			return
		}
	}
	method := req.TokenEndpointAuthMethod
	if method == "" {
		method = "none"
	}
	if method != "none" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "only token_endpoint_auth_method=none is supported")
		return
	}
	grantTypes := req.GrantTypes
	if len(grantTypes) == 0 {
		grantTypes = []string{"authorization_code", "refresh_token"}
	}
	for _, g := range grantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported grant_type: "+g)
			return
		}
	}
	responseTypes := req.ResponseTypes
	if len(responseTypes) == 0 {
		responseTypes = []string{"code"}
	}
	for _, rt := range responseTypes {
		if rt != "code" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported response_type: "+rt)
			return
		}
	}
	id, err := randomString(16)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "invalid_request", "could not generate client_id")
		return
	}
	now := s.now()
	clientID, err := s.signer.Sign(Claims{
		Iss:          s.issuer,
		Aud:          s.issuer,
		Jti:          id,
		Type:         TypeClient,
		RedirectURIs: req.RedirectURIs,
		ClientName:   req.ClientName,
		Scope:        strings.TrimSpace(req.Scope),
		Iat:          now.Unix(),
		Exp:          now.Add(clientTokenTTL).Unix(),
	})
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "invalid_request", "could not sign client_id")
		return
	}
	resp := struct {
		ClientID                string   `json:"client_id"`
		ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
		RedirectURIs            []string `json:"redirect_uris"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		ClientName              string   `json:"client_name"`
		Scope                   string   `json:"scope,omitempty"`
	}{
		ClientID:                clientID,
		ClientIDIssuedAt:        now.Unix(),
		RedirectURIs:            req.RedirectURIs,
		GrantTypes:              grantTypes,
		ResponseTypes:           responseTypes,
		TokenEndpointAuthMethod: "none",
		ClientName:              req.ClientName,
		Scope:                   strings.TrimSpace(req.Scope),
	}
	writeJSONResponse(w, http.StatusCreated, resp)
}

func (s *Server) verifyClient(raw string) (*Claims, error) {
	c, err := s.signer.Verify(raw)
	if err != nil {
		return nil, err
	}
	if c.Type != TypeClient {
		return nil, errors.New("not a client token")
	}
	if !s.validateIssuerAudience(c) {
		return nil, errors.New("invalid client issuer or audience")
	}
	if len(c.RedirectURIs) == 0 {
		return nil, errors.New("client has no redirect_uris")
	}
	return c, nil
}

func clientHasRedirect(c *Claims, uri string) bool {
	for _, u := range c.RedirectURIs {
		if u == uri {
			return true
		}
	}
	return false
}

func redirectHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return raw
	}
	if u.Host != "" {
		return u.Host
	}
	if u.Scheme != "" {
		return u.Scheme
	}
	return raw
}

var loginPageTemplate = template.Must(template.New("login").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Mattermost MCP</title>
<style>
body { font-family: system-ui, -apple-system, sans-serif; background: #f4f5f7; color: #1f2328; margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center; }
main { background: #fff; border: 1px solid #d0d7de; border-radius: 10px; padding: 2rem; width: min(92vw, 26rem); box-shadow: 0 4px 16px rgba(0,0,0,.06); }
h1 { font-size: 1.35rem; margin: 0 0 .5rem; }
p { line-height: 1.45; margin: .5rem 0; }
.meta { color: #57606a; font-size: .92rem; }
.error { background: #ffebe9; border: 1px solid #ff8182; color: #82071e; border-radius: 6px; padding: .6rem .75rem; margin: 1rem 0; }
label { display: block; font-weight: 600; margin: 1rem 0 .35rem; }
input[type=password] { box-sizing: border-box; width: 100%; padding: .65rem .75rem; font: inherit; border: 1px solid #d0d7de; border-radius: 6px; }
button { margin-top: 1.1rem; width: 100%; padding: .7rem; font: inherit; font-weight: 600; color: #fff; background: #1f883d; border: 0; border-radius: 6px; cursor: pointer; }
button:hover { background: #1a7f37; }
</style>
</head>
<body>
<main>
<h1>Mattermost MCP</h1>
<p>Authorize <strong>{{.ClientName}}</strong> to access the Mattermost MCP server.</p>
<p class="meta">Redirect host: <code>{{.RedirectHost}}</code></p>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
<form method="post" action="{{.Action}}">
<input type="hidden" name="request" value="{{.RequestToken}}">
<label for="password">Password</label>
<input id="password" name="password" type="password" autocomplete="current-password" autofocus required>
<button type="submit">Authorize</button>
</form>
</main>
</body>
</html>
`))

func setAuthorizeHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'")
}

var htmlErrorTemplate = template.Must(template.New("error").Parse(`<!DOCTYPE html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Mattermost MCP - {{.Title}}</title></head>
<body><h1>{{.Title}}</h1><p>{{.Message}}</p></body>
</html>
`))

func (s *Server) writeHTMLError(w http.ResponseWriter, status int, title, message string) {
	setAuthorizeHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = htmlErrorTemplate.Execute(w, map[string]string{"Title": title, "Message": message})
}

func (s *Server) renderLogin(w http.ResponseWriter, status int, requestToken, clientName, redirectURI, errMsg string) {
	setAuthorizeHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	data := struct {
		Action       string
		RequestToken string
		ClientName   string
		RedirectHost string
		Error        string
	}{
		Action:       s.basePath + "/oauth/authorize",
		RequestToken: requestToken,
		ClientName:   clientName,
		RedirectHost: redirectHost(redirectURI),
		Error:        errMsg,
	}
	if data.ClientName == "" {
		data.ClientName = "MCP client"
	}
	w.WriteHeader(status)
	if err := loginPageTemplate.Execute(w, data); err != nil {
		s.logger.Error("render login page failed", "error", err.Error())
	}
}

// HandleAuthorize implements the interactive authorization endpoint. GET
// validates the request and renders a password login page; POST verifies the
// password and redirects with an authorization code.
func (s *Server) HandleAuthorize(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleAuthorizeGet(w, r)
	case http.MethodPost:
		s.handleAuthorizePost(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		s.writeHTMLError(w, http.StatusMethodNotAllowed, "Method not allowed", "Use GET to start authorization or POST to submit the password form.")
	}
}

func (s *Server) handleAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fail := func(msg string) {
		s.writeHTMLError(w, http.StatusBadRequest, "Invalid authorization request", msg)
	}
	if q.Get("response_type") != "code" {
		fail("response_type must be code")
		return
	}
	clientIDRaw := q.Get("client_id")
	if clientIDRaw == "" {
		fail("client_id is required")
		return
	}
	client, err := s.verifyClient(clientIDRaw)
	if err != nil {
		fail("client_id is invalid or expired")
		return
	}
	redirectURI := q.Get("redirect_uri")
	if redirectURI == "" {
		fail("redirect_uri is required")
		return
	}
	if !clientHasRedirect(client, redirectURI) || !s.isAllowedRedirectURI(redirectURI) {
		fail("redirect_uri is not registered for this client or is not allowed")
		return
	}
	if q.Get("code_challenge_method") != "S256" {
		fail("code_challenge_method must be S256")
		return
	}
	codeChallenge := q.Get("code_challenge")
	if !validCodeChallenge(codeChallenge) {
		fail("code_challenge must be 43-128 base64url characters")
		return
	}
	scope, err := normalizeScope(q.Get("scope"))
	if err != nil {
		fail("invalid_scope: " + err.Error())
		return
	}
	resource := q.Get("resource")
	if resource != "" && resource != s.issuer && resource != s.issuer+"/" {
		fail("resource does not match this MCP server")
		return
	}
	state := q.Get("state")
	if len(state) > 2048 {
		fail("state is too long")
		return
	}
	now := s.now()
	nonce, err := randomString(16)
	if err != nil {
		s.writeHTMLError(w, http.StatusInternalServerError, "Server error", "Could not create authorization request.")
		return
	}
	reqToken, err := s.signer.Sign(Claims{
		Iss:                 s.issuer,
		Aud:                 s.issuer,
		Jti:                 nonce,
		Type:                TypeRequest,
		ClientID:            clientIDRaw,
		RedirectURI:         redirectURI,
		ResponseType:        "code",
		CodeChallenge:       codeChallenge,
		CodeChallengeMethod: "S256",
		State:               state,
		Scope:               scope,
		Resource:            resource,
		Iat:                 now.Unix(),
		Exp:                 now.Add(loginRequestTTL).Unix(),
	})
	if err != nil {
		s.writeHTMLError(w, http.StatusInternalServerError, "Server error", "Could not create authorization request.")
		return
	}
	s.renderLogin(w, http.StatusOK, reqToken, client.ClientName, redirectURI, "")
}

func (s *Server) handleAuthorizePost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		s.writeHTMLError(w, http.StatusBadRequest, "Invalid request", "The authorization form could not be parsed.")
		return
	}
	reqRaw := r.PostFormValue("request")
	if reqRaw == "" {
		s.writeHTMLError(w, http.StatusBadRequest, "Invalid authorization request", "Missing authorization request token.")
		return
	}
	reqClaims, err := s.signer.Verify(reqRaw)
	if err != nil || reqClaims.Type != TypeRequest || !s.validateIssuerAudience(reqClaims) {
		s.writeHTMLError(w, http.StatusBadRequest, "Invalid authorization request", "The authorization request is invalid or expired. Start again from your MCP client.")
		return
	}
	if reqClaims.ResponseType != "code" || reqClaims.CodeChallengeMethod != "S256" || !validCodeChallenge(reqClaims.CodeChallenge) ||
		reqClaims.ClientID == "" || reqClaims.RedirectURI == "" || !s.isAllowedRedirectURI(reqClaims.RedirectURI) {
		s.writeHTMLError(w, http.StatusBadRequest, "Invalid authorization request", "The authorization request is malformed. Start again from your MCP client.")
		return
	}
	if _, err := normalizeScope(reqClaims.Scope); err != nil {
		s.writeHTMLError(w, http.StatusBadRequest, "Invalid authorization request", "The authorization request has an invalid scope.")
		return
	}
	client, err := s.verifyClient(reqClaims.ClientID)
	if err != nil || !clientHasRedirect(client, reqClaims.RedirectURI) {
		s.writeHTMLError(w, http.StatusBadRequest, "Invalid authorization request", "The authorization request references an invalid client or redirect URI.")
		return
	}

	ip := clientIP(r)
	if !s.allowLoginAttempt(ip) {
		s.writeHTMLError(w, http.StatusTooManyRequests, "Too many attempts", "Too many failed login attempts. Wait a minute and try again.")
		return
	}
	password := r.PostFormValue("password")
	if !s.checkPassword(password) {
		s.recordLoginFailure(ip)
		s.logger.Warn("OAuth login failed", "remote_ip", ip)
		s.renderLogin(w, http.StatusUnauthorized, reqRaw, client.ClientName, reqClaims.RedirectURI, "Incorrect password. Try again.")
		return
	}
	s.clearLoginFailures(ip)

	now := s.now()
	jti, err := randomString(16)
	if err != nil {
		s.writeHTMLError(w, http.StatusInternalServerError, "Server error", "Could not create authorization code.")
		return
	}
	code, err := s.signer.Sign(Claims{
		Iss:                 s.issuer,
		Aud:                 s.issuer,
		Sub:                 "mattermost-mcp",
		Jti:                 jti,
		Type:                TypeCode,
		ClientID:            reqClaims.ClientID,
		RedirectURI:         reqClaims.RedirectURI,
		CodeChallenge:       reqClaims.CodeChallenge,
		CodeChallengeMethod: "S256",
		Scope:               reqClaims.Scope,
		Iat:                 now.Unix(),
		Exp:                 now.Add(authCodeTTL).Unix(),
	})
	if err != nil {
		s.writeHTMLError(w, http.StatusInternalServerError, "Server error", "Could not create authorization code.")
		return
	}
	target, err := url.Parse(reqClaims.RedirectURI)
	if err != nil {
		s.writeHTMLError(w, http.StatusInternalServerError, "Server error", "Invalid redirect URI.")
		return
	}
	q := target.Query()
	q.Set("code", code)
	if reqClaims.State != "" {
		q.Set("state", reqClaims.State)
	}
	target.RawQuery = q.Encode()
	setNoStore(w)
	w.Header().Set("Location", target.String())
	w.WriteHeader(http.StatusFound)
}

// HandleToken implements the token endpoint for authorization_code and
// refresh_token grants.
func (s *Server) HandleToken(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeOAuthError(w, http.StatusMethodNotAllowed, "invalid_request", "token endpoint requires POST")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "could not parse form body")
		return
	}
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		s.handleAuthorizationCode(w, r)
	case "refresh_token":
		s.handleRefreshToken(w, r)
	case "":
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "grant_type is required")
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "unsupported grant_type")
	}
}

type issuedTokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64
	Scope        string
}

func (s *Server) issueTokens(clientID, scope string) (*issuedTokens, error) {
	now := s.now()
	accessJTI, err := randomString(16)
	if err != nil {
		return nil, err
	}
	refreshJTI, err := randomString(24)
	if err != nil {
		return nil, err
	}
	access, err := s.signer.Sign(Claims{
		Iss:      s.issuer,
		Aud:      s.issuer,
		Sub:      "mattermost-mcp",
		Jti:      accessJTI,
		Type:     TypeAccess,
		ClientID: clientID,
		Scope:    scope,
		Iat:      now.Unix(),
		Exp:      now.Add(s.tokenTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	refresh, err := s.signer.Sign(Claims{
		Iss:      s.issuer,
		Aud:      s.issuer,
		Sub:      "mattermost-mcp",
		Jti:      refreshJTI,
		Type:     TypeRefresh,
		ClientID: clientID,
		Scope:    scope,
		Iat:      now.Unix(),
		Exp:      now.Add(s.refreshTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	return &issuedTokens{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    int64(s.tokenTTL / time.Second),
		Scope:        scope,
	}, nil
}

func writeTokenResponse(w http.ResponseWriter, tokens *issuedTokens) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
	}{
		AccessToken:  tokens.AccessToken,
		TokenType:    "Bearer",
		ExpiresIn:    tokens.ExpiresIn,
		RefreshToken: tokens.RefreshToken,
		Scope:        tokens.Scope,
	})
}

func (s *Server) handleAuthorizationCode(w http.ResponseWriter, r *http.Request) {
	codeRaw := r.PostFormValue("code")
	redirectURI := r.PostFormValue("redirect_uri")
	clientID := r.PostFormValue("client_id")
	verifier := r.PostFormValue("code_verifier")
	switch {
	case codeRaw == "":
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "code is required")
		return
	case redirectURI == "":
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "redirect_uri is required")
		return
	case clientID == "":
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "client_id is required")
		return
	case verifier == "":
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "code_verifier is required")
		return
	}
	claims, err := s.signer.Verify(codeRaw)
	if err != nil || claims.Type != TypeCode || !s.validateIssuerAudience(claims) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "authorization code is invalid or expired")
		return
	}
	if claims.ClientID != clientID {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "client_id does not match the authorization code")
		return
	}
	if claims.RedirectURI != redirectURI {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization code")
		return
	}
	if !verifyPKCE(verifier, claims.CodeChallenge) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid code_verifier")
		return
	}
	scope := claims.Scope
	if scope == "" {
		scope = "mcp"
	}
	if !scopeContains(scope, "mcp") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "authorization code has invalid scope")
		return
	}
	if !s.consumeCode(claims.Jti, claims.Exp) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "authorization code has already been used")
		return
	}
	tokens, err := s.issueTokens(clientID, scope)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "invalid_request", "could not issue tokens")
		return
	}
	writeTokenResponse(w, tokens)
}

func (s *Server) handleRefreshToken(w http.ResponseWriter, r *http.Request) {
	refreshRaw := r.PostFormValue("refresh_token")
	clientID := r.PostFormValue("client_id")
	switch {
	case refreshRaw == "":
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	case clientID == "":
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "client_id is required")
		return
	}
	claims, err := s.signer.Verify(refreshRaw)
	if err != nil || claims.Type != TypeRefresh || !s.validateIssuerAudience(claims) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "refresh token is invalid or expired")
		return
	}
	if claims.ClientID != clientID {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "client_id does not match the refresh token")
		return
	}
	scope := claims.Scope
	if scope == "" {
		scope = "mcp"
	}
	if !scopeContains(scope, "mcp") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "refresh token has invalid scope")
		return
	}
	tokens, err := s.issueTokens(clientID, scope)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "invalid_request", "could not issue tokens")
		return
	}
	writeTokenResponse(w, tokens)
}
