# CLI and configuration

Precedence: CLI flags > environment variables > saved config. Empty environment variables are treated as unset. Booleans accept `1/true/yes/on` and `0/false/no/off`. All environment variables are listed in [environment.md](environment.md).

## Commands

| Command | Description |
| --- | --- |
| `mattermost-mcp [serve] [flags]` | Run the MCP server (stdio default; `serve` optional). |
| `mattermost-mcp login [flags]` | Validate and save credentials (mode `0600`). |
| `mattermost-mcp status [flags]` | Print server, user, auth mode, write/destructive state as JSON (never secrets). |
| `mattermost-mcp logout [flags]` | Revoke session when applicable and remove saved config. |
| `mattermost-mcp version` / `--version` | Print version. |
| `mattermost-mcp help` / `--help` | Show help. |

`login` accepts the credential, URL, TLS, and default-team flags plus `--password-stdin` (mutually exclusive with `--password`). `logout` accepts `--config` and `--insecure`. `status` accepts credential, guardrail, and mode flags to preview resolved state.

Saved config path: `$XDG_CONFIG_HOME/mattermost-mcp/config.json`, falling back to `~/.config/mattermost-mcp/config.json` (override with `--config` or `MATTERMOST_CONFIG`). `login` writes the file atomically with mode `0600` inside a `0700` directory; files with group/other permissions are refused at load time until fixed with `chmod 600`.

## Serve flags

| Flag | Description |
| --- | --- |
| `--transport stdio\|http` | Transport (default `stdio`). |
| `--host HOST` | HTTP bind host (default `127.0.0.1`). Non-loopback hosts require an MCP bearer token or OAuth. |
| `--port PORT` | HTTP bind port (default `8732`). |
| `--path PATH` | HTTP MCP path when no base path is set (default `/mcp`; `/health` is always separate). With a base path, served under that prefix in addition to `<base>` and `<base>/mcp`. |
| `--base-path PATH` | Mount prefix for all HTTP endpoints (for example `/mattermost`; env `MATTERMOST_MCP_BASE_PATH`). Empty means root. |
| `--public-url URL` | Public base URL of the MCP endpoint without trailing slash, used as OAuth issuer and resource identifier. Required with HTTP + OAuth. |
| `--oauth-enabled` | Enable the embedded OAuth 2.1 authorization server (env `MATTERMOST_OAUTH_ENABLED=1`). |
| `--mcp-token TOKEN` | Require `Authorization: Bearer TOKEN` on HTTP MCP paths, or accept it alongside OAuth. Prefer `MATTERMOST_MCP_TOKEN`. |
| `--check` | Validate config, print a redacted JSON summary, and exit without starting the server or touching the network. |
| `--url`, `--token`, `--username`, `--password`, `--mfa-token`, `--cookie`, `--csrf`, `--user-id`, `--auth-mode`, `--default-team`, `--config` | Credential, identity, and config path flags. |
| `--read-only[=bool]`, `--enable-write`, `--allow-destructive` | Guardrail modes. `--read-only` forces read-only; `--read-only=false` or `--enable-write` enables writes. |
| `--allowlist`, `--team-allowlist`, `--channel-allowlist` | Allowlist settings (see [safety.md](safety.md)). |
| `--max-message-len`, `--write-limit`, `--show-emails` | Message limit, writes per 10 minutes, email visibility. |
| `--insecure`, `--allow-http`, `--extra-ca-certs` | TLS and HTTP controls. |
| `--timeout`, `--max-retries`, `--cache-ttl`, `--max-download-mb`, `--upload-dirs`, `--downloads-dir`, `--log-level` | Client tuning. |
