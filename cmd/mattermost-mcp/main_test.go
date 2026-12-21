package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nizarcan/mattermost-mcp/internal/config"
	"github.com/nizarcan/mattermost-mcp/internal/mmtest"
)

var envVars = []string{
	"MATTERMOST_URL", "MATTERMOST_TOKEN", "MATTERMOST_ACCESS_TOKEN", "MATTERMOST_USERNAME", "MATTERMOST_LOGIN_ID",
	"MATTERMOST_PASSWORD", "MATTERMOST_MFA_TOKEN", "MATTERMOST_COOKIE", "MATTERMOST_CSRF", "MATTERMOST_USER_ID",
	"MATTERMOST_AUTH_MODE", "MATTERMOST_DEFAULT_TEAM_ID", "MATTERMOST_DEFAULT_TEAM", "MATTERMOST_CONFIG",
	"MATTERMOST_ENABLE_WRITE", "MATTERMOST_READ_ONLY", "MATTERMOST_ALLOW_DESTRUCTIVE", "MATTERMOST_ALLOWLIST",
	"MATTERMOST_TEAM_ALLOWLIST", "MATTERMOST_CHANNEL_ALLOWLIST", "MATTERMOST_MAX_MESSAGE_LEN", "MATTERMOST_WRITE_LIMIT",
	"MATTERMOST_SHOW_EMAILS", "MATTERMOST_TIMEOUT", "MATTERMOST_MAX_RETRIES", "MATTERMOST_VERIFY_SSL",
	"MATTERMOST_ALLOW_HTTP", "MATTERMOST_EXTRA_CA_CERTS", "MATTERMOST_LOG_LEVEL", "MATTERMOST_CACHE_TTL",
	"MATTERMOST_MAX_DOWNLOAD_MB", "MATTERMOST_UPLOAD_DIRS", "MATTERMOST_DOWNLOADS_DIR", "MATTERMOST_MCP_TOKEN",
	"MATTERMOST_MCP_TRANSPORT", "MATTERMOST_MCP_HOST", "MATTERMOST_MCP_PORT", "MATTERMOST_MCP_PATH",
	"MATTERMOST_MCP_BASE_PATH", "MATTERMOST_PUBLIC_URL", "MATTERMOST_OAUTH_ENABLED",
	"MATTERMOST_OAUTH_PASSWORD", "MATTERMOST_OAUTH_PASSWORD_FILE",
	"MATTERMOST_OAUTH_SIGNING_KEY", "MATTERMOST_OAUTH_SIGNING_KEY_FILE",
	"MATTERMOST_OAUTH_TOKEN_TTL", "MATTERMOST_OAUTH_REFRESH_TTL",
	"MATTERMOST_OAUTH_ALLOWED_REDIRECT_URIS",
}

func clearMattermostEnv(t *testing.T) {
	t.Helper()
	for _, k := range envVars {
		t.Setenv(k, "")
	}
}

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr, strings.NewReader(stdin))
	return code, stdout.String(), stderr.String()
}

func TestVersionHelpAndErrors(t *testing.T) {
	clearMattermostEnv(t)
	oldVersion := version
	version = "9.9.9-test"
	defer func() { version = oldVersion }()

	if code, out, _ := runCLI(t, "", "version"); code != 0 || strings.TrimSpace(out) != "mattermost-mcp 9.9.9-test" {
		t.Fatalf("version: code=%d out=%q", code, out)
	}
	if code, out, _ := runCLI(t, "", "--version"); code != 0 || !strings.Contains(out, "9.9.9-test") {
		t.Fatalf("--version: code=%d out=%q", code, out)
	}
	if code, out, _ := runCLI(t, "", "help"); code != 0 || !strings.Contains(out, "mattermost-mcp login") || !strings.Contains(out, "MATTERMOST_ALLOW_DESTRUCTIVE") {
		t.Fatalf("help: code=%d out=%q", code, out)
	}
	if code, out, _ := runCLI(t, "", "--help"); code != 0 || !strings.Contains(out, "Usage:") {
		t.Fatalf("--help: code=%d out=%q", code, out)
	}
	if code, _, errOut := runCLI(t, "", "bogus"); code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Fatalf("unknown command: code=%d stderr=%q", code, errOut)
	}
	if code, _, errOut := runCLI(t, "", "serve", "--no-such-flag"); code != 2 || !strings.Contains(errOut, "flag provided but not defined") {
		t.Fatalf("bad flag: code=%d stderr=%q", code, errOut)
	}
	if code, out, _ := runCLI(t, "", "serve", "--help"); code != 0 || !strings.Contains(out, "--allow-destructive") || !strings.Contains(out, "--transport") {
		t.Fatalf("serve --help: code=%d", code)
	}
	if code, out, _ := runCLI(t, "", "login", "--help"); code != 0 || !strings.Contains(out, "password-stdin") {
		t.Fatalf("login --help: code=%d out=%q", code, out)
	}
}

func TestServeCheckValidation(t *testing.T) {
	clearMattermostEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("MATTERMOST_URL", "https://mm.example.test")
	t.Setenv("MATTERMOST_TOKEN", "check-token-secret")
	code, out, errOut := runCLI(t, "", "--check", "--config", cfgPath)
	if code != 0 {
		t.Fatalf("serve --check: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(out), &summary); err != nil {
		t.Fatalf("check output not JSON: %v\n%s", err, out)
	}
	if summary["ok"] != true || summary["server_url"] != "https://mm.example.test" || summary["read_only"] != true {
		t.Fatalf("check summary = %v", summary)
	}
	if strings.Contains(out, "check-token-secret") || strings.Contains(errOut, "check-token-secret") {
		t.Fatalf("serve --check leaked token")
	}
	// Invalid allowlist is detected by NewApp during --check.
	code, _, errOut = runCLI(t, "", "--check", "--config", cfgPath, "--allowlist", "bad/entry/extra")
	if code != 1 || !strings.Contains(errOut, "invalid MATTERMOST_ALLOWLIST entry") {
		t.Fatalf("bad allowlist --check: code=%d stderr=%q", code, errOut)
	}
	// Non-loopback HTTP without bearer token is refused before binding.
	code, _, errOut = runCLI(t, "", "--transport", "http", "--host", "0.0.0.0", "--config", cfgPath)
	if code != 1 || !strings.Contains(errOut, "non-loopback") || !strings.Contains(errOut, "bearer token") {
		t.Fatalf("non-loopback http without token: code=%d stderr=%q", code, errOut)
	}
}

func TestLoginTokenStatusLogout(t *testing.T) {
	clearMattermostEnv(t)
	fake := mmtest.New()
	defer fake.Close()
	cfgPath := filepath.Join(t.TempDir(), "cfg", "config.json")

	// login with token.
	code, out, errOut := runCLI(t, "", "login", "--url", fake.URL, "--token", fake.Token, "--config", cfgPath)
	if code != 0 {
		t.Fatalf("login token: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if strings.Contains(out, fake.Token) || strings.Contains(errOut, fake.Token) {
		t.Fatalf("login output leaked token")
	}
	var loginOut map[string]any
	if err := json.Unmarshal([]byte(out), &loginOut); err != nil || loginOut["logged_in"] != true || loginOut["auth_mode"] != "token" {
		t.Fatalf("login output = %q err=%v", out, err)
	}
	info, err := os.Stat(cfgPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved config stat = %v err=%v", info, err)
	}
	dirInfo, _ := os.Stat(filepath.Dir(cfgPath))
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("config dir mode = %o, want 700", dirInfo.Mode().Perm())
	}
	saved, err := config.LoadSaved(cfgPath)
	if err != nil || saved.Token != fake.Token || saved.AuthMode != "token" || saved.URL != fake.URL {
		t.Fatalf("saved config = %+v err=%v", saved, err)
	}

	// status uses saved token and never prints it.
	code, out, errOut = runCLI(t, "", "status", "--config", cfgPath)
	if code != 0 {
		t.Fatalf("status: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if strings.Contains(out, fake.Token) || strings.Contains(errOut, fake.Token) || strings.Contains(out, "me@example.com") {
		t.Fatalf("status leaked token or email: %s / %s", out, errOut)
	}
	var st map[string]any
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("status JSON: %v\n%s", err, out)
	}
	if st["server_url"] != fake.URL || st["auth_mode"] != "token" || st["user"].(map[string]any)["username"] != "me" ||
		st["write_enabled"] != false || st["destructive_enabled"] != false || st["read_only"] != true || st["authenticated"] != true {
		t.Fatalf("status = %v", st)
	}

	// Guardrail state reflected from env/flags.
	t.Setenv("MATTERMOST_ENABLE_WRITE", "1")
	t.Setenv("MATTERMOST_ALLOW_DESTRUCTIVE", "1")
	code, out, _ = runCLI(t, "", "status", "--config", cfgPath)
	if code != 0 {
		t.Fatalf("status write env failed")
	}
	st = map[string]any{}
	_ = json.Unmarshal([]byte(out), &st)
	if st["write_enabled"] != true || st["destructive_enabled"] != true || st["read_only"] != false {
		t.Fatalf("status write env = %v", st)
	}
	code, out, _ = runCLI(t, "", "status", "--config", cfgPath, "--read-only")
	if code != 0 {
		t.Fatalf("status --read-only failed")
	}
	st = map[string]any{}
	_ = json.Unmarshal([]byte(out), &st)
	if st["write_enabled"] != false || st["destructive_enabled"] != false {
		t.Fatalf("status --read-only = %v", st)
	}
	t.Setenv("MATTERMOST_ENABLE_WRITE", "")
	t.Setenv("MATTERMOST_ALLOW_DESTRUCTIVE", "")

	// status with an explicit flag token beats env/saved.
	code, out, _ = runCLI(t, "", "status", "--config", cfgPath, "--token", fake.Token)
	if code != 0 || strings.Contains(out, fake.Token) {
		t.Fatalf("status flag token: code=%d out=%q", code, out)
	}

	// logout for token mode does not call server logout and removes config.
	fake.ClearRequests()
	code, out, errOut = runCLI(t, "", "logout", "--config", cfgPath)
	if code != 0 || !strings.Contains(out, "Removed saved config") || !strings.Contains(out, "cannot be revoked") {
		t.Fatalf("logout token: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out, fake.Token) || strings.Contains(errOut, fake.Token) {
		t.Fatalf("logout leaked token")
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("config still exists after logout: %v", err)
	}
	for _, r := range fake.RequestsCopy() {
		if r.Path == "/api/v4/users/logout" {
			t.Fatalf("token-mode logout must not call /users/logout")
		}
	}
	code, out, _ = runCLI(t, "", "logout", "--config", cfgPath)
	if code != 0 || !strings.Contains(out, "Not logged in") {
		t.Fatalf("second logout: code=%d out=%q", code, out)
	}
}

func TestLoginPasswordStdinAndLogoutRevokes(t *testing.T) {
	clearMattermostEnv(t)
	fake := mmtest.New()
	defer fake.Close()
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	code, out, errOut := runCLI(t, "secret-password\n", "login", "--url", fake.URL, "--username", "me@example.com", "--password-stdin", "--config", cfgPath)
	if code != 0 {
		t.Fatalf("login password stdin: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out, "secret-password") || strings.Contains(out, "session-token") || strings.Contains(errOut, "secret-password") {
		t.Fatalf("password login output leaked secrets")
	}
	var loginOut map[string]any
	_ = json.Unmarshal([]byte(out), &loginOut)
	if loginOut["auth_mode"] != "password" || asTestMap(loginOut["user"])["username"] != "me" {
		t.Fatalf("login password output = %v", loginOut)
	}
	saved, err := config.LoadSaved(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.AuthMode != "password" || saved.Username != "me@example.com" || saved.Password != "secret-password" || !strings.HasPrefix(saved.Token, "session-token-") || saved.UserID != "user-me" {
		t.Fatalf("saved password config = %+v", saved)
	}
	info, _ := os.Stat(cfgPath)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("saved config mode = %o", info.Mode().Perm())
	}

	// status works with saved session token; it must not contain password or token.
	code, out, errOut = runCLI(t, "", "status", "--config", cfgPath)
	if code != 0 {
		t.Fatalf("status password: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out, "secret-password") || strings.Contains(out, saved.Token) {
		t.Fatalf("status leaked password/session token")
	}

	// logout revokes the saved session token by calling /users/logout.
	fake.ClearRequests()
	code, out, errOut = runCLI(t, "", "logout", "--config", cfgPath)
	if code != 0 {
		t.Fatalf("logout password: code=%d out=%q err=%q", code, out, errOut)
	}
	if !strings.Contains(out, "session revoked") {
		t.Fatalf("logout password output = %q (stderr %q)", out, errOut)
	}
	foundLogout := false
	for _, r := range fake.RequestsCopy() {
		if r.Method == "POST" && r.Path == "/api/v4/users/logout" && r.Authorization == "Bearer "+saved.Token {
			foundLogout = true
		}
	}
	if !foundLogout {
		t.Fatalf("logout did not POST /api/v4/users/logout with saved session token: %+v", fake.RequestsCopy())
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("config still exists after logout")
	}

	// Wrong password fails with verbatim API error and writes no config.
	badPath := filepath.Join(t.TempDir(), "bad.json")
	code, out, errOut = runCLI(t, "", "login", "--url", fake.URL, "--username", "me@example.com", "--password", "wrong-password", "--config", badPath)
	if code != 1 || !strings.Contains(errOut, "HTTP 401") || !strings.Contains(errOut, "Enter a valid email or username and/or password.") {
		t.Fatalf("bad password login: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out, "wrong-password") || strings.Contains(errOut, "wrong-password") {
		t.Fatalf("login error leaked password")
	}
	if _, err := os.Stat(badPath); !os.IsNotExist(err) {
		t.Fatalf("failed login wrote config")
	}
	// --password and --password-stdin are mutually exclusive.
	code, _, errOut = runCLI(t, "pw\n", "login", "--url", fake.URL, "--username", "u", "--password", "pw", "--password-stdin", "--config", badPath)
	if code != 2 || !strings.Contains(errOut, "cannot be used together") {
		t.Fatalf("password conflict: code=%d err=%q", code, errOut)
	}
}

func TestLoginCookieStatusLogout(t *testing.T) {
	clearMattermostEnv(t)
	fake := mmtest.New()
	defer fake.Close()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cookie := "MMAUTHTOKEN=" + fake.Cookie + "; MMCSRF=" + fake.CSRF
	code, out, errOut := runCLI(t, "", "login", "--url", fake.URL, "--cookie", cookie, "--config", cfgPath)
	if code != 0 {
		t.Fatalf("login cookie: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out, fake.Cookie) || strings.Contains(out, fake.CSRF) || strings.Contains(errOut, fake.Cookie) {
		t.Fatalf("cookie login output leaked cookie/csrf")
	}
	saved, err := config.LoadSaved(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if saved.AuthMode != "cookie" || saved.Cookie != fake.Cookie || saved.CSRF != fake.CSRF || saved.UserID != "user-me" {
		t.Fatalf("saved cookie config = %+v", saved)
	}
	code, out, errOut = runCLI(t, "", "status", "--config", cfgPath)
	if code != 0 {
		t.Fatalf("status cookie: code=%d out=%q err=%q", code, out, errOut)
	}
	if strings.Contains(out, fake.Cookie) || strings.Contains(out, fake.CSRF) {
		t.Fatalf("status leaked cookie/csrf: %s", out)
	}
	var st map[string]any
	_ = json.Unmarshal([]byte(out), &st)
	if st["auth_mode"] != "cookie" || asTestMap(st["user"])["username"] != "me" {
		t.Fatalf("status cookie = %v", st)
	}
	fake.ClearRequests()
	code, out, errOut = runCLI(t, "", "logout", "--config", cfgPath)
	if code != 0 || !strings.Contains(out, "session revoked") {
		t.Fatalf("logout cookie: code=%d out=%q err=%q", code, out, errOut)
	}
	found := false
	for _, r := range fake.RequestsCopy() {
		if r.Path == "/api/v4/users/logout" && r.CSRFToken == fake.CSRF && strings.Contains(r.Cookie, "MMAUTHTOKEN="+fake.Cookie) {
			found = true
		}
	}
	if !found {
		t.Fatalf("cookie logout did not send cookie + CSRF: %+v", fake.RequestsCopy())
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("config still exists after cookie logout")
	}
}

func TestLoginFailureAndStatusWithoutConfig(t *testing.T) {
	clearMattermostEnv(t)
	fake := mmtest.New()
	defer fake.Close()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	code, _, errOut := runCLI(t, "", "login", "--url", fake.URL, "--token", "wrong-token", "--config", cfgPath)
	if code != 1 || !strings.Contains(errOut, "authentication failed") || !strings.Contains(errOut, "Invalid or expired session") {
		t.Fatalf("bad token login: code=%d err=%q", code, errOut)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("failed login wrote config")
	}
	// status without URL/credentials fails clearly.
	code, _, errOut = runCLI(t, "", "status", "--config", cfgPath)
	if code != 1 || !strings.Contains(errOut, "Mattermost server URL is required") || !strings.Contains(errOut, "MATTERMOST_URL") {
		t.Fatalf("status without config: code=%d err=%q", code, errOut)
	}
	// login without credentials errors clearly.
	code, _, errOut = runCLI(t, "", "login", "--url", fake.URL, "--config", cfgPath)
	if code != 1 || !strings.Contains(errOut, "no Mattermost credentials found") {
		t.Fatalf("login without creds: code=%d err=%q", code, errOut)
	}
	// Public plain HTTP without --insecure is refused.
	code, _, errOut = runCLI(t, "", "login", "--url", "http://mm.example.com", "--token", "t", "--config", cfgPath)
	if code != 1 || !strings.Contains(errOut, "refusing plain HTTP") {
		t.Fatalf("login public http: code=%d err=%q", code, errOut)
	}
}

func asTestMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
