# 0035: Dashboard page for sync status per account and resource

- status: open
- agent: -
- branch: issue/0035-sync-status-page
- depends-on: 0020, 0026
- touches: internal/web, internal/admin (queries only)
- docs: README.md

## Goal
The operator sees, per account and resource, whether the replica is complete and current (ARCH.md, Replica: coverage; G3, G9). Split out of 0026 so that the UI work goes to a UI agent.

## Acceptance criteria
- [ ] Page with the coverage of each account and resource: initial load done, last sync, lag, last error (sanitized), and jobs paused for an account that needs reauthorization.
- [ ] Follows `.agents/skills/dashboard-ui` and passes `.agents/skills/dashboard-ui-review`.
- [ ] Handler tests. Gate green.

## Log

## Follow-ups

## Result
