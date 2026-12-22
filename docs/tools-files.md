# File tools

File metadata, link, content, and download tools are read-classified except `upload_file`. Naming conventions are in [tools.md](tools.md).

| Tool | Class | Idempotent | What it does |
| --- | --- | --- | --- |
| `upload_file` | write | no | Upload a local regular file (`file_path`, optional `filename`) to a channel; enforces `MATTERMOST_UPLOAD_DIRS`; returns file metadata for use in `post_message` `file_ids`. |
| `get_file_info` | read | yes | File metadata; linked post/channel is allowlist-checked. |
| `get_file_link` | read | yes | Public link (verbatim error if disabled) plus server `download_url`. |
| `get_file_content` | read | yes | File bytes as base64; default cap 8 MiB, `max_bytes` up to `MATTERMOST_MAX_DOWNLOAD_MB`. |
| `download_file` | read (local write; `readOnlyHint: false`) | no | Stream a file into `MATTERMOST_DOWNLOADS_DIR` (or a subdirectory via `destination_dir`); safe unique filename, size cap, partial cleanup. |

## File handling rules

- **Downloads** default to `~/Downloads/mattermost`. `destination_dir` may be relative (resolved inside the downloads root) or absolute, but must remain inside `MATTERMOST_DOWNLOADS_DIR` after symlink resolution.
- Filenames are reduced to a single path component; control characters and Windows-invalid characters are removed/replaced; trailing dots/spaces are stripped; reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `COM1-9`, `LPT1-9`) are prefixed with `_`; long names are trimmed to <=255 UTF-8 bytes preserving the extension. Existing files are never overwritten: `name.ext`, `name (1).ext`, `name (2).ext`, ...
- Downloads exceeding `MATTERMOST_MAX_DOWNLOAD_MB` are refused; a truncated or failed stream removes the partial file.
- **Uploads** accept any readable regular file unless `MATTERMOST_UPLOAD_DIRS` is set; then the symlink-resolved path must be inside one of those directories.
- `download_file` writes only locally, so it is available in read-only mode even though its MCP annotation is `readOnlyHint: false`.
