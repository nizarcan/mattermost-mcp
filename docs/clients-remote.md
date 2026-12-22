# Remote MCP client configuration

Use the public OAuth-enabled URL (for example `https://mcp.example.com/mattermost`) so the client needs no local binary or Mattermost token. The server must be reachable at that public URL with OAuth enabled; see [oauth.md](oauth.md) and [deployment.md](deployment.md).

- **ChatGPT:** Settings > Connectors > **Add custom MCP server**, enter `https://mcp.example.com/mattermost`. ChatGPT discovers OAuth metadata, registers a client, opens the Mattermost MCP login page, and completes PKCE. Enter the `MATTERMOST_OAUTH_PASSWORD` value on the browser login page.
- **Claude Code:**

  ```bash
  claude mcp add --transport http mattermost https://mcp.example.com/mattermost
  ```

  Run `/mcp` inside Claude Code if it prompts for authentication, then log in with `MATTERMOST_OAUTH_PASSWORD`. For a static token instead, pass `--header "Authorization: Bearer $MATTERMOST_MCP_TOKEN"`.
- **Claude.ai / Claude Desktop custom connector:** add a remote MCP connector with URL `https://mcp.example.com/mattermost` and complete OAuth login in the browser.
- **OpenCode remote config:** add a `remote` server entry next to the local one (see [clients.md](clients.md)); OpenCode supports OAuth 2.1 browser authorization, or you can use a static bearer header with `MATTERMOST_MCP_TOKEN`:

  ```json
  {
    "$schema": "https://opencode.ai/config.json",
    "mcp": {
      "servers": {
        "mattermost-remote": {
          "type": "remote",
          "url": "https://mcp.example.com/mattermost"
        }
      }
    }
  }
  ```

  Complete the browser login with `MATTERMOST_OAUTH_PASSWORD` when prompted. If your OpenCode version does not implement browser OAuth, use the local stdio config or a static bearer header.

For a static-token HTTP client instead of OAuth, see [transports.md](transports.md).
