// Command mattermost-mcp is a standalone Mattermost MCP server with
// read-only defaults, layered guardrails, and a credential management CLI.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/config"
	"github.com/nizarcan/mattermost-mcp/internal/mcpserver"
	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}

func run(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	if len(args) == 0 {
		return runServe(nil, stdout, stderr)
	}
	switch args[0] {
	case "help", "-h", "--help":
		printRootUsage(stdout)
		return 0
	case "version", "--version", "-version":
		fmt.Fprintf(stdout, "mattermost-mcp %s\n", version)
		return 0
	case "serve":
		return runServe(args[1:], stdout, stderr)
	case "login":
		return runLogin(args[1:], stdout, stderr, stdin)
	case "status":
		return runStatus(args[1:], stdout, stderr)
	case "logout":
		return runLogout(args[1:], stdout, stderr)
	default:
		if strings.HasPrefix(args[0], "-") {
			return runServe(args, stdout, stderr)
		}
		fmt.Fprintf(stderr, "mattermost-mcp: unknown command %q\n\n", args[0])
		printRootUsage(stderr)
		return 2
	}
}

func printRootUsage(w io.Writer) {
	fmt.Fprintf(w, `mattermost-mcp %s - standalone Mattermost MCP server

Usage:
  mattermost-mcp [serve] [flags]     Run the MCP server (stdio by default; "serve" may be omitted)
  mattermost-mcp login [flags]       Validate credentials and save them to the config file
  mattermost-mcp status [flags]      Show server, user, auth mode, and guardrail state (never secrets)
  mattermost-mcp logout [flags]      Revoke a session token when applicable and remove saved config
  mattermost-mcp version             Print the version
  mattermost-mcp help                Show this help

Common configuration precedence: CLI flags > environment variables > saved config
($XDG_CONFIG_HOME/mattermost-mcp/config.json or ~/.config/mattermost-mcp/config.json).

Environment variables:
  MATTERMOST_URL, MATTERMOST_TOKEN (alias MATTERMOST_ACCESS_TOKEN),
  MATTERMOST_USERNAME (alias MATTERMOST_LOGIN_ID), MATTERMOST_PASSWORD,
  MATTERMOST_MFA_TOKEN, MATTERMOST_COOKIE, MATTERMOST_CSRF, MATTERMOST_USER_ID,
  MATTERMOST_AUTH_MODE (auto|token|password|cookie), MATTERMOST_DEFAULT_TEAM_ID,
  MATTERMOST_ENABLE_WRITE=1 | MATTERMOST_READ_ONLY=false, MATTERMOST_ALLOW_DESTRUCTIVE=1,
  MATTERMOST_ALLOWLIST, MATTERMOST_TEAM_ALLOWLIST, MATTERMOST_CHANNEL_ALLOWLIST,
  MATTERMOST_MAX_MESSAGE_LEN, MATTERMOST_WRITE_LIMIT, MATTERMOST_SHOW_EMAILS=1,
  MATTERMOST_TIMEOUT, MATTERMOST_MAX_RETRIES, MATTERMOST_VERIFY_SSL=false,
  MATTERMOST_ALLOW_HTTP=1, MATTERMOST_EXTRA_CA_CERTS, MATTERMOST_LOG_LEVEL,
  MATTERMOST_CACHE_TTL, MATTERMOST_MAX_DOWNLOAD_MB, MATTERMOST_UPLOAD_DIRS,
  MATTERMOST_DOWNLOADS_DIR, MATTERMOST_MCP_TOKEN.

Run 'mattermost-mcp <command> --help' for command-specific flags.
`, version)
}

func printServeUsage(w io.Writer) {
	fmt.Fprintf(w, `Usage: mattermost-mcp [serve] [flags]

Runs the MCP server. Default transport is stdio (stdout is protocol only; logs go to stderr).

Server flags:
  --transport stdio|http     Transport (default stdio)
  --host HOST                HTTP bind host (default 127.0.0.1; non-loopback requires --mcp-token)
  --port PORT                HTTP bind port (default 8732)
  --path PATH                HTTP MCP endpoint path (default /mcp)
  --mcp-token TOKEN          Require Authorization: Bearer TOKEN on the HTTP MCP endpoint (env MATTERMOST_MCP_TOKEN preferred)
  --check                    Validate configuration, print redacted summary, and exit

Credential flags (fall back to env, then saved config):
  --url URL                  Mattermost server URL (https; http only for localhost/private hosts or with --insecure)
  --token TOKEN              Bot/PAT token
  --username USER            Username or email for password login
  --password PASS            Password for password login (env MATTERMOST_PASSWORD preferred)
  --mfa-token TOKEN          MFA token for password login
  --cookie COOKIE            MMAUTHTOKEN value or full cookie header (MMAUTHTOKEN=...; MMCSRF=...)
  --csrf TOKEN               CSRF token for cookie-auth writes
  --user-id ID               Optional user ID metadata (cookie mode)
  --auth-mode MODE           auto|token|password|cookie
  --default-team ID          Default team ID for name-only channel resolution
  --config PATH              Config file path

Guardrail flags:
  --read-only[=bool]         Default true. --read-only forces read-only; --read-only=false enables writes
  --enable-write             Enable non-destructive write tools (same as MATTERMOST_ENABLE_WRITE=1)
  --allow-destructive        Also register destructive tools (requires writes enabled)
  --allowlist CSV            team, team/channel, @username, * (MATTERMOST_ALLOWLIST grammar)
  --team-allowlist CSV       Team IDs allowed (MATTERMOST_TEAM_ALLOWLIST)
  --channel-allowlist CSV    Channel IDs allowed (MATTERMOST_CHANNEL_ALLOWLIST)
  --max-message-len N        Maximum message length in Unicode code points (default 16383)
  --write-limit N            Writes per 10 minutes, 0 disables (default 20)
  --show-emails              Include email addresses in user outputs (default false)

Network/tuning flags:
  --insecure                 Disable TLS verification (and allow plain HTTP)
  --allow-http               Allow plain HTTP for non-local hosts
  --extra-ca-certs PATH      PEM file with extra CA certificates
  --timeout SECONDS          HTTP request timeout (default 30)
  --max-retries N            Retries on 429/5xx/network errors (default 3)
  --cache-ttl SECONDS        Channel/team/user metadata cache TTL, 0 disables (default 60)
  --max-download-mb N        Max download size in MiB (default 25)
  --upload-dirs CSV          Restrict upload_file to these directories (default any readable file)
  --downloads-dir DIR        Download directory (default ~/Downloads/mattermost)
  --log-level LEVEL          debug|info|warn|error (default info; stderr)
`)
}

func bindCommonFlags(fs *flag.FlagSet, v *config.FlagValues) {
	fs.StringVar(&v.ConfigPath, "config", "", "config file path")
	fs.StringVar(&v.URL, "url", "", "Mattermost server URL")
	fs.StringVar(&v.Token, "token", "", "bot or personal access token")
	fs.StringVar(&v.Username, "username", "", "login username or email")
	fs.StringVar(&v.Password, "password", "", "login password")
	fs.StringVar(&v.MFAToken, "mfa-token", "", "MFA token for password login")
	fs.StringVar(&v.AuthMode, "auth-mode", "", "auto|token|password|cookie")
	fs.StringVar(&v.Cookie, "cookie", "", "MMAUTHTOKEN value or cookie header")
	fs.StringVar(&v.CSRF, "csrf", "", "CSRF token for cookie auth")
	fs.StringVar(&v.UserID, "user-id", "", "user ID metadata (cookie mode)")
	fs.StringVar(&v.DefaultTeam, "default-team", "", "default team ID")
	fs.BoolVar(&v.Insecure, "insecure", false, "disable TLS verification (and allow HTTP)")
	fs.BoolVar(&v.AllowHTTP, "allow-http", false, "allow plain HTTP for non-local hosts")
	fs.StringVar(&v.ExtraCACerts, "extra-ca-certs", "", "PEM file with extra CA certificates")
	fs.StringVar(&v.LogLevel, "log-level", "", "debug|info|warn|error")
}

func bindGuardFlags(fs *flag.FlagSet, v *config.FlagValues) {
	fs.BoolVar(&v.ReadOnly, "read-only", false, "force read-only mode (default); --read-only=false enables writes")
	fs.BoolVar(&v.EnableWrite, "enable-write", false, "enable non-destructive write tools")
	fs.BoolVar(&v.AllowDestructive, "allow-destructive", false, "enable destructive tools (requires writes)")
	fs.StringVar(&v.Allowlist, "allowlist", "", "allowlist grammar: team, team/channel, @username, *")
	fs.StringVar(&v.TeamAllowlist, "team-allowlist", "", "CSV of allowed team IDs")
	fs.StringVar(&v.ChannelAllowlist, "channel-allowlist", "", "CSV of allowed channel IDs")
	fs.IntVar(&v.MaxMessageLen, "max-message-len", 0, "maximum message length in code points")
	fs.IntVar(&v.WriteLimit, "write-limit", 0, "writes per 10 minutes (0 disables)")
	fs.BoolVar(&v.ShowEmails, "show-emails", false, "include email addresses in user outputs")
}

func parseFlags(fs *flag.FlagSet, args []string, vals *config.FlagValues) (help bool, err error) {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return true, nil
		}
		return false, err
	}
	if fs.NArg() > 0 {
		return false, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	vals.Set = make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { vals.Set[f.Name] = true })
	return false, nil
}

func newLogger(level string, w io.Writer) *slog.Logger {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: l}))
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func readPasswordStdin(r io.Reader) (string, error) {
	br := bufio.NewReader(r)
	line, err := br.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", fmt.Errorf("no password received on stdin")
	}
	return line, nil
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.Trim(host, "[]"))
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func runServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var vals config.FlagValues
	bindCommonFlags(fs, &vals)
	bindGuardFlags(fs, &vals)
	fs.IntVar(&vals.Timeout, "timeout", 0, "HTTP timeout in seconds")
	fs.IntVar(&vals.MaxRetries, "max-retries", 0, "retries on 429/5xx/network errors")
	fs.IntVar(&vals.CacheTTL, "cache-ttl", 0, "metadata cache TTL in seconds")
	fs.IntVar(&vals.MaxDownloadMB, "max-download-mb", 0, "max download size in MiB")
	fs.StringVar(&vals.UploadDirs, "upload-dirs", "", "CSV of allowed upload directories")
	fs.StringVar(&vals.DownloadsDir, "downloads-dir", "", "download directory")
	fs.StringVar(&vals.Transport, "transport", "", "stdio|http")
	fs.StringVar(&vals.Host, "host", "", "HTTP bind host")
	fs.IntVar(&vals.Port, "port", 0, "HTTP bind port")
	fs.StringVar(&vals.Path, "path", "", "HTTP MCP path")
	fs.StringVar(&vals.MCPToken, "mcp-token", "", "HTTP bearer token")
	fs.BoolVar(&vals.Check, "check", false, "validate configuration and exit")
	help, err := parseFlags(fs, args, &vals)
	if help {
		printServeUsage(stdout)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp serve: %v\nRun 'mattermost-mcp serve --help' for usage.\n", err)
		return 2
	}
	cfg, err := config.Resolve(vals, os.LookupEnv)
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp: %v\n", err)
		return 1
	}
	cfg.Check = vals.Check
	logger := newLogger(cfg.LogLevel, stderr)
	app, err := mcpserver.NewApp(cfg, logger, version)
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp: %v\n", err)
		return 1
	}
	if cfg.Check {
		out := cfg.Redacted()
		out["ok"] = true
		out["mcp_server_version"] = version
		_ = printJSON(stdout, out)
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch cfg.Transport {
	case "stdio":
		logger.Info("starting mattermost-mcp", "transport", "stdio", "server", cfg.ServerURL, "auth_mode", cfg.AuthMode,
			"write_enabled", cfg.WriteEnabled, "destructive_enabled", cfg.DestructiveEnabled, "allowlist_restricted", app.Guard.Allowlist().Restricted())
		srv := app.NewServer()
		if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("mcp server stopped with error", "error", err.Error())
			return 1
		}
		return 0
	case "http":
		if err := runHTTP(ctx, app, cfg, logger); err != nil {
			logger.Error("http server failed", "error", err.Error())
			return 1
		}
		return 0
	default:
		fmt.Fprintf(stderr, "mattermost-mcp: unsupported transport %q\n", cfg.Transport)
		return 1
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func bearerAuth(expected string, next http.Handler) http.Handler {
	if expected == "" {
		return next
	}
	expectedHash := sha256.Sum256([]byte(expected))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		const prefix = "bearer "
		hasPrefix := len(header) > len(prefix) && strings.EqualFold(header[:len(prefix)], prefix)
		provided := ""
		if hasPrefix {
			provided = strings.TrimSpace(header[len(prefix):])
		}
		providedHash := sha256.Sum256([]byte(provided))
		if !hasPrefix || subtle.ConstantTimeCompare(providedHash[:], expectedHash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="mattermost-mcp"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized", "message": "missing or invalid bearer token"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func runHTTP(ctx context.Context, app *mcpserver.App, cfg *config.Config, logger *slog.Logger) error {
	if cfg.HTTPPath == "/health" {
		return fmt.Errorf("HTTP path must not be /health")
	}
	if !isLoopbackHost(cfg.HTTPHost) && cfg.MCPToken == "" {
		return fmt.Errorf("refusing to bind HTTP transport on non-loopback host %q without a bearer token; set MATTERMOST_MCP_TOKEN or --mcp-token", cfg.HTTPHost)
	}
	srv := app.NewServer()
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Logger:         logger,
		SessionTimeout: time.Hour,
	})
	protected := bearerAuth(cfg.MCPToken, mcpHandler)
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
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
				"auth_required":       cfg.MCPToken != "",
			})
		case cfg.HTTPPath:
			protected.ServeHTTP(w, r)
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		}
	})

	addr := net.JoinHostPort(cfg.HTTPHost, strconv.Itoa(cfg.HTTPPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	httpSrv := &http.Server{
		Handler:           root,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	logger.Info("starting mattermost-mcp HTTP server", "url", "http://"+ln.Addr().String()+cfg.HTTPPath, "health", "http://"+ln.Addr().String()+"/health",
		"server", cfg.ServerURL, "auth_mode", cfg.AuthMode, "write_enabled", cfg.WriteEnabled, "destructive_enabled", cfg.DestructiveEnabled,
		"auth_required", cfg.MCPToken != "", "allowlist_restricted", app.Guard.Allowlist().Restricted())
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

func runLogin(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	var vals config.FlagValues
	bindCommonFlags(fs, &vals)
	passwordStdin := fs.Bool("password-stdin", false, "read the password from the first line of stdin")
	help, err := parseFlags(fs, args, &vals)
	if help {
		fmt.Fprintf(stdout, "Usage: mattermost-mcp login [flags] [--password-stdin]\n\nValidates credentials against the Mattermost API and saves them to the config file (mode 0600).\nSupports token, username/password (+ MFA), and cookie (--cookie/--csrf) authentication.\nAccepts the same credential, URL, TLS, and default-team flags as serve.\n")
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp login: %v\n", err)
		return 2
	}
	if *passwordStdin {
		if vals.Set["password"] {
			fmt.Fprintln(stderr, "mattermost-mcp login: --password and --password-stdin cannot be used together")
			return 2
		}
		pw, err := readPasswordStdin(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "mattermost-mcp login: %v\n", err)
			return 1
		}
		vals.Password = pw
		vals.Set["password"] = true
	}
	cfg, err := config.ResolveLogin(vals, os.LookupEnv)
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp login: %v\n", err)
		return 1
	}
	logger := newLogger("warn", stderr)
	app, err := mcpserver.NewApp(cfg, logger, version)
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp login: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout+5*time.Second)
	defer cancel()

	var user *mm.User
	switch cfg.AuthMode {
	case config.AuthPassword:
		user, err = app.Client.Login(ctx)
	default:
		user, err = app.Client.Me(ctx)
	}
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp login: authentication failed: %v\n", err)
		return 1
	}
	saved := config.Saved{
		URL:           cfg.ServerURL,
		AuthMode:      cfg.AuthMode,
		UserID:        cfg.UserID,
		DefaultTeamID: cfg.DefaultTeamID,
	}
	switch cfg.AuthMode {
	case config.AuthToken:
		saved.Token = cfg.Token
		saved.Username = user.Username
	case config.AuthPassword:
		saved.Token = app.Client.SessionToken()
		saved.Username = cfg.Username
		saved.Password = cfg.Password
		saved.UserID = user.ID
	case config.AuthCookie:
		saved.Cookie = cfg.Cookie
		saved.CSRF = cfg.CSRF
		saved.UserID = user.ID
		saved.Username = user.Username
	}
	if err := config.SaveSaved(cfg.ConfigPath, saved); err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp login: %v\n", err)
		return 1
	}
	_ = printJSON(stdout, map[string]any{
		"logged_in":   true,
		"server_url":  cfg.ServerURL,
		"auth_mode":   cfg.AuthMode,
		"user":        map[string]any{"id": user.ID, "username": user.Username},
		"config_path": cfg.ConfigPath,
	})
	return 0
}

func runStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	var vals config.FlagValues
	bindCommonFlags(fs, &vals)
	bindGuardFlags(fs, &vals)
	help, err := parseFlags(fs, args, &vals)
	if help {
		fmt.Fprintf(stdout, "Usage: mattermost-mcp status [flags]\n\nValidates the resolved configuration against the Mattermost API and prints server, user, auth mode, and guardrail state as JSON (never secrets).\n")
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp status: %v\n", err)
		return 2
	}
	cfg, err := config.Resolve(vals, os.LookupEnv)
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp status: %v\n", err)
		return 1
	}
	logger := newLogger("warn", stderr)
	app, err := mcpserver.NewApp(cfg, logger, version)
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp status: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout+5*time.Second)
	defer cancel()
	me, err := app.Client.Me(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp status: %v\n", err)
		return 1
	}
	out := cfg.Redacted()
	out["authenticated"] = true
	out["user"] = app.Guard.UserView(me)
	if ping, err := app.Client.Ping(ctx); err == nil {
		if st, ok := ping["status"]; ok {
			out["server_status"] = st
		}
	}
	if err := printJSON(stdout, out); err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp status: %v\n", err)
		return 1
	}
	return 0
}

func runLogout(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	var vals config.FlagValues
	fs.StringVar(&vals.ConfigPath, "config", "", "config file path")
	fs.BoolVar(&vals.Insecure, "insecure", false, "disable TLS verification when revoking the session")
	help, err := parseFlags(fs, args, &vals)
	if help {
		fmt.Fprintf(stdout, "Usage: mattermost-mcp logout [--config PATH] [--insecure]\n\nRevokes the saved session token for password/cookie auth when applicable, then deletes the saved config file.\n")
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp logout: %v\n", err)
		return 2
	}
	path := config.ConfigPath(vals, os.LookupEnv)
	saved, err := config.LoadSaved(path)
	if err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp logout: %v\n", err)
		return 1
	}
	if saved == nil {
		fmt.Fprintf(stdout, "Not logged in (no saved config at %s).\n", path)
		return 0
	}
	revokeNote := ""
	switch saved.AuthMode {
	case config.AuthPassword, config.AuthCookie:
		if saved.Token == "" && saved.AuthMode == config.AuthPassword {
			revokeNote = "no saved session token to revoke"
		} else {
			baseURL, verr := config.ValidateURL(saved.URL, true)
			if verr != nil {
				fmt.Fprintf(stderr, "mattermost-mcp logout: warning: could not revoke session: %v\n", verr)
			} else {
				client, cerr := mm.NewClient(mm.Options{
					BaseURL: baseURL, AuthMode: saved.AuthMode, Token: saved.Token,
					Username: saved.Username, Password: saved.Password, Cookie: saved.Cookie, CSRF: saved.CSRF,
					Timeout: 10 * time.Second, MaxRetries: 0, VerifySSL: !vals.Insecure,
				})
				if cerr != nil {
					fmt.Fprintf(stderr, "mattermost-mcp logout: warning: could not revoke session: %v\n", cerr)
				} else {
					ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
					if lerr := client.Logout(ctx); lerr != nil {
						fmt.Fprintf(stderr, "mattermost-mcp logout: warning: could not revoke session: %v\n", lerr)
					} else {
						revokeNote = "session revoked"
					}
					cancel()
				}
			}
		}
	case config.AuthToken:
		revokeNote = "token credentials cannot be revoked by this command; revoke the token in Mattermost if needed"
	}
	if err := config.DeleteSaved(path); err != nil {
		fmt.Fprintf(stderr, "mattermost-mcp logout: %v\n", err)
		return 1
	}
	msg := "Logged out. Removed saved config at " + path + "."
	if revokeNote != "" {
		msg += " (" + revokeNote + ")"
	}
	fmt.Fprintln(stdout, msg)
	return 0
}
