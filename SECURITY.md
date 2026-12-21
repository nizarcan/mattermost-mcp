# Security Policy

## Reporting a vulnerability

Please report security issues privately through GitHub's private vulnerability
reporting at <https://github.com/nizarcan/mattermost-mcp/security/advisories/new>
instead of opening a public issue. Include the affected version, a description
of the impact, and reproduction steps. Please do not include real Mattermost
tokens or message contents in reports.

## Design and default posture

- **Read-only by default.** Write tools are not registered on the MCP server
  and are not listed by `tools/list` unless writes are enabled explicitly
  (`MATTERMOST_ENABLE_WRITE=1`, `MATTERMOST_READ_ONLY=false`, or
  `--read-only=false`). `--read-only` always forces read-only mode.
- **Destructive operations are double-gated.** `delete_post`, `archive_channel`,
  `remove_member`, and `delete_bookmark` require both writes and destructive
  mode (`MATTERMOST_ALLOW_DESTRUCTIVE=1` or `--allow-destructive`), plus the
  per-call argument `confirm: true`. Even when the tools are registered,
  handlers re-check writes, destructive mode, and confirmation.
- **Layered allowlists.** `MATTERMOST_ALLOWLIST` supports the grammar
  `team`, `team/channel`, `@username`, and `*`; `MATTERMOST_TEAM_ALLOWLIST`
  and `MATTERMOST_CHANNEL_ALLOWLIST` accept comma-separated IDs. Checks are
  applied after resolving target resources and fail closed, including when
  message-scoped tools must resolve a post's channel. Unknown-channel errors
  only enumerate channels that are inside the allowlist.
- **Message guardrails.** Messages (and serialized attachments) containing
  `@all`, `@channel`, or `@here` are refused. Message length is capped in
  Unicode code points. `edit_post` refuses posts authored by other users.
- **Rate limiting.** Mutating tools share a sliding-window limit
  (`MATTERMOST_WRITE_LIMIT`, default 20 writes per 10 minutes) that is enforced
  server-side and is not consumed by denied validation calls.
- **Email redaction.** User email addresses are omitted from all tool outputs
  unless `MATTERMOST_SHOW_EMAILS=1`.
- **Credential storage.** `mattermost-mcp login` writes credentials atomically
  with file mode `0600` inside a `0700` directory under
  `$XDG_CONFIG_HOME/mattermost-mcp/` (or `~/.config/mattermost-mcp/`). Saved
  files with group/other permissions are rejected until fixed with `chmod 600`.
  `status` and logs never print tokens, passwords, cookies, or CSRF values.
- **TLS and HTTP.** HTTPS is required for non-local hosts. Plain HTTP is only
  accepted for localhost/private hosts or with an explicit `--insecure`,
  `--allow-http`, or `MATTERMOST_ALLOW_HTTP=1`. Certificate verification is on
  by default and can be augmented with `MATTERMOST_EXTRA_CA_CERTS`.
- **HTTP transport.** The Streamable HTTP endpoint binds `127.0.0.1` by default.
  Binding to a non-loopback host without `MATTERMOST_MCP_TOKEN` is refused.
  When the token is set, every request to the MCP path requires
  `Authorization: Bearer <token>` compared in constant time. `/health` exposes
  only status, version, and guardrail booleans. The endpoint runs behind the
  MCP Go SDK's DNS-rebinding protection.
- **Files.** Downloads are confined to `MATTERMOST_DOWNLOADS_DIR`, use
  sanitized portable filenames, never overwrite existing files (numeric
  suffixes), shorten long UTF-8 names safely, and remove partial files on
  failure. Uploads are restricted to `MATTERMOST_UPLOAD_DIRS` when configured,
  with symlink-resolved containment checks.

## Known trade-offs

- Saved password-mode configs include the username, password, and current
  session token so the server can re-authenticate on `401` after a restart.
  MFA tokens are never saved. Prefer a bot/PAT token or cookie auth if you do
  not want the password at rest, or keep the file on an encrypted home.
- `download_file` writes a new local file under the downloads directory and is
  therefore annotated `readOnlyHint: false` even though it is available in
  read-only mode and does not mutate Mattermost.
- `get_direct_messages`, `create_dm`, and `send_dm` may call
  `POST /api/v4/channels/direct` when they need to resolve a DM channel. This
  is Mattermost's idempotent lookup-or-create endpoint, and allowlist
  pre-checks still run before the call.
- HTTP retries cover 429, 5xx, and network errors for all methods, including
  `POST /api/v4/posts`. If a response is lost after Mattermost committed a
  post, a retry could create a duplicate; use a lower `MATTERMOST_MAX_RETRIES`
  if this matters for your deployment.
- Bot tokens and PATs are bound by the permissions and channel memberships of
  the underlying Mattermost account. A bot that is not a member of a private
  channel cannot read it; add the bot to the channel or use an appropriate
  user token.
