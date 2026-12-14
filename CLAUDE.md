# Guidelines for AI Coding Agents

Use context7 when working on this project to get the required knowledge about the libraries and dependencies used here. Do not use your own knowledge of these dependencies, it is outdated.

## What This Is

Deckel is a beverage tab management system for the K4 Bar. Members order drinks, view transactions, and export data. Admins manage the menu, users, transactions, and settings. Built with Go, PostgreSQL, HTMX, and DaisyUI. Authentication is handled externally via oauth2-proxy forwarded headers (`X-Forwarded-Email`, `X-Forwarded-Groups`, `X-Forwarded-Access-Token`).

## Build & Run Commands

```sh
# Full stack (app + Postgres + oauth2-proxy)
docker compose up --build

# Build and run locally (Go 1.27; requires DECKEL_DATABASE_URL and a running Postgres; dev mode needs no proxy secret)
go build -o deckel ./cmd/server && DECKEL_DEV_MODE=true DECKEL_DATABASE_URL="postgres://deckel:deckel@localhost:5432/deckel?sslmode=disable" ./deckel

# Build CSS (requires Node.js, one-time: npm install). Templates and static
# assets are embedded in the binary, so rebuild after changing them.
make css

# Unit + integration tests (DB-backed tests are skipped unless DECKEL_TEST_DATABASE_URL is set)
make test

# Rebuild only the app container (force no-cache if templates changed)
podman build --no-cache -t deckel_app . && docker compose up -d --force-recreate app
```

Run `make test` for Go tests, `make e2e` for end-to-end tests (see E2E Tests section below). `make lint` / `make vuln` run golangci-lint / govulncheck if installed.

## Architecture

Server-rendered Go app. Handlers return errors, a central `Wrap()` function maps them to HTTP responses. Store methods accept a `DBTX` interface so they work with both the connection pool and transactions. Templates are HTMX-driven with OOB swaps for partial updates. Explore the codebase to understand specifics — the layout is conventional:

- `cmd/server/` — entrypoint, routing
- `internal/handler/` — HTTP handlers
- `internal/store/` — database queries
- `internal/render/` — template rendering
- `internal/auth/` — authentication middleware (proxy secret, OIDC subject identity)
- `internal/middleware/` — middleware chain (CSRF, security headers incl. CSP)
- `internal/ledger/` — all balance-changing operations (orders, deposits, cancellations, kiosk PIN); one place for spending-limit, idempotency and undo rules
- `internal/money/` — strict amount parsing/formatting (rejects `inf`, exponents, ambiguous `1.000`)
- `internal/jobs/` — background scheduler (auto-anonymization, reminders, monthly statements); runs once per period, guarded by `job_runs` and an advisory lock
- `internal/testdb/` — Postgres helper for Go integration tests (`DECKEL_TEST_DATABASE_URL`; tests skip when unset)
- `migrations/` — Goose migrations (embedded, auto-applied at startup)
- `templates/` — HTML templates (`layouts/`, `pages/`, `partials/`, `components/`)
- `static/` — CSS and assets

`templates/` and `static/` are embedded into the binary (`assets.go`); the env vars below only override them from disk (dev hot-reload).

All monetary values are stored as cents (bigint) and rendered as `1,50 €` (U+00A0 before the euro sign). Items use soft-delete (`deleted_at`). Bookings (orders, deposits, custom transactions) carry an `idempotency_key` hidden field so a replayed submit books once; the spending limit is checked under the user row lock and allows landing exactly on the limit.

### Frontend contract

- **No inline JS** and no inline event handlers: the CSP is `script-src 'self'`. Behaviour lives in `static/js/app.js` and is wired with `data-*` attributes (`data-close-modal`, `data-close-on-success`, `data-action`, `data-qty-*`, ...). Never add `onclick=` or `<script>` blocks to templates.
- **Modals** are native `<dialog>` elements rendered into `#modal` with a real `<form>` (Enter submits, `required`/`pattern` give client-side validation).
- **HX-Trigger events** (see `internal/handler/trigger.go`): `deckel:closeModal` closes the open dialog, `deckel:balanceChanged` refreshes `#header-stats`.
- **Error contract**: handlers return typed errors (`ValidationError` 400, `ForbiddenError` 403, `NotFoundError` 404, `ledger.Error` 400/403/404/409). For HTMX requests `Wrap()` answers with the error status, `HX-Reswap: none` and an OOB error toast, so the page and open dialog stay untouched; non-HTMX requests get the error page.

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| DECKEL_DATABASE_URL | (required) | Postgres connection string |
| DECKEL_LISTEN_ADDR | :8080 | Server bind address |
| DECKEL_DEV_MODE | false | Enables template hot-reload, disables cache headers |
| DECKEL_ADMIN_GROUP | admin | Group name that grants admin access |
| DECKEL_KIOSK_GROUP | kiosk | Group name that grants kiosk access |
| DECKEL_STATIC_DIR | (empty = embedded) | Serve static assets from this directory instead of the embedded copy |
| DECKEL_TEMPLATE_DIR | (empty = embedded) | Load templates from this directory instead of the embedded copy |
| DECKEL_ORGANIZATION | K4-Bar | Organization name shown in navbar and page title |
| DECKEL_APP_NAME | Deckel | App name shown in page title |
| DECKEL_TRUSTED_PROXY_SECRET | (required outside dev) | Requests must carry a matching X-Proxy-Auth header, otherwise 401 (defense against direct backend access forging identity headers). The app refuses to start without it unless `DECKEL_DEV_MODE=true` or `DECKEL_ALLOW_NO_PROXY_SECRET=true` |
| DECKEL_ALLOW_NO_PROXY_SECRET | false | Explicit opt-out of the proxy secret for setups that isolate the app by other means (private network) |
| DECKEL_CSRF_SECRET | (empty) | If set, used as the CSRF signing secret so tokens survive restarts and are shared across replicas; if empty, a random per-process secret is generated (invalidates open tabs on restart) |
| DECKEL_INSECURE_COOKIES | false | Sends the CSRF cookie without the Secure flag. Only for previews served over plain HTTP (browsers drop Secure cookies on http:// origins other than localhost); never in production |

## Pitfalls

- **OOB swap with `<tr>`**: Browsers strip `<tr>` tags when parsed inside a `<div>` (which HTMX uses for OOB responses). Never use `hx-swap-oob` on table rows. Instead, return the `<tr>` as the primary response and use `hx-target="#row-id"` + `hx-swap="outerHTML"` on the triggering element. See `confirm_toggle_modal.html` and `ToggleActive` handler for the correct pattern.
- **CSRF token**: The token is injected into all HTMX requests via `htmx:configRequest` in `static/js/app.js` (read from the `csrf-token` meta tag). Every state-changing endpoint must be behind the CSRF middleware chain.
- **Middleware composition**: Right-to-left — first argument is outermost. Two chains exist (`base` and `withCSRF`). Admin routes add `RequireAdmin` on top. Read `internal/middleware/chain.go` before changing the chain.

## E2E Tests

Playwright e2e tests live in `e2e/`, which is a self-contained directory with its own `package.json` and `playwright.config.ts`. Run `make e2e` to spin up the full Docker test stack (Postgres, Keycloak, oauth2-proxy, coverage-instrumented app), execute tests, and collect Go coverage. `make e2e-up` / `make e2e-down` manage the stack independently. Install test deps with `cd e2e && npm install && npx playwright install --with-deps chromium`. Auth storage state is saved per role in `e2e/.auth/` — the `setup` project drives the real Keycloak login flow. Tests run sequentially against shared DB state. Use cases in `docs/use-cases.md` are the source for test scenarios. Shared helpers live in `e2e/helpers.ts`; seeded users in `test/seed.sql` must set `given_name`/`family_name` and be `is_active=false` unless a spec needs them active (active users change the rank totals asserted by `rank-exclusion.spec.ts`; specs activate and re-deactivate them through the admin UI). Specs restore settings and balances they change. Scope menu locators to `#menu-categories` because favourites and "Zuletzt bestellt" repeat item rows.

## Node.js Policy

This is a Go project. Node.js is used only as a build tool — the root `package.json` exists solely to download the Tailwind CLI and DaisyUI for CSS generation (`make css`). Do not add application dependencies, scripts, metadata (description, license, author), or test tooling to the root `package.json`. Build tasks go in the `Makefile`, not in npm scripts. The `e2e/` directory has its own isolated `package.json` for Playwright.

## Use Cases (`docs/use-cases.md`)

Concise acceptance-level use cases used to derive e2e tests. Schema:

```markdown
## <Concern>
- <Name>: <Akteur> does <Interaktion>. <Akzeptanzkriterium>.
```

When adding or changing user-facing behaviour (new route, new UI interaction, changed business rule), update the use cases file to match. Keep entries short — one sentence for the interaction, one for the expected outcome. Do not duplicate, reorder, or reformat existing entries.
