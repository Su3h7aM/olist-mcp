# 0038: One replica freshness rule for the dashboard and the MCP

- status: open
- agent: -
- branch: issue/0038-freshness-rule
- depends-on: 0028, 0035
- touches: internal/replica, internal/query, internal/admin, internal/storage/migrations, tests/integration
- docs: ARCH.md (Replica coverage)

## Goal
Two places now decide if the replica of a resource is current, with two rules. The Sync page (`internal/admin/sync_status.go`) computes the data age in Go and calls a resource "behind" after two sync intervals of that resource. The MCP (`internal/query/agent.go` with `replica.read_coverage` in migration `011_`) computes the same data age in SQL and calls the result complete only below a fixed 30 minutes. AGENTS.md forbids duplicated logic, and the operator and the agent must never see a different answer for the same account and resource. Make one rule, in one place, used by both.

## Acceptance criteria
- [ ] One definition of data age and of "current" per resource (it depends on the resource's sync interval), used by the dashboard and by the MCP completeness.
- [ ] The read-only role still reaches coverage only for its granted accounts (the security of `read_coverage` stays as it is or gets stronger).
- [ ] Tests show that the Sync page and an MCP result agree for the same coverage rows (current, behind, failed, not started).
- [ ] Gate green.

## Log

## Follow-ups

## Result
