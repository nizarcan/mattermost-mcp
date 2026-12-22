# Tool catalog

Naming and resolution conventions:

- **Teams:** `team_id` or `team_name`; an explicit ID wins. The default team ID is used when a team is needed for name-only channel resolution.
- **Channels:** `channel_id` or `channel_name` (+ `team_id`/`team_name`). With no team, the default team is tried; otherwise a unique name match across your channels is used. Ambiguous names return matching `team/channel` options.
- **Users:** `user_id` or `username` (leading `@` stripped); an explicit ID wins.
- **Posts:** `post_id`; thread root is derived automatically.
- **Pagination:** list tools default to `limit: 50`, cap at 200, and report `count`, `total`/`has_more`, `truncated`, and `limit_capped` where relevant. `get_mentions` defaults to 20 (max 200).
- Output is compact JSON in text content and `structuredContent`.

All parameters for each tool are published in its MCP input schema. Message tools are in [tools-messages.md](tools-messages.md); file tools are in [tools-files.md](tools-files.md).

## Server and teams

| Tool | Class | Idempotent | What it does |
| --- | --- | --- | --- |
| `get_me` | read | yes | Authenticated user (sanitized), teams, server URL, auth mode, write/destructive state. |
| `get_server_info` | read | yes | Server URL, `/system/ping` result, server version/build from client config (best effort). |
| `list_teams` | read | yes | Teams you belong to, allowlist-filtered; `limit`, `offset`. |
| `get_team` | read | yes | Team by ID or slug. |
| `get_team_members` | read | yes | Team members with `page`/`limit`. |

## Channels

| Tool | Class | Idempotent | What it does |
| --- | --- | --- | --- |
| `list_channels` | read | yes | Your channels with unread/mention counts, mute state, sidebar category, DM/group channels. Filters: `team_id`/`team_name`, `only_unread`, `include_dms` (default true), `muted`, `limit`/`offset`. |
| `list_public_channels` | read | yes | Public channels in a team; allowlist-filtered; `page`/`limit`. |
| `get_channel` | read | yes | Channel metadata including display name, header, and purpose. |
| `get_channel_members` | read | yes | Channel members with `page`/`limit`. |
| `get_unreads` | read | yes | Channels with unread/mention counts; `skip_muted` defaults true, `limit`. |
| `create_channel` | write | no | Create public (`O`, default) or private (`P`) channel. Requires team-level allowlist access. |
| `join_channel` | write | yes | Add your own membership to a channel. |
| `leave_channel` | write | yes | Remove your own membership. |
| `add_member` | write | yes | Add a user to a channel. |
| `archive_channel` | destructive | yes | Archive a channel; requires `confirm: true`. |
| `remove_member` | destructive | yes | Remove a user from a channel; requires `confirm: true`. |
| `mark_channel_read` | write | yes | Mark a channel read via `/channels/members/{me}/mark_read`. |
| `create_dm` | write | yes | Create or fetch the DM channel with a user. |

## Users

| Tool | Class | Idempotent | What it does |
| --- | --- | --- | --- |
| `get_user` | read | yes | User by ID or username; email redacted unless enabled. |
| `search_users` | read | yes | Search with `term` and optional `team_id`/`team_name`, `not_in_team_name`, `not_in_team_id`, `in_channel_name`, `in_channel_id`, `limit`. |
| `get_user_status` | read | yes | Presence: online, away, dnd, offline. |
| `set_status` | write | yes | Set your presence (`online`/`away`/`dnd`/`offline`), optional `dnd_end_time`. |
| `set_custom_status` | write | yes | Set your custom status `emoji` + `text`, optional `duration`/`expires_at`. |

## Bookmarks (Mattermost Entry+)

| Tool | Class | Idempotent | What it does |
| --- | --- | --- | --- |
| `list_bookmarks` | read | yes | Channel bookmarks, optional `bookmarks_since` epoch ms. |
| `create_bookmark` | write | no | Create a `link` (requires `link_url`) or `file` (requires `file_id`) bookmark. |
| `update_bookmark` | write | yes | Update any of `display_name`, `link_url`, `file_id`, `image_url`, `emoji`. |
| `update_bookmark_sort_order` | write | yes | Set a bookmark's integer `sort_order`. |
| `delete_bookmark` | destructive | yes | Delete a bookmark; requires `confirm: true`. |

Unsupported or license-gated bookmark endpoints return the original Mattermost error verbatim with an added hint; they never crash the server.
