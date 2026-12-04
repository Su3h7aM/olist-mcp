# Olist Gateway & MCP

Go gateway and MCP server for Olist ERP API v3 with an account-isolated PostgreSQL replica, per-account rate-limit budgets, durable sync, write logging, and an operator dashboard.

## Quick start

- Run checks: `mise run gate` (`scripts/gate`)
- Unit tests: `mise run test` (`scripts/test`)
- Dashboard demo: `scripts/dashboard-demo`
- Sandbox: `docs/sandbox.md`

## Operator documentation

- Olist API v3 live facts: `docs/olist-api.md`
- Deployment & operations: `docs/runbooks/gateway-compose.md`, `docs/runbooks/go-live.md`, `docs/runbooks/postgres-backup.md`
