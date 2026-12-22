# Deployment

## Container image

The multi-stage [`Dockerfile`](../Dockerfile) builds a static (`CGO_ENABLED=0`) binary with `golang:1.25` and copies it into `gcr.io/distroless/static-debian12:nonroot`. It runs as `nonroot:nonroot`, exposes port `8732`, has entrypoint `/usr/local/bin/mattermost-mcp`, and defaults to `serve`. Cross-compilation uses `TARGETOS`/`TARGETARCH`, so `docker buildx build --platform linux/amd64,linux/arm64` works.

```bash
docker build -t mattermost-mcp:0.1.0 .     # or: make docker-build
docker run --rm mattermost-mcp:0.1.0 --version

docker run --rm -p 8732:8732 \
  -e MATTERMOST_URL=https://mattermost.example.com \
  -e MATTERMOST_TOKEN="$MATTERMOST_TOKEN" \
  -e MATTERMOST_MCP_BASE_PATH=/mattermost \
  -e MATTERMOST_PUBLIC_URL=http://localhost:8732/mattermost \
  -e MATTERMOST_OAUTH_ENABLED=1 \
  -e MATTERMOST_OAUTH_PASSWORD="$MATTERMOST_OAUTH_PASSWORD" \
  -e MATTERMOST_OAUTH_SIGNING_KEY="$(openssl rand -hex 32)" \
  mattermost-mcp:0.1.0 serve --transport http --host 0.0.0.0 --port 8732
```

Distroless has no shell and runs as non-root; mount writable volumes for `MATTERMOST_DOWNLOADS_DIR` and upload paths if you use file tools. CA certificates for HTTPS Mattermost servers are included.

## Kubernetes example

Reference settings for `https://mcp.example.com/mattermost`:

```yaml
# Container environment (secrets injected via secret manager / mounted files)
MATTERMOST_URL: https://mattermost.example.com
MATTERMOST_TOKEN: <your Mattermost bot or user token>
MATTERMOST_MCP_BASE_PATH: /mattermost
MATTERMOST_PUBLIC_URL: https://mcp.example.com/mattermost
MATTERMOST_OAUTH_ENABLED: "1"
MATTERMOST_OAUTH_PASSWORD_FILE: /run/secrets/oauth-password
MATTERMOST_OAUTH_SIGNING_KEY_FILE: /run/secrets/oauth-signing-key
MATTERMOST_READ_ONLY: "true"
```

Run the image listening on `0.0.0.0:8732` (the image default command is `serve`; pass `--transport http --host 0.0.0.0`). Route both `/mattermost*` and `/.well-known/*/mattermost*` (for example Traefik path prefix rules) to the service, and probe `/health` or `/mattermost/health` on port `8732`. Keep the signing key and OAuth password in Kubernetes secrets; never bake them into the image or a ConfigMap. The password is what users type on the browser login page during OAuth authorization.
