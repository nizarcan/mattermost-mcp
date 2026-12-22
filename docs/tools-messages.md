# Message tools

Naming, resolution, and pagination conventions are in [tools.md](tools.md).

| Tool | Class | Idempotent | What it does |
| --- | --- | --- | --- |
| `post_message` | write | no | Post to a channel or thread (`root_id`) with optional `file_ids` (max 5), `props`, and `attachments` merged into `props.attachments`. |
| `get_channel_posts` | read | yes | Posts newest first. Supports `limit`, `page`, `per_page`, `since` (RFC3339 string or epoch ms), `before_post_id`, `unread_only`. |
| `get_thread` | read | yes | Full thread for any post ID in it; `limit`. |
| `get_post` | read | yes | Single post. |
| `search_posts` | read | yes | Mattermost search syntax; `team_id`/`team_name` (default team if configured, else all teams); `channel_id`/`channel_name` adds `in:<channel>` and post-filters; `is_or_search`; `skip_muted` default true; `page`/`limit`. |
| `edit_post` | write | yes | Edit your own post only; mentions and length limits apply. |
| `delete_post` | destructive | yes | Delete a post; requires `confirm: true`. |
| `send_dm` | write | no | Send a DM to a user (creates/fetches the DM channel). |
| `send_group_message` | write | no | Message 2-7 distinct other users (`user_ids` and/or `usernames`, deduped, self rejected); current user is added automatically. |
| `pin_post` / `unpin_post` | write | yes | Pin or unpin a post. |
| `get_pinned_posts` | read | yes | Pinned posts in a channel; `limit`. |
| `get_mentions` | read | yes | Unread mentions (default) or mentions `since` (RFC3339/epoch ms) scanning accessible channels, including muted channels. Finds `@yourusername` and channel-wide mention posts. |
| `get_direct_messages` | read | yes | Posts in your DM with a user; `since`, `before_post_id`, `limit`. |
| `add_reaction` | write | yes | Add an emoji reaction (`emoji_name` without colons; colons are stripped). |
| `remove_reaction` | write | yes | Remove your reaction; absent reaction returns `already_absent: true`. |
| `list_reactions` | read | yes | Reactions on a post. |

`get_direct_messages` is read-classified but uses Mattermost's idempotent `POST /channels/direct` when it needs to resolve a DM channel; allowlist pre-checks still happen before that call. `send_dm`, `create_dm`, and `get_direct_messages` may trigger the same lookup.
