# Authentication

`auto` picks credentials by source. Precedence is CLI flags > env vars > saved config; within a source the order is token > cookie > password. Explicit `MATTERMOST_AUTH_MODE`/`--auth-mode` forces a mode and fills its fields from the same precedence. `login` never reuses saved credentials; saved config may supply the URL and default team.

## Modes

| Mode | Behavior |
| --- | --- |
| `token` | Sends `Authorization: Bearer <token>` on every API call. Works with PATs and bot tokens. `logout` cannot revoke these server-side; revoke the token in Mattermost. |
| `password` | `POST /api/v4/users/login` with `login_id`, `password`, and optional MFA `token`; captures the session token from the `Token` response header. On `401`, one goroutine refreshes the session (single-flight under a mutex) and retries once. Saved configs may include a cached session token; `logout` revokes it via `POST /api/v4/users/logout`. |
| `cookie` | Sends `MMAUTHTOKEN` (and `MMCSRF` when available) as cookies. Mutating requests also send `X-CSRF-Token`; missing CSRF fails mutating calls locally before any network request. Write-enabled startup refuses cookie mode without a CSRF token. |

## Login and saved config

```bash
# Token (validated against /api/v4/users/me, saved mode 0600)
mattermost-mcp login --url https://mattermost.example.com --token "$MATTERMOST_TOKEN"

# Password (+ optional --mfa-token, or read password from stdin)
printf '%s' "$MATTERMOST_PASSWORD" | mattermost-mcp login --url https://mattermost.example.com \
  --username me@example.com --password-stdin

# Browser cookie (MMAUTHTOKEN; pass MMCSRF in cookie header or --csrf)
mattermost-mcp login --url https://mattermost.example.com \
  --cookie "MMAUTHTOKEN=$MMAUTHTOKEN; MMCSRF=$MMCSRF"

mattermost-mcp logout   # revoke session when applicable and delete saved config
```

Saved config lives at `$XDG_CONFIG_HOME/mattermost-mcp/config.json` or `~/.config/mattermost-mcp/config.json` (override `--config`/`MATTERMOST_CONFIG`). It is written atomically with mode `0600` inside a `0700` directory; looser permissions are refused at load time until fixed with `chmod 600`. `status` and logs never print tokens, passwords, cookies, or CSRF values.

- **Bot token vs user PAT:** a bot token is best for read-only monitoring. Use a user PAT for writes (clear audit trail, easy revocation, no password at rest), or cookie auth with CSRF.
- **Password mode** saves username, password, and the current session token so the server can re-login after `401` across restarts. MFA tokens are one-time values and are never saved; set `MATTERMOST_MFA_TOKEN` when a fresh code is needed.
- **Cookie mode** supports `MATTERMOST_COOKIE` and `--enable-write` as convenience options beyond the minimum env/flag list.

## HTTP client notes

- Redirects are not followed, so auth headers are not forwarded and SSO redirects surface as errors.
- Proxies come from standard `HTTP_PROXY`, `HTTPS_PROXY`, and `NO_PROXY` environment variables.
- HTTPS is required for non-local hosts unless `--allow-http`, `--insecure`, or `MATTERMOST_ALLOW_HTTP=1` is set. `MATTERMOST_EXTRA_CA_CERTS` appends PEM roots.
