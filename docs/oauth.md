# OAuth 2.1 for remote MCP clients

With `MATTERMOST_OAUTH_ENABLED=1` or `--oauth-enabled`, the HTTP transport embeds a self-contained OAuth 2.1 authorization server implemented with the Go standard library. Remote clients dynamically register, open a browser login page, and receive short-lived bearer access tokens plus refresh tokens after PKCE verification. No external identity provider is required.

```bash
export MATTERMOST_URL="https://mattermost.example.com"
export MATTERMOST_TOKEN="..."                       # bot/PAT token used toward Mattermost
export MATTERMOST_MCP_BASE_PATH="/mattermost"       # serve MCP at /mattermost and /mattermost/mcp
export MATTERMOST_PUBLIC_URL="https://mcp.example.com/mattermost"
export MATTERMOST_OAUTH_ENABLED="1"
export MATTERMOST_OAUTH_PASSWORD_FILE="/run/secrets/mattermost-oauth-password"
export MATTERMOST_OAUTH_SIGNING_KEY_FILE="/run/secrets/mattermost-oauth-signing-key"  # >= 32 bytes
export MATTERMOST_MCP_TOKEN="$(openssl rand -hex 24)"   # optional static bearer fallback

mattermost-mcp serve --transport http --host 0.0.0.0 --port 8732
```

`MATTERMOST_PUBLIC_URL` is the public base URL of the MCP endpoint (no trailing slash), used as OAuth issuer, token audience, and resource identifier. It is required and validated when OAuth is enabled with HTTP; malformed values fail at startup. `MATTERMOST_OAUTH_PASSWORD` and `MATTERMOST_OAUTH_SIGNING_KEY` can be given directly or via `*_FILE` (env wins over file, trailing newlines are trimmed, signing key must be at least 32 bytes). `MATTERMOST_MCP_TOKEN` is still accepted alongside valid OAuth access tokens. OAuth is disabled by default: without `MATTERMOST_OAUTH_ENABLED=1`, none of the OAuth or metadata routes exist.

## Endpoints

With `<base>` = `MATTERMOST_MCP_BASE_PATH` (empty for root):

| Endpoint | Auth | Purpose |
| --- | --- | --- |
| `<base>`, `<base>/mcp` | Bearer | MCP Streamable HTTP endpoint (canonical and alias; trailing slash accepted). |
| `/health`, `<base>/health` | none | Health JSON including `oauth_enabled` and `base_path`. |
| `<base>/oauth/register` | none | RFC 7591 dynamic client registration (`POST`, public clients only, `token_endpoint_auth_method: "none"`). |
| `<base>/oauth/authorize` | none (password gate on POST) | `GET` validates the request and renders the login page; `POST` verifies password and redirects with `code` + `state`. |
| `<base>/oauth/token` | none | `POST` form-encoded `authorization_code` (PKCE S256 verifier required) and `refresh_token` grants. |
| `/.well-known/oauth-protected-resource<base>`, `<base>/.well-known/oauth-protected-resource`, `/.well-known/oauth-protected-resource` | none | RFC 9728 protected resource metadata. |
| `/.well-known/oauth-authorization-server<base>`, `<base>/.well-known/oauth-authorization-server`, `/.well-known/oauth-authorization-server` | none | RFC 8414 authorization server metadata. |
| `/.well-known/openid-configuration<base>`, `<base>/.well-known/openid-configuration`, `/.well-known/openid-configuration` | none | Alias returning the same JSON as authorization server metadata. |

Keep `<base>` and `/.well-known/*<base>` routed together when behind a proxy. Metadata is also served under the `MATTERMOST_PUBLIC_URL` path suffix when it differs from `<base>`.

## Flow

1. `POST <base>/oauth/register` accepts `redirect_uris` (each must match an allowed pattern), optional `client_name`, `grant_types`, `response_types`, and `scope`. The returned `client_id` is a signed token encoding random client ID, redirect URIs, client name, and issue time; no client secret is issued.
2. `GET <base>/oauth/authorize` requires `response_type=code`, `client_id`, registered `redirect_uri`, `code_challenge` (43-128 base64url chars), `code_challenge_method=S256`, optional `state`, `scope` (`mcp` default; `offline_access` also accepted; unknown scopes or missing `mcp` rejected with 400), and optional `resource` (must equal `<MATTERMOST_PUBLIC_URL>` or its trailing-slash form). Validation errors return an HTML 400 and never redirect to an unvalidated URI.
3. The browser login page ("Mattermost MCP") shows client name and redirect host, posts to `<base>/oauth/authorize` with a signed 10-minute request token, and requires `MATTERMOST_OAUTH_PASSWORD` (constant-time compare). Failed logins return 401 and are rate-limited to 10 per IP per minute. Success mints a signed 120-second authorization code and redirects with `code` (and `state` if provided).
4. `POST <base>/oauth/token` with `grant_type=authorization_code` requires `code`, `redirect_uri`, `client_id`, and `code_verifier`; it verifies signature, type, issuer/audience, expiry, client/redirect match, and PKCE `S256` (`base64url(sha256(verifier)) == code_challenge`), then returns `access_token`, `token_type: "Bearer"`, `expires_in`, `refresh_token`, and `scope` with `Cache-Control: no-store` and `Pragma: no-cache`. Codes are single-use via an in-memory replay guard.
5. `grant_type=refresh_token` with `refresh_token` and `client_id` issues a new access token and rotated refresh token. Defaults: access token 3600s (`MATTERMOST_OAUTH_TOKEN_TTL`), refresh token 30 days (`MATTERMOST_OAUTH_REFRESH_TTL`).

## Redirect URI patterns

Built-in patterns (`*` matches any characters including `/`); add comma-separated globs with `MATTERMOST_OAUTH_ALLOWED_REDIRECT_URIS`:

```text
http://localhost:*
http://127.0.0.1:*
https://claude.ai/*
https://chatgpt.com/connector/oauth/*
https://chatgpt.com/connector_platform_oauth_redirect
https://vscode.dev/redirect
https://insiders.vscode.dev/redirect
https://antigravity.google/oauth-callback
https://www.cursor.com/*
cursor://anysphere.cursor-mcp/oauth/*
https://oauth-redirect.googleusercontent.com/r/*
https://grok.com/connectors-oauth-exchange-code/
```

## MCP endpoint authentication and tokens

A request without a valid OAuth access token (or static `MATTERMOST_MCP_TOKEN`) receives `401` with `WWW-Authenticate: Bearer resource_metadata="https://<host>/.well-known/oauth-protected-resource<base>", scope="mcp"`; when an invalid bearer token was supplied, `error="invalid_token"` is appended. Tokens must be type `access`, match issuer/audience, be unexpired, and include the `mcp` scope. The 401 is returned directly as JSON by auth middleware so MCP clients see an unauthenticated request, not an SSE 200.

Tokens are stateless compact JWTs signed with HS256 using `MATTERMOST_OAUTH_SIGNING_KEY`. There is no server-side token storage, so individual tokens cannot be revoked; rotate the signing key to invalidate all access and refresh tokens. Refresh tokens rotate on use, but old refresh tokens remain valid until their own expiry because verification is stateless. Authorization code replay protection is in-memory and clears on restart. The login password is a shared browser gate; store a strong secret in your secret manager.
