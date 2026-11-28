# 0026: First slice: orders replicated and served by the mirror

- status: done
- agent: agent-2
- branch: issue/0026-orders-slice
- depends-on: 0024, 0025, 0032, 0033
- touches: internal/replica (order tables), internal/sync (orders), internal/query (new), internal/proxy or internal/mirror, tests/mockolist, tests/integration
- docs: ARCH.md, docs/olist-api.md

## Goal
The first resource end to end: Olist -> replica -> mirror. Phase D of `PLAN.md`.

## Acceptance criteria
- [x] Tables for `pedido`, `pedido_item`, and the records orders reference that are needed for joins (`contato`, `produto`, and others found in the spec), with foreign keys.
- [x] Initial load in two phases (list, then detail by priority), incremental sync with `dataAlteracao`/`dataAtualizacao` and overlapping windows, dependency order, durable jobs.
- [x] Read-through: a detail or list not yet replicated for the account is fetched from Olist, stored and answered.
- [x] Mirror routes of orders served from the replica with the official parameters; parity tests against the fake Olist (same request, same answer) for every supported parameter; a parameter without a replica predicate goes read-through.
- [x] Coverage rows (`replica_coverage`) kept current by the sync, so the dashboard page (0035) can show them.
- [x] Gate green.

## Notes
Order items have no Olist ID: key from the order, replace with the order. Do not sum stock across accounts (multiempresa scope unknown).

## Log

- The first change adds account-scoped order, item and reference tables in the storage migration directory. The order response contract is in `olist-api olist-api-v3/operations/get_pedidos.md:1` and `olist-api olist-api-v3/operations/get_pedidos-idPedido.md:1` (swagger SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The full schemas show that updates are a list filter and have no returned timestamp.

- The sync uses the queue and rate lane contracts at `olistmcp-src internal/jobs/queue.go:45` and `olistmcp-src internal/ratelimit/budget.go:83` (`4c07ef1b`). It adds atomic rescheduling to the queue. It reads standalone dependencies before it commits an order detail and checks contact and product update filters for known references. The product filter is in `olist-api olist-api-v3/operations/get_produtos.md:67` (same swagger SHA-256 as above).
- P0026-1 records the filter and sort rules that need verification. P0026-2 records the embedded reference limits and the payment mapping.

- The query uses policy-resolved UUIDs with `olistmcp-src internal/replica/read.go:16` (`4c07ef1b`). The mirror keeps existing paging and account tags. Gateway startup wires one worker to the shared upstream budget. This wiring touches `internal/gateway`. The durable job changes touch `internal/jobs`.

## Follow-ups

- P0026-1 and P0026-2 record contract gaps. No live Olist check was done. Issue 0035 owns the dashboard view.
- Check upstream list filter semantics and update window format on an authorized pilot. A read-through page with incomplete coverage is stored as observations. Only a complete unfiltered sweep can establish account-wide list coverage.

## Result

For an authorized account, `GET /v1/pedidos`, `GET /v1/pedidos/{idPedido}`, and the markers route can use the replica. The list supports `limit`, `offset`, `numero`, `situacao`, `origemPedido` and `idVendedor` through SQL. Other parameters go to Olist with the account's read-through lane. List responses retain account tags and the existing combined page contract.

The Gateway schedules one recurring order job per active account. It reads list pages first, then prioritizes open and recent details, and saves coverage under resource `pedido`. Incremental cycles use a 48-hour overlap, the normal cycle interval is 15 minutes, and a full order sweep runs at least daily when upstream is available. Tombstones require two complete scans. The background worker requires at least two database connections. One connection is sufficient for the request path.

PostgreSQL integration covers shared IDs, stale observations, reference guards, partial and duplicate scans, two-scan deletion, incremental reference updates, and mirror parity with the fake Olist. The mirror parity test also runs the Gateway's sync worker and reads a detail that it loaded.

