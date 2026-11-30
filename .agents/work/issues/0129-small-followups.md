# 0129: Small follow-ups: parts total name and grant check order

- status: done
- agent: agent-2
- branch: issue/0129-small-followups
- depends-on: none
- touches: internal/replica/registry_l.go (one column), internal/storage/migrations (056, yours only), internal/policy, internal/proxy (call order only), tests, docs/replica-parity.md
- docs: docs/replica-parity.md

## Goal

Two small follow-ups from earlier reviews.

1. 0122 marked the former service order column (Olist `totalPecas`) as money, because it is the value of the parts. The name says a count. Rename the column to `parts_total` (migration 056, registry, read model, tests, docs). Keep the money flag.
2. 0121 review: `policy.Authorize` validates query parameters before it checks the account and the grant, so a denied caller can tell a known route from an unknown one by the error. Check account and grant first for every route, then parameters. Add a test that a denied caller gets the same error for a bad and a good parameter set.

## Acceptance criteria

- [x] Use `parts_total` in the current schema and code. The migration preserves existing values.
- [x] Authorization order fixed in the shared path (no per-route branch); test as above.
- [x] Gate and focused integration tests green.

## Log

- Migration 056 renames the column. The registry and sync test use the new name. The read model takes the name from PostgreSQL and the money flag from the registry.
- XERJ sources on `olistmcp-src` at `fba6f6e4fcfb`: `internal/storage/migrations/036_service_orders.sql:12`, `internal/storage/migrations/023_english_replica_identifiers.sql:37`, `internal/replica/registry_l.go:33`, `internal/replica/registry_l_test.go:74`, `internal/replica/read_schema.go:17`, `internal/query/read_model.go:96`, `internal/olistfake/postings.go:135` and `tests/integration/service_orders_sync_test.go:70`.
- Olist contract: `olist-api olist-api-v3/schemas/ObterOrdemServicoModelResponse.md:35` (OpenAPI SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). It gives `totalPecas` as a string.
- `TestParityGroupLRegistry`, `TestReadMoneyFlags` and `TestServiceOrderSync` passed with `-race`. On a disposable PostgreSQL database, migration 056 preserved an existing value of `12.34`.
- The policy and proxy tests cover denied calls with valid and invalid values. The proxy tests also cover malformed URL encoding. The new policy test failed before the fix and passed after it.
- XERJ sources on `olistmcp-src` at `fba6f6e4fcfb`: `internal/policy/policy.go:55`, `internal/proxy/request.go:34`, `internal/proxy/document.go:45`, `internal/proxy/proxy.go:201`, `internal/proxy/request_test.go:70` and `tests/integration/replica_identifiers_test.go:90`. The identifier check required a reviewed `parts` entry.

## Result

Use `parts_total` for the part value in typed service order reads. Migration 056 preserves stored values. The shared policy checks account access and all selected grants before it validates query parameters.

On `dev` base `fba6f6e4fcfb`, `mise run gate` passed. `TestServiceOrderSync` and `TestTypedMCPListObservations` passed with `-race` against a disposable PostgreSQL container.
