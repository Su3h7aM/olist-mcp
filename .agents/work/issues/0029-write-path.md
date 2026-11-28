# 0029: Write path: Olist first, then the replica

- status: done
- agent: agent-2
- branch: issue/0029-writes
- depends-on: 0026
- touches: internal/writes/ (new), internal/proxy or internal/mirror, internal/replica, internal/storage/migrations, tests/mockolist, tests/integration
- docs: ARCH.md (Write)

## Goal
Phase F of `PLAN.md`: writes through the mirror (and later the MCP) as in `ARCH.md` "Write" (D0051, D0047).

## Acceptance criteria
- [x] Durable write log: intent before send, Olist result after. Repeated request ID returns the recorded result.
- [x] On success: fetch the record from Olist, write it into the replica in one transaction, answer with the Olist result. If the fetch or replica write fails, answer with the Olist success and the ID anyway; no completion job (sync or the next read of the ID replicates it).
- [x] Uncertain result: never resent; answered as uncertain; lookup when the operation allows it.
- [x] Write routes of the mirror for orders and orçamentos, granted per credential; budget write lane.
- [x] Tests with the fake Olist, including fetch failure (answer is the Olist success; next read replicates it) and uncertain timeout.
- [x] Manual live check steps written in `docs/status.md` (create and delete a test record).
- [x] Gate green.

## Log

- P0029-1 proposes `Idempotency-Key`. The provisional key is unique per credential and account. The log stores a key digest and a request fingerprint. A committed intent whose result is missing stays uncertain.

- The mirror enables catalog writes below `/pedidos` and `/orcamentos`. `internal/admin` allows explicit grants for the same operations. `internal/gateway` wires the log. The dashboard remains under issue 0020. Writes use `LaneWrite` and make one upstream attempt.
- The Olist contract returned 200 with an integer `id` and a string `numeroPedido` or `numeroProposta` on create. It returned 204 on update and orçamento delete. There is no order delete in the pinned catalog. XERJ led to `olist-api olist-api-v3/operations/post_pedidos.md:1`, `olist-api olist-api-v3/operations/put_pedidos-idPedido.md:1`, `olist-api olist-api-v3/operations/post_orcamentos.md:1`, `olist-api olist-api-v3/operations/put_orcamentos-idOrcamento.md:1`, and `olist-api olist-api-v3/operations/delete_orcamentos-idOrcamento.md:1` (swagger SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The other order and orçamento operations were checked against the same pin.

- The confirmed order result and its observation revision commit together. Older order observations cannot clear the pending detail or publish an old sweep. The read-back uses the existing order recorder and transaction. Orçamentos have no replica tables in this issue. The orçamento sale operation returns a new order ID, which uses the order replica path. Its response schema is in `olist-api olist-api-v3/operations/post_orcamentos-idOrcamento-venda.md:1` (same swagger pin).
- An uncertain write with a known target tries a detail lookup and records its HTTP status for the operator. A lookup does not resolve the outcome. Standalone creates have no returned record ID on a timeout and the pinned contract does not guarantee a unique lookup for them.
- The focused PostgreSQL race tests passed for concurrent claims, grant denial, account isolation, quota separation, replay, order read-back and stale observations, and uncertainty across restart. After rebase onto `dev` at `8450e1e7`, `mise run gate` passed in the standard unit-test environment and `mise run integration` passed against PostgreSQL 18 in 67.787 s. A gate run with a shared integration DSN hit an audit-test collision with the OAuth package. The audit test passed with the DSN in a separate run.

## Follow-ups

- Run the manual check in [docs/status.md](../../../docs/status.md) with an authorized account. The issue tests use a fake Olist.
- Future MCP write tools can use the same write path. Dashboard write controls remain outside this issue.

## Result

The mirror serves catalog mutations for orders and orçamentos. A write needs one granted account and an `Idempotency-Key`. The Gateway records the intent before sending a single Olist write. It replays the recorded result for the same request and reports uncertainty when the result is missing or ambiguous. After an order write, it fetches and records the Olist order. If the refresh fails, the write keeps its Olist response and the next read or sync can fetch the order.
