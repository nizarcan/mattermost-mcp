# Development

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

Tests are fully offline: `internal/mmtest` is a stateful fake Mattermost REST server enforcing bearer/cookie/CSRF auth, exact paths, and guardrails. Integration tests cover in-memory MCP sessions, a built binary over stdio, the Streamable HTTP transport with bearer auth and `/health`, base-path/well-known routing, the full OAuth 2.1 flow (DCR, login page, PKCE exchange, refresh, replay rejection, 401 `WWW-Authenticate`), and OAuth with the built binary. CI (`.github/workflows/ci.yml`) runs vet, race tests, a native build, and static `linux/amd64` and `linux/arm64` cross-builds. `.github/workflows/release.yaml` publishes the multi-arch image to GHCR on `v*` tags.

## Repository layout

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
| `docs/` | Configuration, safety, transports, OAuth, tool catalog, and deployment pages. |
