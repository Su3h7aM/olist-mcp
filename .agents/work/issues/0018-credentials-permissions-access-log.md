# 0018: Credentials, permissions, fixed filters and access log

- status: done
- agent: neon
- branch: issue/0018-credentials
- depends-on: 0016, 0017
- touches: internal/admin (new: credentials use cases), internal/storage (migration and repositories), internal/server (auth middleware, forwarding headers), internal/proxy (authorization hook), internal/ratelimit (per-credential rate), internal/telemetry, internal/gateway, tests/integration
- docs: TESTING.md

## Goal
Apply D0041, D0042 and D0046 on the api listener. Replace the single service token by credentials with permissions, and record every request.

## Acceptance criteria
- [x] Tables for credentials (hash of token, prefix, status), granted accounts, granted operations with fixed filters (validated against the catalog), and `access_log`. Forward migration.
- [x] `internal/admin` use cases: create credential (returns the token once), list, revoke, set permissions, set rate. The token is random (at least 32 bytes) with a readable prefix (for example `olgw_`).
- [x] Middleware authenticates the bearer by hash (constant-time where relevant) and puts the credential in the context. Revoked or unknown → `401`. `GATEWAY_SERVICE_TOKEN` is removed.
- [x] Authorization after route match and account resolution: account not granted → same response as unknown account; operation not granted → `403`; fixed filter applied; caller sends a fixed parameter → `403`. Write methods are never forwarded.
- [x] Forwarding headers (`X-Forwarded-*`, `Forwarded`, `CF-*`) are removed instead of refused; `CF-Connecting-IP` gives the client IP for logs.
- [x] Optional per-credential rate per account inside the account budget.
- [x] Access log: asynchronous batched writes, drop counter metric, retention purge job (`GATEWAY_ACCESS_LOG_RETENTION`, default 90 days). Fields as in D0046; never tokens or bodies.
- [x] Integration tests: partner credential limited to one operation with `situacao=atrasadas` on several accounts; denied account, denied operation, overridden filter, revoked credential; access-log rows written and purged; no token in logs or rows.

## Notes
Until the dashboard pages exist (0020), tests create credentials through `internal/admin` directly. A temporary CLI for credentials is not wanted (D0045).

## Log

- 2026-11-26: Started issue 0018 in workspace `neon`. Planned four changes: (1) storage migration `003_credentials_access_log.sql` and repositories, (2) `internal/admin` credential use cases with catalog validation, (3) `internal/ratelimit` per-credential rate and `internal/proxy` authorization and fixed filters, (4) `internal/config`, `internal/server` auth/forwarding/access-log, `internal/gateway` wiring, and integration tests. Note: `internal/config` is also touched minimally to remove `GATEWAY_SERVICE_TOKEN` and add `GATEWAY_ACCESS_LOG_RETENTION`.
- Note on ungranted accounts: `internal/proxy/errors.go` defines `errNoAccount` as `404 account_not_found`. Returning `errNoAccount` for an ungranted account gives the exact same status, headers, and body as an unknown account (acceptance criterion 4 and D0041 goal).
- 2026-11-26: Implemented all four changes, verified `scripts/gate` and `scripts/integration` against PostgreSQL 18.
- 2026-11-26: Addressed coordinator review: validated every caller query parameter against the matched catalog operation in `internal/proxy/request.go` (unknown name, non-array multiplicity, and `Parameter.Valid` return `400 invalid_request`), deduplicated Authorization header parsing in `internal/server/auth.go`, and updated unit and integration tests.

## Follow-ups

- Dashboard pages for credential management and access-log search/live view (issue 0020).
- Clarify D0041 wording on ungranted account status code: `errNoAccount` in `internal/proxy/errors.go` is `404 account_not_found` (kept unchanged so ungranted accounts return the exact same status and body as unknown accounts).

## Result

- Added forward migration `003_credentials_access_log.sql` and repository methods in `internal/storage/credentials.go` and `internal/storage/access_log.go`.
- Added `internal/admin/credentials.go` (`Create`, `List`, `Revoke`, `SetPermissions`, `SetRate`) generating 32-byte random `olgw_` bearer tokens (SHA-256 hashed, prefix stored) and validating grants against `internal/catalog` (GET-only JSON operations and typed/enum fixed query filters).
- Added per-credential rate limiting per account in `internal/ratelimit/credential.go` and enforced credential presence, account/operation grants, and non-overridable fixed filters in `internal/proxy`.
- Replaced `GATEWAY_SERVICE_TOKEN` with hash-based credential authentication in `internal/server/auth.go`, added forwarding-header stripping (`Forwarded`, `X-Forwarded-*`, `CF-*`) and `CF-Connecting-IP` extraction in `internal/server/forwarding.go`, added async batched `AccessLogger` with `gateway_access_log_dropped_total` metric and `GATEWAY_ACCESS_LOG_RETENTION` (default `90d`) purge job in `internal/server/accesslog.go`, and wired everything in `internal/gateway`.
- Verified with unit tests (`scripts/gate`) and PostgreSQL 18 integration tests (`scripts/integration`, `internal/storage`, `cmd/gateway`).
