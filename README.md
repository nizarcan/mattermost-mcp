# mattermost-mcp

A standalone [Model Context Protocol](https://modelcontextprotocol.io) server
for self-hosted Mattermost, written in Go. It combines the strongest ideas from
ten community Mattermost MCP servers (see [docs/prior-art.md](docs/prior-art.md))
into one native binary with **read-only defaults**, **layered guardrails**, and
**no Enterprise license requirement**.

- **50 tools:** 26 read tools, 20 non-destructive write tools, 4 destructive
  tools. Only the tools allowed by your configuration are registered.
- **Read-only by default.** Writes require an explicit opt-in; destructive
  tools require a second opt-in and `confirm: true` on every call.
- **Guardrails enforced server-side:** channel/team/DM allowlists, `@all` /
  `@channel` / `@here` refusal, Unicode code-point message limit, shared write
  rate limit, email redaction, and own-post-only editing.
- **Flexible auth:** bot/PAT bearer token, username/password (+ MFA) with
  automatic single-flight re-login on `401`, or cookie + CSRF. Credentials saved
  by `login` are mode `0600` in an XDG config directory.
- **Transports:** stdio (default) and Streamable HTTP with `/health`,
  optional base-path mounting, static bearer protection, and an embedded
  OAuth 2.1 authorization server (PKCE, dynamic client registration) for
  remote MCP clients such as ChatGPT and Claude.
- **Container image:** multi-stage `Dockerfile` producing a static non-root
  distroless image for `linux/amd64` and `linux/arm64`.
- **Resilient client:** timeouts, retries with exponential backoff + jitter,
  `Retry-After` support, connection pooling, proxy env support, extra CA certs,
  optional TLS verification bypass, metadata TTL cache, and parallel team /
  unread / mention fetching.
- **Safe files:** upload directory allowlist, bounded file reads/downloads,
  never-overwrite numeric suffixes, 255-byte UTF-8 filename shortening,
  Windows-reserved-name handling, symlink-aware confinement, partial-download
  cleanup.

## Installation

Requires Go 1.25+ (the module is built and tested with Go 1.25.1).

```bash
# From this repository
make build                      # -> bin/mattermost-mcp
make install                    # -> $(go env GOPATH)/bin/mattermost-mcp (or GOBIN)
go install github.com/nizarcan/mattermost-mcp/cmd/mattermost-mcp@latest

# Direct build (matches CI)
go build -ldflags "-s -w -X main.version=0.1.0" -o bin/mattermost-mcp ./cmd/mattermost-mcp
```

CI cross-builds static `linux/amd64` and `linux/arm64` binaries (`CGO_ENABLED=0`),
so the same binary works on ARM64 hosts and x86 hosts.

## Quick start

This example uses `https://mattermost.example.com`, team slug `eng`, and
channels such as `engineering` and `ops-alerts`. A read-oriented bot
token (`mattermost-bot`) is stored in your secret manager at `kv-apps/mattermost/app` field `token`.

```bash
# Read the bot token into an environment variable without echoing it.
export MATTERMOST_URL="https://mattermost.example.com"
export MATTERMOST_TOKEN="$(VAULT_ADDR=https://vault.example.com vault kv get -field=token kv-apps/mattermost/app)"

# Check what the server sees (prints no secrets).
mattermost-mcp status

# Run over stdio; MCP clients can also exec `mattermost-mcp` with no arguments.
mattermost-mcp serve
```

The bot account only sees channels it is a member of (for `mattermost-bot` on the
reference server: `eng/engineering`, `eng/town-square`, and
`eng/off-topic`). Add the bot to a private channel, or authenticate as a user
with a PAT or `login`, to access other channels. Everything is **read-only**
unless you opt in to writes; a bot needs appropriate permissions and channel
membership for writes too.

To save credentials locally for clients that do not pass env vars:

```bash
# Token (validated against /api/v4/users/me, saved mode 0600)
mattermost-mcp login --url https://mattermost.example.com --token "$MATTERMOST_TOKEN"

# Password (+ optional --mfa-token, or read the password from stdin)
printf '%s' "$MATTERMOST_PASSWORD" | mattermost-mcp login --url https://mattermost.example.com \
  --username me@example.com --password-stdin

# Browser cookie (MMAUTHTOKEN; pass MMCSRF via the cookie header or --csrf)
mattermost-mcp login --url https://mattermost.example.com \
  --cookie "MMAUTHTOKEN=$MMAUTHTOKEN; MMCSRF=$MMCSRF"

mattermost-mcp status
mattermost-mcp logout            # revokes session token when applicable + deletes config
```

Saved config path: `$XDG_CONFIG_HOME/mattermost-mcp/config.json`, falling back
to `~/.config/mattermost-mcp/config.json` (override with `--config` or
`MATTERMOST_CONFIG`). `login` writes the file atomically with mode `0600` inside
a `0700` directory; files with group/other permissions are refused at load time
until fixed with `chmod 600`.

> **Token vs. password vs. cookie:** A bot token is best for read-only
> monitoring. Use a **user PAT** for writes (clear audit trail, easy revocation,
> no password stored), or cookie auth with CSRF. Password mode saves the
> username, password, and current session token so the server can re-login
> after a `401` across restarts. MFA tokens are one-time values and are never
> saved; set `MATTERMOST_MFA_TOKEN` when a fresh code is needed.

## CLI

```
mattermost-mcp [serve] [flags]     Run the MCP server (stdio default; "serve" can be omitted)
mattermost-mcp login [flags]       Validate and save credentials (0600)
mattermost-mcp status [flags]      Print server, user, auth mode, write/destructive state
mattermost-mcp logout [flags]      Revoke session when applicable and remove saved config
mattermost-mcp version | --version
mattermost-mcp help | --help
```

`serve` flags (every flag has an env equivalent in the table below; flags beat
env, env beats saved config):

| Flag | Description |
| --- | --- |
| `--transport stdio\|http` | Transport (default `stdio`). |
| `--host HOST` | HTTP bind host (default `127.0.0.1`). Non-loopback hosts require an MCP bearer token or OAuth. |
| `--port PORT` | HTTP bind port (default `8732`). |
| `--path PATH` | HTTP MCP path when no base path is set (default `/mcp`; `/health` is always served separately). With a base path, it is served under that prefix in addition to `<base>` and `<base>/mcp`. |
| `--base-path PATH` | Mount prefix for all HTTP endpoints (for example `/mattermost`; env `MATTERMOST_MCP_BASE_PATH`). Empty means root. |
| `--public-url URL` | Public base URL of the MCP endpoint (no trailing slash), used as OAuth issuer and resource identifier (env `MATTERMOST_PUBLIC_URL`). Required when OAuth is enabled with HTTP. |
| `--oauth-enabled` | Enable the embedded OAuth 2.1 authorization server (env `MATTERMOST_OAUTH_ENABLED=1`). |
| `--mcp-token TOKEN` | Require `Authorization: Bearer TOKEN` on the HTTP MCP paths (or accept it alongside OAuth). Prefer `MATTERMOST_MCP_TOKEN` so the token is not in process args. |
| `--check` | Validate configuration, print a redacted JSON summary, and exit without starting the server or touching the network. |
| `--url`, `--token`, `--username`, `--password`, `--mfa-token`, `--cookie`, `--csrf`, `--user-id`, `--auth-mode`, `--default-team`, `--config` | Credential / identity / config path flags. |
| `--read-only[=bool]`, `--enable-write`, `--allow-destructive` | Guardrail mode flags. `--read-only` forces read-only; `--read-only=false` or `--enable-write` enables writes. |
| `--allowlist`, `--team-allowlist`, `--channel-allowlist` | Allowlist settings (grammar below). |
| `--max-message-len`, `--write-limit`, `--show-emails` | Message limit, writes per 10 minutes, email visibility. |
| `--insecure`, `--allow-http`, `--extra-ca-certs` | TLS / HTTP controls. |
| `--timeout`, `--max-retries`, `--cache-ttl`, `--max-download-mb`, `--upload-dirs`, `--downloads-dir`, `--log-level` | Client tuning. |

`login` accepts the credential/URL/TLS/default-team flags plus
`--password-stdin` (mutually exclusive with `--password`). `logout` accepts
`--config` and `--insecure`. `status` accepts the credential, guardrail, and
mode flags so you can preview resolved state.

## Configuration reference

Precedence: **CLI flags > environment variables > saved config**. Empty
environment variables are treated as unset. Booleans accept
`1/true/yes/on` and `0/false/no/off`.

### Credentials, identity, and config path

| Environment variable | Default | Description |
| --- | --- | --- |
| `MATTERMOST_URL` | saved config | Server URL. Normalized by stripping a trailing slash. HTTPS required except localhost/private hosts or explicit HTTP opt-in. |
| `MATTERMOST_TOKEN` / `MATTERMOST_ACCESS_TOKEN` | saved config | Bot or personal access token (bearer). `MATTERMOST_TOKEN` wins over the alias. |
| `MATTERMOST_USERNAME` / `MATTERMOST_LOGIN_ID` | saved config | Login ID (username or email) for password auth. |
| `MATTERMOST_PASSWORD` | saved config | Password for password auth. Prefer env or `--password-stdin` over `--password` (process args). |
| `MATTERMOST_MFA_TOKEN` | none (not saved) | MFA token sent as `token` in the login request. |
| `MATTERMOST_COOKIE` | saved config | `MMAUTHTOKEN` value, or a full cookie header such as `MMAUTHTOKEN=...; MMCSRF=...`. |
| `MATTERMOST_CSRF` | cookie `MMCSRF` / saved config | CSRF token. Required for cookie-authenticated writes (`--csrf` flag). |
| `MATTERMOST_USER_ID` | saved config | Optional user ID metadata in cookie mode (`--user-id`). |
| `MATTERMOST_AUTH_MODE` | `auto` | `auto`, `token`, `password`, or `cookie`. |
| `MATTERMOST_DEFAULT_TEAM_ID` | none | Default team ID for name-only channel resolution (`--default-team`). |
| `MATTERMOST_CONFIG` | XDG default | Config file path (`--config`). |
| `MATTERMOST_VERIFY_SSL` | `true` | `false` disables TLS verification (`--insecure` also disables it and allows plain HTTP). |
| `MATTERMOST_ALLOW_HTTP` | `false` | Allow plain HTTP for non-local hosts (`--allow-http`). Localhost/private/link-local hosts always allow HTTP. |
| `MATTERMOST_EXTRA_CA_CERTS` | none | PEM file appended to the system root pool (`--extra-ca-certs`). |

### Guardrails

| Environment variable | Default | Description |
| --- | --- | --- |
| `MATTERMOST_READ_ONLY` | `true` | Set `false` to enable writes. If set, it takes precedence over `MATTERMOST_ENABLE_WRITE`; `--read-only` beats both. |
| `MATTERMOST_ENABLE_WRITE` | `0` | Set `1` to enable non-destructive write tools. |
| `MATTERMOST_ALLOW_DESTRUCTIVE` | `0` | Set `1` (together with writes) to register the 4 destructive tools. Every call still requires `confirm: true`. |
| `MATTERMOST_ALLOWLIST` | empty (unrestricted) | Comma-separated grammar: `myteam`, `myteam/general`, `@alex`, `*`. |
| `MATTERMOST_TEAM_ALLOWLIST` | empty | Comma-separated team IDs. |
| `MATTERMOST_CHANNEL_ALLOWLIST` | empty | Comma-separated channel IDs (including DM channel IDs). |
| `MATTERMOST_MAX_MESSAGE_LEN` | `16383` | Maximum message length in Unicode code points (`--max-message-len`). |
| `MATTERMOST_WRITE_LIMIT` | `20` | Sliding-window write limit per 10 minutes across all mutating tools; `0` disables (`--write-limit`). |
| `MATTERMOST_SHOW_EMAILS` | `0` | Set `1` to include `email` in sanitized user outputs (`--show-emails`). |

### Client, cache, files, HTTP transport, logging

| Environment variable | Default | Description |
| --- | --- | --- |
| `MATTERMOST_TIMEOUT` | `30` | HTTP request timeout in seconds (`--timeout`). |
| `MATTERMOST_MAX_RETRIES` | `3` | Retries on `429`, `5xx`, and network errors (`--max-retries`). `Retry-After` is honored, capped at 60s. |
| `MATTERMOST_CACHE_TTL` | `60` | TTL in seconds for channel/team/user/me metadata; `0` disables (`--cache-ttl`). |
| `MATTERMOST_MAX_DOWNLOAD_MB` | `25` | Maximum download size and `get_file_content` hard cap (`--max-download-mb`). |
| `MATTERMOST_UPLOAD_DIRS` | empty | Comma-separated directories allowed for `upload_file`. Empty means any readable regular file (`--upload-dirs`). |
| `MATTERMOST_DOWNLOADS_DIR` | `~/Downloads/mattermost` | Download directory; `destination_dir` must remain inside it (`--downloads-dir`). |
| `MATTERMOST_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`; all logs go to stderr (`--log-level`). |
| `MATTERMOST_MCP_TOKEN` | empty | When set, the HTTP MCP endpoint requires `Authorization: Bearer <token>` (constant-time hash comparison). With OAuth enabled, either this static token or a valid OAuth access token is accepted. |
| `MATTERMOST_MCP_TRANSPORT`, `MATTERMOST_MCP_HOST`, `MATTERMOST_MCP_PORT`, `MATTERMOST_MCP_PATH` | `stdio`, `127.0.0.1`, `8732`, `/mcp` | Optional env equivalents for transport flags. |
| `MATTERMOST_MCP_BASE_PATH` | empty (root) | HTTP mount prefix, normalized to a leading slash with no trailing slash (for example `/mattermost`). |
| `MATTERMOST_PUBLIC_URL` | empty | Public base URL of the MCP endpoint (for example `https://mcp.example.com/mattermost`), used as OAuth issuer and resource identifier. Required for HTTP + OAuth. |
| `MATTERMOST_OAUTH_ENABLED` | `0` | Set `1` to enable the OAuth 2.1 authorization server and protect the HTTP MCP endpoint with OAuth access tokens (plus `MATTERMOST_MCP_TOKEN` if also set). |
| `MATTERMOST_OAUTH_PASSWORD` / `MATTERMOST_OAUTH_PASSWORD_FILE` | none | Password for the browser login page that gates authorization. The env var wins over the file; the file has trailing newlines trimmed. Required when OAuth is enabled. |
| `MATTERMOST_OAUTH_SIGNING_KEY` / `MATTERMOST_OAUTH_SIGNING_KEY_FILE` | none | HMAC-SHA256 secret (at least 32 bytes) used to sign all OAuth tokens. The env var wins over the file. Required when OAuth is enabled. |
| `MATTERMOST_OAUTH_TOKEN_TTL` | `3600` | Access token lifetime in seconds. |
| `MATTERMOST_OAUTH_REFRESH_TTL` | `2592000` | Refresh token lifetime in seconds (30 days). |
| `MATTERMOST_OAUTH_ALLOWED_REDIRECT_URIS` | empty | Comma-separated extra redirect URI glob patterns (see below). Built-in client redirect patterns are always allowed. |

## Authentication modes

`auto` picks credentials by source. CLI flags beat env vars, which beat saved
config; within a source the order is token > cookie > password. Explicit
`MATTERMOST_AUTH_MODE`/`--auth-mode` forces a mode and fills its fields with
flags > env > saved. `login` never reuses saved credentials: it requires
credentials from flags or env, while saved config may supply the URL and
default team.

| Mode | Behavior |
| --- | --- |
| `token` | Sends `Authorization: Bearer <token>` on every API call. Works with PATs and bot tokens. `logout` cannot revoke these server-side; revoke the token in Mattermost. |
| `password` | `POST /api/v4/users/login` with `login_id`, `password`, and optional MFA `token`; captures the session token from the `Token` response header. On a `401`, one goroutine refreshes the session (single-flight under a mutex) and the request is retried once. Saved configs may include a cached session token; `logout` revokes it via `POST /api/v4/users/logout`. |
| `cookie` | Sends `MMAUTHTOKEN` (and `MMCSRF` when available) as cookies. Mutating requests also send `X-CSRF-Token`; if CSRF is missing, mutating calls fail locally before any network request. Write-enabled startup refuses cookie mode without a CSRF token. |

Rate-limit/redirect notes: the HTTP client does not follow redirects (so auth
headers cannot be forwarded and SSO redirects surface as errors). Proxies are
configured via the standard `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY` environment
variables.

## Safety and guardrails

### Tool visibility matrix

| Mode | Tools registered | How to enable |
| --- | --- | --- |
| Read-only (default) | 26 read tools | Default. `--read-only` forces this even if env enables writes. |
| Read-write | 46 tools (no destructive) | `MATTERMOST_ENABLE_WRITE=1`, `MATTERMOST_READ_ONLY=false`, `--read-only=false`, or `--enable-write`. |
| Full | 50 tools | Writes plus `MATTERMOST_ALLOW_DESTRUCTIVE=1` or `--allow-destructive`. |

Destructive tools (`archive_channel`, `remove_member`, `delete_post`,
`delete_bookmark`) are not registered unless both writes and destructive mode
are on, and each has a required `confirm` boolean argument (`"must be true to
confirm ..."`). Passing `confirm: false` is refused; handlers re-check all gates
even if called directly.

Every tool carries explicit MCP annotations: `readOnlyHint`, `destructiveHint`,
`idempotentHint`, and `openWorldHint`. `download_file` is available in
read-only mode but truthfully has `readOnlyHint: false` because it creates a
new local file.

### Allowlists

When no allowlist entries are configured, access is unrestricted within the
authenticated account. Any entry switches to default-deny for that resource
class; entries combine additively. `*` grants everything in the account.

| Entry / variable | Grants |
| --- | --- |
| `myteam` | All channels in team slug `myteam` (matched by team slug or ID), team metadata, and creating channels in that team. |
| `myteam/general` | Only channel `general` in team `myteam`. Team metadata for `myteam` is visible, but creating channels is not allowed. |
| `@alex` | DMs with user `alex`. Pre-authorizes creating/opening a DM with `alex`; group messages are allowed only if **every** participant has an `@username` entry (or `*`). |
| `*` | Everything, including all teams, channels, DMs, group messages, and channel creation. |
| `MATTERMOST_TEAM_ALLOWLIST=id1,id2` | All channels in those teams, team metadata, and channel creation there. |
| `MATTERMOST_CHANNEL_ALLOWLIST=id1,id2` | Those channel IDs only (including DM channel IDs). Existing allowlisted DM channels can be read and messaged by username; creating new DMs still requires `@username` or `*`. |

Enforcement details:

- Channel-scoped tools resolve `channel_id` or `channel_name` (+ team) first,
  then check the allowlist. Message-scoped tools (`get_post`, `get_thread`,
  `edit_post`, `delete_post`, reactions, pins) resolve the post's channel and
  check it. Files linked to a post or channel are checked the same way.
- `search_posts`, `get_mentions`, `list_channels`, `get_unreads`,
  `list_public_channels`, and `list_teams` filter out disallowed resources.
  Group channels are hidden unless the group channel ID is explicitly
  allowlisted or `*` is set.
- Unknown-channel errors list accessible choices only (bounded to 30) and honor
  the allowlist.
- Reads and writes outside scope fail with `access denied by allowlist: ...`
  before the target API call. DM creation pre-checks happen before
  `POST /channels/direct`.

### Messages, rate limit, and privacy

- `@all`, `@channel`, and `@here` (case-insensitive, token boundaries) are
  refused in `post_message`, `edit_post`, `send_dm`, and `send_group_message`.
  Attachments are serialized and scanned for the same mentions.
- Messages longer than `MATTERMOST_MAX_MESSAGE_LEN` Unicode code points are
  refused (emoji count as one code point, not bytes); empty/whitespace-only
  messages are refused.
- `edit_post` verifies the post author equals the authenticated user and refuses
  otherwise.
- `remove_reaction` is idempotent: a `404` for an absent reaction returns
  `already_absent: true` without error.
- The rate limiter is a server-side sliding window (`MATTERMOST_WRITE_LIMIT`
  writes per 10 minutes, default 20) applied to every mutating tool, including
  `mark_channel_read`, status changes, uploads, and bookmarks. Refused
  validation/policy calls do not consume budget.
- Email addresses are removed from every user output unless
  `MATTERMOST_SHOW_EMAILS=1`.

### API errors

Mattermost API errors are surfaced verbatim with their HTTP status and message,
for example `Mattermost API error: HTTP 404 (GET /api/v4/posts/post-x): Post not found`.
Bookmark calls add a short hint preserving the original error when the server
appears not to support or license channel bookmarks (Entry+ feature).

## Transports

### stdio (default)

```bash
mattermost-mcp serve
# or simply:
mattermost-mcp
```

stdout is reserved for MCP JSON-RPC; all logs go to stderr. This is the mode
for OpenCode, Claude Desktop, and most local MCP clients.

### Streamable HTTP

```bash
export MATTERMOST_URL="https://mattermost.example.com"
export MATTERMOST_TOKEN="…"
export MATTERMOST_MCP_TOKEN="$(openssl rand -hex 24)"   # optional static bearer token

mattermost-mcp serve --transport http --host 127.0.0.1 --port 8732 --path /mcp
```

- MCP endpoint: `<base>` and `<base>/mcp` (Go SDK `StreamableHTTPHandler`).
  With no base path, the existing `--path` (default `/mcp`) is used; with a
  base path such as `--base-path /mattermost`, both `/mattermost` and
  `/mattermost/mcp` (plus trailing-slash forms) serve the MCP handler.
- Health endpoint (unauthenticated): `GET /health` and `GET <base>/health` →
  `{"status":"ok","name":"mattermost-mcp","version":"0.1.0","transport":"http","write_enabled":false,"destructive_enabled":false,"auth_required":true,"oauth_enabled":false,"base_path":""}`.
- When `MATTERMOST_MCP_TOKEN` (or `--mcp-token`) is set, the MCP endpoint
  requires `Authorization: Bearer <token>`; missing/invalid tokens receive
  `401` with `WWW-Authenticate: Bearer realm="mattermost-mcp"`. Comparison uses
  SHA-256 + constant-time compare.
- Binding to a non-loopback host without an MCP bearer token or OAuth is
  refused at startup. If neither is configured on a loopback bind, the server
  keeps the unauthenticated behavior and logs a warning.
- The SDK's localhost/DNS-rebinding protection is active by default. Put TLS
  (or a private network/tunnel) in front of the HTTP transport for remote use.

```bash
curl -s http://127.0.0.1:8732/health
# MCP clients send JSON-RPC POSTs to /mcp (or <base>) with the bearer header.
```

Generic remote MCP client entry with a static token:

```json
{
  "mcpServers": {
    "mattermost": {
      "type": "http",
      "url": "http://127.0.0.1:8732/mcp",
      "headers": { "Authorization": "Bearer <MATTERMOST_MCP_TOKEN>" }
    }
  }
}
```

### OAuth 2.1 for remote MCP clients

When `MATTERMOST_OAUTH_ENABLED=1` (or `--oauth-enabled`), the HTTP transport
embeds a self-contained OAuth 2.1 authorization server implemented with the Go
standard library. Remote clients dynamically register, open a browser login
page, and receive short-lived bearer access tokens (plus refresh tokens) after
PKCE verification. No new dependencies or external identity provider are
required.

```bash
export MATTERMOST_URL="https://mattermost.example.com"
export MATTERMOST_TOKEN="…"                       # bot/PAT token the MCP server uses toward Mattermost
export MATTERMOST_MCP_BASE_PATH="/mattermost"     # serve MCP at /mattermost and /mattermost/mcp
export MATTERMOST_PUBLIC_URL="https://mcp.example.com/mattermost"
export MATTERMOST_OAUTH_ENABLED="1"
export MATTERMOST_OAUTH_PASSWORD_FILE="/run/secrets/mattermost-oauth-password"
export MATTERMOST_OAUTH_SIGNING_KEY_FILE="/run/secrets/mattermost-oauth-signing-key"  # >= 32 bytes
export MATTERMOST_MCP_TOKEN="$(openssl rand -hex 24)"   # optional static bearer fallback

mattermost-mcp serve --transport http --host 0.0.0.0 --port 8732
```

`MATTERMOST_PUBLIC_URL` is the public base URL of the MCP endpoint (no trailing
slash). It is used as the OAuth issuer, token audience, and resource
identifier. It is required (and validated) when OAuth is enabled with the HTTP
transport; malformed values fail at startup. `MATTERMOST_OAUTH_PASSWORD` and
`MATTERMOST_OAUTH_SIGNING_KEY` can be given directly or via `*_FILE` (env wins
over file, trailing newlines are trimmed; the signing key must be at least 32
bytes). Alternatively use `--base-path`, `--public-url`, and `--oauth-enabled`.
With OAuth enabled, `MATTERMOST_MCP_TOKEN` is still accepted alongside valid
OAuth access tokens.

Endpoints (with `<base>` = `MATTERMOST_MCP_BASE_PATH`, empty for root):

| Endpoint | Auth | Purpose |
| --- | --- | --- |
| `<base>`, `<base>/mcp` | Bearer | MCP Streamable HTTP endpoint (canonical and alias; trailing slash accepted). |
| `/health`, `<base>/health` | none | Health JSON including `oauth_enabled` and `base_path`. |
| `<base>/oauth/register` | none | RFC 7591 dynamic client registration (`POST`, public clients, `token_endpoint_auth_method: "none"` only). |
| `<base>/oauth/authorize` | none (password gate on POST) | `GET` validates the request and renders the self-contained login page; `POST` verifies `MATTERMOST_OAUTH_PASSWORD` and redirects with `code` + `state`. |
| `<base>/oauth/token` | none | `POST` form-encoded `authorization_code` (PKCE S256 verifier required) and `refresh_token` grants. |
| `/.well-known/oauth-protected-resource<base>`, `<base>/.well-known/oauth-protected-resource`, `/.well-known/oauth-protected-resource` | none | RFC 9728 protected resource metadata. |
| `/.well-known/oauth-authorization-server<base>`, `<base>/.well-known/oauth-authorization-server`, `/.well-known/oauth-authorization-server` | none | RFC 8414 authorization server metadata. |
| `/.well-known/openid-configuration<base>`, `<base>/.well-known/openid-configuration`, `/.well-known/openid-configuration` | none | Alias returning the same JSON as authorization server metadata. |

Flow and details:

1. The client registers via `POST <base>/oauth/register` with `redirect_uris`
   (each must match an allowed redirect pattern), optional `client_name`,
   `grant_types`, `response_types`, and `scope`. The returned `client_id` is a
   signed token encoding a random client ID, redirect URIs, client name, and
   issue time; no client secret is issued (`token_endpoint_auth_method: none`).
2. The client sends the user to `GET <base>/oauth/authorize` with
   `response_type=code`, `client_id`, registered `redirect_uri`,
   `code_challenge` (43–128 base64url chars), `code_challenge_method=S256`,
   optional `state`, `scope` (`mcp` default; `offline_access` also accepted,
   unknown scopes or missing `mcp` rejected with 400), and optional `resource`
   (must equal `<MATTERMOST_PUBLIC_URL>` or with a trailing slash). Validation
   errors return an HTML 400 and never redirect to an unvalidated URI.
3. The browser login page (title “Mattermost MCP”) shows the client name and
   redirect host, posts to `<base>/oauth/authorize` with a signed 10-minute
   request token, and requires `MATTERMOST_OAUTH_PASSWORD` (constant-time
   comparison). Failed logins return 401 and are crudely rate-limited to 10
   per IP per minute. Success mints a signed 120-second authorization code and
   redirects to `redirect_uri` with `code` (and `state` if provided).
4. `POST <base>/oauth/token` with `grant_type=authorization_code` requires
   `code`, `redirect_uri`, `client_id`, and `code_verifier`, verifies the code
   (signature, type, issuer/audience, expiry, client/redirect match) and PKCE
   `S256` (`base64url(sha256(verifier)) == code_challenge`), then returns
   `access_token`, `token_type: "Bearer"`, `expires_in`, `refresh_token`, and
   `scope` with `Cache-Control: no-store` and `Pragma: no-cache`. Auth codes are
   single-use via a short-lived in-memory replay guard.
5. `grant_type=refresh_token` with `refresh_token` and `client_id` issues a new
   access token and a rotated refresh token. Defaults: access token 3600s
   (`MATTERMOST_OAUTH_TOKEN_TTL`), refresh token 30 days
   (`MATTERMOST_OAUTH_REFRESH_TTL`).

Built-in redirect URI patterns (plus comma-separated extra glob patterns from
`MATTERMOST_OAUTH_ALLOWED_REDIRECT_URIS`; `*` matches any characters including
`/`):

```text
http://localhost:*
http://127.0.0.1:*
https://claude.ai/*
https://chatgpt.com/connector/oauth/*
https://chatgpt.com/connector_platform_oauth_redirect
https://vscode.dev/redirect
https://insiders.vscode.dev/redirect
https://antigravity.google/oauth-callback
https://www.cursor.com/*
cursor://anysphere.cursor-mcp/oauth/*
https://oauth-redirect.googleusercontent.com/r/*
https://grok.com/connectors-oauth-exchange-code/
```

MCP endpoint authentication: a request without a valid OAuth access token (or
valid static `MATTERMOST_MCP_TOKEN`) receives `401` with
`WWW-Authenticate: Bearer resource_metadata="https://<host>/.well-known/oauth-protected-resource<base>", scope="mcp"`;
when a bearer token was supplied but invalid, `error="invalid_token"` is
appended. Tokens must be type `access`, match issuer/audience, be unexpired,
and include the `mcp` scope. The 401 is returned directly as JSON by the auth
middleware so MCP clients see an unauthenticated request, not an SSE 200.

Tokens are stateless compact JWTs signed with HS256 (HMAC-SHA256) using
`MATTERMOST_OAUTH_SIGNING_KEY`. There is no server-side token storage, so
individual tokens cannot be revoked; rotate the signing key (all existing
access/refresh tokens are invalidated) to revoke access, and keep the key
secret. Refresh tokens are rotated on each use, but because verification is
stateless the previous refresh token remains valid until its own expiry;
rotate the signing key for immediate revocation. Authorization codes are
single-use per process via an in-memory guard (restart clears it). OAuth is
disabled by default: without `MATTERMOST_OAUTH_ENABLED=1`, none of the OAuth
or metadata routes exist and existing HTTP behavior is unchanged.

### Kubernetes deployment example

Reference settings for `https://mcp.example.com/mattermost`:

```yaml
# Container environment (secrets injected via your secret manager / mounted files)
MATTERMOST_URL: https://mattermost.example.com
MATTERMOST_TOKEN: <from your secret manager kv-apps/mattermost/app>
MATTERMOST_MCP_BASE_PATH: /mattermost
MATTERMOST_PUBLIC_URL: https://mcp.example.com/mattermost
MATTERMOST_OAUTH_ENABLED: "1"
MATTERMOST_OAUTH_PASSWORD_FILE: /run/secrets/oauth-password
MATTERMOST_OAUTH_SIGNING_KEY_FILE: /run/secrets/oauth-signing-key
MATTERMOST_READ_ONLY: "true"
```

Run the image listening on `0.0.0.0:8732` (the image default command is
`serve`; pass `--transport http --host 0.0.0.0`). Route both `/mattermost*`
and `/.well-known/*/mattermost*` (for example Traefik path prefix rules) to
the service, and probe `/health` (or `/mattermost/health`) on port `8732`.
Keep the signing key and OAuth password in Kubernetes secrets sourced from
your secret manager; never bake them into the image or ConfigMap. The password is what users
type on the browser login page during OAuth authorization.

## Container image

The multi-stage [`Dockerfile`](Dockerfile) builds a static (`CGO_ENABLED=0`)
binary with `golang:1.25` and copies it into
`gcr.io/distroless/static-debian12:nonroot`. It runs as `nonroot:nonroot`,
exposes port `8732`, has entrypoint `/usr/local/bin/mattermost-mcp`, and
defaults to `serve`. Cross-compilation uses `TARGETOS`/`TARGETARCH`, so
`docker buildx build --platform linux/amd64,linux/arm64` works without
architecture-specific code.

```bash
docker build -t mattermost-mcp:0.1.0 .     # or: make docker-build
docker run --rm mattermost-mcp:0.1.0 --version

docker run --rm -p 8732:8732 \
  -e MATTERMOST_URL=https://mattermost.example.com \
  -e MATTERMOST_TOKEN="$MATTERMOST_TOKEN" \
  -e MATTERMOST_MCP_BASE_PATH=/mattermost \
  -e MATTERMOST_PUBLIC_URL=http://localhost:8732/mattermost \
  -e MATTERMOST_OAUTH_ENABLED=1 \
  -e MATTERMOST_OAUTH_PASSWORD="$MATTERMOST_OAUTH_PASSWORD" \
  -e MATTERMOST_OAUTH_SIGNING_KEY="$(openssl rand -hex 32)" \
  mattermost-mcp:0.1.0 serve --transport http --host 0.0.0.0 --port 8732
```

Distroless has no shell and runs as non-root; mount writable volumes for
`MATTERMOST_DOWNLOADS_DIR` / upload paths if you use the file tools. The image
includes CA certificates for HTTPS Mattermost servers.

## MCP client configuration

Ready-to-copy files live in [`examples/`](examples/). Replace the binary path
if `mattermost-mcp` is not on the client's `PATH`.

### Remote clients (ChatGPT, Claude, OpenCode)

Use the public OAuth-enabled URL (for example
`https://mcp.example.com/mattermost`) — no local binary or Mattermost token is
needed in the client:

- **ChatGPT:** Settings → Connectors → **Add custom MCP server**, enter
  `https://mcp.example.com/mattermost`. ChatGPT discovers the OAuth metadata,
  registers a client, opens the Mattermost MCP login page, and completes PKCE.
  Enter the `MATTERMOST_OAUTH_PASSWORD` value configured for the
  server (the password is only on the browser login page, not in ChatGPT).
  The server must be reachable at the public URL with OAuth enabled.
- **Claude Code:**

  ```bash
  claude mcp add --transport http mattermost https://mcp.example.com/mattermost
  ```

  Run `/mcp` inside Claude Code if it prompts for authentication, then log in
  with `MATTERMOST_OAUTH_PASSWORD`. For a static token instead, pass
  `--header "Authorization: Bearer $MATTERMOST_MCP_TOKEN"`.
- **Claude.ai / Claude Desktop custom connector:** add a remote MCP connector
  with URL `https://mcp.example.com/mattermost` and complete the OAuth login in
  the browser.
- **OpenCode remote config:** add a remote server entry next to the local one
  (alongside `mcp.servers` in the example below); OpenCode connects to the HTTP
  endpoint and supports OAuth 2.1 browser authorization, or you can use a
  static bearer header with `MATTERMOST_MCP_TOKEN`:

  ```json
  {
    "$schema": "https://opencode.ai/config.json",
    "mcp": {
      "servers": {
        "mattermost-remote": {
          "type": "remote",
          "url": "https://mcp.example.com/mattermost"
        }
      }
    }
  }
  ```

  Complete the browser login with `MATTERMOST_OAUTH_PASSWORD` when prompted;
  if your OpenCode version does not implement the browser OAuth flow, use the
  local stdio config below or configure the static bearer header.

### OpenCode (`~/.config/opencode/opencode.json`)

Merge this `mattermost` entry into the existing `mcp.servers` object. OpenCode
substitutes `{env:MATTERMOST_TOKEN}` from the environment in which OpenCode
runs, so export `MATTERMOST_TOKEN` there (or start OpenCode from a shell that
has it) — never commit a real token.

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "mattermost": {
        "type": "local",
        "command": ["mattermost-mcp", "serve"],
        "environment": {
          "MATTERMOST_URL": "https://mattermost.example.com",
          "MATTERMOST_TOKEN": "{env:MATTERMOST_TOKEN}",
          "MATTERMOST_READ_ONLY": "true"
        }
      }
    }
  }
}
```

To enable writes in OpenCode, set `"MATTERMOST_READ_ONLY": "false"` (and
`"MATTERMOST_ALLOW_DESTRUCTIVE": "1"` only if you really want destructive
tools). See `examples/opencode.json`.

### Claude Desktop

Edit `claude_desktop_config.json` (`~/Library/Application Support/Claude/` on
macOS, `~/.config/Claude/` on Linux) and merge:

```json
{
  "mcpServers": {
    "mattermost": {
      "command": "mattermost-mcp",
      "args": ["serve"],
      "env": {
        "MATTERMOST_URL": "https://mattermost.example.com",
        "MATTERMOST_TOKEN": "<your-bot-or-personal-access-token>",
        "MATTERMOST_READ_ONLY": "true"
      }
    }
  }
}
```

See `examples/claude/claude_desktop_config.json`. Claude Desktop does not expand
`{env:...}` in this file; use a local wrapper or saved `login` config if you do
not want the token literal in the client config.

### Generic stdio config

See `examples/generic-mcp.json`. The minimal env is `MATTERMOST_URL` plus one
credential source (`MATTERMOST_TOKEN`, or `MATTERMOST_COOKIE` + `MATTERMOST_CSRF`,
or `MATTERMOST_USERNAME` + `MATTERMOST_PASSWORD`), or nothing when you have run
`mattermost-mcp login`.

## Tool catalog (50)

Naming and resolution conventions:

- **Teams:** `team_id` or `team_name`; an explicit ID wins. The default team ID
  is used when a team is needed for name-only channel resolution.
- **Channels:** `channel_id` or `channel_name` (+ `team_id`/`team_name`). With
  no team, the default team is tried; otherwise a unique name match across your
  channels is used. Ambiguous names return the matching `team/channel` options.
- **Users:** `user_id` or `username` (leading `@` stripped); an explicit ID
  wins.
- **Posts:** `post_id`; thread root is derived automatically.
- **Pagination:** list tools default to `limit: 50`, cap at 200, and report
  `count`, `total`/`has_more`, `truncated`, and `limit_capped` where relevant.
  `get_mentions` defaults to 20 (max 200).
- Output is compact JSON in text content and `structuredContent`.

### Server and teams

| Tool | Class | Idempotent hint | What it does |
| --- | --- | --- | --- |
| `get_me` | read | yes | Authenticated user (sanitized), teams, server URL, auth mode, write/destructive state. |
| `get_server_info` | read | yes | Server URL, `/system/ping` result, server version/build from client config (best effort). |
| `list_teams` | read | yes | Teams you belong to, allowlist-filtered; `limit`, `offset`. |
| `get_team` | read | yes | Team by ID or slug. |
| `get_team_members` | read | yes | Team members with `page`/`limit`. |

### Channels

| Tool | Class | Idempotent hint | What it does |
| --- | --- | --- | --- |
| `list_channels` | read | yes | Your channels with unread/mention counts, mute state, sidebar category, DM/group channels. Filters: `team_id`/`team_name`, `only_unread`, `include_dms` (default true), `muted` (`true` only muted, `false` exclude), `limit`/`offset`. |
| `list_public_channels` | read | yes | Public channels in a team; allowlist-filtered; `page`/`limit`. |
| `get_channel` | read | yes | Channel metadata including display name, header, and purpose. |
| `get_channel_members` | read | yes | Channel members with `page`/`limit`. |
| `get_unreads` | read | yes | Channels with unread/mention counts; `skip_muted` defaults true, `limit`. |
| `create_channel` | write | no | Create public (`O`, default) or private (`P`) channel. Requires team-level allowlist access. |
| `join_channel` | write | yes | Add your own membership to a channel. |
| `leave_channel` | write | yes | Remove your own membership. |
| `add_member` | write | yes | Add a user to a channel. |
| `archive_channel` | **destructive** | yes | Archive a channel; requires `confirm: true`. |
| `remove_member` | **destructive** | yes | Remove a user from a channel; requires `confirm: true`. |
| `mark_channel_read` | write | yes | Mark a channel read via `/channels/members/{me}/mark_read`. |
| `create_dm` | write | yes | Create or fetch the DM channel with a user. |

### Messages, threads, reactions

| Tool | Class | Idempotent hint | What it does |
| --- | --- | --- | --- |
| `post_message` | write | no | Post to a channel or thread (`root_id`) with optional `file_ids` (max 5), `props`, and `attachments` merged into `props.attachments`. |
| `get_channel_posts` | read | yes | Posts newest first. Supports `limit`, `page`, `per_page`, `since` (RFC3339 string or epoch ms), `before_post_id`, `unread_only`. |
| `get_thread` | read | yes | Full thread for any post ID in it; `limit`. |
| `get_post` | read | yes | Single post. |
| `search_posts` | read | yes | Mattermost search syntax; `team_id`/`team_name` (default team if configured, else all teams); `channel_id`/`channel_name` adds `in:<channel>` and post-filters; `is_or_search`; `skip_muted` default true; `page`/`limit`. |
| `edit_post` | write | yes | Edit your **own** post only; mentions and length limits apply. |
| `delete_post` | **destructive** | yes | Delete a post; requires `confirm: true`. |
| `send_dm` | write | no | Send a DM to a user (creates/fetches the DM channel). |
| `send_group_message` | write | no | Message 2–7 distinct other users (`user_ids` and/or `usernames`, deduped, self rejected); current user is added automatically. |
| `pin_post` / `unpin_post` | write | yes | Pin or unpin a post. |
| `get_pinned_posts` | read | yes | Pinned posts in a channel; `limit`. |
| `get_mentions` | read | yes | Unread mentions (default) or mentions `since` (RFC3339/epoch ms) scanning accessible channels, including muted channels. Finds `@yourusername` and channel-wide mention posts. |
| `get_direct_messages` | read | yes | Posts in your DM with a user; `since`, `before_post_id`, `limit`. |
| `add_reaction` | write | yes | Add an emoji reaction (`emoji_name` without colons; colons are stripped). |
| `remove_reaction` | write | yes | Remove your reaction; absent reaction returns `already_absent: true`. |
| `list_reactions` | read | yes | Reactions on a post. |

### Users

| Tool | Class | Idempotent hint | What it does |
| --- | --- | --- | --- |
| `get_user` | read | yes | User by ID or username; email redacted unless enabled. |
| `search_users` | read | yes | Search with `term` and optional `team_id`/`team_name`, `not_in_team_name`, `not_in_team_id`, `in_channel_name`, `in_channel_id`, `limit`. |
| `get_user_status` | read | yes | Presence: online, away, dnd, offline. |
| `set_status` | write | yes | Set your presence (`online`/`away`/`dnd`/`offline`), optional `dnd_end_time`. |
| `set_custom_status` | write | yes | Set your custom status `emoji` + `text`, optional `duration`/`expires_at`. |

### Files

| Tool | Class | Idempotent hint | What it does |
| --- | --- | --- | --- |
| `upload_file` | write | no | Upload a local regular file (`file_path`, optional `filename`) to a channel; enforces `MATTERMOST_UPLOAD_DIRS`; returns file metadata for use in `post_message` `file_ids`. |
| `get_file_info` | read | yes | File metadata; linked post/channel is allowlist-checked. |
| `get_file_link` | read | yes | Public link (verbatim error if disabled) plus server `download_url`. |
| `get_file_content` | read | yes | File bytes as base64; default cap 8 MiB, `max_bytes` up to `MATTERMOST_MAX_DOWNLOAD_MB`. |
| `download_file` | read (local write; `readOnlyHint: false`) | no | Stream a file into `MATTERMOST_DOWNLOADS_DIR` (or a subdirectory inside it via `destination_dir`); safe unique filename, size cap, partial cleanup. |

### Bookmarks (Mattermost Entry+)

| Tool | Class | Idempotent hint | What it does |
| --- | --- | --- | --- |
| `list_bookmarks` | read | yes | Channel bookmarks, optional `bookmarks_since` epoch ms. |
| `create_bookmark` | write | no | Create a `link` (requires `link_url`) or `file` (requires `file_id`) bookmark. |
| `update_bookmark` | write | yes | Update any of `display_name`, `link_url`, `file_id`, `image_url`, `emoji`. |
| `update_bookmark_sort_order` | write | yes | Set a bookmark's integer `sort_order`. |
| `delete_bookmark` | **destructive** | yes | Delete a bookmark; requires `confirm: true`. |

Unsupported/license-gated bookmark endpoints return the original Mattermost
error verbatim with an added hint; they never crash the server.

## File handling details

- **Downloads** default to `~/Downloads/mattermost`. `destination_dir` may be
  relative (resolved inside the downloads root) or absolute, but must remain
  inside `MATTERMOST_DOWNLOADS_DIR` after symlink resolution.
- Filenames are reduced to a single path component, control characters and
  Windows-invalid characters are removed/replaced, trailing dots/spaces are
  stripped, reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `COM1-9`,
  `LPT1-9`) are prefixed with `_`, and long names are trimmed to ≤255 UTF-8
  bytes preserving the extension. Existing files are never overwritten:
  `name.ext`, `name (1).ext`, `name (2).ext`, …
- Downloads exceeding `MATTERMOST_MAX_DOWNLOAD_MB` are refused; a truncated or
  failed stream removes the partial file.
- **Uploads** accept any readable regular file unless `MATTERMOST_UPLOAD_DIRS`
  is set; then the symlink-resolved path must be inside one of those
  directories.

## Development

```bash
make build      # bin/mattermost-mcp
make vet        # go vet ./...
make test       # unit + MCP integration tests (offline)
make race       # go test -race ./...
make check      # vet + test + build
make fmt        # gofmt -s -w cmd internal
make run        # build and run `serve` (stdio)
make docker-build  # docker build -t mattermost-mcp:$(VERSION) .
make clean
```

Tests are fully offline: `internal/mmtest` is a stateful fake Mattermost REST
server enforcing bearer/cookie/CSRF auth, exact paths, and guardrails.
Integration tests cover in-memory MCP sessions, a built binary over stdio, the
Streamable HTTP transport with bearer auth and `/health`, base-path/well-known
routing, the full OAuth 2.1 flow (DCR, login page, PKCE exchange, refresh,
replay rejection, 401 `WWW-Authenticate`), and OAuth with the built binary.
CI (`.github/workflows/ci.yml`) runs vet, race tests, a native build, and
static `linux/amd64` + `linux/arm64` cross-builds.

### Repository layout

| Path | Purpose |
| --- | --- |
| `cmd/mattermost-mcp/` | CLI (`serve`, `login`, `status`, `logout`, `version`), HTTP transport, CLI/binary integration tests. |
| `internal/config/` | Flag/env/saved-config resolution, URL/redirect/base-path validation, `0600` credential storage. |
| `internal/oauth/` | Embedded OAuth 2.1 authorization server: HS256 token signer, redirect glob matcher, DCR/authorize/token handlers. |
| `internal/mm/` | Mattermost REST v4 client: auth, single-flight 401 refresh, retries, TLS, caching, typed API methods. |
| `internal/policy/` | Allowlist parser/checker, write/destructive gates, mention and length validation, rate limiter, email redaction. |
| `internal/fsutil/` | Portable filename sanitization, never-overwrite creation, directory confinement, upload allowlist. |
| `internal/mcpserver/` | MCP server wiring, 50 tools, resource resolution, output views, downloads/uploads. |
| `internal/mmtest/` | Test-only fake Mattermost server. |
| `Dockerfile`, `.dockerignore` | Multi-stage static non-root container image (`linux/amd64` / `linux/arm64`). |
| `examples/` | OpenCode, Claude Desktop, and generic MCP client configs. |
| `docs/prior-art.md` | Feature catalog of the ten reference servers, comparison, adopted ideas. |

## Known trade-offs and deviations

- `get_direct_messages` is read-classified but uses Mattermost's idempotent
  `POST /channels/direct` when it needs to resolve a DM channel; allowlist
  pre-checks still happen before that call.
- HTTP retries apply to all methods, including post creation. A lost response
  after server-side commit can cause a duplicate if retried; lower
  `MATTERMOST_MAX_RETRIES` if this matters.
- `download_file` writes only locally and is available in read-only mode, but
  its MCP annotation is `readOnlyHint: false`.
- Password mode stores the password (and session token) in the `0600` config
  file so it can refresh sessions after restart; MFA tokens are never stored.
- `MATTERMOST_COOKIE` and `--enable-write` are convenience additions beyond the
  minimum env/flag list.
- OAuth tokens are stateless HS256 JWTs: there is no server-side revocation
  list, so rotate `MATTERMOST_OAUTH_SIGNING_KEY` to invalidate all tokens.
  Refresh tokens are rotated on use, but a previous refresh token remains valid
  until its own expiry for the same reason. Authorization code replay
  protection is in-memory only (cleared on restart). The login password is a
  shared browser gate (constant-time compared, 10 failures/IP/minute); use a
  strong secret stored in your secret manager.

## License

MIT — see [LICENSE](LICENSE). Copyright (c) 2026 Nizar Can.
