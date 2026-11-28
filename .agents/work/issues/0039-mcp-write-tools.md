# 0039: MCP write tools for orders and orçamentos

- status: done
- agent: agent-3
- branch: issue/0039-mcp-writes
- depends-on: 0028, 0029
- touches: internal/mcp, internal/writes, internal/proxy (write path only), tests/integration
- docs: ARCH.md (MCP, Write), README.md

## Goal
D0047: agents read and also write (for example create an orçamento). The mirror can write (0029, D0055) and the MCP can read (0028), but the MCP has no write tools. Add task-shaped write tools for the operations the write path supports, through the same write path, so a write from an agent has exactly the same guarantees as a write through the mirror: granted per credential, account and operation (never by default), durable write log, Olist first, never resent when uncertain, replica refreshed after success.

## Acceptance criteria
- [x] Write tools only for granted write operations; the tool list shows them only to a credential that holds the grant.
- [x] Annotations: writes without `readOnlyHint`; deletes with `destructiveHint` (D0047: the MCP host asks for confirmation).
- [x] One write path for the mirror and the MCP: the write orchestration is shared code, not a copy (move it out of `internal/proxy` if needed, as its own change).
- [x] Idempotency per D0055: each tool call carries or gets a key so that a retried call never writes twice; an uncertain result is reported as uncertain to the agent.
- [x] Same access log and write log as the mirror.
- [x] Integration tests with the fake Olist: ungranted write absent, create, update, delete with annotation, retry with same key, uncertain timeout, cross-account isolation.
- [x] Gate green.

## Log

- XERJ found the mirror orchestration in `internal/proxy/writes.go` and the durable claim in `internal/writes/log.go:46`. The extraction keeps the mirror fingerprint, rate limits, result recording and order read-back.
- The PostgreSQL tests `TestMirrorWrite|TestWriteLog` passed after the extraction.
- P0039-1 proposes a required caller-supplied `idempotency_key`. This is the implementation default. The key survives a new JSON-RPC request ID or a reconnect.
- Verified the XERJ hits against the pinned Olist contract `5a2bc545…`: `operations/post_pedidos.md:1`, `operations/put_pedidos-idPedido.md:1`, `operations/post_orcamentos.md:1`, `operations/delete_orcamentos-idOrcamento.md:1`, and `operations/delete_pedidos-idPedido-marcadores.md:1`. Checked all 21 mirror write body shapes in the split OpenAPI operations.
- XERJ found `ToolAnnotations` in `go-sdk/mcp/protocol.go:2065`. The installed SDK `v1.8.0` at `mcp/protocol.go:1964` emits a false `readOnlyHint` by default. The MCP tool list omits the field for writes and retains `destructiveHint` for deletes. The registration decodes the original JSON to preserve 64-bit IDs, as recorded in XERJ memory for 0028.
- Gateway wiring and README changed to connect and document the new tools. The extraction also shares response header and token checks in `internal/olist`.
- The focused race tests passed on PostgreSQL 18. The same key replays across the MCP and the mirror. A timeout stays uncertain after a restart. The order refresh and access log retain the selected account.
- Issue 0037 generalized the replica recorder. The rebase passes that recorder to the shared write service and shares the resource ID parser with the mirror read path.

## Follow-ups

- Coordinator review of P0039-1 and the description in `ARCH.md`.

## Result

The MCP lists 21 write tools across all grants. Each tool call needs one granted account and an `idempotency_key`. Writes use the mirror claim, outcome log, rate limits and replica refresh. Delete tools have the destructive annotation. The integration tests used the fake Olist server and PostgreSQL 18.

On the line rebased onto `dev` at `7eded275`, `mise run gate` ended with `gate: passed` and `mise run integration` passed in 80.083 seconds.
