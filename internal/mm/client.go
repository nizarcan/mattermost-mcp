package mm

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Options configures a Mattermost API client.
type Options struct {
	BaseURL    string
	AuthMode   string // token, password, or cookie
	Token      string // PAT/bot token, or cached session token for password mode
	Username   string
	Password   string
	MFAToken   string
	Cookie     string // MMAUTHTOKEN value
	CSRF       string
	UserID     string
	Timeout    time.Duration
	MaxRetries int
	// RetryBaseDelay is the base exponential backoff delay. Defaults to 200ms.
	// Tests set this small.
	RetryBaseDelay time.Duration
	VerifySSL      bool
	ExtraCACerts   string
	CacheTTL       time.Duration
	Logger         *slog.Logger
	UserAgent      string
	Now            func() time.Time
}

// Client talks to the Mattermost REST API v4.
type Client struct {
	baseURL        string
	httpClient     *http.Client
	authMode       string
	username       string
	password       string
	mfaToken       string
	cookie         string
	csrf           string
	userID         string
	userAgent      string
	maxRetries     int
	retryBaseDelay time.Duration
	cacheTTL       time.Duration
	now            func() time.Time
	logger         *slog.Logger

	loginMu  sync.Mutex
	authMu   sync.RWMutex
	token    string
	tokenGen uint64

	channelCache *ttlCache[*Channel]
	teamCache    *ttlCache[*Team]
	userCache    *ttlCache[*User]
	meCache      *ttlCache[*User]
}

// NewClient constructs a client with a tuned, pooled HTTP transport, TLS
// settings, retries, and metadata caches.
func NewClient(opts Options) (*Client, error) {
	mode := strings.ToLower(strings.TrimSpace(opts.AuthMode))
	if mode == "" {
		switch {
		case opts.Token != "":
			mode = "token"
		case opts.Cookie != "":
			mode = "cookie"
		case opts.Username != "" || opts.Password != "":
			mode = "password"
		default:
			return nil, fmt.Errorf("no Mattermost credentials supplied")
		}
	}
	switch mode {
	case "token":
		if opts.Token == "" {
			return nil, fmt.Errorf("token authentication requires a token")
		}
	case "password":
		if opts.Username == "" || opts.Password == "" {
			return nil, fmt.Errorf("password authentication requires a username and password")
		}
	case "cookie":
		if opts.Cookie == "" {
			return nil, fmt.Errorf("cookie authentication requires a cookie")
		}
	default:
		return nil, fmt.Errorf("unsupported auth mode %q", opts.AuthMode)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	maxRetries := opts.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	baseDelay := opts.RetryBaseDelay
	if baseDelay <= 0 {
		baseDelay = 200 * time.Millisecond
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	userAgent := opts.UserAgent
	if userAgent == "" {
		userAgent = "mattermost-mcp"
	}

	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		// #nosec G402 -- explicitly controlled by --insecure / MATTERMOST_VERIFY_SSL.
		InsecureSkipVerify: !opts.VerifySSL,
	}
	if opts.ExtraCACerts != "" {
		pemData, err := os.ReadFile(opts.ExtraCACerts)
		if err != nil {
			return nil, fmt.Errorf("read extra CA certificates %s: %w", opts.ExtraCACerts, err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pemData) {
			return nil, fmt.Errorf("no valid PEM certificates found in %s", opts.ExtraCACerts)
		}
		tlsConfig.RootCAs = pool
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyFromEnvironment
	transport.TLSClientConfig = tlsConfig
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 20
	transport.IdleConnTimeout = 90 * time.Second
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ExpectContinueTimeout = time.Second
	transport.ForceAttemptHTTP2 = true

	httpClient := &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			// Do not follow redirects: this avoids forwarding auth headers and
			// surfaces unexpected redirects (for example SSO login pages) as
			// explicit API errors.
			return http.ErrUseLastResponse
		},
	}

	return &Client{
		baseURL:        strings.TrimRight(opts.BaseURL, "/"),
		httpClient:     httpClient,
		authMode:       mode,
		username:       opts.Username,
		password:       opts.Password,
		mfaToken:       opts.MFAToken,
		cookie:         opts.Cookie,
		csrf:           opts.CSRF,
		userID:         opts.UserID,
		userAgent:      userAgent,
		maxRetries:     maxRetries,
		retryBaseDelay: baseDelay,
		cacheTTL:       opts.CacheTTL,
		now:            now,
		logger:         logger,
		token:          opts.Token,
		channelCache:   newTTLCache[*Channel](),
		teamCache:      newTTLCache[*Team](),
		userCache:      newTTLCache[*User](),
		meCache:        newTTLCache[*User](),
	}, nil
}

// AuthMode returns the resolved authentication mode.
func (c *Client) AuthMode() string { return c.authMode }

// SessionToken returns the current session/PAT token (empty in cookie mode).
func (c *Client) SessionToken() string {
	c.authMu.RLock()
	defer c.authMu.RUnlock()
	return c.token
}

// APIError is returned for non-2xx Mattermost API responses. It preserves the
// HTTP status code and the server's message verbatim.
type APIError struct {
	StatusCode    int
	Method        string
	Path          string
	ID            string
	Message       string
	DetailedError string
	RequestID     string
	Raw           string
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = e.Raw
	}
	if msg == "" {
		msg = http.StatusText(e.StatusCode)
	}
	if len(msg) > 1024 {
		msg = msg[:1024] + "..."
	}
	where := ""
	if e.Method != "" || e.Path != "" {
		where = fmt.Sprintf(" (%s %s)", e.Method, e.Path)
	}
	s := fmt.Sprintf("Mattermost API error: HTTP %d%s: %s", e.StatusCode, where, msg)
	if e.DetailedError != "" && e.DetailedError != e.Message {
		s += " [" + e.DetailedError + "]"
	}
	return s
}

// IsNotFound reports whether err is a Mattermost API 404 error.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.StatusCode == http.StatusNotFound
}

// StatusCode returns the HTTP status code carried by err, or 0.
func StatusCode(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.StatusCode
	}
	return 0
}

func checkResponse(resp *http.Response, method, path string) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	ae := &APIError{
		StatusCode: resp.StatusCode,
		Method:     method,
		Path:       path,
		Raw:        strings.TrimSpace(string(data)),
	}
	var parsed struct {
		ID            string `json:"id"`
		Message       string `json:"message"`
		DetailedError string `json:"detailed_error"`
		RequestID     string `json:"request_id"`
	}
	if err := json.Unmarshal(data, &parsed); err == nil {
		ae.ID = parsed.ID
		ae.Message = parsed.Message
		ae.DetailedError = parsed.DetailedError
		ae.RequestID = parsed.RequestID
	}
	if len(ae.Raw) > 1024 {
		ae.Raw = ae.Raw[:1024] + "..."
	}
	return ae
}

func decodeJSONBody(r io.Reader, out any) error {
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r, 1<<20))
		return nil
	}
	dec := json.NewDecoder(r)
	if err := dec.Decode(out); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return nil
}

type authSnapshot struct {
	mode   string
	token  string
	csrf   string
	gen    uint64
	userID string
}

func (c *Client) snapshot() authSnapshot {
	if c.authMode == "password" {
		c.authMu.RLock()
		defer c.authMu.RUnlock()
		return authSnapshot{mode: c.authMode, token: c.token, gen: c.tokenGen, userID: c.userID}
	}
	c.authMu.RLock()
	defer c.authMu.RUnlock()
	token := c.token
	if c.authMode == "cookie" {
		token = c.cookie
	}
	return authSnapshot{mode: c.authMode, token: token, csrf: c.csrf, userID: c.userID}
}

func isMutating(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

func (c *Client) buildTarget(path string, query url.Values) string {
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return target
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body []byte, contentType string, noAuth bool, accept string) (*http.Response, error) {
	if !noAuth && c.authMode == "password" {
		if err := c.ensureToken(ctx); err != nil {
			return nil, err
		}
	}
	reauthAttempted := false
	for {
		snap := c.snapshot()
		if !noAuth {
			if snap.mode == "cookie" {
				if snap.token == "" {
					return nil, fmt.Errorf("no cookie credential available")
				}
				if isMutating(method) && snap.csrf == "" {
					return nil, fmt.Errorf("cookie authentication requires a CSRF token for %s requests: set --csrf or MATTERMOST_CSRF", method)
				}
			} else if snap.token == "" {
				return nil, fmt.Errorf("no authentication token available")
			}
		}
		resp, err := c.sendWithRetry(ctx, method, path, query, body, contentType, accept, noAuth, snap)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusUnauthorized && !noAuth && c.authMode == "password" && !reauthAttempted {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			if err := c.refreshLogin(ctx, snap.gen); err != nil {
				return nil, err
			}
			reauthAttempted = true
			continue
		}
		return resp, nil
	}
}

func (c *Client) sendWithRetry(ctx context.Context, method, path string, query url.Values, body []byte, contentType, accept string, noAuth bool, snap authSnapshot) (*http.Response, error) {
	target := c.buildTarget(path, query)
	for attempt := 0; ; attempt++ {
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, reader)
		if err != nil {
			return nil, fmt.Errorf("build %s %s request: %w", method, path, err)
		}
		if accept == "" {
			accept = "application/json"
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if !noAuth {
			switch snap.mode {
			case "cookie":
				cookie := "MMAUTHTOKEN=" + snap.token
				if snap.csrf != "" {
					cookie += "; MMCSRF=" + snap.csrf
					if isMutating(method) {
						req.Header.Set("X-CSRF-Token", snap.csrf)
					}
				}
				req.Header.Set("Cookie", cookie)
			default:
				req.Header.Set("Authorization", "Bearer "+snap.token)
			}
		}
		start := time.Now()
		resp, err := c.httpClient.Do(req)
		if err != nil {
			if attempt >= c.maxRetries || ctx.Err() != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, fmt.Errorf("%s %s failed: %w", method, path, err)
			}
			delay := c.retryDelay(attempt, "")
			c.logger.Debug("mattermost request failed; retrying", "method", method, "path", path, "attempt", attempt+1, "delay", delay.String(), "error", err.Error())
			if err := sleepCtx(ctx, delay); err != nil {
				return nil, err
			}
			continue
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < c.maxRetries {
			retryAfter := resp.Header.Get("Retry-After")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			delay := c.retryDelay(attempt, retryAfter)
			c.logger.Debug("mattermost server error; retrying", "method", method, "path", path, "status", resp.StatusCode, "attempt", attempt+1, "delay", delay.String())
			if err := sleepCtx(ctx, delay); err != nil {
				return nil, err
			}
			continue
		}
		c.logger.Debug("mattermost request", "method", method, "path", path, "status", resp.StatusCode, "duration_ms", time.Since(start).Milliseconds(), "attempt", attempt+1)
		return resp, nil
	}
}

func (c *Client) retryDelay(attempt int, retryAfter string) time.Duration {
	const capDelay = 60 * time.Second
	if retryAfter = strings.TrimSpace(retryAfter); retryAfter != "" {
		if secs, err := strconv.Atoi(retryAfter); err == nil {
			d := time.Duration(secs) * time.Second
			if d < 0 {
				d = 0
			}
			if d > capDelay {
				d = capDelay
			}
			return d
		}
		if t, err := http.ParseTime(retryAfter); err == nil {
			d := time.Until(t)
			if d < 0 {
				d = 0
			}
			if d > capDelay {
				d = capDelay
			}
			return d
		}
	}
	base := c.retryBaseDelay << min(attempt, 10)
	if base > 30*time.Second {
		base = 30 * time.Second
	}
	var jitter time.Duration
	if half := c.retryBaseDelay / 2; half > 0 {
		jitter = time.Duration(rand.Int64N(int64(half) + 1))
	}
	return base + jitter
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, in any, out any) error {
	var body []byte
	var contentType string
	if in != nil {
		var err error
		body, err = json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encode %s %s request: %w", method, path, err)
		}
		contentType = "application/json"
	}
	return c.doBytes(ctx, method, path, query, body, contentType, out)
}

func (c *Client) doBytes(ctx context.Context, method, path string, query url.Values, body []byte, contentType string, out any) error {
	resp, err := c.do(ctx, method, path, query, body, contentType, false, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkResponse(resp, method, path); err != nil {
		return err
	}
	if err := decodeJSONBody(resp.Body, out); err != nil {
		return fmt.Errorf("decode %s %s response: %w", method, path, err)
	}
	return nil
}

func (c *Client) getStream(ctx context.Context, path string, accept string) (*http.Response, error) {
	resp, err := c.do(ctx, http.MethodGet, path, nil, nil, "", false, accept)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(resp, http.MethodGet, path); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// ensureToken lazily logs in for password mode when no session token is cached.
func (c *Client) ensureToken(ctx context.Context) error {
	if c.authMode != "password" {
		return nil
	}
	c.authMu.RLock()
	tok := c.token
	c.authMu.RUnlock()
	if tok != "" {
		return nil
	}
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	c.authMu.RLock()
	tok = c.token
	c.authMu.RUnlock()
	if tok != "" {
		return nil
	}
	_, err := c.loginLocked(ctx)
	return err
}

// refreshLogin performs a single-flight re-login when the session token that
// produced a 401 has not already been replaced by another goroutine.
func (c *Client) refreshLogin(ctx context.Context, failedGen uint64) error {
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	c.authMu.RLock()
	gen, tok := c.tokenGen, c.token
	c.authMu.RUnlock()
	if tok != "" && gen != failedGen {
		return nil
	}
	_, err := c.loginLocked(ctx)
	return err
}

// loginLocked must be called with loginMu held. It authenticates with
// username/password (+ optional MFA token) and captures the session token from
// the login response's Token header.
func (c *Client) loginLocked(ctx context.Context) (*User, error) {
	payload := map[string]string{
		"login_id": c.username,
		"password": c.password,
	}
	if c.mfaToken != "" {
		payload["token"] = c.mfaToken
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(ctx, http.MethodPost, "/api/v4/users/login", nil, body, "application/json", true, "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := checkResponse(resp, http.MethodPost, "/api/v4/users/login"); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(resp.Header.Get("Token"))
	if token == "" {
		return nil, fmt.Errorf("Mattermost login succeeded but the response did not include a Token header")
	}
	var user User
	if err := decodeJSONBody(resp.Body, &user); err != nil {
		return nil, fmt.Errorf("decode login response: %w", err)
	}
	c.authMu.Lock()
	c.token = token
	c.tokenGen++
	c.authMu.Unlock()
	return &user, nil
}

// Login performs an explicit username/password login and returns the user.
func (c *Client) Login(ctx context.Context) (*User, error) {
	if c.authMode != "password" {
		return nil, fmt.Errorf("explicit login requires password authentication mode (current mode: %s)", c.authMode)
	}
	c.loginMu.Lock()
	defer c.loginMu.Unlock()
	return c.loginLocked(ctx)
}

// Logout revokes the current session for password/cookie modes by calling
// POST /api/v4/users/logout. Token mode cannot be revoked through this API.
func (c *Client) Logout(ctx context.Context) error {
	if c.authMode == "token" {
		return fmt.Errorf("token authentication cannot be logged out; revoke the token in Mattermost")
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v4/users/logout", nil, nil, nil)
}
