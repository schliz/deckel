# Upgrading

## To the 2026-12 hardening release

This release changes how the app trusts oauth2-proxy and how the container
runs. Existing deployments must be adjusted before starting the new image.

### Required changes

1. **Proxy secret.** Generate a secret (`openssl rand -base64 32`) and set
   `DECKEL_TRUSTED_PROXY_SECRET` in `.env`. oauth2-proxy sends it as the
   `X-Proxy-Auth` header and the app answers every request without it with
   401. The app refuses to start without the secret unless
   `DECKEL_DEV_MODE=true` or `DECKEL_ALLOW_NO_PROXY_SECRET=true` (only for
   setups that isolate the app by other means).
2. **oauth2-proxy alpha config.** oauth2-proxy (now v7.15.6) is configured
   through `deploy/oauth2-proxy/alpha.yml`, mounted by `docker-compose.yml`.
   The `.env` variable names stay the same; compose maps them to `PROXY_*`
   container variables because oauth2-proxy rejects legacy `OAUTH2_PROXY_*`
   options next to `--alpha-config`. If you run oauth2-proxy outside this
   compose file, port the header injection from `alpha.yml`: `X-Proxy-Auth`,
   `X-Forwarded-User` (the OIDC subject), `-Email`, `-Groups`,
   `-Preferred-Username`, `-Access-Token`. Do not set `userIDClaim`.
3. **Container image.** The image is distroless and runs as uid 65532 on a
   read-only root filesystem. There is no shell or `wget`; use
   `/deckel healthcheck` for health checks. Templates, static files and
   migrations are embedded in the binary; `DECKEL_STATIC_DIR` and
   `DECKEL_TEMPLATE_DIR` now default to the embedded copies and are only
   needed for development hot reload.

### Database migrations (applied automatically at startup)

| Migration | Change |
|-----------|--------|
| 006 | `users.subject`: users are bound to their OIDC subject on first login after the upgrade |
| 007 | NOT NULL backfill, CHECK constraints, indexes |
| 008 | Stored balance (`users.tx_balance`) maintained by a trigger |
| 009 | Audit log (`audit_events`) |
| 010 | Idempotency keys, menu batch sessions in the database |
| 011 | Automation settings and `job_runs` (all jobs off by default) |
| 012 | Favourites, booking notices, kiosk PIN |
| 013 | Privacy switches (leaderboard visibility, free-text removal on anonymization) |
| 014 | Validates the range checks from 007 on existing rows where possible |

Migration 007 adds its money and settings range checks as `NOT VALID`, so
historic rows cannot block the upgrade. Migration 014 validates every check
whose existing rows already comply. A check that is still violated stays
`NOT VALID` and is logged as a `WARNING` at startup. Find the offending rows:

```sql
SELECT id, user_id, amount, type, created_at FROM transactions WHERE abs(amount) > 100000000;
SELECT id, name, price_barteamer, price_helfer FROM items
 WHERE NOT (price_barteamer > 0 AND price_barteamer <= 10000000)
    OR NOT (price_helfer > 0 AND price_helfer <= 10000000);
```

Book a correcting transaction (or fix the item price) and validate the
constraint, e.g. `ALTER TABLE transactions VALIDATE CONSTRAINT transactions_amount_range;`.

### Behaviour changes users will notice

- A purchase is rejected when it would push the balance past the hard
  spending limit (landing exactly on the limit is allowed). Before, only users
  already at the limit were blocked.
- Amounts are shown as `1,50 €`. Amount inputs accept `12`, `12,50`, `12.50`
  and `1.234,56`; ambiguous input like `1.000` and values such as `inf` are
  rejected.
- Repeated submits of the same booking form book once.
- Reminder mails are sent in the background; the admin gets a toast when the
  run starts and the result is recorded in the audit log.
- New member features: undo after ordering, favourites, "Zuletzt bestellt",
  menu search, notices about bookings made by others, monthly statement,
  optional kiosk PIN.
- New admin features: user search/filter/sort, Barabend bulk deposits, quick
  amounts, audit log viewer, automation (auto-anonymization, scheduled
  reminders, monthly statement mails), kiosk privacy mode, privacy switches.
  All automation and privacy options default to the previous behaviour.
