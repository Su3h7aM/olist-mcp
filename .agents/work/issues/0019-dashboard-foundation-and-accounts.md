# 0019: Dashboard foundation, login and account management

- status: in-progress
- agent: terra
- branch: issue/0019-dashboard
- depends-on: 0016
- touches: internal/web (new), internal/admin (accounts, users, audit), internal/storage (users, sessions, audit), internal/server (web listener), internal/gateway, cmd/gateway, scripts (generate, gate check), .mise/config.toml (Tailwind CLI, templ), go.mod
- docs: TESTING.md, README.md

## Goal
Apply D0045. Build the dashboard base and move account management from the CLI to it.

## Acceptance criteria
- [ ] Toolchain: templ and the Tailwind standalone CLI pinned in mise; `scripts/generate` builds templ code and CSS; generated files committed and embedded; the gate fails when they are out of date. `datastar-go`, `templ`, `golang.org/x/crypto` added (D0045).
- [ ] DatastarUI components copied into `internal/web` (only those used), with their license notice.
- [ ] Web listener serves the dashboard and the OAuth callback (D0042).
- [ ] Users: Argon2id passwords, CLI `user create` and `user reset-password`; login, logout, server-side sessions (hash stored), `HttpOnly`/`Secure`/`SameSite=Strict` cookies, CSRF on every state change, login rate limit.
- [ ] Audit trail table and writes from `internal/admin` for every administrative action.
- [ ] Account pages: list with status and token validity; add account (slug, name, client ID, client secret, sealed at once); authorize or reauthorize (redirect to Olist consent, back to the dashboard with the result); rename; disable.
- [ ] The `account` CLI commands are removed (D0045).
- [ ] Tests: `internal/admin` use cases, handler tests for login, CSRF refusal, session expiry, account flows against the fake Keycloak.

## Notes
Use the `design` skill direction: clean, dense admin UI, not a template look. Keep handlers thin; every rule lives in `internal/admin`.

## Log

- Pinned templ and Tailwind. Added an embedded stylesheet and a generation check that does not write to the workspace.
- Added migration 004 for users, sessions and audit. The migration runner permits the gap before issue 0018 adds migration 003. Login tests check cookie attributes, rate limits, session expiry and rotation, and CSRF.
- Reuse the OAuth state and token transactions in `internal/oauth` and `internal/storage`. Bind dashboard state to the session and attach the actor to the audit entry.

## Follow-ups

## Result
