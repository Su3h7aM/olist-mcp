# 0074: The MCP read tool runs on the compiler; the old evaluators go

- status: done
- agent: agent-6
- branch: issue/0074-mcp-cutover
- depends-on: 0060, 0071, 0073
- touches: internal/mcp, internal/query, internal/gateway (startup checks), tests
- docs: ARCH.md (MCP; coordinator)

## Goal

Second half of 0060 (P0060-1): publish the typed read tool whose schema is cut by the module grant, call `replica.CheckRelations` at startup with the descriptor relations, add the invoice `document_url` field (D0068), and delete the hand-written evaluators and tools (`internal/query/agent.go`, `internal/mcp/erp_read.go`, the 11 tools) once parity and isolation tests pass.

## Acceptance criteria

Taken from the original 0060 criteria that 0060 did not cover (P0060-1). 0060 delivered the descriptors (orders, order items, contacts, products) and the pure compiler in `internal/query/{descriptor,read_model,plan,compile}.go`.

- [x] The table lookup of the descriptors comes from the sync registry (0069); `replica.CheckRelations` runs at startup with the descriptor relations and fails fast.
- [x] Warm path: a read over covered data makes zero upstream calls; a test asserts the call count. The answer is always computed by the compiled SQL.
- [x] Cold path: a list whose coverage is missing or older than the sync interval refuses with `data_not_ready`, `retry_after` and a narrowing hint, and registers the demand. A known-ID read loads that record through the normal ingestion path, then executes in a new read snapshot. Never partial rows.
- [x] Runtime limits (D0066): `statement_timeout`, request deadline, upstream-call cap and encoded-byte cap. Tests per credential.
- [x] The cursor is bound to account, query and grant; a coverage-generation change invalidates it.
- [x] One read tool is published with a schema cut by the module grant (0073). The invoice descriptor gives `document_url` (D0068).
- [x] The 11 legacy tools, `internal/query/agent.go` and `internal/mcp/erp_read.go` are deleted in the last commit, after the new tool passes parity on orders, contacts and products.
- [x] Tests: warm/cold equality per entity; refusal of an incomplete list; module refusal; two accounts with equal Olist IDs; fixed filters; page boundary after child fan-out; execution under the reader role. `EXPLAIN` checks for the declared access paths, recorded in the log.

## Log

- Added the compiled `read` path beside the legacy tools for parity checks. Table lookup uses `vocabulary.TableOf` and `replica.ResourceByName`. Startup checks the declared relations. The executor uses one scoped reader snapshot for freshness and execution, and starts a new snapshot after ingestion.
- Focused checks passed on the disposable PostgreSQL instance: `TestTypedMCPRead`, `TestTypedMCPReadThrough`, and `TestIndexedRelations`. `EXPLAIN ANALYZE` used `(account_id, customer_id)` on `orders` and `(account_id, product_id)` on `order_items`; each test query returned one row.
- XERJ references: `olistmcp-src internal/query/compile.go:34` (63db0a70), `internal/replica/coverage.go:27` (63db0a70), `internal/storage/migrations/020_list_coverage.sql:21` (63db0a70), `internal/proxy/replica.go:24` (63db0a70), and `internal/jobs/queue.go:300` (63db0a70). Read the source in the issue workspace before use.
- The proxy and queue changes are outside the original path list. They cap the upstream attempts and register demand through the existing retry and sync job paths.
- Added registry-backed root identity descriptors for list resources and a descriptor for invoices. `document_url` comes from the mirror document route and includes the selected account. `TestTypedMCPInvoiceURL` checked the URL on a covered order with no upstream calls. The contract reference is `olist-api olist-api-v3/operations/get_notas-idNota-comprovante.md:1` (canonical SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- `TestTypedMCPRead` checked the child limit and encoded size cap. `TestTypedMCPStatementTimeout` blocked the orders table and confirmed refusal before the whole-request timeout. The compiler records its estimate and returned row count in the structured request log.
- Read-through ingestion now handles detail-only registry references. This small change in `internal/sync` uses the existing `StoreReference` path.
- Removed the 11 legacy tools and both old evaluators after the focused parity tests passed. Updated the Agent MCP section of `README.md` and replaced legacy test calls with typed calls.
- `TestTypedMCPUpstreamAttemptCap` stopped at four requests with eight attempts configured. `TestTypedMCPRequestDeadline` stopped a hung upstream call at the five-second request bound. The coverage fixture disables the background worker when it measures upstream calls made by a tool request.
- The cursor is opaque and expires on a Gateway restart. It also expires when an account, credential, query, read grant or observed coverage generation changes.

- Rebased onto `dev` at `bb394239`. `mise run gate` passed. `mise run integration` passed in 221 seconds with the disposable database.

## Follow-ups

None.

## Result

The `read` tool executes the typed compiler output under `gateway_replica_reader`. Its schema follows the credential's module grants. Covered reads use the replica. A cold known-ID read loads the record through the normal ingestion path and opens a new snapshot. An incomplete or stale list returns `data_not_ready` and queues sync. The invoice descriptor gives an account-specific `document_url` for the mirror route.

Generic list resources from the sync registry expose `id`. Orders, order items, contacts and products keep their typed descriptors. The 11 previous MCP read tools and the two old evaluators are removed.
