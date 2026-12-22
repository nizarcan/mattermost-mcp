# Transports

## stdio (default)

```bash
mattermost-mcp serve
# or simply:
mattermost-mcp
```

stdout is reserved for MCP JSON-RPC; all logs go to stderr. Use this for OpenCode, Claude Desktop, and most local MCP clients.

## Streamable HTTP

```bash
export MATTERMOST_URL="https://mattermost.example.com"
export MATTERMOST_TOKEN="..."
export MATTERMOST_MCP_TOKEN="$(openssl rand -hex 24)"   # optional static bearer token

mattermost-mcp serve --transport http --host 127.0.0.1 --port 8732 --path /mcp
```

- MCP endpoint: `<base>` and `<base>/mcp` (Go SDK `StreamableHTTPHandler`). With no base path, `--path` (default `/mcp`) is used; with `--base-path /mattermost`, both `/mattermost` and `/mattermost/mcp` (plus trailing-slash forms) serve the MCP handler.
- Health endpoint (unauthenticated): `GET /health` and `GET <base>/health`.
- When `MATTERMOST_MCP_TOKEN` or `--mcp-token` is set, the MCP endpoint requires `Authorization: Bearer <token>`. Missing or invalid tokens receive `401` with `WWW-Authenticate: Bearer realm="mattermost-mcp"`. Comparison uses SHA-256 plus constant-time compare.
- Binding to a non-loopback host without an MCP bearer token or OAuth is refused at startup. On a loopback bind with neither configured, the server keeps unauthenticated behavior and logs a warning.
- The SDK's localhost/DNS-rebinding protection is active by default. Put TLS (or a private network/tunnel) in front of HTTP for remote use.
- HTTP retries apply to all methods, including post creation. A lost response after server-side commit can cause a duplicate if retried; lower `MATTERMOST_MAX_RETRIES` if this matters.

```bash
curl -s http://127.0.0.1:8732/health
# {"status":"ok","name":"mattermost-mcp","version":"0.1.0","transport":"http",
#  "write_enabled":false,"destructive_enabled":false,"auth_required":true,
#  "oauth_enabled":false,"base_path":""}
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

For browser-based OAuth 2.1 instead of a static token, see [oauth.md](oauth.md). Client configs are in [clients.md](clients.md) and [clients-remote.md](clients-remote.md).
