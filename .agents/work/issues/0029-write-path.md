# 0029: Write path: Olist first, then the replica

- status: in-progress
- agent: -
- branch: issue/0029-writes
- depends-on: 0026
- touches: internal/writes/ (new), internal/proxy or internal/mirror, internal/replica, internal/storage/migrations, tests/mockolist, tests/integration
- docs: ARCH.md (Write)

## Goal
Phase F of `PLAN.md`: writes through the mirror (and later the MCP) as in `ARCH.md` "Write" (D0051, D0047).

## Acceptance criteria
- [ ] Durable write log: intent before send, Olist result after. Repeated request ID returns the recorded result.
- [ ] On success: fetch the record from Olist, write it into the replica in one transaction, answer with the Olist result. If the fetch or replica write fails, answer with the Olist success and the ID anyway; no completion job (sync or the next read of the ID replicates it).
- [ ] Uncertain result: never resent; answered as uncertain; lookup when the operation allows it.
- [ ] Write routes of the mirror for orders and orçamentos, granted per credential; budget write lane.
- [ ] Tests with the fake Olist, including fetch failure (answer is the Olist success; next read replicates it) and uncertain timeout.
- [ ] Manual live check steps written in `docs/status.md` (create and delete a test record).
- [ ] Gate green.

## Log

- P0029-1 proposes `Idempotency-Key`. The provisional key is unique per credential and account. The log stores a key digest and a request fingerprint. A committed intent whose result is missing stays uncertain.

- The mirror enables catalog writes below `/pedidos` and `/orcamentos`. `internal/admin` allows explicit grants for the same operations. `internal/gateway` wires the log. The dashboard remains under issue 0020. Writes use `LaneWrite` and make one upstream attempt.
- The Olist contract returned 200 with an integer `id` and a string `numeroPedido` or `numeroProposta` on create. It returned 204 on update and orçamento delete. There is no order delete in the pinned catalog. XERJ led to `olist-api olist-api-v3/operations/post_pedidos.md:1`, `olist-api olist-api-v3/operations/put_pedidos-idPedido.md:1`, `olist-api olist-api-v3/operations/post_orcamentos.md:1`, `olist-api olist-api-v3/operations/put_orcamentos-idOrcamento.md:1`, and `olist-api olist-api-v3/operations/delete_orcamentos-idOrcamento.md:1` (swagger SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The other order and orçamento operations were checked against the same pin.

## Follow-ups

## Result
