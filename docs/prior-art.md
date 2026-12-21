# Prior art and design notes

`mattermost-mcp` is a clean-room Go implementation informed by the feature sets
of ten open-source or community Mattermost MCP servers and the official
Enterprise offering. No code was copied from these projects; this document
preserves the feature catalog that guided the design and records what was
adopted, adapted, or intentionally left out.

## Catalog

### 1. BryanBerger98/mattermost-mcp

- **Stack / license:** Node.js / TypeScript, MIT.
- **Scope:** 34 tools — messaging (13), channels and teams (12), users and
  presence (6), files (3).
- **Authentication:** personal access token (PAT); username/password with MFA;
  OAuth2 authorization code + PKCE (S256) with refresh tokens; browser SSO
  cookie capture. Password login captures the session token from the login
  response `Token` header and automatically re-authenticates on `401`.
- **CLI:** login wizard, `status`, `logout`, `--help`, `--version`. Credentials
  are stored with mode `0600` in the XDG config directory; environment variables
  override saved credentials.
- **Guardrails:** read-only mode; destructive-operation gate requiring both an
  environment flag and per-call `confirm: true`; team/channel allowlists by ID;
  maximum message length measured in Unicode code points.
- **Resilience:** retries on `429`, `5xx`, and network errors with exponential
  backoff and jitter; request timeout; Zod input validation; Mattermost API
  errors returned verbatim.
- **Testing:** Docker-compose integration tests.

### 2. maruTA-bis5/mmmcp

- **Stack / license:** Node.js, MIT.
- **Scope:** 19 tools — 14 read tools always available, 5 write tools only when
  writable mode is enabled.
- **Authentication:** PAT or username/password.
- **Resource lookup:** every tool accepts an ID or a slug/name — `team_id` or
  `team_name`; `channel_id` or `channel_name` plus team; `user_id` or
  `username` with a leading `@` ignored. An explicit ID wins when both are
  supplied.
- **Messaging:** `send_group_message` accepts 2–7 distinct users via user IDs
  and/or usernames and combines them into a group DM.
- **Users:** `search_users` supports `team_name`, `not_in_team_name`, and
  `in_channel_name` filters.
- **Download hygiene:** never overwrites existing files (appends a numeric
  suffix); shortens filenames longer than 255 UTF-8 bytes including their
  extension; strips trailing dots and spaces; avoids Windows reserved device
  names; cleans up partial files on failure; handles temporary directories.
- **Operations:** structured stderr logging with levels; Docker integration
  tests across a version matrix.

### 3. kakehashi-inc/mcp-server-mattermost

- **Stack / license:** Node.js, MIT.
- **Transports:** stdio, HTTP stream, and SSE.
- **Configuration:** default team and channel names are configurable.
- **Notable feature:** cross-channel message search.

### 4. iamr8/Mattermost-MCP

- **Stack / license:** .NET, PolyForm Noncommercial.
- **Scope / defaults:** read-only by default; requires HTTPS; prebuilt release
  binaries.
- **Allowlist grammar:** `myteam` (all channels in a team), `myteam/general`
  (one channel), `@alex` (DMs with a user), and `*` (everything).
- **Guardrails:** refuses messages containing `@all`, `@channel`, or `@here`;
  write rate limit of 20 writes per 10 minutes; never exposes email addresses.

### 5. cloud-ru-tech/mcp-server-mattermost

- **Stack / license:** Python / FastMCP, MIT.
- **Scope:** 39 tools — channels (11), messages (5), reactions and threads (6),
  users (5), teams (3), files (4), bookmarks (5; Entry+ edition feature).
- **Messaging / reads:** rich message attachments; `unread_only` and `since`
  filters; `list_my_channels` with unread counts and an `only_unread` filter.
- **Authentication modes:** `static_token`; `client_token` (per-request
  `Authorization: Bearer` for the HTTP transport); `oauth_proxy` (MCP OAuth with
  dynamic client registration backed by a Mattermost OAuth app).
- **HTTP transport:** `/health` endpoint; `Host`/`Origin` DNS-rebinding
  protection with allowed-hosts configuration; TLS verification toggle and
  extra CA certificates; connection pool tuning; log level and JSON/text log
  format.
- **Packaging / testing:** Docker image; Testcontainers integration tests; docs
  and `llms.txt`.
- **Configuration:** default team ID for team-scoped tools.

### 6. StApZzZ/mattermost-mcp

- **Stack / license:** Python single-file PEP 723 script, MIT.
- **Scope / features:** unread digest that identifies "whose turn to reply";
  single-file `uv` script with a pinned lockfile.
- **Authentication:** cookie auth (`MMAUTHTOKEN`) or password login with
  session renewal, logout, and MFA.
- **Files:** downloads confined to a directory with a maximum size in MB;
  upload directory allowlist.
- **Transports:** stdio or Streamable HTTP with a bearer token.

### 7. toffguy77/mattermost-mcp

- **Stack / license:** Python / `uv`, MIT.
- **Safety defaults:** read-only by default; write tools are unregistered until
  `MATTERMOST_ENABLE_WRITE=1`, and the HTTP client hard-blocks non-`GET` requests
  except read-only `POST` search endpoints.
- **Unread counts:** match the Mattermost client badge (skip muted channels and
  use collapsed-thread counts); sidebar category filters; mentions from muted
  channels are still shown.
- **Credential precedence:** env > cookie host (over SSH, refreshed on `401`) >
  saved login session > OS keychain; browser login, password login,
  `--from-firefox`, and auto-login on `401`; cookie + CSRF for writes; `0600`
  session file.
- **Performance:** channel metadata TTL cache; parallel per-team fetch.
- **Search / reads:** Mattermost search syntax scoped to a channel or category,
  skipping muted channels by default; mentions, unreads, DMs, pinned posts, and
  `get_post`.
- **Tooling:** `get_me` reports auth mode and write mode; updates only own
  posts; idempotent `remove_reaction`; MCP annotations (`readOnlyHint`,
  `destructiveHint`, `idempotentHint`); never deletes posts, changes channels,
  or performs admin actions.
- **Operations:** proxy environment toggle; customizable `AUTH_HELP`.

### 8. neprel/mattermost-boards-mcp

- **Stack / license:** Node.js, Apache-2.0.
- **Scope:** 32 tools for the Mattermost Boards plugin, organized into
  toolsets: directory, boards, cards, members, monitor.
- **Errors:** self-correcting errors that list valid property names.
- **Cards:** addressed by property names rather than opaque IDs; `where`
  filters; Markdown in and out; warning about mentions on private boards.
- **Watch:** channel subscription or cheap polling instead of a blocking wait.
- **Scoping:** `readOnly`, toolsets, teams, boards, and `denyTools`; YAML/JSON
  config with `${VAR}` expansion; flags take precedence over env.
- **HTTP:** shared HTTP mode requires a per-request bearer token and refuses a
  static fallback, as opposed to sidecar stdio mode.
- **Testing:** fake Mattermost test server that enforces plugin rules.

### 9. karti-ai/mattermost-mcp-server

- **Stack / license:** Go, Apache-2.0.
- **Scope:** 27 tools — teams (1), channels (5), channel admin (4), messaging
  (6), users (4), DMs (2), reactions (3), files (2), unread (1). The
  `--read-only` flag exposes only the 14 read tools.
- **Authentication:** dual token support — bot token for reads, PAT for writes.
- **CLI / config:** flags and env for host, token, bot-token, PAT, team, debug,
  insecure, read-only, and version.
- **Distribution:** single native Go binary, `go install`, prebuilt releases.
- **Features:** upload and download, set own status, debug logging, insecure
  TLS flag.

### 10. Official Mattermost MCP (Agents plugin, Enterprise)

- **Scope:** 121+ tools (now roughly 172) with read-only and state-changing
  classification.
- **Identity / permissions:** runs as the signed-in user and inherits that
  user's Mattermost permissions; OAuth 2.0 with dynamic client registration or
  PAT; audit log of session grants.
- **Tool loading:** dynamic tool discovery via `search_tools` / `load_tool`.
- **Output:** posts created by the agent are marked AI-generated.
- **Transport / integrations:** Streamable HTTP; remote MCP servers for agents.
- **Licensing:** Enterprise-gated HTTP endpoint and write tools. This is the
  main reason a standalone community implementation is useful for a
  self-hosted server without an Enterprise license.

## Comparison

| Project | Stack / License | Tools | Auth | Transports | Safety posture | Standout ideas |
| --- | --- | --- | --- | --- | --- | --- |
| BryanBerger98/mattermost-mcp | Node/TS, MIT | 34 | PAT, password+MFA, OAuth2 PKCE, SSO cookie | stdio | Read-only mode, destructive confirm + env gate, ID allowlists, length limit | CLI credential manager, 401 refresh, retries/backoff, verbatim errors |
| maruTA-bis5/mmmcp | Node, MIT | 19 | PAT, password | stdio | Writes only when writable | ID-or-slug lookup, 2–7 user group DMs, download hygiene, user search filters |
| kakehashi-inc/mcp-server-mattermost | Node, MIT | n/a | token | stdio, HTTP stream, SSE | n/a | Default team/channel, cross-channel search |
| iamr8/Mattermost-MCP | .NET, PolyForm Noncommercial | n/a | token | stdio | Read-only default, HTTPS required, mention refusal, write rate limit, no emails | `team`, `team/channel`, `@user`, `*` allowlist grammar |
| cloud-ru-tech/mcp-server-mattermost | Python/FastMCP, MIT | 39 | static token, per-request bearer, OAuth proxy + DCR | stdio, HTTP | Configurable token modes | `/health`, DNS-rebinding protection, TLS/CA options, unread/since, bookmarks, rich attachments |
| StApZzZ/mattermost-mcp | Python PEP 723, MIT | n/a | cookie / password + MFA | stdio, Streamable HTTP + bearer | Download size limit, upload dir allowlist | "Whose turn to reply" digest, single-file deployment |
| toffguy77/mattermost-mcp | Python/uv, MIT | n/a | env/cookie/session/keychain, cookie+CSRF writes | stdio | Read-only default, writes unregistered, never admin/delete | Badge-matching unreads, muted handling, metadata cache, MCP annotations, idempotent reactions |
| neprel/mattermost-boards-mcp | Node, Apache-2.0 | 32 (Boards) | Mattermost auth | stdio, HTTP | Scopes, denyTools, readOnly, bearer-only shared HTTP | Self-correcting errors, `where` filters, polling instead of blocking waits, fake server enforcing rules |
| karti-ai/mattermost-mcp-server | Go, Apache-2.0 | 27 (14 read with flag) | bot token + PAT | stdio | `--read-only` flag | Single native binary, go install, dual token idea |
| Official Mattermost MCP | Embedded (Enterprise) | 121+ (~172) | OAuth 2.0 + DCR, PAT | Streamable HTTP | Read-only vs state-changing classification, user permissions, audit log | Dynamic tool loading, AI-generated marker, remote MCP servers |
| **mattermost-mcp (this repo)** | **Go, MIT** | **50 (26 read / 20 write / 4 destructive)** | **PAT/bot bearer, password + MFA with 401 refresh, cookie + CSRF, saved 0600 config** | **stdio, Streamable HTTP + bearer, `/health`** | **Read-only default, destructive double gate + `confirm`, full allowlist grammar, mentions, length, rate limit, email redaction** | **Union of the strongest guardrails and ergonomics from the catalog** |

## What this implementation adopted

| Idea | Source(s) | How it is implemented here |
| --- | --- | --- |
| CLI with `serve` (default), `login`, `status`, `logout`, `version`, `--help` | BryanBerger98, karti-ai | `cmd/mattermost-mcp`; `serve` is also the default when the binary is exec'd with no subcommand. |
| Credential file mode `0600` in XDG config dir, flags > env > saved config | BryanBerger98, toffguy77 | `internal/config`; directories are `0700`; files with looser permissions are rejected instead of silently trusted. |
| PAT/bot bearer token, password + MFA login, cookie + CSRF | BryanBerger98, maruTA-bis5, cloud-ru, StApZzZ, toffguy77 | `internal/mm`; login captures the `Token` header; mutating cookie requests send `X-CSRF-Token` and are refused locally if CSRF is missing. |
| Single-flight automatic re-login on `401` | BryanBerger98, toffguy77 | `refreshLogin` with generation check under a mutex; concurrent 401s cause one login attempt. |
| Read-only by default with write tools unregistered | toffguy77, maruTA-bis5, iamr8, karti-ai | `App.visible` gates registration; handlers also call `Guard.CheckWrite`. |
| Destructive env gate + per-call `confirm: true` | BryanBerger98 | Destructive tools need writes + `MATTERMOST_ALLOW_DESTRUCTIVE=1`; schema requires `confirm` (must be `true`) and handlers call `Guard.CheckDestructive`. |
| Allowlist grammar `team`, `team/channel`, `@user`, `*` plus ID lists | iamr8, BryanBerger98 | `internal/policy`; enforced on channel, team, post, file, bookmark, DM, search, and mention paths. Existing DM channel IDs are honored for DM reads/writes. |
| Refuse `@all`, `@channel`, `@here`; max message length in code points; 20 writes / 10 min | iamr8, BryanBerger98 | `Guard.ValidateMessage`, `Guard.ValidateAttachments`, `Guard.RecordWrite`; rate limit also covers reactions, status, uploads, bookmarks, and reads that mutate read state. |
| Never expose emails | iamr8 | `Guard.UserView` strips `email` unless `MATTERMOST_SHOW_EMAILS=1`. |
| ID wins over slug/name; `@` stripped; helpful not-found errors | maruTA-bis5, neprel | `resolveTeam`/`resolveChannel`/`resolveUser`; unknown channel/team errors list accessible choices, bounded and allowlist-filtered. |
| Group DM with 2–7 distinct users via IDs/usernames | maruTA-bis5 | `send_group_message` resolves, dedupes, rejects self, adds current user to the API call (3–8 IDs total). |
| Safe download filenames, never overwrite, numeric suffix, 255-byte trimming, reserved names, partial cleanup | maruTA-bis5, StApZzZ | `internal/fsutil`; downloads are confined to `MATTERMOST_DOWNLOADS_DIR`; uploads can be limited with `MATTERMOST_UPLOAD_DIRS`. |
| Unread digest, badge-style muted handling, mentions even from muted channels | toffguy77, StApZzZ | `list_channels`, `get_unreads`, `get_mentions`; `mark_unread == "mention"` is treated as muted; `get_mentions` includes muted channels. |
| Channel metadata TTL cache and parallel per-team fetch | toffguy77 | `internal/mm` TTL cache for channels/teams/users; `gatherMyChannels`, unread and mention scans use bounded concurrency. |
| Mattermost search syntax plus channel scoping and skip-muted | toffguy77, kakehashi-inc | `search_posts` appends `in:<channel>` for channel filters and post-filters results by channel ID, allowlist, and mute state. |
| Own-post-only editing and idempotent reaction removal | toffguy77 | `edit_post` verifies `post.user_id == me.id`; `remove_reaction` treats `404` as `already_absent: true` without error. |
| MCP annotations on every tool | toffguy77 | All 50 tools carry `readOnlyHint`, `destructiveHint`, `idempotentHint`, and `openWorldHint` explicitly; `download_file` truthfully reports `readOnlyHint: false`. |
| Retries with backoff + jitter, honor `Retry-After`, timeouts, TLS extras, pool tuning, proxy env | BryanBerger98, cloud-ru | `internal/mm` HTTP client; `MATTERMOST_VERIFY_SSL`, `--insecure`, `MATTERMOST_EXTRA_CA_CERTS`, `MATTERMOST_TIMEOUT`, `MATTERMOST_MAX_RETRIES`, `http.ProxyFromEnvironment`. |
| Streamable HTTP with `/health`, bearer protection, allowed path | cloud-ru, StApZzZ, neprel | `cmd/mattermost-mcp`; constant-time bearer compare, refusal to bind non-loopback without token, SDK DNS-rebinding protection, JSON `/health`. |
| Bookmark tools with graceful passthrough errors for license/edition issues | cloud-ru | Five bookmark tools; Mattermost API errors remain verbatim and gain a short Entry+ hint when unsupported. |
| Single native Go binary, `go install`, prebuilt releases | karti-ai | Go 1.25, `CGO_ENABLED=0` CI cross-builds for `linux/amd64` and `linux/arm64`. |
| Offline fake-server tests | neprel, others | `internal/mmtest` implements a stateful fake Mattermost REST API; unit and MCP integration tests never touch the network. |

## Deliberately not adopted (for now)

- **OAuth2 authorization-code + PKCE, MCP OAuth proxy/DCR, browser SSO cookie capture, Firefox cookie import, OS keychain.** These add significant surface area and are unnecessary for a bot token or PAT. The existing token/password/cookie modes cover local and remote use.
- **Boards plugin tools (32 tools).** Boards is a separate plugin API; channel bookmarks cover lightweight link/file bookmarks, and a future optional toolset can be added without changing the core.
- **Rich attachment builder UI and unread "whose turn" heuristics.** Attachments can be passed through as JSON, but the server does not construct them. `get_unreads`/`get_mentions` return counts and posts rather than reply-turn inference.
- **Dynamic tool loading (`search_tools`/`load_tool`) and AI-generated markers.** The toolset is intentionally compact (50 tools, 26 in read-only mode). Marking posts as AI-generated would require non-standard props and is left to callers.
- **Admin, team-management, user-management, and delete-channel actions.** The server never exposes user/team/role administration. It also does not delete channels; `archive_channel` is the only channel lifecycle mutation and is destructive-gated.
- **Read-only POST blocking at the HTTP layer.** Guardrails are enforced at tool registration and handler level. Read tools that use Mattermost `POST` search endpoints or the idempotent direct-channel lookup remain available in read-only mode; every mutating tool is blocked.
- **Blocking waits / websocket subscriptions.** `get_mentions` scans on demand; agents can poll cheaply. No long-lived websocket connection is kept.
- **Basic auth in URLs, HTTP for public hosts by default, or admin tokens in saved files.** URL credentials are rejected; HTTPS is required for remote hosts; config files are `0600` and checked on load.

## Tool count

| Visibility | Tools |
| --- | --- |
| Default / read-only | 26 |
| Writes enabled (`MATTERMOST_ENABLE_WRITE=1`, `MATTERMOST_READ_ONLY=false`, `--read-only=false`, or `--enable-write`) | 46 |
| Fully enabled (`MATTERMOST_ALLOW_DESTRUCTIVE=1` or `--allow-destructive` with writes) | 50 |
