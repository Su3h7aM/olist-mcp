# Olist Gateway

Go HTTP gateway for Olist ERP API v3. It joins many Olist accounts behind one API and keeps an account-isolated PostgreSQL replica, with per-account rate-limit budgets, durable sync, write logging, and an operator dashboard.

## What it serves

- **HTTP API**: the routes, parameters and response shapes of Olist API v3, in Portuguese, under `/v1`.
- **Account selection**: `contas=<slug>[,<slug>]` selects accounts. A list route without a path ID can cover many accounts. Without `contas`, a request covers all accounts where the credential has the grant. All other requests need exactly one account. A write also needs an `Idempotency-Key` header.
- **Replica**: PostgreSQL tables with standard English names.

This project has no MCP server. An MCP server is a separate external project that can use this API.

## Quick start

- Run checks: `mise run gate` (`scripts/gate`)
- Unit tests: `mise run test` (`scripts/test`)
- Dashboard demo: `scripts/dashboard-demo`
- Sandbox: `docs/sandbox.md`

## Operator documentation

- Olist API v3 live facts: `docs/olist-api.md`
- Deployment & operations: `docs/runbooks/gateway-compose.md`, `docs/runbooks/go-live.md`, `docs/runbooks/postgres-backup.md`
