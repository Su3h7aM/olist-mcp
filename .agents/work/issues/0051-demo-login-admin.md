# 0051: Demo login admin / admin

- status: open
- agent: agent-2
- branch: issue/0051-demo-login
- depends-on: -
- touches: tests/dashboarddemo, tests/demo, scripts/dashboard-demo (only the printed text), docs that name the demo login
- docs: .agents/skills/dashboard-ui-review (if it names the demo login), README or TESTING.md (if they name it)

## Goal
Developer request: the dashboard demo is only for tests, with fictional data on loopback. Its login must be username `admin`, password `admin`, so the developer does not have to look up a password. Today the demo creates user `operator` with a long fixed passphrase, because `admin.NewUsers(...).Create` enforces the production password policy (at least 15 characters, `internal/admin/password.go`).

## Acceptance criteria
- [ ] `mise run dashboard-demo` (and any other demo or smoke stack that creates a dashboard user for a person to log in) creates `admin` / `admin` and prints it.
- [ ] The production password policy, the CLI (`user create`, `user reset-password`) and every non-demo path stay unchanged. The short password is possible only in the demo binary (`tests/...`), never in `cmd/gateway` or `internal/...` code paths that production uses. A test proves that production user creation still refuses `admin`.
- [ ] Docs and skills that name the old demo login are updated.
- [ ] Gate and integration green.

## Log

## Follow-ups

## Result
