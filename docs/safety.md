# Safety and guardrails

## Tool visibility

| Mode | Tools registered | How to enable |
| --- | --- | --- |
| Read-only (default) | 26 read tools | Default. `--read-only` forces this even if env enables writes. |
| Read-write | 46 tools (no destructive) | `MATTERMOST_ENABLE_WRITE=1`, `MATTERMOST_READ_ONLY=false`, `--read-only=false`, or `--enable-write`. |
| Full | 50 tools | Writes plus `MATTERMOST_ALLOW_DESTRUCTIVE=1` or `--allow-destructive`. |

Destructive tools (`archive_channel`, `remove_member`, `delete_post`, `delete_bookmark`) are not registered unless both writes and destructive mode are on. Each has a required `confirm` boolean argument (`"must be true to confirm ..."`); `confirm: false` is refused, and handlers re-check all gates even if called directly.

Every tool carries explicit MCP annotations: `readOnlyHint`, `destructiveHint`, `idempotentHint`, and `openWorldHint`. `download_file` is available in read-only mode but reports `readOnlyHint: false` because it creates a new local file.

## Allowlists

With no allowlist entries, access is unrestricted within the authenticated account. Any entry switches to default-deny for that resource class; entries combine additively. `*` grants everything in the account.

| Entry / variable | Grants |
| --- | --- |
| `myteam` | All channels in team slug/ID `myteam`, team metadata, and creating channels in that team. |
| `myteam/general` | Only channel `general` in team `myteam`. Team metadata is visible; creating channels is not allowed. |
| `@alex` | DMs with user `alex`, including creating/opening the DM. Group messages require an `@username` entry (or `*`) for every participant. |
| `*` | Everything: teams, channels, DMs, group messages, and channel creation. |
| `MATTERMOST_TEAM_ALLOWLIST=id1,id2` | All channels in those teams, team metadata, and channel creation there. |
| `MATTERMOST_CHANNEL_ALLOWLIST=id1,id2` | Those channel IDs only (including DM channel IDs). Allowlisted DM channels can be read and messaged by username; new DMs still require `@username` or `*`. |

Enforcement details:

- Channel-scoped tools resolve `channel_id` or `channel_name` (+ team), then check the allowlist. Message-scoped tools (`get_post`, `get_thread`, `edit_post`, `delete_post`, reactions, pins) resolve the post's channel and check it. Files linked to a post or channel are checked the same way.
- `search_posts`, `get_mentions`, `list_channels`, `get_unreads`, `list_public_channels`, and `list_teams` filter out disallowed resources. Group channels are hidden unless the group channel ID is allowlisted or `*` is set.
- Unknown-channel errors list accessible choices only (bounded to 30) and honor the allowlist.
- Reads and writes outside scope fail with `access denied by allowlist: ...` before the target API call. DM creation pre-checks happen before `POST /channels/direct`.

## Messages, rate limit, and privacy

- `@all`, `@channel`, and `@here` (case-insensitive, token boundaries) are refused in `post_message`, `edit_post`, `send_dm`, and `send_group_message`. Serialized attachments are scanned for the same mentions.
- Messages longer than `MATTERMOST_MAX_MESSAGE_LEN` Unicode code points are refused (emoji count as one code point, not bytes); empty or whitespace-only messages are refused.
- `edit_post` verifies the post author equals the authenticated user and refuses otherwise.
- `remove_reaction` is idempotent: `404` for an absent reaction returns `already_absent: true` without error.
- The rate limiter is a server-side sliding window (`MATTERMOST_WRITE_LIMIT` writes per 10 minutes, default 20) applied to every mutating tool, including `mark_channel_read`, status changes, uploads, and bookmarks. Refused validation/policy calls do not consume budget.
- Email addresses are removed from every user output unless `MATTERMOST_SHOW_EMAILS=1`.

## API errors

Mattermost API errors are surfaced verbatim with HTTP status and message, for example `Mattermost API error: HTTP 404 (GET /api/v4/posts/post-x): Post not found`. Bookmark calls add a short hint preserving the original error when the server appears not to support or license channel bookmarks (Entry+ feature).
