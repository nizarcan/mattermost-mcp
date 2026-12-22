# Local MCP client configuration

Ready-to-copy files live in [`examples/`](../examples/). Replace the binary path if `mattermost-mcp` is not on the client's `PATH`. Remote HTTP/OAuth clients are covered in [clients-remote.md](clients-remote.md).

## OpenCode (`~/.config/opencode/opencode.json`)

Merge the `mattermost` entry into `mcp.servers`. OpenCode substitutes `{env:MATTERMOST_TOKEN}` from its own environment, so export the token there and never commit a real token.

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

To enable writes, set `"MATTERMOST_READ_ONLY": "false"`; add `"MATTERMOST_ALLOW_DESTRUCTIVE": "1"` only if destructive tools are required. See [`examples/opencode.json`](../examples/opencode.json).

## Claude Desktop

Edit `claude_desktop_config.json` (`~/Library/Application Support/Claude/` on macOS, `~/.config/Claude/` on Linux) and merge:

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

Claude Desktop does not expand `{env:...}` here; use a local wrapper or saved `login` config if you do not want the token literal in the client config. See [`examples/claude/claude_desktop_config.json`](../examples/claude/claude_desktop_config.json).

## Generic stdio

See [`examples/generic-mcp.json`](../examples/generic-mcp.json). Minimal env is `MATTERMOST_URL` plus one credential source (`MATTERMOST_TOKEN`, or `MATTERMOST_COOKIE` + `MATTERMOST_CSRF`, or `MATTERMOST_USERNAME` + `MATTERMOST_PASSWORD`), or nothing when you have run `mattermost-mcp login`.
