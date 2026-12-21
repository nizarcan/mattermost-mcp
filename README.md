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
- **Transports:** stdio (default) and Streamable HTTP with `/health` and
  optional constant-time bearer protection.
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
| `--host HOST` | HTTP bind host (default `127.0.0.1`). Non-loopback hosts require an MCP bearer token. |
| `--port PORT` | HTTP bind port (default `8732`). |
| `--path PATH` | HTTP MCP path (default `/mcp`; `/health` is always served separately). |
| `--mcp-token TOKEN` | Require `Authorization: Bearer TOKEN` on the HTTP MCP path. Prefer `MATTERMOST_MCP_TOKEN` so the token is not in process args. |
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
| `MATTERMOST_MCP_TOKEN` | empty | When set, `/mcp` requires `Authorization: Bearer <token>` (constant-time hash comparison). |
| `MATTERMOST_MCP_TRANSPORT`, `MATTERMOST_MCP_HOST`, `MATTERMOST_MCP_PORT`, `MATTERMOST_MCP_PATH` | `stdio`, `127.0.0.1`, `8732`, `/mcp` | Optional env equivalents for transport flags. |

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
export MATTERMOST_MCP_TOKEN="$(openssl rand -hex 24)"   # optional but recommended

mattermost-mcp serve --transport http --host 127.0.0.1 --port 8732 --path /mcp
```

- MCP endpoint: `http://127.0.0.1:8732/mcp` (Go SDK `StreamableHTTPHandler`).
- Health endpoint (unauthenticated): `GET /health` →
  `{"status":"ok","name":"mattermost-mcp","version":"0.1.0","transport":"http","write_enabled":false,"destructive_enabled":false,"auth_required":true}`.
- When `MATTERMOST_MCP_TOKEN` (or `--mcp-token`) is set, `/mcp` requires
  `Authorization: Bearer <token>`; missing/invalid tokens receive `401` with
  `WWW-Authenticate: Bearer`. Comparison uses SHA-256 + constant-time compare.
- Binding to a non-loopback host without an MCP bearer token is refused at
  startup.
- The SDK's localhost/DNS-rebinding protection is active by default. Put TLS
  (or a private network/tunnel) in front of the HTTP transport for remote use.

```bash
curl -s http://127.0.0.1:8732/health
# MCP clients send JSON-RPC POSTs to /mcp with the bearer header.
```

Generic remote MCP client entry:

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

## MCP client configuration

Ready-to-copy files live in [`examples/`](examples/). Replace the binary path
if `mattermost-mcp` is not on the client's `PATH`.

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
make clean
```

Tests are fully offline: `internal/mmtest` is a stateful fake Mattermost REST
server enforcing bearer/cookie/CSRF auth, exact paths, and guardrails.
Integration tests cover in-memory MCP sessions, a built binary over stdio, and
the Streamable HTTP transport with bearer auth and `/health`. CI
(`.github/workflows/ci.yml`) runs vet, race tests, a native build, and static
`linux/amd64` + `linux/arm64` cross-builds.

### Repository layout

| Path | Purpose |
| --- | --- |
| `cmd/mattermost-mcp/` | CLI (`serve`, `login`, `status`, `logout`, `version`), HTTP transport, CLI/binary integration tests. |
| `internal/config/` | Flag/env/saved-config resolution, URL and cookie validation, `0600` credential storage. |
| `internal/mm/` | Mattermost REST v4 client: auth, single-flight 401 refresh, retries, TLS, caching, typed API methods. |
| `internal/policy/` | Allowlist parser/checker, write/destructive gates, mention and length validation, rate limiter, email redaction. |
| `internal/fsutil/` | Portable filename sanitization, never-overwrite creation, directory confinement, upload allowlist. |
| `internal/mcpserver/` | MCP server wiring, 50 tools, resource resolution, output views, downloads/uploads. |
| `internal/mmtest/` | Test-only fake Mattermost server. |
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

## License

MIT — see [LICENSE](LICENSE). Copyright (c) 2026 Nizar Can.
