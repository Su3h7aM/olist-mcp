# 0111: Pending-detail indexes match the newest-first order; sync log fixes

- status: done
- agent: agent-10
- branch: issue/0111-pending-indexes
- depends-on: 0108
- touches: internal/storage/migrations (049 only), internal/sync/cycle.go (restart log line), docs/runbooks/gateway-compose.md (log field notes), tests
- docs: docs/runbooks/gateway-compose.md

## Goal

Review of 0108 (merged): the detail stage now orders pending records by `<date> DESC NULLS LAST, olist_id DESC`. The older pending indexes on `orders`, `receivables` and `payables` use `DESC` without `NULLS LAST` (migrations 008, 012, 016, renamed in 023), so the planner may sort instead of using them. `contacts` and `products` order by `olist_updated_at` with no matching index (only `(account_id) WHERE detail_pending`, migration 015). Two log details also need fixing.

## Acceptance criteria

- [x] Migration 049 replaces the three old pending indexes with indexes whose order matches the query exactly (`(account_id, <date> DESC NULLS LAST, olist_id DESC) WHERE detail_pending`), and adds the same for `contacts` and `products`. Take the column of each resource from the registry (`PendingDate`), not from memory. Use `CREATE INDEX CONCURRENTLY` only if the migration runner supports it outside a transaction; otherwise plain `CREATE INDEX` (tables are small).
- [x] An integration test checks with `EXPLAIN` that the pending query of each of the five tables uses its index (no `Sort` or `Incremental Sort` node) on a seeded table.
- [x] The "replica sync sweep restarted" warning prints the cumulative cycle counters, as the job and cycle lines do.
- [x] The runbook says that `rate_limit_wait_ms` includes the wait of a canceled lease.
- [x] `mise run gate` and `mise run integration` green (integration under the shared flock).

## Notes

- Read the 0108 issue file and `internal/replica/registry.go` (`DetailOrder`, `PendingDate`), `internal/sync/detail.go`.
- Migration number 049 is yours. Small issue: finish it in one run.

## Log

- 2026-11-30: The brief assigns migration 048, but issue 0108 already added `048_pending_detail_date.sql`. This issue assigns 049. I will use 049 and keep the change in the stated areas.
- The registry gives `created_at` for orders, `issue_date` for receivables and payables, and `olist_updated_at` for contacts and products. XERJ `olistmcp-src internal/replica/registry.go:158`, `internal/replica/detail_order_test.go:28`, `internal/sync/detail.go:35` (base `400b7116`).
- The migration runner applies each file in one transaction, so migration 049 uses plain `CREATE INDEX`. XERJ `olistmcp-src internal/storage/storage.go:120` (base `400b7116`).
- The new integration test failed before migration 049: all five plans had a `Sort` node and no matching index. It passed after the migration: `go test -race -tags integration ./tests/integration -run '^TestPendingDetailIndexesMatchQueryOrder$' -count=1 -timeout=150s`.
- The restart warning used `s.calls`, so it reported only the current lease. The existing service-order restart test now seeds earlier checkpoint counters and reports one current call. It failed with lease-only values, then passed after the warning used `state.Calls`. XERJ `olistmcp-src internal/sync/cycle.go:113`, `internal/sync/calls.go:23`, `tests/integration/service_orders_sync_test.go:270` (base `400b7116`).
- The runbook now says that `rate_limit_wait_ms` includes wait already accumulated when a lease is canceled.
- Rebased the reviewed line onto `dev` at `0acc44bf` with no conflicts. The gate passed. The full integration suite passed under the shared flock in 398.196 seconds.
- Review found two test gaps. `sync.PendingDetailQuery` now builds the selector for both the worker and the `EXPLAIN` test. The test rejects `Sort` and `Incremental Sort`, so a missing `olist_id DESC` index key cannot pass.

## Result

Migration 049 replaces the pending-detail indexes for orders, receivables and payables, and replaces the account-only pending indexes for contacts and products. Each index matches the registry order and the full pending predicate. The integration test seeds each table and runs `sync.PendingDetailQuery` with `EXPLAIN`. It requires the matching index with no `Sort` or `Incremental Sort` node.

The `replica sync sweep restarted` warning now reports cumulative cycle counters. The runbook defines canceled-lease wait in `rate_limit_wait_ms`. No proposal or follow-up is open.

## Follow-ups

None.
