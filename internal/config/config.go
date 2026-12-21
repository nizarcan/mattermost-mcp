// Package config resolves mattermost-mcp configuration from CLI flags,
// environment variables, and the user's saved credentials file.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	AppName = "mattermost-mcp"

	AuthAuto     = "auto"
	AuthToken    = "token"
	AuthPassword = "password"
	AuthCookie   = "cookie"

	DefaultMaxMessageLen      = 16383
	DefaultWriteLimit         = 20
	DefaultWriteWindow        = 10 * time.Minute
	DefaultTimeoutSec         = 30
	DefaultMaxRetries         = 3
	DefaultCacheTTLSec        = 60
	DefaultMaxDownloadMB      = 25
	DefaultHTTPHost           = "127.0.0.1"
	DefaultHTTPPort           = 8732
	DefaultHTTPPath           = "/mcp"
	DefaultLogLevel           = "info"
	DefaultOAuthTokenTTLSec   = 3600
	DefaultOAuthRefreshTTLSec = 2592000
	MinOAuthSigningKeyBytes   = 32
)

// LookupEnv is the environment lookup used by config resolution. It matches
// os.LookupEnv and allows tests to inject a fake environment.
type LookupEnv func(string) (string, bool)

// FlagValues holds values parsed from CLI flags for one subcommand. Set records
// which flags were explicitly provided so that zero values can still override
// environment variables and saved configuration.
type FlagValues struct {
	ConfigPath string

	URL      string
	Token    string
	Username string
	Password string
	MFAToken string
	Cookie   string
	CSRF     string
	UserID   string
	AuthMode string

	DefaultTeam string

	Allowlist        string
	TeamAllowlist    string
	ChannelAllowlist string

	LogLevel     string
	ExtraCACerts string
	UploadDirs   string
	DownloadsDir string

	Insecure         bool
	AllowHTTP        bool
	ReadOnly         bool
	EnableWrite      bool
	AllowDestructive bool
	ShowEmails       bool

	MaxMessageLen int
	WriteLimit    int
	Timeout       int
	MaxRetries    int
	CacheTTL      int
	MaxDownloadMB int

	Transport string
	Host      string
	Port      int
	Path      string
	MCPToken  string
	Check     bool

	BasePath     string
	PublicURL    string
	OAuthEnabled bool

	Set map[string]bool
}

func (f FlagValues) isSet(name string) bool {
	return f.Set != nil && f.Set[name]
}

// Config is the fully resolved runtime configuration.
type Config struct {
	ServerURL     string
	AuthMode      string // token, password, or cookie
	Token         string // PAT/bot token, or session token for password mode
	Username      string
	Password      string
	MFAToken      string
	Cookie        string // MMAUTHTOKEN value for cookie mode
	CSRF          string
	UserID        string
	DefaultTeamID string

	ConfigPath string

	WriteEnabled       bool
	DestructiveEnabled bool
	AllowlistRaw       string
	TeamAllowlist      []string
	ChannelAllowlist   []string
	MaxMessageLen      int
	WriteLimit         int
	WriteWindow        time.Duration
	ShowEmails         bool

	Timeout       time.Duration
	MaxRetries    int
	VerifySSL     bool
	AllowHTTP     bool
	ExtraCACerts  string
	LogLevel      string
	CacheTTL      time.Duration
	MaxDownloadMB int
	UploadDirs    []string
	DownloadsDir  string

	Transport string
	HTTPHost  string
	HTTPPort  int
	HTTPPath  string
	MCPToken  string
	Check     bool

	BasePath     string
	PublicURL    string
	OAuthEnabled bool

	OAuthPassword              string
	OAuthSigningKey            []byte
	OAuthTokenTTL              time.Duration
	OAuthRefreshTTL            time.Duration
	OAuthExtraRedirectPatterns []string
}

// Redacted returns a map safe for logging and status output. It never includes
// tokens, passwords, cookies, or CSRF values.
func (c *Config) Redacted() map[string]any {
	return map[string]any{
		"server_url":                   c.ServerURL,
		"auth_mode":                    c.AuthMode,
		"default_team_id":              c.DefaultTeamID,
		"write_enabled":                c.WriteEnabled,
		"destructive_enabled":          c.DestructiveEnabled,
		"read_only":                    !c.WriteEnabled,
		"allowlist_restricted":         c.AllowlistRaw != "" || len(c.TeamAllowlist) > 0 || len(c.ChannelAllowlist) > 0,
		"max_message_len":              c.MaxMessageLen,
		"write_limit":                  c.WriteLimit,
		"timeout_seconds":              int(c.Timeout / time.Second),
		"max_retries":                  c.MaxRetries,
		"verify_ssl":                   c.VerifySSL,
		"cache_ttl_seconds":            int(c.CacheTTL / time.Second),
		"max_download_mb":              c.MaxDownloadMB,
		"downloads_dir":                c.DownloadsDir,
		"transport":                    c.Transport,
		"config_path":                  c.ConfigPath,
		"base_path":                    c.BasePath,
		"public_url":                   c.PublicURL,
		"oauth_enabled":                c.OAuthEnabled,
		"oauth_token_ttl_seconds":      int(c.OAuthTokenTTL / time.Second),
		"oauth_refresh_ttl_seconds":    int(c.OAuthRefreshTTL / time.Second),
		"oauth_password_configured":    c.OAuthPassword != "",
		"oauth_signing_key_configured": len(c.OAuthSigningKey) > 0,
	}
}

// ParseBool accepts the common boolean spellings used in environment files.
func ParseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q (expected 1/true/yes/on or 0/false/no/off)", s)
	}
}

// SplitCSV splits a comma-separated list, trimming whitespace and dropping
// empty entries.
func SplitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func homeDir(lookup LookupEnv) string {
	if v, ok := lookup("HOME"); ok && strings.TrimSpace(v) != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	return h
}

// ExpandHome expands a leading "~" or "~/" using HOME from the lookup source.
func ExpandHome(path string, lookup LookupEnv) string {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	path = strings.TrimSpace(path)
	if path == "~" {
		return homeDir(lookup)
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(homeDir(lookup), path[2:])
	}
	return path
}

// DefaultConfigPath returns $XDG_CONFIG_HOME/mattermost-mcp/config.json or
// ~/.config/mattermost-mcp/config.json.
func DefaultConfigPath(lookup LookupEnv) string {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	if xdg, ok := lookup("XDG_CONFIG_HOME"); ok && strings.TrimSpace(xdg) != "" {
		return filepath.Join(xdg, AppName, "config.json")
	}
	return filepath.Join(homeDir(lookup), ".config", AppName, "config.json")
}

// ConfigPath resolves --config > MATTERMOST_CONFIG > default XDG path.
func ConfigPath(flags FlagValues, lookup LookupEnv) string {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	if flags.isSet("config") && strings.TrimSpace(flags.ConfigPath) != "" {
		return ExpandHome(flags.ConfigPath, lookup)
	}
	if v, ok := lookup("MATTERMOST_CONFIG"); ok && strings.TrimSpace(v) != "" {
		return ExpandHome(v, lookup)
	}
	return DefaultConfigPath(lookup)
}

func envValue(lookup LookupEnv, names ...string) (string, string, bool) {
	for _, n := range names {
		if v, ok := lookup(n); ok && strings.TrimSpace(v) != "" {
			return v, n, true
		}
	}
	return "", "", false
}

func stringValue(flags FlagValues, flagName, flagVal string, lookup LookupEnv, envNames []string, fallback string) string {
	if flags.isSet(flagName) {
		return flagVal
	}
	if v, _, ok := envValue(lookup, envNames...); ok {
		return v
	}
	return fallback
}

func boolValue(flags FlagValues, flagName string, flagVal bool, lookup LookupEnv, envNames []string, fallback bool) (bool, error) {
	if flags.isSet(flagName) {
		return flagVal, nil
	}
	for _, n := range envNames {
		raw, ok := lookup(n)
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		v, err := ParseBool(raw)
		if err != nil {
			return false, fmt.Errorf("%s: %w", n, err)
		}
		return v, nil
	}
	return fallback, nil
}

func intValue(flags FlagValues, flagName string, flagVal int, lookup LookupEnv, envNames []string, fallback int) (int, error) {
	if flags.isSet(flagName) {
		return flagVal, nil
	}
	for _, n := range envNames {
		raw, ok := lookup(n)
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		v, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return 0, fmt.Errorf("%s must be an integer, got %q", n, raw)
		}
		return v, nil
	}
	return fallback, nil
}

// ParseCookie extracts the MMAUTHTOKEN value and optional MMCSRF value from a
// raw cookie header, or treats a bare token without cookie separators as the
// MMAUTHTOKEN value.
func ParseCookie(raw string) (token, csrf string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if !strings.ContainsAny(raw, "=;") {
		return raw, ""
	}
	var plain []string
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, found := strings.Cut(part, "=")
		if !found {
			plain = append(plain, part)
			continue
		}
		switch strings.TrimSpace(name) {
		case "MMAUTHTOKEN":
			token = strings.TrimSpace(value)
		case "MMCSRF":
			csrf = strings.TrimSpace(value)
		}
	}
	if token == "" && len(plain) > 0 {
		token = plain[0]
	}
	return token, csrf
}

// ValidateURL normalizes and validates the Mattermost server URL. Plain HTTP
// is only accepted for localhost/private-network hosts unless allowHTTP is set
// explicitly (--insecure, --allow-http, or MATTERMOST_ALLOW_HTTP=1).
func ValidateURL(raw string, allowHTTP bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("Mattermost server URL is required")
	}
	if !strings.Contains(raw, "://") {
		return "", fmt.Errorf("invalid Mattermost URL %q: include the scheme (https://...)", raw)
	}
	u, err := parseURL(raw)
	if err != nil {
		return "", fmt.Errorf("invalid Mattermost URL %q: %w", raw, err)
	}
	if u.User != nil {
		return "", fmt.Errorf("invalid Mattermost URL: credentials in the URL are not supported")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid Mattermost URL: query strings and fragments are not supported")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("invalid Mattermost URL: missing host")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !allowHTTP && !IsPrivateHost(host) {
			return "", fmt.Errorf("refusing plain HTTP for non-local host %q: use https, or explicitly pass --insecure / --allow-http / MATTERMOST_ALLOW_HTTP=1", host)
		}
	default:
		return "", fmt.Errorf("invalid Mattermost URL scheme %q: only https (or http for localhost/private hosts) is supported", u.Scheme)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// NormalizeBasePath normalizes an HTTP mount prefix such as "/mattermost".
// Leading slashes are ensured, trailing slashes are removed, and an empty
// value (or "/") means the root path.
func NormalizeBasePath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "/" {
		return "", nil
	}
	if strings.ContainsAny(raw, " \t\r\n?#") {
		return "", fmt.Errorf("invalid base path %q: must not contain whitespace, query, or fragment characters", raw)
	}
	cleaned := pathpkg.Clean("/" + strings.Trim(raw, "/"))
	if cleaned == "/" || cleaned == "." {
		return "", nil
	}
	switch {
	case cleaned == "/health":
		return "", fmt.Errorf("invalid base path %q: /health is reserved", raw)
	case cleaned == "/oauth" || strings.HasPrefix(cleaned, "/oauth/"):
		return "", fmt.Errorf("invalid base path %q: /oauth is reserved", raw)
	case cleaned == "/.well-known" || strings.HasPrefix(cleaned, "/.well-known/"):
		return "", fmt.Errorf("invalid base path %q: /.well-known is reserved", raw)
	}
	return cleaned, nil
}

// ValidatePublicURL normalizes and validates MATTERMOST_PUBLIC_URL, the
// publicly reachable base URL of the MCP endpoint (for example
// https://mcp.example.com/mattermost). It has no trailing slash, query, or
// fragment.
func ValidatePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if !strings.Contains(raw, "://") {
		return "", fmt.Errorf("invalid public URL %q: include the scheme (https://...)", raw)
	}
	if strings.ContainsAny(raw, " \t\r\n\"\\<>") {
		return "", fmt.Errorf("invalid public URL %q: contains disallowed characters", raw)
	}
	u, err := parseURL(raw)
	if err != nil {
		return "", fmt.Errorf("invalid public URL %q: %w", raw, err)
	}
	if u.User != nil {
		return "", fmt.Errorf("invalid public URL: credentials in the URL are not supported")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid public URL: query strings and fragments are not supported")
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("invalid public URL: missing host")
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "http":
	default:
		return "", fmt.Errorf("invalid public URL scheme %q: only http and https are supported", u.Scheme)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(pathpkg.Clean("/"+strings.Trim(u.Path, "/")), "/")
	if u.Path == "/" {
		u.Path = ""
	}
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func readSecretEnv(lookup LookupEnv, valueName, fileName string) (string, error) {
	if v, ok := lookup(valueName); ok && strings.TrimSpace(v) != "" {
		return v, nil
	}
	path, ok := lookup(fileName)
	if !ok || strings.TrimSpace(path) == "" {
		return "", nil
	}
	path = ExpandHome(path, lookup)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", fileName, err)
	}
	v := strings.TrimRight(string(data), "\r\n")
	if strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("%s (%s) is empty", fileName, path)
	}
	return v, nil
}

// Resolve resolves serve/status configuration using the precedence:
// CLI flags > environment variables > saved config file.
func Resolve(flags FlagValues, lookup LookupEnv) (*Config, error) {
	cfg, _, err := resolve(flags, lookup, true)
	return cfg, err
}

// ResolveLogin resolves configuration for the login subcommand. Saved config
// supplies only the server URL and default team; credentials must be provided
// through flags or environment variables.
func ResolveLogin(flags FlagValues, lookup LookupEnv) (*Config, error) {
	cfg, _, err := resolve(flags, lookup, false)
	return cfg, err
}

func resolve(flags FlagValues, lookup LookupEnv, useSavedCreds bool) (*Config, *Saved, error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	path := ConfigPath(flags, lookup)
	saved, err := LoadSaved(path)
	if err != nil {
		return nil, nil, err
	}
	credSaved := saved
	if !useSavedCreds {
		credSaved = nil
	}

	// TLS / HTTP allowances.
	verifySSL := true
	allowHTTP := false
	if flags.isSet("insecure") {
		verifySSL = !flags.Insecure
		if flags.Insecure {
			allowHTTP = true
		}
	} else if v, set, err := envBool(lookup, "MATTERMOST_VERIFY_SSL"); err != nil {
		return nil, nil, err
	} else if set {
		verifySSL = v
	}
	if flags.isSet("allow-http") {
		allowHTTP = flags.AllowHTTP
	} else if v, set, err := envBool(lookup, "MATTERMOST_ALLOW_HTTP"); err != nil {
		return nil, nil, err
	} else if set {
		allowHTTP = v
	}
	if flags.isSet("insecure") && flags.Insecure {
		allowHTTP = true
	}

	// URL: flags > env > saved.
	savedURL := ""
	if saved != nil {
		savedURL = saved.URL
	}
	rawURL := stringValue(flags, "url", flags.URL, lookup, []string{"MATTERMOST_URL"}, savedURL)
	if strings.TrimSpace(rawURL) == "" {
		return nil, nil, fmt.Errorf("Mattermost server URL is required: set --url, MATTERMOST_URL, or run 'mattermost-mcp login'")
	}
	serverURL, err := ValidateURL(rawURL, allowHTTP)
	if err != nil {
		return nil, nil, err
	}

	// Default team.
	savedTeam := ""
	if saved != nil {
		savedTeam = saved.DefaultTeamID
	}
	defaultTeam := strings.TrimSpace(stringValue(flags, "default-team", flags.DefaultTeam, lookup, []string{"MATTERMOST_DEFAULT_TEAM_ID"}, savedTeam))

	// Auth mode + credentials.
	rawMode := strings.ToLower(strings.TrimSpace(stringValue(flags, "auth-mode", flags.AuthMode, lookup, []string{"MATTERMOST_AUTH_MODE"}, "")))
	if rawMode == "" {
		rawMode = AuthAuto
	}
	switch rawMode {
	case AuthAuto, AuthToken, AuthPassword, AuthCookie:
	default:
		return nil, nil, fmt.Errorf("invalid auth mode %q: expected auto, token, password, or cookie", rawMode)
	}
	auth, err := resolveAuth(flags, lookup, credSaved, rawMode)
	if err != nil {
		return nil, nil, err
	}

	// Write / destructive guardrails.
	writeEnabled, err := resolveWriteEnabled(flags, lookup)
	if err != nil {
		return nil, nil, err
	}
	allowDestructive, err := boolValue(flags, "allow-destructive", flags.AllowDestructive, lookup, []string{"MATTERMOST_ALLOW_DESTRUCTIVE"}, false)
	if err != nil {
		return nil, nil, err
	}

	allowRaw := stringValue(flags, "allowlist", flags.Allowlist, lookup, []string{"MATTERMOST_ALLOWLIST"}, "")
	teamAllowRaw := stringValue(flags, "team-allowlist", flags.TeamAllowlist, lookup, []string{"MATTERMOST_TEAM_ALLOWLIST"}, "")
	channelAllowRaw := stringValue(flags, "channel-allowlist", flags.ChannelAllowlist, lookup, []string{"MATTERMOST_CHANNEL_ALLOWLIST"}, "")

	maxMsgLen, err := intValue(flags, "max-message-len", flags.MaxMessageLen, lookup, []string{"MATTERMOST_MAX_MESSAGE_LEN"}, DefaultMaxMessageLen)
	if err != nil {
		return nil, nil, err
	}
	if maxMsgLen <= 0 {
		return nil, nil, fmt.Errorf("MATTERMOST_MAX_MESSAGE_LEN must be greater than 0")
	}
	writeLimit, err := intValue(flags, "write-limit", flags.WriteLimit, lookup, []string{"MATTERMOST_WRITE_LIMIT"}, DefaultWriteLimit)
	if err != nil {
		return nil, nil, err
	}
	if writeLimit < 0 {
		return nil, nil, fmt.Errorf("MATTERMOST_WRITE_LIMIT must be 0 (disabled) or greater")
	}
	showEmails, err := boolValue(flags, "show-emails", flags.ShowEmails, lookup, []string{"MATTERMOST_SHOW_EMAILS"}, false)
	if err != nil {
		return nil, nil, err
	}

	// Client tuning.
	timeoutSec, err := intValue(flags, "timeout", flags.Timeout, lookup, []string{"MATTERMOST_TIMEOUT"}, DefaultTimeoutSec)
	if err != nil {
		return nil, nil, err
	}
	if timeoutSec <= 0 {
		return nil, nil, fmt.Errorf("MATTERMOST_TIMEOUT must be greater than 0 seconds")
	}
	maxRetries, err := intValue(flags, "max-retries", flags.MaxRetries, lookup, []string{"MATTERMOST_MAX_RETRIES"}, DefaultMaxRetries)
	if err != nil {
		return nil, nil, err
	}
	if maxRetries < 0 {
		return nil, nil, fmt.Errorf("MATTERMOST_MAX_RETRIES must be 0 or greater")
	}
	cacheTTLSec, err := intValue(flags, "cache-ttl", flags.CacheTTL, lookup, []string{"MATTERMOST_CACHE_TTL"}, DefaultCacheTTLSec)
	if err != nil {
		return nil, nil, err
	}
	if cacheTTLSec < 0 {
		return nil, nil, fmt.Errorf("MATTERMOST_CACHE_TTL must be 0 (disabled) or greater")
	}
	maxDownloadMB, err := intValue(flags, "max-download-mb", flags.MaxDownloadMB, lookup, []string{"MATTERMOST_MAX_DOWNLOAD_MB"}, DefaultMaxDownloadMB)
	if err != nil {
		return nil, nil, err
	}
	if maxDownloadMB <= 0 {
		return nil, nil, fmt.Errorf("MATTERMOST_MAX_DOWNLOAD_MB must be greater than 0")
	}
	if maxDownloadMB > 1024 {
		return nil, nil, fmt.Errorf("MATTERMOST_MAX_DOWNLOAD_MB must be 1024 or less")
	}

	logLevelRaw := strings.ToLower(strings.TrimSpace(stringValue(flags, "log-level", flags.LogLevel, lookup, []string{"MATTERMOST_LOG_LEVEL"}, DefaultLogLevel)))
	switch logLevelRaw {
	case "debug", "info", "warn", "error":
	default:
		return nil, nil, fmt.Errorf("invalid log level %q: expected debug, info, warn, or error", logLevelRaw)
	}

	extraCA := strings.TrimSpace(stringValue(flags, "extra-ca-certs", flags.ExtraCACerts, lookup, []string{"MATTERMOST_EXTRA_CA_CERTS"}, ""))
	if extraCA != "" {
		extraCA = ExpandHome(extraCA, lookup)
	}
	uploadDirsRaw := stringValue(flags, "upload-dirs", flags.UploadDirs, lookup, []string{"MATTERMOST_UPLOAD_DIRS"}, "")
	uploadDirs := make([]string, 0)
	for _, d := range SplitCSV(uploadDirsRaw) {
		uploadDirs = append(uploadDirs, ExpandHome(d, lookup))
	}
	defaultDownloads := filepath.Join(homeDir(lookup), "Downloads", "mattermost")
	downloadsDir := ExpandHome(stringValue(flags, "downloads-dir", flags.DownloadsDir, lookup, []string{"MATTERMOST_DOWNLOADS_DIR"}, defaultDownloads), lookup)
	if strings.TrimSpace(downloadsDir) == "" {
		return nil, nil, fmt.Errorf("MATTERMOST_DOWNLOADS_DIR must not be empty")
	}

	// MCP HTTP transport settings.
	transport := strings.ToLower(strings.TrimSpace(stringValue(flags, "transport", flags.Transport, lookup, []string{"MATTERMOST_MCP_TRANSPORT"}, "stdio")))
	switch transport {
	case "stdio", "http":
	default:
		return nil, nil, fmt.Errorf("invalid transport %q: expected stdio or http", transport)
	}
	host := strings.TrimSpace(stringValue(flags, "host", flags.Host, lookup, []string{"MATTERMOST_MCP_HOST"}, DefaultHTTPHost))
	if host == "" {
		return nil, nil, fmt.Errorf("HTTP host must not be empty")
	}
	port, err := intValue(flags, "port", flags.Port, lookup, []string{"MATTERMOST_MCP_PORT"}, DefaultHTTPPort)
	if err != nil {
		return nil, nil, err
	}
	if port < 1 || port > 65535 {
		return nil, nil, fmt.Errorf("HTTP port must be between 1 and 65535")
	}
	httpPath := stringValue(flags, "path", flags.Path, lookup, []string{"MATTERMOST_MCP_PATH"}, DefaultHTTPPath)
	if !strings.HasPrefix(httpPath, "/") || strings.ContainsAny(httpPath, " \t\r\n") {
		httpPath = "/" + httpPath
	}
	if strings.TrimSpace(strings.TrimPrefix(httpPath, "/")) == "" {
		httpPath = DefaultHTTPPath
	}
	mcpToken := stringValue(flags, "mcp-token", flags.MCPToken, lookup, []string{"MATTERMOST_MCP_TOKEN"}, "")

	// Base path / public URL / OAuth 2.1 authorization server settings.
	basePathRaw := stringValue(flags, "base-path", flags.BasePath, lookup, []string{"MATTERMOST_MCP_BASE_PATH"}, "")
	basePath, err := NormalizeBasePath(basePathRaw)
	if err != nil {
		return nil, nil, err
	}
	publicURLRaw := stringValue(flags, "public-url", flags.PublicURL, lookup, []string{"MATTERMOST_PUBLIC_URL"}, "")
	publicURL, err := ValidatePublicURL(publicURLRaw)
	if err != nil {
		return nil, nil, err
	}
	oauthEnabled, err := boolValue(flags, "oauth-enabled", flags.OAuthEnabled, lookup, []string{"MATTERMOST_OAUTH_ENABLED"}, false)
	if err != nil {
		return nil, nil, err
	}
	oauthPassword, err := readSecretEnv(lookup, "MATTERMOST_OAUTH_PASSWORD", "MATTERMOST_OAUTH_PASSWORD_FILE")
	if err != nil {
		return nil, nil, err
	}
	oauthSigningKeyRaw, err := readSecretEnv(lookup, "MATTERMOST_OAUTH_SIGNING_KEY", "MATTERMOST_OAUTH_SIGNING_KEY_FILE")
	if err != nil {
		return nil, nil, err
	}
	oauthSigningKey := []byte(strings.TrimSpace(oauthSigningKeyRaw))
	oauthTokenTTLSec, err := intValue(flags, "oauth-token-ttl", 0, lookup, []string{"MATTERMOST_OAUTH_TOKEN_TTL"}, DefaultOAuthTokenTTLSec)
	if err != nil {
		return nil, nil, err
	}
	if oauthTokenTTLSec <= 0 {
		return nil, nil, fmt.Errorf("MATTERMOST_OAUTH_TOKEN_TTL must be greater than 0 seconds")
	}
	oauthRefreshTTLSec, err := intValue(flags, "oauth-refresh-ttl", 0, lookup, []string{"MATTERMOST_OAUTH_REFRESH_TTL"}, DefaultOAuthRefreshTTLSec)
	if err != nil {
		return nil, nil, err
	}
	if oauthRefreshTTLSec <= 0 {
		return nil, nil, fmt.Errorf("MATTERMOST_OAUTH_REFRESH_TTL must be greater than 0 seconds")
	}
	oauthExtraRedirects := SplitCSV(stringValue(flags, "oauth-allowed-redirect-uris", "", lookup, []string{"MATTERMOST_OAUTH_ALLOWED_REDIRECT_URIS"}, ""))
	if oauthEnabled {
		if transport == "http" && publicURL == "" {
			return nil, nil, fmt.Errorf("MATTERMOST_PUBLIC_URL is required when OAuth is enabled with the HTTP transport (set --public-url or MATTERMOST_PUBLIC_URL)")
		}
		if strings.TrimSpace(oauthPassword) == "" {
			return nil, nil, fmt.Errorf("MATTERMOST_OAUTH_PASSWORD or MATTERMOST_OAUTH_PASSWORD_FILE is required when OAuth is enabled")
		}
		if len(oauthSigningKey) < MinOAuthSigningKeyBytes {
			return nil, nil, fmt.Errorf("MATTERMOST_OAUTH_SIGNING_KEY or MATTERMOST_OAUTH_SIGNING_KEY_FILE must be at least %d bytes when OAuth is enabled", MinOAuthSigningKeyBytes)
		}
	}

	if writeEnabled && auth.Mode == AuthCookie && auth.CSRF == "" {
		return nil, nil, fmt.Errorf("cookie authentication with writes enabled requires a CSRF token (set --csrf or MATTERMOST_CSRF)")
	}

	cfg := &Config{
		ServerURL:                  serverURL,
		AuthMode:                   auth.Mode,
		Token:                      auth.Token,
		Username:                   auth.Username,
		Password:                   auth.Password,
		MFAToken:                   auth.MFAToken,
		Cookie:                     auth.Cookie,
		CSRF:                       auth.CSRF,
		UserID:                     auth.UserID,
		DefaultTeamID:              defaultTeam,
		ConfigPath:                 path,
		WriteEnabled:               writeEnabled,
		DestructiveEnabled:         writeEnabled && allowDestructive,
		AllowlistRaw:               allowRaw,
		TeamAllowlist:              SplitCSV(teamAllowRaw),
		ChannelAllowlist:           SplitCSV(channelAllowRaw),
		MaxMessageLen:              maxMsgLen,
		WriteLimit:                 writeLimit,
		WriteWindow:                DefaultWriteWindow,
		ShowEmails:                 showEmails,
		Timeout:                    time.Duration(timeoutSec) * time.Second,
		MaxRetries:                 maxRetries,
		VerifySSL:                  verifySSL,
		AllowHTTP:                  allowHTTP,
		ExtraCACerts:               extraCA,
		LogLevel:                   logLevelRaw,
		CacheTTL:                   time.Duration(cacheTTLSec) * time.Second,
		MaxDownloadMB:              maxDownloadMB,
		UploadDirs:                 uploadDirs,
		DownloadsDir:               downloadsDir,
		Transport:                  transport,
		HTTPHost:                   host,
		HTTPPort:                   port,
		HTTPPath:                   httpPath,
		MCPToken:                   mcpToken,
		Check:                      flags.Check,
		BasePath:                   basePath,
		PublicURL:                  publicURL,
		OAuthEnabled:               oauthEnabled,
		OAuthPassword:              oauthPassword,
		OAuthSigningKey:            oauthSigningKey,
		OAuthTokenTTL:              time.Duration(oauthTokenTTLSec) * time.Second,
		OAuthRefreshTTL:            time.Duration(oauthRefreshTTLSec) * time.Second,
		OAuthExtraRedirectPatterns: oauthExtraRedirects,
	}
	return cfg, saved, nil
}

func envBool(lookup LookupEnv, key string) (bool, bool, error) {
	raw, ok := lookup(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return false, false, nil
	}
	v, err := ParseBool(raw)
	if err != nil {
		return false, true, fmt.Errorf("%s: %w", key, err)
	}
	return v, true, nil
}

func resolveWriteEnabled(flags FlagValues, lookup LookupEnv) (bool, error) {
	// Explicit CLI flags win over everything.
	if flags.isSet("read-only") {
		if flags.ReadOnly {
			return false, nil
		}
		return true, nil
	}
	if flags.isSet("enable-write") && flags.EnableWrite {
		return true, nil
	}
	// Then MATTERMOST_READ_ONLY (true forces read-only, false enables writes).
	if v, set, err := envBool(lookup, "MATTERMOST_READ_ONLY"); err != nil {
		return false, err
	} else if set {
		return !v, nil
	}
	if v, set, err := envBool(lookup, "MATTERMOST_ENABLE_WRITE"); err != nil {
		return false, err
	} else if set {
		return v, nil
	}
	return false, nil
}

type authResult struct {
	Mode     string
	Token    string
	Username string
	Password string
	MFAToken string
	Cookie   string
	CSRF     string
	UserID   string
}

type credSource struct {
	token, username, password, cookieRaw, csrf, userID, mfa                   string
	tokenSet, usernameSet, passwordSet, cookieSet, csrfSet, userIDSet, mfaSet bool
}

func (c credSource) any() bool {
	return c.tokenSet || c.usernameSet || c.passwordSet || c.cookieSet || c.csrfSet || c.mfaSet || c.userIDSet
}

func (c credSource) hasAuthCreds() bool {
	return c.tokenSet || c.usernameSet || c.passwordSet || c.cookieSet
}

func (c credSource) detect() (string, error) {
	if c.tokenSet {
		if c.token == "" {
			return "", fmt.Errorf("token credential is empty")
		}
		return AuthToken, nil
	}
	if c.cookieSet {
		if c.cookieRaw == "" {
			return "", fmt.Errorf("cookie credential is empty")
		}
		return AuthCookie, nil
	}
	if c.usernameSet || c.passwordSet {
		if c.username == "" || c.password == "" {
			return "", fmt.Errorf("password authentication requires both a username and a password")
		}
		return AuthPassword, nil
	}
	return "", nil
}

func flagCreds(flags FlagValues) credSource {
	c := credSource{}
	if flags.isSet("token") {
		c.token, c.tokenSet = flags.Token, true
	}
	if flags.isSet("username") {
		c.username, c.usernameSet = flags.Username, true
	}
	if flags.isSet("password") {
		c.password, c.passwordSet = flags.Password, true
	}
	if flags.isSet("cookie") {
		c.cookieRaw, c.cookieSet = flags.Cookie, true
	}
	if flags.isSet("csrf") {
		c.csrf, c.csrfSet = flags.CSRF, true
	}
	if flags.isSet("user-id") {
		c.userID, c.userIDSet = flags.UserID, true
	}
	if flags.isSet("mfa-token") {
		c.mfa, c.mfaSet = flags.MFAToken, true
	}
	return c
}

func envCreds(lookup LookupEnv) credSource {
	c := credSource{}
	if v, _, ok := envValue(lookup, "MATTERMOST_TOKEN", "MATTERMOST_ACCESS_TOKEN"); ok {
		c.token, c.tokenSet = v, true
	}
	if v, _, ok := envValue(lookup, "MATTERMOST_USERNAME", "MATTERMOST_LOGIN_ID"); ok {
		c.username, c.usernameSet = v, true
	}
	if v, ok := lookup("MATTERMOST_PASSWORD"); ok && v != "" {
		c.password, c.passwordSet = v, true
	}
	if v, _, ok := envValue(lookup, "MATTERMOST_COOKIE"); ok {
		c.cookieRaw, c.cookieSet = v, true
	}
	if v, _, ok := envValue(lookup, "MATTERMOST_CSRF"); ok {
		c.csrf, c.csrfSet = v, true
	}
	if v, _, ok := envValue(lookup, "MATTERMOST_USER_ID"); ok {
		c.userID, c.userIDSet = v, true
	}
	if v, _, ok := envValue(lookup, "MATTERMOST_MFA_TOKEN"); ok {
		c.mfa, c.mfaSet = v, true
	}
	return c
}

func savedCreds(saved *Saved) credSource {
	c := credSource{}
	if saved == nil {
		return c
	}
	if saved.Token != "" {
		c.token, c.tokenSet = saved.Token, true
	}
	if saved.Username != "" {
		c.username, c.usernameSet = saved.Username, true
	}
	if saved.Password != "" {
		c.password, c.passwordSet = saved.Password, true
	}
	if saved.Cookie != "" {
		c.cookieRaw, c.cookieSet = saved.Cookie, true
	}
	if saved.CSRF != "" {
		c.csrf, c.csrfSet = saved.CSRF, true
	}
	if saved.UserID != "" {
		c.userID, c.userIDSet = saved.UserID, true
	}
	return c
}

func resolveAuth(flags FlagValues, lookup LookupEnv, saved *Saved, rawMode string) (authResult, error) {
	fc := flagCreds(flags)
	ec := envCreds(lookup)
	sc := savedCreds(saved)

	// Non-auth identity/meta fields follow flags > env > saved.
	meta := func(sel func(credSource) (string, bool)) (string, bool) {
		if v, ok := sel(fc); ok {
			return v, true
		}
		if v, ok := sel(ec); ok {
			return v, true
		}
		if v, ok := sel(sc); ok {
			return v, true
		}
		return "", false
	}
	mfa, _ := meta(func(c credSource) (string, bool) { return c.mfa, c.mfaSet })
	userID, _ := meta(func(c credSource) (string, bool) { return c.userID, c.userIDSet })

	mode := rawMode
	var chosen credSource
	var explicitCSRF string
	var csrfSet bool

	switch rawMode {
	case AuthAuto:
		switch {
		case fc.hasAuthCreds():
			m, err := fc.detect()
			if err != nil {
				return authResult{}, err
			}
			mode, chosen = m, fc
		case ec.hasAuthCreds():
			m, err := ec.detect()
			if err != nil {
				return authResult{}, err
			}
			mode, chosen = m, ec
		case sc.hasAuthCreds():
			if saved != nil && saved.AuthMode != "" && saved.AuthMode != AuthAuto {
				switch saved.AuthMode {
				case AuthToken, AuthPassword, AuthCookie:
					mode = saved.AuthMode
				default:
					return authResult{}, fmt.Errorf("saved config has invalid auth_mode %q: expected token, password, or cookie", saved.AuthMode)
				}
			} else {
				m, err := sc.detect()
				if err != nil {
					return authResult{}, fmt.Errorf("saved config: %w", err)
				}
				mode = m
			}
			chosen = sc
		default:
			return authResult{}, fmt.Errorf("no Mattermost credentials found: set MATTERMOST_TOKEN, MATTERMOST_COOKIE, or MATTERMOST_USERNAME and MATTERMOST_PASSWORD, or run 'mattermost-mcp login'")
		}
	case AuthToken:
		mode = AuthToken
		chosen = credSource{}
		switch {
		case fc.tokenSet:
			chosen.token, chosen.tokenSet = fc.token, true
		case ec.tokenSet:
			chosen.token, chosen.tokenSet = ec.token, true
		case sc.tokenSet && (saved == nil || saved.AuthMode == "" || saved.AuthMode == AuthAuto || saved.AuthMode == AuthToken):
			chosen.token, chosen.tokenSet = sc.token, true
		}
	case AuthPassword:
		mode = AuthPassword
		chosen = credSource{}
		// Merge username/password field by field with flags > env > saved.
		if fc.usernameSet {
			chosen.username, chosen.usernameSet = fc.username, true
		} else if ec.usernameSet {
			chosen.username, chosen.usernameSet = ec.username, true
		} else if sc.usernameSet {
			chosen.username, chosen.usernameSet = sc.username, true
		}
		if fc.passwordSet {
			chosen.password, chosen.passwordSet = fc.password, true
		} else if ec.passwordSet {
			chosen.password, chosen.passwordSet = ec.password, true
		} else if sc.passwordSet {
			chosen.password, chosen.passwordSet = sc.password, true
		}
		// Only reuse a saved session token when the identity itself came from saved config.
		usedSavedIdentity := !fc.usernameSet && !fc.passwordSet && !ec.usernameSet && !ec.passwordSet
		if usedSavedIdentity && saved != nil && saved.AuthMode == AuthPassword && saved.Token != "" {
			chosen.token, chosen.tokenSet = saved.Token, true
		}
	case AuthCookie:
		mode = AuthCookie
		chosen = credSource{}
		switch {
		case fc.cookieSet:
			chosen.cookieRaw, chosen.cookieSet = fc.cookieRaw, true
		case ec.cookieSet:
			chosen.cookieRaw, chosen.cookieSet = ec.cookieRaw, true
		case sc.cookieSet && (saved == nil || saved.AuthMode == "" || saved.AuthMode == AuthAuto || saved.AuthMode == AuthCookie):
			chosen.cookieRaw, chosen.cookieSet = sc.cookieRaw, true
		}
		// CSRF comes from the same source as the cookie when the cookie is
		// explicitly overridden, otherwise fall back to saved CSRF after parsing.
		if fc.csrfSet {
			explicitCSRF, csrfSet = fc.csrf, true
		} else if ec.csrfSet {
			explicitCSRF, csrfSet = ec.csrf, true
		}
	}

	if rawMode == AuthAuto && mode == AuthCookie && chosen.csrfSet {
		explicitCSRF, csrfSet = chosen.csrf, true
	}
	res := authResult{Mode: mode, MFAToken: mfa, UserID: userID}
	switch mode {
	case AuthToken:
		if chosen.token == "" {
			return authResult{}, fmt.Errorf("token authentication requires a token: set --token, MATTERMOST_TOKEN, or MATTERMOST_ACCESS_TOKEN")
		}
		res.Token = chosen.token
	case AuthPassword:
		if chosen.username == "" || chosen.password == "" {
			return authResult{}, fmt.Errorf("password authentication requires both a username and a password: set --username/--password, MATTERMOST_USERNAME/MATTERMOST_PASSWORD, or run 'mattermost-mcp login'")
		}
		res.Username = chosen.username
		res.Password = chosen.password
		if chosen.tokenSet {
			res.Token = chosen.token // cached session token
		}
	case AuthCookie:
		if chosen.cookieRaw == "" {
			return authResult{}, fmt.Errorf("cookie authentication requires a cookie: set --cookie, MATTERMOST_COOKIE, or run 'mattermost-mcp login --cookie ...'")
		}
		tok, parsedCSRF := ParseCookie(chosen.cookieRaw)
		if tok == "" {
			return authResult{}, fmt.Errorf("could not extract MMAUTHTOKEN from the provided cookie")
		}
		res.Cookie = tok
		if csrfSet {
			res.CSRF = explicitCSRF
		} else if parsedCSRF != "" {
			res.CSRF = parsedCSRF
		} else if saved != nil && saved.CSRF != "" && chosen.cookieRaw == saved.Cookie {
			res.CSRF = saved.CSRF
		}
	}
	return res, nil
}

// IsPrivateHost reports whether host is localhost or an IP address in a
// loopback, private, or link-local range. Private hostnames under .local and
// .internal are also treated as local. Plain HTTP is allowed for these hosts
// without any extra flags.
func IsPrivateHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
	}
	return false
}

func parseURL(raw string) (*url.URL, error) {
	return url.Parse(raw)
}
