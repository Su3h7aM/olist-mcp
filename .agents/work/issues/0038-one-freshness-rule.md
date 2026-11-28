# 0038: One replica freshness rule for the dashboard and the MCP

- status: done
- agent: agent-1
- branch: issue/0038-freshness-rule
- depends-on: 0028, 0035
- touches: internal/replica, internal/query, internal/admin, internal/storage/migrations, tests/integration
- docs: ARCH.md (Replica coverage)

## Goal
Two places now decide if the replica of a resource is current, with two rules. The Sync page (`internal/admin/sync_status.go`) computes the data age in Go and calls a resource "behind" after two sync intervals of that resource. The MCP (`internal/query/agent.go` with `replica.read_coverage` in migration `011_`) computes the same data age in SQL and calls the result complete only below a fixed 30 minutes. AGENTS.md forbids duplicated logic, and the operator and the agent must never see a different answer for the same account and resource. Make one rule, in one place, used by both.

## Acceptance criteria
- [x] One definition of data age and of "current" per resource (it depends on the resource's sync interval), used by the dashboard and by the MCP completeness.
- [x] The read-only role still reaches coverage only for its granted accounts (the security of `read_coverage` stays as it is or gets stronger).
- [x] Tests show that the Sync page and an MCP result agree for the same coverage rows (current, behind, failed, not started).
- [x] Gate green.

## Log

- XERJ found the age calculations in `internal/admin/sync_status.go:127` and `internal/storage/migrations/011_agent_reference_fields.sql:12`, the MCP cutoff in `internal/query/agent.go:161`, and the resource intervals in `internal/replica/coverage.go:6`. Checked each file in this workspace. Memory recall found no entries.
- Kept changes in shared code to the resource lookup and the MCP coverage read. Migration `013_` returns the recorded age inputs and failure flag through the same account check and reader grant. The Go rule checks age before rounding it for MCP output.
- A failed sync attempt leaves the age of the last successful sync intact. The dashboard reports its age and the failure. MCP reports the same freshness and failure, and marks the result incomplete.
- Stored the verified cutoff test method in XERJ memory `olist-mcp`. No proposal was needed.

## Follow-ups

## Result

The Sync page and MCP use `replica.Resource.Freshness`. Data from a completed initial load is current up to and including twice its resource's sync interval. `replica.read_coverage` still restricts the reader to granted accounts.

`mise run gate` and `mise run integration` passed on `dev` base `daae2630`, with PostgreSQL 18 and fictional data. Integration compared the rendered Sync page with MCP results for current, behind, failed and not started coverage. It also verified the account grant check. No follow-ups.
