# 0020: Dashboard pages for credentials, permissions, access log and audit

- status: in-progress
- agent: sonnet
- branch: issue/0020-dashboard-credentials
- depends-on: 0018, 0019
- touches: internal/web, internal/admin (queries only), internal/storage (log queries)
- docs: README.md

## Goal
The operator manages credentials and permissions and monitors their use in the dashboard (D0041, D0045, D0046).

## Acceptance criteria
- [ ] Credentials: create (token shown once, with a copy button), list, revoke, set rate.
- [ ] Permissions: choose accounts (by slug) and operations from the catalog grouped by tag; write operations shown but disabled; fixed filters per operation chosen from the catalog's query parameters (enum values as a select); warning when a detail route is granted next to a filtered list.
- [ ] Access log page: filters (credential, account, operation, status, period), request detail, live view with Datastar server-sent events.
- [ ] Audit page: administrative actions with actor, time and target.
- [ ] Usage summary per credential and per account (requests, errors, 429).
- [ ] Tests for every page handler and for the permission form validation.

## Log

- 2026-11-27: Started in workspace `agent-4`. Plan: (1) backend rules in `internal/storage`, `internal/admin` and `internal/policy`, (2) credential and permission pages, (3) access log, live view, usage and audit pages, (4) demo seed, UI review and docs. No migration.
- Outside `touches:` as queries only: credential changes wrote no audit row, so the audit page could not show them (D0045). The credential use cases now take the actor and write the audit event in the same transaction. A per-account permission edit replaces only the chosen accounts inside one locked transaction, so two edits cannot restore access that one of them removed.

## Follow-ups

## Result
