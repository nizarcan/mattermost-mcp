# mattermost-mcp

A standalone [Model Context Protocol](https://modelcontextprotocol.io) server for self-hosted Mattermost, written in Go, with read-only defaults and no Enterprise license requirement.

- **50 tools:** 26 read, 20 non-destructive write, 4 destructive. Only tools allowed by configuration are registered.
- **Read-only by default:** writes require an explicit opt-in; destructive tools require a second opt-in and `confirm: true` per call.
- **Guardrails:** channel/team/DM allowlists, `@all`/`@channel`/`@here` refusal, Unicode code-point message limit, shared write rate limit, email redaction, own-post-only editing.
- **Auth:** bot/PAT bearer token, username/password (+ MFA) with single-flight `401` re-login, or cookie + CSRF. Saved credentials use mode `0600`.
- **Transports:** stdio (default) and Streamable HTTP with `/health`, base-path mounting, static bearer auth, and an embedded OAuth 2.1 authorization server (PKCE, dynamic client registration).
- **Packaging:** static Go binary; multi-stage `Dockerfile` builds a distroless non-root image for `linux/amd64` and `linux/arm64`.

## Installation

Requires Go 1.25+.

```bash
make build                      # -> bin/mattermost-mcp
make install                    # -> $(go env GOPATH)/bin/mattermost-mcp (or GOBIN)
go install github.com/nizarcan/mattermost-mcp/cmd/mattermost-mcp@latest
```

## Quick start

```bash
export MATTERMOST_URL="https://mattermost.example.com"
export MATTERMOST_TOKEN="<your-bot-or-personal-access-token>"

mattermost-mcp status    # validate config, print redacted summary
mattermost-mcp serve     # stdio server; `mattermost-mcp` with no args also serves
```

The account only sees channels it is a member of. Everything is read-only unless writes are enabled. To save credentials for clients that do not pass env vars:

```bash
mattermost-mcp login --url https://mattermost.example.com --token "$MATTERMOST_TOKEN"
printf '%s' "$MATTERMOST_PASSWORD" | mattermost-mcp login --url https://mattermost.example.com \
  --username me@example.com --password-stdin
mattermost-mcp login --url https://mattermost.example.com --cookie "MMAUTHTOKEN=$MMAUTHTOKEN; MMCSRF=$MMCSRF"
mattermost-mcp logout    # revoke session when applicable and delete saved config
```

Saved config: `$XDG_CONFIG_HOME/mattermost-mcp/config.json` or `~/.config/mattermost-mcp/config.json` (override with `--config` or `MATTERMOST_CONFIG`). Files with group/other permissions are refused.

## Documentation

| Page | Summary |
| --- | --- |
| [Configuration](docs/configuration.md) | CLI commands, serve flags, precedence, saved config. |
| [Environment variables](docs/environment.md) | Full environment variable reference with defaults. |
| [Authentication](docs/authentication.md) | Token, password (+ MFA), and cookie modes; login and session refresh. |
| [Safety and guardrails](docs/safety.md) | Tool visibility, allowlists, message limits, rate limit, privacy. |
| [Transports](docs/transports.md) | stdio and Streamable HTTP setup, endpoints, and auth. |
| [OAuth 2.1](docs/oauth.md) | Embedded OAuth server, endpoints, flow, and redirect URIs. |
| [Local clients](docs/clients.md) | OpenCode, Claude Desktop, and generic stdio configs. |
| [Remote clients](docs/clients-remote.md) | ChatGPT, Claude Code, Claude.ai, and OpenCode remote setup. |
| [Tool catalog](docs/tools.md) | Naming conventions, server, channel, user, and bookmark tools. |
| [Message tools](docs/tools-messages.md) | Posts, threads, reactions, DMs, and mentions. |
| [File tools](docs/tools-files.md) | Upload/download tools and file handling rules. |
| [Deployment](docs/deployment.md) | Container image, Docker run, and Kubernetes example. |
| [Development](docs/development.md) | Make targets, test strategy, CI, and repository layout. |

## License

MIT, see [LICENSE](LICENSE). Copyright (c) 2026 Nizar Can.
