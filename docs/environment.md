# Environment variables

Precedence: CLI flags > environment variables > saved config. Empty environment variables are treated as unset. Booleans accept `1/true/yes/on` and `0/false/no/off`. CLI flags are listed in [configuration.md](configuration.md).

## Credentials, identity, and config path

| Environment variable | Default | Description |
| --- | --- | --- |
| `MATTERMOST_URL` | saved config | Server URL; trailing slash stripped. HTTPS required except localhost/private hosts or explicit HTTP opt-in. |
| `MATTERMOST_TOKEN` / `MATTERMOST_ACCESS_TOKEN` | saved config | Bot or personal access token (bearer). `MATTERMOST_TOKEN` wins over the alias. |
| `MATTERMOST_USERNAME` / `MATTERMOST_LOGIN_ID` | saved config | Login ID (username or email) for password auth. |
| `MATTERMOST_PASSWORD` | saved config | Password for password auth. Prefer env or `--password-stdin` over `--password`. |
| `MATTERMOST_MFA_TOKEN` | none (not saved) | MFA token sent as `token` in the login request. |
| `MATTERMOST_COOKIE` | saved config | `MMAUTHTOKEN` value or full cookie header such as `MMAUTHTOKEN=...; MMCSRF=...`. |
| `MATTERMOST_CSRF` | cookie `MMCSRF` / saved config | CSRF token. Required for cookie-authenticated writes (`--csrf`). |
| `MATTERMOST_USER_ID` | saved config | Optional user ID metadata in cookie mode (`--user-id`). |
| `MATTERMOST_AUTH_MODE` | `auto` | `auto`, `token`, `password`, or `cookie`. |
| `MATTERMOST_DEFAULT_TEAM_ID` | none | Default team ID for name-only channel resolution (`--default-team`). |
| `MATTERMOST_CONFIG` | XDG default | Config file path (`--config`). |
| `MATTERMOST_VERIFY_SSL` | `true` | `false` disables TLS verification (`--insecure` also disables it and allows plain HTTP). |
| `MATTERMOST_ALLOW_HTTP` | `false` | Allow plain HTTP for non-local hosts (`--allow-http`). Localhost/private/link-local hosts always allow HTTP. |
| `MATTERMOST_EXTRA_CA_CERTS` | none | PEM file appended to the system root pool (`--extra-ca-certs`). |

## Guardrails

| Environment variable | Default | Description |
| --- | --- | --- |
| `MATTERMOST_READ_ONLY` | `true` | Set `false` to enable writes. Takes precedence over `MATTERMOST_ENABLE_WRITE`; `--read-only` beats both. |
| `MATTERMOST_ENABLE_WRITE` | `0` | Set `1` to enable non-destructive write tools. |
| `MATTERMOST_ALLOW_DESTRUCTIVE` | `0` | Set `1` (with writes) to register the 4 destructive tools; each call also needs `confirm: true`. |
| `MATTERMOST_ALLOWLIST` | empty (unrestricted) | Comma-separated grammar: `myteam`, `myteam/general`, `@alex`, `*`. |
| `MATTERMOST_TEAM_ALLOWLIST` | empty | Comma-separated team IDs. |
| `MATTERMOST_CHANNEL_ALLOWLIST` | empty | Comma-separated channel IDs (including DM channel IDs). |
| `MATTERMOST_MAX_MESSAGE_LEN` | `16383` | Maximum message length in Unicode code points (`--max-message-len`). |
| `MATTERMOST_WRITE_LIMIT` | `20` | Sliding-window write limit per 10 minutes across all mutating tools; `0` disables (`--write-limit`). |
| `MATTERMOST_SHOW_EMAILS` | `0` | Set `1` to include `email` in sanitized user outputs (`--show-emails`). |

## Client, cache, files, HTTP transport, logging

| Environment variable | Default | Description |
| --- | --- | --- |
| `MATTERMOST_TIMEOUT` | `30` | HTTP request timeout in seconds (`--timeout`). |
| `MATTERMOST_MAX_RETRIES` | `3` | Retries on `429`, `5xx`, and network errors (`--max-retries`). `Retry-After` honored, capped at 60s. |
| `MATTERMOST_CACHE_TTL` | `60` | TTL in seconds for channel/team/user/me metadata; `0` disables (`--cache-ttl`). |
| `MATTERMOST_MAX_DOWNLOAD_MB` | `25` | Maximum download size and `get_file_content` hard cap (`--max-download-mb`). |
| `MATTERMOST_UPLOAD_DIRS` | empty | Comma-separated directories allowed for `upload_file`. Empty allows any readable regular file (`--upload-dirs`). |
| `MATTERMOST_DOWNLOADS_DIR` | `~/Downloads/mattermost` | Download directory; `destination_dir` must remain inside it (`--downloads-dir`). |
| `MATTERMOST_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`; logs go to stderr (`--log-level`). |
| `MATTERMOST_MCP_TOKEN` | empty | Require `Authorization: Bearer <token>` on the HTTP MCP endpoint (constant-time hash comparison). With OAuth enabled, either this token or a valid OAuth access token is accepted. |
| `MATTERMOST_MCP_TRANSPORT`, `MATTERMOST_MCP_HOST`, `MATTERMOST_MCP_PORT`, `MATTERMOST_MCP_PATH` | `stdio`, `127.0.0.1`, `8732`, `/mcp` | Env equivalents for transport flags. |
| `MATTERMOST_MCP_BASE_PATH` | empty (root) | HTTP mount prefix, normalized to a leading slash with no trailing slash (for example `/mattermost`). |
| `MATTERMOST_PUBLIC_URL` | empty | Public base URL of the MCP endpoint, used as OAuth issuer and resource identifier. Required for HTTP + OAuth. |
| `MATTERMOST_OAUTH_ENABLED` | `0` | Set `1` to enable the OAuth 2.1 authorization server and protect the HTTP endpoint with OAuth access tokens. |
| `MATTERMOST_OAUTH_PASSWORD` / `MATTERMOST_OAUTH_PASSWORD_FILE` | none | Browser login page password. Env wins over file; file trailing newlines trimmed. Required with OAuth. |
| `MATTERMOST_OAUTH_SIGNING_KEY` / `MATTERMOST_OAUTH_SIGNING_KEY_FILE` | none | HMAC-SHA256 secret (at least 32 bytes) signing all OAuth tokens. Env wins over file. Required with OAuth. |
| `MATTERMOST_OAUTH_TOKEN_TTL` | `3600` | Access token lifetime in seconds. |
| `MATTERMOST_OAUTH_REFRESH_TTL` | `2592000` | Refresh token lifetime in seconds (30 days). |
| `MATTERMOST_OAUTH_ALLOWED_REDIRECT_URIS` | empty | Comma-separated extra redirect URI glob patterns (see [oauth.md](oauth.md)). Built-in client patterns are always allowed. |
