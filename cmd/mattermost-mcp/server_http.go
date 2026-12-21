package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/config"
	"github.com/nizarcan/mattermost-mcp/internal/mcpserver"
	"github.com/nizarcan/mattermost-mcp/internal/oauth"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func parseBearer(header string) (string, bool) {
	const prefix = "bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	if token == "" {
		return "", false
	}
	return token, true
}

func bearerAuth(expected string, next http.Handler) http.Handler {
	if expected == "" {
		return next
	}
	expectedHash := sha256.Sum256([]byte(expected))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		provided, ok := parseBearer(header)
		providedHash := sha256.Sum256([]byte(provided))
		if !ok || subtle.ConstantTimeCompare(providedHash[:], expectedHash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="mattermost-mcp"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized", "message": "missing or invalid bearer token"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func oauthOrStaticAuth(cfg *config.Config, oauthSrv *oauth.Server, next http.Handler) http.Handler {
	var staticHash [32]byte
	hasStatic := cfg.MCPToken != ""
	if hasStatic {
		staticHash = sha256.Sum256([]byte(cfg.MCPToken))
	}
	resourceMetadata := oauthSrv.ProtectedResourceMetadataURL()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		provided, ok := parseBearer(header)
		authorized := false
		if ok {
			if hasStatic {
				providedHash := sha256.Sum256([]byte(provided))
				if subtle.ConstantTimeCompare(providedHash[:], staticHash[:]) == 1 {
					authorized = true
				}
			}
			if !authorized {
				if _, err := oauthSrv.ValidateAccessToken(provided); err == nil {
					authorized = true
				}
			}
		}
		if !authorized {
			www := fmt.Sprintf(`Bearer resource_metadata="%s", scope="mcp"`, resourceMetadata)
			if strings.TrimSpace(header) != "" {
				www += `, error="invalid_token"`
			}
			w.Header().Set("WWW-Authenticate", www)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized", "message": "missing or invalid bearer token"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func normalizeRoutePath(p string) string {
	if p == "" {
		return "/"
	}
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	if p == "" {
		return "/"
	}
	return p
}

func joinBasePath(base, p string) string {
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return base + p
}

// newHTTPHandler builds the complete HTTP handler (MCP, health, and optional
// OAuth endpoints) for the given configuration. It is shared by runHTTP and
// tests.
func newHTTPHandler(app *mcpserver.App, cfg *config.Config, logger *slog.Logger) (http.Handler, *oauth.Server, error) {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.HTTPPath == "/health" {
		return nil, nil, fmt.Errorf("HTTP path must not be /health")
	}
	mcpSrv := app.NewServer()
	// Stateless mode is required for the MCP 2026-07-28 protocol (SEP-2575 /
	// server/discover). Modern clients such as OpenCode ignore the tools of
	// stateful servers that only negotiate 2025-11-25. None of the tools keep
	// per-session state, so every request can safely get a fresh session.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpSrv }, &mcp.StreamableHTTPOptions{
		Logger:    logger,
		Stateless: true,
	})

	var oauthSrv *oauth.Server
	var err error
	if cfg.OAuthEnabled {
		oauthSrv, err = oauth.NewServer(oauth.Options{
			Issuer:                cfg.PublicURL,
			BasePath:              cfg.BasePath,
			SigningKey:            cfg.OAuthSigningKey,
			Password:              cfg.OAuthPassword,
			TokenTTL:              cfg.OAuthTokenTTL,
			RefreshTTL:            cfg.OAuthRefreshTTL,
			ExtraRedirectPatterns: cfg.OAuthExtraRedirectPatterns,
			Logger:                logger,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("OAuth configuration: %w", err)
		}
	}

	var protectedMCP http.Handler
	if cfg.OAuthEnabled {
		protectedMCP = oauthOrStaticAuth(cfg, oauthSrv, mcpHandler)
	} else {
		protectedMCP = bearerAuth(cfg.MCPToken, mcpHandler)
	}

	base := cfg.BasePath
	healthPaths := map[string]bool{
		normalizeRoutePath("/health"):                     true,
		normalizeRoutePath(joinBasePath(base, "/health")): true,
	}

	mcpPaths := make(map[string]bool)
	if base != "" {
		mcpPaths[normalizeRoutePath(base)] = true
		mcpPaths[normalizeRoutePath(base+"/mcp")] = true
		if cfg.HTTPPath != "" {
			mcpPaths[normalizeRoutePath(joinBasePath(base, cfg.HTTPPath))] = true
		}
	} else {
		httpPath := cfg.HTTPPath
		if httpPath == "" {
			httpPath = config.DefaultHTTPPath
		}
		mcpPaths[normalizeRoutePath(httpPath)] = true
	}

	metadataPaths := make(map[string]string)
	var registerPath, authorizePath, tokenPath string
	if cfg.OAuthEnabled {
		registerPath = normalizeRoutePath(joinBasePath(base, "/oauth/register"))
		authorizePath = normalizeRoutePath(joinBasePath(base, "/oauth/authorize"))
		tokenPath = normalizeRoutePath(joinBasePath(base, "/oauth/token"))

		suffixes := map[string]bool{"": true}
		if base != "" {
			suffixes[base] = true
		}
		if u, err := url.Parse(cfg.PublicURL); err == nil && u.Path != "" {
			suffixes[strings.TrimRight(u.Path, "/")] = true
		}
		for suffix := range suffixes {
			protected := "/.well-known/oauth-protected-resource" + suffix
			metadataPaths[normalizeRoutePath(protected)] = "protected-resource"
			metadataPaths[normalizeRoutePath(suffix+"/.well-known/oauth-protected-resource")] = "protected-resource"

			authServer := "/.well-known/oauth-authorization-server" + suffix
			metadataPaths[normalizeRoutePath(authServer)] = "authorization-server"
			metadataPaths[normalizeRoutePath(suffix+"/.well-known/oauth-authorization-server")] = "authorization-server"

			openid := "/.well-known/openid-configuration" + suffix
			metadataPaths[normalizeRoutePath(openid)] = "openid-configuration"
			metadataPaths[normalizeRoutePath(suffix+"/.well-known/openid-configuration")] = "openid-configuration"
		}
	}

	// Reject route collisions early so misconfiguration fails at startup.
	for p := range mcpPaths {
		if healthPaths[p] {
			return nil, nil, fmt.Errorf("HTTP path must not be /health")
		}
		if cfg.OAuthEnabled {
			if p == registerPath || p == authorizePath || p == tokenPath {
				return nil, nil, fmt.Errorf("HTTP path %q conflicts with an OAuth endpoint", p)
			}
			if _, ok := metadataPaths[p]; ok {
				return nil, nil, fmt.Errorf("HTTP path %q conflicts with an OAuth metadata endpoint", p)
			}
		}
	}

	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := normalizeRoutePath(r.URL.Path)
		if healthPaths[p] {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"status":              "ok",
				"name":                "mattermost-mcp",
				"version":             version,
				"transport":           "http",
				"write_enabled":       cfg.WriteEnabled,
				"destructive_enabled": cfg.DestructiveEnabled,
				"auth_required":       cfg.MCPToken != "" || cfg.OAuthEnabled,
				"oauth_enabled":       cfg.OAuthEnabled,
				"base_path":           cfg.BasePath,
			})
			return
		}
		if cfg.OAuthEnabled {
			if kind, ok := metadataPaths[p]; ok {
				if r.Method != http.MethodGet && r.Method != http.MethodHead {
					w.Header().Set("Allow", "GET, HEAD")
					writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
					return
				}
				switch kind {
				case "protected-resource":
					writeJSON(w, http.StatusOK, oauthSrv.ProtectedResourceMetadata())
				default:
					writeJSON(w, http.StatusOK, oauthSrv.AuthorizationServerMetadata())
				}
				return
			}
			switch p {
			case registerPath:
				oauthSrv.HandleRegister(w, r)
				return
			case authorizePath:
				oauthSrv.HandleAuthorize(w, r)
				return
			case tokenPath:
				oauthSrv.HandleToken(w, r)
				return
			}
		}
		if mcpPaths[p] {
			protectedMCP.ServeHTTP(w, r)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
	})
	return root, oauthSrv, nil
}

func runHTTP(ctx context.Context, app *mcpserver.App, cfg *config.Config, logger *slog.Logger) error {
	if cfg.HTTPPath == "/health" {
		return fmt.Errorf("HTTP path must not be /health")
	}
	if !isLoopbackHost(cfg.HTTPHost) && cfg.MCPToken == "" && !cfg.OAuthEnabled {
		return fmt.Errorf("refusing to bind HTTP transport on non-loopback host %q without a bearer token; set MATTERMOST_MCP_TOKEN or --mcp-token, or enable OAuth", cfg.HTTPHost)
	}
	if cfg.MCPToken == "" && !cfg.OAuthEnabled {
		logger.Warn("HTTP transport has no authentication configured; the MCP endpoint is publicly accessible")
	}
	handler, _, err := newHTTPHandler(app, cfg, logger)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(cfg.HTTPHost, strconv.Itoa(cfg.HTTPPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	mcpDisplayPath := cfg.HTTPPath
	if cfg.BasePath != "" {
		mcpDisplayPath = cfg.BasePath
	}
	healthDisplayPath := "/health"
	if cfg.BasePath != "" {
		healthDisplayPath = cfg.BasePath + "/health"
	}
	logger.Info("starting mattermost-mcp HTTP server",
		"url", "http://"+ln.Addr().String()+mcpDisplayPath,
		"health", "http://"+ln.Addr().String()+healthDisplayPath,
		"server", cfg.ServerURL, "auth_mode", cfg.AuthMode,
		"write_enabled", cfg.WriteEnabled, "destructive_enabled", cfg.DestructiveEnabled,
		"auth_required", cfg.MCPToken != "" || cfg.OAuthEnabled,
		"oauth_enabled", cfg.OAuthEnabled, "base_path", cfg.BasePath, "public_url", cfg.PublicURL,
		"allowlist_restricted", app.Guard.Allowlist().Restricted())
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.Serve(ln) }()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
