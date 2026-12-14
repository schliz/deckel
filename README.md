# Deckel

Beverage tab management system for the K4 Bar. Members can order drinks, view their transaction history, and export their data. Admins manage the menu, users, transactions, and settings.

Built with Go, PostgreSQL, HTMX, and DaisyUI. Authentication is handled externally via oauth2-proxy (forwarded headers).

## Quick Start

```sh
cp .env.example .env
docker compose up --build
```

After connecting an OIDC IdP the app is available at `http://localhost:4180`. PostgreSQL starts automatically.

## Deployment and authentication

Upgrading an existing deployment? Read [docs/UPGRADING.md](docs/UPGRADING.md) first.

Deckel does not authenticate users itself. It trusts identity headers set by
[oauth2-proxy](https://oauth2-proxy.github.io/oauth2-proxy/), which is configured through the
alpha config file `deploy/oauth2-proxy/alpha.yml`. The file injects:

| Header | Source |
|--------|--------|
| `X-Forwarded-User` | OIDC subject (`sub`) |
| `X-Forwarded-Email` | `email` claim |
| `X-Forwarded-Groups` | `groups` claim |
| `X-Forwarded-Preferred-Username` | `preferred_username` claim |
| `X-Forwarded-Access-Token` | access token |
| `X-Proxy-Auth` | static shared secret |

`DECKEL_TRUSTED_PROXY_SECRET` must be set in `.env`. docker compose passes the same value to
the app and to oauth2-proxy; the app rejects every request whose `X-Proxy-Auth` header does not
match, so reaching the app container directly (bypassing oauth2-proxy) does not allow forging
identity headers. Never expose port 8080 of the app publicly regardless.
The app refuses to start without the secret unless `DECKEL_DEV_MODE=true` or
`DECKEL_ALLOW_NO_PROXY_SECRET=true` is set. The latter is an explicit opt-out for setups that
isolate the app by other means (for example a private network that only oauth2-proxy can reach).

The `OAUTH2_PROXY_*` variables in `.env` are mapped to `PROXY_*` inside the compose file and
substituted into the alpha config. oauth2-proxy rejects legacy options (`pass-user-headers`,
`provider`, `upstream`, `oidc-*`, ...) when `--alpha-config` is used, so do not set them as
`OAUTH2_PROXY_*` environment variables on that container. Static assets, `sw.js`,
`manifest.json`, `favicon.ico` and `/healthz` skip authentication (anchored, GET only).

The container runs as non-root (distroless nonroot, uid 65532). The production compose service uses a read-only
root filesystem with a tmpfs on `/tmp`.

## Development

> [!TIP]
> While originally written for ai coding agents, the [CLAUDE.md](CLAUDE.md) file provides a brief overview that can be beneficial to human contributors as well.

```sh
# Build CSS (requires Node.js + npm, one-time: npm install)
make css

# Run the Go server (requires DECKEL_DATABASE_URL; DECKEL_DEV_MODE=true skips the proxy secret.
# Without oauth2-proxy, send X-Forwarded-Email/-Groups headers yourself, e.g. with curl.
# Set DECKEL_TEMPLATE_DIR=./templates DECKEL_STATIC_DIR=./static to hot-reload from disk instead
# of the embedded assets.)
go build -o deckel ./cmd/server && DECKEL_DEV_MODE=true DECKEL_DATABASE_URL="postgres://deckel:deckel@localhost:5432/deckel?sslmode=disable" ./deckel

# Unit tests, lint, vulnerability scan (lint/vuln need golangci-lint / govulncheck installed)
make test lint vuln

# Run end to end tests
make e2e
```

For local testing with oauth2-proxy reachable only via HTTP, use the following `docker-compose.override.yml`:

```yaml
services:
  oauth2_proxy:
    ports:
      - "4180:4180"
    environment:
      OAUTH2_PROXY_COOKIE_SECURE: "false"
```

Beer icon used in logo from [https://github.com/cyberalien/RemixIcon/blob/master/License](RemixIcon) licensed under the Apache 2.0 License.
