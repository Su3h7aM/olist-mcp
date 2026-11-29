# 0051: Demo login admin / admin

- status: done
- agent: agent-2
- branch: issue/0051-demo-login
- depends-on: -
- touches: tests/dashboarddemo, tests/demo, scripts/dashboard-demo (only the printed text), docs that name the demo login
- docs: .agents/skills/dashboard-ui-review (if it names the demo login), README or TESTING.md (if they name it)

## Goal
Developer request: the dashboard demo is only for tests, with fictional data on loopback. Its login must be username `admin`, password `admin`, so the developer does not have to look up a password. Today the demo creates user `operator` with a long fixed passphrase, because `admin.NewUsers(...).Create` enforces the production password policy (at least 15 characters, `internal/admin/password.go`).

## Acceptance criteria
- [x] `mise run dashboard-demo` (and any other demo or smoke stack that creates a dashboard user for a person to log in) creates `admin` / `admin` and prints it.
- [x] The production password policy, the CLI (`user create`, `user reset-password`) and every non-demo path stay unchanged. The short password is possible only in the demo binary (`tests/...`), never in `cmd/gateway` or `internal/...` code paths that production uses. A test proves that production user creation still refuses `admin`.
- [x] Docs and skills that name the old demo login are updated.
- [x] Gate and integration green.

## Log

- Seeded the dashboard demo user with a fixed test hash and kept the user creation audit entry.
- Checked the demo on port 8818. The login request returned HTTP 303 and the signed-in dashboard returned HTTP 200.
- `mise run gate` passed. `mise run integration` passed with disposable PostgreSQL.

## Follow-ups

## Result

Run `mise run dashboard-demo` and sign in with username `admin` and password `admin`. The demo prints both values. The focused test confirms that production user creation rejects this password.
