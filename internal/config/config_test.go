package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mapLookup(m map[string]string) LookupEnv {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestValidateURL(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		allowHTTP bool
		want      string
		wantErr   string
	}{
		{"https trailing slash", "https://mattermost.example.com/", false, "https://mattermost.example.com", ""},
		{"https subpath", "https://example.com/mm/", false, "https://example.com/mm", ""},
		{"localhost http", "http://localhost:8065/", false, "http://localhost:8065", ""},
		{"loopback http", "http://127.0.0.1:8065", false, "http://127.0.0.1:8065", ""},
		{"private 10 http", "http://10.0.0.10:8065", false, "http://10.0.0.10:8065", ""},
		{"private 192 http", "http://192.168.1.5:8065", false, "http://192.168.1.5:8065", ""},
		{"private 172 http", "http://172.16.5.4:8065", false, "http://172.16.5.4:8065", ""},
		{"public http refused", "http://mattermost.example.com", false, "", "refusing plain HTTP"},
		{"public http allowed explicitly", "http://mattermost.example.com/", true, "http://mattermost.example.com", ""},
		{"bad scheme", "ftp://example.com", true, "", "invalid Mattermost URL scheme"},
		{"no scheme", "mattermost.example.com", false, "", "include the scheme"},
		{"userinfo refused", "https://user:pass@example.com", false, "", "credentials in the URL"},
		{"query refused", "https://example.com?x=1", false, "", "query strings"},
		{"missing", "", false, "", "required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateURL(tc.raw, tc.allowHTTP)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("ValidateURL(%q, %v) err=%v, want substring %q", tc.raw, tc.allowHTTP, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateURL(%q, %v) unexpected error: %v", tc.raw, tc.allowHTTP, err)
			}
			if got != tc.want {
				t.Fatalf("ValidateURL(%q, %v)=%q, want %q", tc.raw, tc.allowHTTP, got, tc.want)
			}
		})
	}
}

func TestParseCookie(t *testing.T) {
	cases := []struct {
		raw, token, csrf string
	}{
		{"abc123", "abc123", ""},
		{"MMAUTHTOKEN=abc; MMCSRF=def", "abc", "def"},
		{"MMCSRF=def; MMAUTHTOKEN=abc; other=1", "abc", "def"},
		{"  abc  ", "abc", ""},
		{"", "", ""},
	}
	for _, tc := range cases {
		tok, csrf := ParseCookie(tc.raw)
		if tok != tc.token || csrf != tc.csrf {
			t.Errorf("ParseCookie(%q)=(%q,%q), want (%q,%q)", tc.raw, tok, csrf, tc.token, tc.csrf)
		}
	}
}

func TestSavedConfigPermissionsAndPermissionsCheck(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg", "config.json")
	s := Saved{URL: "https://mm.example", AuthMode: AuthToken, Token: "secret-token"}
	if err := SaveSaved(path, s); err != nil {
		t.Fatalf("SaveSaved: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config mode = %o, want 600", perm)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("config dir mode = %o, want 700", perm)
	}
	loaded, err := LoadSaved(path)
	if err != nil || loaded == nil || loaded.Token != "secret-token" || loaded.UpdatedAt == "" {
		t.Fatalf("LoadSaved = %+v, err=%v", loaded, err)
	}
	// Loosening permissions must make LoadSaved refuse the file.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSaved(path); err == nil || !strings.Contains(err.Error(), "insecure permissions") {
		t.Fatalf("LoadSaved with 0644 should fail, got %v", err)
	}
	// SaveSaved tightens permissions even if the file existed with looser mode.
	if err := SaveSaved(path, s); err != nil {
		t.Fatalf("SaveSaved overwrite: %v", err)
	}
	info, _ = os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode after overwrite = %o, want 600", info.Mode().Perm())
	}
	// Missing file returns (nil, nil).
	missing, err := LoadSaved(filepath.Join(dir, "nope.json"))
	if missing != nil || err != nil {
		t.Fatalf("missing LoadSaved = (%v,%v), want (nil,nil)", missing, err)
	}
	if err := DeleteSaved(path); err != nil {
		t.Fatal(err)
	}
	if err := DeleteSaved(path); err != nil {
		t.Fatalf("DeleteSaved missing should be nil: %v", err)
	}
}

func writeSaved(t *testing.T, path string, s Saved) {
	t.Helper()
	if err := SaveSaved(path, s); err != nil {
		t.Fatalf("SaveSaved: %v", err)
	}
}

func TestResolvePrecedence(t *testing.T) {
	home := t.TempDir()
	xdg := filepath.Join(t.TempDir(), "xdg")
	cfgPath := filepath.Join(xdg, "mattermost-mcp", "config.json")
	writeSaved(t, cfgPath, Saved{
		URL: "https://saved.example/", AuthMode: AuthToken, Token: "saved-token",
		DefaultTeamID: "saved-team", Username: "saved-user",
	})

	baseEnv := map[string]string{"HOME": home, "XDG_CONFIG_HOME": xdg}

	// 1. Saved config only.
	cfg, err := Resolve(FlagValues{}, mapLookup(baseEnv))
	if err != nil {
		t.Fatalf("Resolve saved: %v", err)
	}
	if cfg.ServerURL != "https://saved.example" || cfg.Token != "saved-token" || cfg.AuthMode != AuthToken || cfg.DefaultTeamID != "saved-team" {
		t.Fatalf("saved-only resolve mismatch: %+v", cfg)
	}
	if cfg.ConfigPath != cfgPath {
		t.Fatalf("config path = %s, want %s", cfg.ConfigPath, cfgPath)
	}
	// Defaults.
	if cfg.WriteEnabled || cfg.DestructiveEnabled {
		t.Fatalf("default guardrails should be read-only")
	}
	if cfg.MaxMessageLen != 16383 || cfg.WriteLimit != 20 || cfg.WriteWindow != 10*time.Minute {
		t.Fatalf("guardrail defaults wrong: %+v", cfg)
	}
	if cfg.Timeout != 30*time.Second || cfg.MaxRetries != 3 || cfg.CacheTTL != 60*time.Second || cfg.MaxDownloadMB != 25 {
		t.Fatalf("client defaults wrong: %+v", cfg)
	}
	if cfg.DownloadsDir != filepath.Join(home, "Downloads", "mattermost") {
		t.Fatalf("downloads dir = %q", cfg.DownloadsDir)
	}
	if !cfg.VerifySSL || cfg.AllowHTTP || cfg.Transport != "stdio" || cfg.HTTPHost != "127.0.0.1" || cfg.HTTPPort != 8732 || cfg.HTTPPath != "/mcp" {
		t.Fatalf("transport/TLS defaults wrong: %+v", cfg)
	}

	// 2. Env overrides saved config.
	env := map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": xdg,
		"MATTERMOST_URL":             "https://env.example/",
		"MATTERMOST_ACCESS_TOKEN":    "env-alias-token",
		"MATTERMOST_DEFAULT_TEAM_ID": "env-team",
		"MATTERMOST_MAX_MESSAGE_LEN": "1000",
		"MATTERMOST_WRITE_LIMIT":     "7",
		"MATTERMOST_TIMEOUT":         "12",
		"MATTERMOST_MAX_RETRIES":     "1",
		"MATTERMOST_CACHE_TTL":       "0",
		"MATTERMOST_MAX_DOWNLOAD_MB": "10",
		"MATTERMOST_LOG_LEVEL":       "debug",
		"MATTERMOST_DOWNLOADS_DIR":   "~/dl",
		"MATTERMOST_UPLOAD_DIRS":     "~/up, /tmp/other",
		"MATTERMOST_MCP_TOKEN":       "mcp-secret",
	}
	cfg, err = Resolve(FlagValues{}, mapLookup(env))
	if err != nil {
		t.Fatalf("Resolve env: %v", err)
	}
	if cfg.ServerURL != "https://env.example" || cfg.Token != "env-alias-token" || cfg.DefaultTeamID != "env-team" {
		t.Fatalf("env override mismatch: %+v", cfg)
	}
	if cfg.MaxMessageLen != 1000 || cfg.WriteLimit != 7 || cfg.Timeout != 12*time.Second || cfg.MaxRetries != 1 || cfg.CacheTTL != 0 || cfg.MaxDownloadMB != 10 {
		t.Fatalf("env tuning mismatch: %+v", cfg)
	}
	if cfg.LogLevel != "debug" || cfg.DownloadsDir != filepath.Join(home, "dl") || len(cfg.UploadDirs) != 2 || cfg.UploadDirs[0] != filepath.Join(home, "up") || cfg.UploadDirs[1] != "/tmp/other" || cfg.MCPToken != "mcp-secret" {
		t.Fatalf("env paths/log mismatch: %+v", cfg)
	}

	// 3. Flags beat env and saved.
	flags := FlagValues{
		URL: "https://flag.example/", Token: "flag-token", DefaultTeam: "flag-team",
		LogLevel: "warn", ConfigPath: filepath.Join(t.TempDir(), "flag-config.json"),
		Set: map[string]bool{"url": true, "token": true, "default-team": true, "log-level": true, "config": true},
	}
	cfg, err = Resolve(flags, mapLookup(env))
	if err != nil {
		t.Fatalf("Resolve flags: %v", err)
	}
	if cfg.ServerURL != "https://flag.example" || cfg.Token != "flag-token" || cfg.DefaultTeamID != "flag-team" || cfg.LogLevel != "warn" {
		t.Fatalf("flag override mismatch: %+v", cfg)
	}
	if cfg.ConfigPath != flags.ConfigPath {
		t.Fatalf("config path flag override failed: %s", cfg.ConfigPath)
	}

	// 4. Redacted output never contains secrets.
	secretCfg := *cfg
	secretCfg.Token = "super-secret-token"
	secretCfg.Password = "super-secret-password"
	secretCfg.Cookie = "super-secret-cookie"
	secretCfg.CSRF = "super-secret-csrf"
	secretCfg.MCPToken = "super-secret-mcp-token"
	data, _ := json.Marshal(secretCfg.Redacted())
	for _, secret := range []string{"super-secret-token", "super-secret-password", "super-secret-cookie", "super-secret-csrf", "super-secret-mcp-token"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("Redacted() leaked %q: %s", secret, data)
		}
	}
}

func TestConfigInsecurePermissionsRefused(t *testing.T) {
	xdg := filepath.Join(t.TempDir(), "xdg")
	path := filepath.Join(xdg, "mattermost-mcp", "config.json")
	writeSaved(t, path, Saved{URL: "https://saved.example", AuthMode: AuthToken, Token: "tok"})
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": t.TempDir(), "XDG_CONFIG_HOME": xdg}
	_, err := Resolve(FlagValues{}, mapLookup(env))
	if err == nil || !strings.Contains(err.Error(), "insecure permissions") {
		t.Fatalf("Resolve should refuse insecure saved config, got %v", err)
	}
}

func TestConfigPathResolution(t *testing.T) {
	home := "/home/test"
	// No XDG -> ~/.config/mattermost-mcp/config.json
	if got := ConfigPath(FlagValues{}, mapLookup(map[string]string{"HOME": home})); got != "/home/test/.config/mattermost-mcp/config.json" {
		t.Fatalf("default config path = %s", got)
	}
	// XDG wins.
	if got := ConfigPath(FlagValues{}, mapLookup(map[string]string{"HOME": home, "XDG_CONFIG_HOME": "/xdg"})); got != "/xdg/mattermost-mcp/config.json" {
		t.Fatalf("XDG config path = %s", got)
	}
	// MATTERMOST_CONFIG wins over XDG.
	if got := ConfigPath(FlagValues{}, mapLookup(map[string]string{"HOME": home, "XDG_CONFIG_HOME": "/xdg", "MATTERMOST_CONFIG": "~/custom.json"})); got != "/home/test/custom.json" {
		t.Fatalf("MATTERMOST_CONFIG path = %s", got)
	}
	// Flag wins over env.
	f := FlagValues{ConfigPath: "/flag/config.json", Set: map[string]bool{"config": true}}
	if got := ConfigPath(f, mapLookup(map[string]string{"MATTERMOST_CONFIG": "/env.json"})); got != "/flag/config.json" {
		t.Fatalf("flag config path = %s", got)
	}
}

func TestAuthModeResolution(t *testing.T) {
	base := t.TempDir()
	savedPath := filepath.Join(base, "config.json")
	writeSaved(t, savedPath, Saved{URL: "https://saved.example", AuthMode: AuthToken, Token: "saved-token", Username: "saved-user", Password: "saved-pass"})
	envBase := map[string]string{"HOME": base, "MATTERMOST_CONFIG": savedPath}

	withEnv := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range envBase {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	// Token wins over username/password in auto mode.
	cfg, err := Resolve(FlagValues{}, mapLookup(withEnv(map[string]string{
		"MATTERMOST_URL": "https://mm.example", "MATTERMOST_TOKEN": "tok", "MATTERMOST_USERNAME": "u", "MATTERMOST_PASSWORD": "p",
	})))
	if err != nil || cfg.AuthMode != AuthToken || cfg.Token != "tok" {
		t.Fatalf("auto token priority: cfg=%+v err=%v", cfg, err)
	}

	// Env password overrides saved token.
	cfg, err = Resolve(FlagValues{}, mapLookup(withEnv(map[string]string{
		"MATTERMOST_USERNAME": "envuser", "MATTERMOST_PASSWORD": "envpass",
	})))
	if err != nil || cfg.AuthMode != AuthPassword || cfg.Username != "envuser" || cfg.Password != "envpass" || cfg.Token != "" {
		t.Fatalf("env password override: cfg=%+v err=%v", cfg, err)
	}

	// Aliases MATTERMOST_LOGIN_ID.
	cfg, err = Resolve(FlagValues{}, mapLookup(withEnv(map[string]string{
		"MATTERMOST_LOGIN_ID": "loginid", "MATTERMOST_PASSWORD": "pw",
	})))
	if err != nil || cfg.AuthMode != AuthPassword || cfg.Username != "loginid" {
		t.Fatalf("MATTERMOST_LOGIN_ID alias: cfg=%+v err=%v", cfg, err)
	}

	// Cookie env parsing + CSRF.
	cfg, err = Resolve(FlagValues{}, mapLookup(withEnv(map[string]string{
		"MATTERMOST_COOKIE": "MMAUTHTOKEN=cookie-tok; MMCSRF=csrf-from-cookie",
	})))
	if err != nil || cfg.AuthMode != AuthCookie || cfg.Cookie != "cookie-tok" || cfg.CSRF != "csrf-from-cookie" {
		t.Fatalf("cookie env: cfg=%+v err=%v", cfg, err)
	}
	// Explicit MATTERMOST_CSRF overrides cookie MMCSRF.
	cfg, err = Resolve(FlagValues{}, mapLookup(withEnv(map[string]string{
		"MATTERMOST_COOKIE": "MMAUTHTOKEN=cookie-tok; MMCSRF=c1", "MATTERMOST_CSRF": "c2",
	})))
	if err != nil || cfg.CSRF != "c2" {
		t.Fatalf("env CSRF override: cfg=%+v err=%v", cfg, err)
	}

	// Flags beat saved token in auto mode.
	flags := FlagValues{Username: "flaguser", Password: "flagpass", Set: map[string]bool{"username": true, "password": true}}
	cfg, err = Resolve(flags, mapLookup(envBase))
	if err != nil || cfg.AuthMode != AuthPassword || cfg.Username != "flaguser" || cfg.Token != "" {
		t.Fatalf("flag password override: cfg=%+v err=%v", cfg, err)
	}

	// Saved password mode reuses saved session token when no higher-precedence creds exist.
	pwPath := filepath.Join(base, "pw.json")
	writeSaved(t, pwPath, Saved{URL: "https://pw.example", AuthMode: AuthPassword, Token: "session-tok", Username: "u", Password: "p"})
	pwEnv := map[string]string{"HOME": base, "MATTERMOST_CONFIG": pwPath}
	cfg, err = Resolve(FlagValues{}, mapLookup(pwEnv))
	if err != nil || cfg.AuthMode != AuthPassword || cfg.Token != "session-tok" || cfg.Username != "u" || cfg.Password != "p" {
		t.Fatalf("saved password resolve: cfg=%+v err=%v", cfg, err)
	}

	// Partial credentials error.
	_, err = Resolve(FlagValues{}, mapLookup(map[string]string{"MATTERMOST_URL": "https://mm.example", "MATTERMOST_USERNAME": "only-user"}))
	if err == nil || !strings.Contains(err.Error(), "requires both a username and a password") {
		t.Fatalf("partial credentials error = %v", err)
	}
	// No credentials error.
	_, err = Resolve(FlagValues{}, mapLookup(map[string]string{"MATTERMOST_URL": "https://mm.example", "HOME": base}))
	if err == nil || !strings.Contains(err.Error(), "no Mattermost credentials found") {
		t.Fatalf("missing credentials error = %v", err)
	}
	// Invalid auth mode.
	_, err = Resolve(FlagValues{}, mapLookup(withEnv(map[string]string{"MATTERMOST_AUTH_MODE": "magic"})))
	if err == nil || !strings.Contains(err.Error(), "invalid auth mode") {
		t.Fatalf("invalid auth mode error = %v", err)
	}
	// Cookie writes require CSRF.
	_, err = Resolve(FlagValues{}, mapLookup(withEnv(map[string]string{
		"MATTERMOST_COOKIE": "cookie-only", "MATTERMOST_ENABLE_WRITE": "1",
	})))
	if err == nil || !strings.Contains(err.Error(), "requires a CSRF token") {
		t.Fatalf("cookie write without CSRF error = %v", err)
	}
	cfg, err = Resolve(FlagValues{}, mapLookup(withEnv(map[string]string{
		"MATTERMOST_COOKIE": "cookie-only", "MATTERMOST_CSRF": "csrf", "MATTERMOST_ENABLE_WRITE": "1",
	})))
	if err != nil || !cfg.WriteEnabled {
		t.Fatalf("cookie write with CSRF: cfg=%+v err=%v", cfg, err)
	}
}

func TestWriteAndDestructiveResolution(t *testing.T) {
	base := map[string]string{"HOME": t.TempDir(), "MATTERMOST_URL": "https://mm.example", "MATTERMOST_TOKEN": "tok"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name            string
		env             map[string]string
		flags           FlagValues
		wantWrite       bool
		wantDestructive bool
		wantErr         string
	}{
		{"default read-only", nil, FlagValues{}, false, false, ""},
		{"enable write", map[string]string{"MATTERMOST_ENABLE_WRITE": "1"}, FlagValues{}, true, false, ""},
		{"enable write yes", map[string]string{"MATTERMOST_ENABLE_WRITE": "yes"}, FlagValues{}, true, false, ""},
		{"read only false", map[string]string{"MATTERMOST_READ_ONLY": "false"}, FlagValues{}, true, false, ""},
		{"read only false + destructive", map[string]string{"MATTERMOST_READ_ONLY": "false", "MATTERMOST_ALLOW_DESTRUCTIVE": "1"}, FlagValues{}, true, true, ""},
		{"destructive without writes", map[string]string{"MATTERMOST_ALLOW_DESTRUCTIVE": "1"}, FlagValues{}, false, false, ""},
		{"enable write + destructive", map[string]string{"MATTERMOST_ENABLE_WRITE": "1", "MATTERMOST_ALLOW_DESTRUCTIVE": "1"}, FlagValues{}, true, true, ""},
		{"read only true beats enable write", map[string]string{"MATTERMOST_ENABLE_WRITE": "1", "MATTERMOST_READ_ONLY": "true"}, FlagValues{}, false, false, ""},
		{"flag read-only true forces off", map[string]string{"MATTERMOST_ENABLE_WRITE": "1"}, FlagValues{ReadOnly: true, Set: map[string]bool{"read-only": true}}, false, false, ""},
		{"flag read-only false overrides env true", map[string]string{"MATTERMOST_READ_ONLY": "true"}, FlagValues{ReadOnly: false, Set: map[string]bool{"read-only": true}}, true, false, ""},
		{"flag enable-write overrides env read-only true", map[string]string{"MATTERMOST_READ_ONLY": "true"}, FlagValues{EnableWrite: true, Set: map[string]bool{"enable-write": true}}, true, false, ""},
		{"flag destructive with env writes", map[string]string{"MATTERMOST_ENABLE_WRITE": "1"}, FlagValues{AllowDestructive: true, Set: map[string]bool{"allow-destructive": true}}, true, true, ""},
		{"bad enable write bool", map[string]string{"MATTERMOST_ENABLE_WRITE": "maybe"}, FlagValues{}, false, false, "invalid boolean"},
		{"negative write limit", map[string]string{"MATTERMOST_WRITE_LIMIT": "-1"}, FlagValues{}, false, false, "MATTERMOST_WRITE_LIMIT"},
		{"bad max message len", map[string]string{"MATTERMOST_MAX_MESSAGE_LEN": "0"}, FlagValues{}, false, false, "MATTERMOST_MAX_MESSAGE_LEN"},
		{"bad log level", map[string]string{"MATTERMOST_LOG_LEVEL": "trace"}, FlagValues{}, false, false, "invalid log level"},
		{"bad transport", map[string]string{"MATTERMOST_MCP_TRANSPORT": "sse"}, FlagValues{}, false, false, "invalid transport"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Resolve(tc.flags, mapLookup(with(tc.env)))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err=%v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.WriteEnabled != tc.wantWrite || cfg.DestructiveEnabled != tc.wantDestructive {
				t.Fatalf("write=%v destructive=%v, want write=%v destructive=%v", cfg.WriteEnabled, cfg.DestructiveEnabled, tc.wantWrite, tc.wantDestructive)
			}
		})
	}
}

func TestBasePathAndPublicURL(t *testing.T) {
	baseCases := []struct {
		raw     string
		want    string
		wantErr string
	}{
		{"", "", ""},
		{"/", "", ""},
		{"mattermost", "/mattermost", ""},
		{"/mattermost", "/mattermost", ""},
		{"/mattermost/", "/mattermost", ""},
		{"//mattermost//", "/mattermost", ""},
		{"/a/b/", "/a/b", ""},
		{"/health", "", "/health is reserved"},
		{"/oauth", "", "/oauth is reserved"},
		{"/oauth/token", "", "/oauth is reserved"},
		{"/.well-known", "", "/.well-known is reserved"},
		{"/bad path", "", "must not contain"},
		{"/bad?x=1", "", "must not contain"},
	}
	for _, tc := range baseCases {
		got, err := NormalizeBasePath(tc.raw)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("NormalizeBasePath(%q) err=%v want %q", tc.raw, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("NormalizeBasePath(%q)=%q,%v want %q", tc.raw, got, err, tc.want)
		}
	}

	urlCases := []struct {
		raw     string
		want    string
		wantErr string
	}{
		{"", "", ""},
		{"https://mcp.example.com/mattermost/", "https://mcp.example.com/mattermost", ""},
		{"https://MCP.EXAMPLE.COM/mattermost", "https://mcp.example.com/mattermost", ""},
		{"https://mcp.example.com/", "https://mcp.example.com", ""},
		{"http://127.0.0.1:8732/mattermost/", "http://127.0.0.1:8732/mattermost", ""},
		{"mcp.example.com/mattermost", "", "include the scheme"},
		{"ftp://mcp.example.com", "", "invalid public URL scheme"},
		{"https://user:pass@mcp.example.com", "", "credentials"},
		{"https://mcp.example.com/mattermost?x=1", "", "query strings"},
		{"https://mcp.example.com/mattermost#frag", "", "query strings and fragments"},
		{`https://mcp.example.com/"bad`, "", "disallowed characters"},
		{"https://", "", "missing host"},
	}
	for _, tc := range urlCases {
		got, err := ValidatePublicURL(tc.raw)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("ValidatePublicURL(%q) err=%v want %q", tc.raw, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ValidatePublicURL(%q)=%q,%v want %q", tc.raw, got, err, tc.want)
		}
	}
}

func TestOAuthConfigResolution(t *testing.T) {
	home := t.TempDir()
	key := strings.Repeat("k", 32)
	baseEnv := map[string]string{
		"HOME": home, "MATTERMOST_URL": "https://mm.example", "MATTERMOST_TOKEN": "tok",
		"MATTERMOST_MCP_TRANSPORT":     "http",
		"MATTERMOST_MCP_BASE_PATH":     "/mattermost/",
		"MATTERMOST_PUBLIC_URL":        "https://mcp.example.com/mattermost/",
		"MATTERMOST_OAUTH_ENABLED":     "1",
		"MATTERMOST_OAUTH_PASSWORD":    "oauth-pass",
		"MATTERMOST_OAUTH_SIGNING_KEY": key,
	}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range baseEnv {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	cfg, err := Resolve(FlagValues{}, mapLookup(with(map[string]string{
		"MATTERMOST_OAUTH_TOKEN_TTL":             "120",
		"MATTERMOST_OAUTH_REFRESH_TTL":           "240",
		"MATTERMOST_OAUTH_ALLOWED_REDIRECT_URIS": "https://extra.example/*, https://two.example/cb",
	})))
	if err != nil {
		t.Fatalf("Resolve OAuth: %v", err)
	}
	if cfg.BasePath != "/mattermost" || cfg.PublicURL != "https://mcp.example.com/mattermost" || !cfg.OAuthEnabled ||
		cfg.OAuthPassword != "oauth-pass" || string(cfg.OAuthSigningKey) != key {
		t.Fatalf("oauth config = base=%q public=%q enabled=%v pw=%q keylen=%d", cfg.BasePath, cfg.PublicURL, cfg.OAuthEnabled, cfg.OAuthPassword, len(cfg.OAuthSigningKey))
	}
	if cfg.OAuthTokenTTL != 120*time.Second || cfg.OAuthRefreshTTL != 240*time.Second {
		t.Fatalf("TTLs = %v/%v", cfg.OAuthTokenTTL, cfg.OAuthRefreshTTL)
	}
	if len(cfg.OAuthExtraRedirectPatterns) != 2 || cfg.OAuthExtraRedirectPatterns[0] != "https://extra.example/*" || cfg.OAuthExtraRedirectPatterns[1] != "https://two.example/cb" {
		t.Fatalf("extra redirect patterns = %v", cfg.OAuthExtraRedirectPatterns)
	}
	if strings.Contains(strings.Join([]string{cfg.PublicURL}, " "), cfg.OAuthPassword) {
		t.Fatal("unexpected secret leak")
	}
	redacted, _ := json.Marshal(cfg.Redacted())
	if strings.Contains(string(redacted), "oauth-pass") || strings.Contains(string(redacted), key) {
		t.Fatalf("Redacted leaked OAuth secrets: %s", redacted)
	}
	if !strings.Contains(string(redacted), `"oauth_enabled":true`) || !strings.Contains(string(redacted), `"base_path":"/mattermost"`) {
		t.Fatalf("Redacted missing OAuth summary fields: %s", redacted)
	}

	// Defaults for TTLs.
	cfg, err = Resolve(FlagValues{}, mapLookup(baseEnv))
	if err != nil {
		t.Fatalf("Resolve defaults: %v", err)
	}
	if cfg.OAuthTokenTTL != time.Hour || cfg.OAuthRefreshTTL != 30*24*time.Hour {
		t.Fatalf("default TTLs = %v/%v", cfg.OAuthTokenTTL, cfg.OAuthRefreshTTL)
	}

	// Missing public URL with HTTP + OAuth.
	env := with(nil)
	delete(env, "MATTERMOST_PUBLIC_URL")
	if _, err := Resolve(FlagValues{}, mapLookup(env)); err == nil || !strings.Contains(err.Error(), "MATTERMOST_PUBLIC_URL is required") {
		t.Fatalf("missing public URL err = %v", err)
	}
	// Malformed public URL.
	env = with(map[string]string{"MATTERMOST_PUBLIC_URL": "mcp.example.com/mattermost"})
	if _, err := Resolve(FlagValues{}, mapLookup(env)); err == nil || !strings.Contains(err.Error(), "invalid public URL") {
		t.Fatalf("malformed public URL err = %v", err)
	}
	// Missing password.
	env = with(nil)
	delete(env, "MATTERMOST_OAUTH_PASSWORD")
	if _, err := Resolve(FlagValues{}, mapLookup(env)); err == nil || !strings.Contains(err.Error(), "MATTERMOST_OAUTH_PASSWORD") {
		t.Fatalf("missing password err = %v", err)
	}
	// Short signing key.
	env = with(map[string]string{"MATTERMOST_OAUTH_SIGNING_KEY": "short"})
	if _, err := Resolve(FlagValues{}, mapLookup(env)); err == nil || !strings.Contains(err.Error(), "at least 32 bytes") {
		t.Fatalf("short key err = %v", err)
	}
	// Invalid TTLs.
	env = with(map[string]string{"MATTERMOST_OAUTH_TOKEN_TTL": "0"})
	if _, err := Resolve(FlagValues{}, mapLookup(env)); err == nil || !strings.Contains(err.Error(), "MATTERMOST_OAUTH_TOKEN_TTL") {
		t.Fatalf("zero token TTL err = %v", err)
	}
	env = with(map[string]string{"MATTERMOST_OAUTH_REFRESH_TTL": "-5"})
	if _, err := Resolve(FlagValues{}, mapLookup(env)); err == nil || !strings.Contains(err.Error(), "MATTERMOST_OAUTH_REFRESH_TTL") {
		t.Fatalf("negative refresh TTL err = %v", err)
	}

	// Password and signing key from files.
	pwFile := filepath.Join(home, "oauth-password")
	keyFile := filepath.Join(home, "oauth-key")
	if err := os.WriteFile(pwFile, []byte("file-pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("f", 40)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env = with(nil)
	delete(env, "MATTERMOST_OAUTH_PASSWORD")
	delete(env, "MATTERMOST_OAUTH_SIGNING_KEY")
	env["MATTERMOST_OAUTH_PASSWORD_FILE"] = pwFile
	env["MATTERMOST_OAUTH_SIGNING_KEY_FILE"] = keyFile
	cfg, err = Resolve(FlagValues{}, mapLookup(env))
	if err != nil {
		t.Fatalf("Resolve secret files: %v", err)
	}
	if cfg.OAuthPassword != "file-pass" || string(cfg.OAuthSigningKey) != strings.Repeat("f", 40) {
		t.Fatalf("file secrets = pw %q key %q", cfg.OAuthPassword, string(cfg.OAuthSigningKey))
	}
	// Env beats file.
	env["MATTERMOST_OAUTH_PASSWORD"] = "env-pass"
	env["MATTERMOST_OAUTH_SIGNING_KEY"] = strings.Repeat("e", 32)
	cfg, err = Resolve(FlagValues{}, mapLookup(env))
	if err != nil || cfg.OAuthPassword != "env-pass" || string(cfg.OAuthSigningKey) != strings.Repeat("e", 32) {
		t.Fatalf("env beat file: cfg=%+v err=%v", cfg, err)
	}
	// Missing secret file errors.
	env["MATTERMOST_OAUTH_PASSWORD_FILE"] = filepath.Join(home, "missing")
	delete(env, "MATTERMOST_OAUTH_PASSWORD")
	if _, err := Resolve(FlagValues{}, mapLookup(env)); err == nil || !strings.Contains(err.Error(), "MATTERMOST_OAUTH_PASSWORD_FILE") {
		t.Fatalf("missing password file err = %v", err)
	}

	// OAuth disabled allows omitting all OAuth secrets; base path still applies.
	env = map[string]string{
		"HOME": home, "MATTERMOST_URL": "https://mm.example", "MATTERMOST_TOKEN": "tok",
		"MATTERMOST_MCP_TRANSPORT": "http", "MATTERMOST_MCP_BASE_PATH": "/mattermost",
	}
	cfg, err = Resolve(FlagValues{}, mapLookup(env))
	if err != nil || cfg.OAuthEnabled || cfg.BasePath != "/mattermost" {
		t.Fatalf("oauth disabled resolve: cfg=%+v err=%v", cfg, err)
	}

	// Stdio + OAuth enabled does not require public URL when password/key exist.
	env["MATTERMOST_MCP_TRANSPORT"] = "stdio"
	env["MATTERMOST_OAUTH_ENABLED"] = "1"
	env["MATTERMOST_OAUTH_PASSWORD"] = "pw"
	env["MATTERMOST_OAUTH_SIGNING_KEY"] = key
	if cfg, err := Resolve(FlagValues{}, mapLookup(env)); err != nil || !cfg.OAuthEnabled || cfg.PublicURL != "" {
		t.Fatalf("stdio oauth resolve: cfg=%+v err=%v", cfg, err)
	}

	// Flags override env for base path, public URL, OAuth enabled.
	flags := FlagValues{
		BasePath: "/flag", PublicURL: "https://flag.example.com/flag", OAuthEnabled: false,
		Set: map[string]bool{"base-path": true, "public-url": true, "oauth-enabled": true},
	}
	cfg, err = Resolve(flags, mapLookup(baseEnv))
	if err != nil || cfg.BasePath != "/flag" || cfg.PublicURL != "https://flag.example.com/flag" || cfg.OAuthEnabled {
		t.Fatalf("flag override resolve: cfg=%+v err=%v", cfg, err)
	}
}

func TestResolveLoginIgnoresSavedCredentials(t *testing.T) {
	base := t.TempDir()
	cfgPath := filepath.Join(base, "config.json")
	writeSaved(t, cfgPath, Saved{URL: "https://saved.example/", AuthMode: AuthToken, Token: "saved-token", DefaultTeamID: "team-x"})
	env := map[string]string{"HOME": base, "MATTERMOST_CONFIG": cfgPath}

	// No provided credentials -> error even though saved config has a token.
	if _, err := ResolveLogin(FlagValues{}, mapLookup(env)); err == nil || !strings.Contains(err.Error(), "no Mattermost credentials found") {
		t.Fatalf("ResolveLogin without creds error = %v", err)
	}
	// Env token with saved URL works.
	envWithToken := map[string]string{"HOME": base, "MATTERMOST_CONFIG": cfgPath, "MATTERMOST_TOKEN": "new-token"}
	cfg, err := ResolveLogin(FlagValues{}, mapLookup(envWithToken))
	if err != nil || cfg.ServerURL != "https://saved.example" || cfg.Token != "new-token" || cfg.DefaultTeamID != "team-x" {
		t.Fatalf("ResolveLogin env token: cfg=%+v err=%v", cfg, err)
	}
	// Password via flags + URL via flags.
	flags := FlagValues{URL: "https://login.example", Username: "alice", Password: "pw", Set: map[string]bool{"url": true, "username": true, "password": true}}
	cfg, err = ResolveLogin(flags, mapLookup(env))
	if err != nil || cfg.ServerURL != "https://login.example" || cfg.AuthMode != AuthPassword || cfg.Username != "alice" || cfg.Password != "pw" {
		t.Fatalf("ResolveLogin password flags: cfg=%+v err=%v", cfg, err)
	}
	// Cookie login.
	flags = FlagValues{Cookie: "MMAUTHTOKEN=ct; MMCSRF=cs", Set: map[string]bool{"cookie": true}}
	cfg, err = ResolveLogin(flags, mapLookup(env))
	if err != nil || cfg.AuthMode != AuthCookie || cfg.Cookie != "ct" || cfg.CSRF != "cs" || cfg.ServerURL != "https://saved.example" {
		t.Fatalf("ResolveLogin cookie: cfg=%+v err=%v", cfg, err)
	}
	// Insecure flag allows public http.
	flags = FlagValues{URL: "http://mm.example", Token: "t", Insecure: true, Set: map[string]bool{"url": true, "token": true, "insecure": true}}
	cfg, err = ResolveLogin(flags, mapLookup(env))
	if err != nil || cfg.ServerURL != "http://mm.example" || cfg.VerifySSL {
		t.Fatalf("ResolveLogin insecure http: cfg=%+v err=%v", cfg, err)
	}
}
