# 0111: Pending-detail indexes match the newest-first order; sync log fixes

- status: in-progress
- agent: agent-10
- branch: issue/0111-pending-indexes
- depends-on: 0108
- touches: internal/storage/migrations (049 only), internal/sync/cycle.go (restart log line), docs/runbooks/gateway-compose.md (log field notes), tests
- docs: docs/runbooks/gateway-compose.md

## Goal

Review of 0108 (merged): the detail stage now orders pending records by `<date> DESC NULLS LAST, olist_id DESC`. The older pending indexes on `orders`, `receivables` and `payables` use `DESC` without `NULLS LAST` (migrations 008, 012, 016, renamed in 023), so the planner may sort instead of using them. `contacts` and `products` order by `olist_updated_at` with no matching index (only `(account_id) WHERE detail_pending`, migration 015). Two log details also need fixing.

## Acceptance criteria

- [x] Migration 049 replaces the three old pending indexes with indexes whose order matches the query exactly (`(account_id, <date> DESC NULLS LAST, olist_id DESC) WHERE detail_pending`), and adds the same for `contacts` and `products`. Take the column of each resource from the registry (`PendingDate`), not from memory. Use `CREATE INDEX CONCURRENTLY` only if the migration runner supports it outside a transaction; otherwise plain `CREATE INDEX` (tables are small).
- [x] An integration test checks with `EXPLAIN` that the pending query of each of the five tables uses its index (no Sort node) on a seeded table.
- [ ] The "replica sync sweep restarted" warning prints the cumulative cycle counters, as the job and cycle lines do.
- [ ] The runbook says that `rate_limit_wait_ms` includes the wait of a canceled lease.
- [ ] `mise run gate` and `mise run integration` green (integration under the shared flock).

## Notes

- Read the 0108 issue file and `internal/replica/registry.go` (`DetailOrder`, `PendingDate`), `internal/sync/detail.go`.
- Migration number 049 is yours. Small issue: finish it in one run.

## Log

- 2026-11-30: The brief assigns migration 048, but issue 0108 already added `048_pending_detail_date.sql`. This issue assigns 049. I will use 049 and keep the change in the stated areas.
- The registry gives `created_at` for orders, `issue_date` for receivables and payables, and `olist_updated_at` for contacts and products. XERJ `olistmcp-src internal/replica/registry.go:158`, `internal/replica/detail_order_test.go:28`, `internal/sync/detail.go:35` (base `400b7116`).
- The migration runner applies each file in one transaction, so migration 049 uses plain `CREATE INDEX`. XERJ `olistmcp-src internal/storage/storage.go:120` (base `400b7116`).
- The new integration test failed before migration 049: all five plans had a `Sort` node and no matching index. It passed after the migration: `go test -race -tags integration ./tests/integration -run '^TestPendingDetailIndexesMatchQueryOrder$' -count=1 -timeout=150s`.
