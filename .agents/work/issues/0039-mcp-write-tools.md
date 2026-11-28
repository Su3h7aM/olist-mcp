# 0039: MCP write tools for orders and orçamentos

- status: in-progress
- agent: agent-3
- branch: issue/0039-mcp-writes
- depends-on: 0028, 0029
- touches: internal/mcp, internal/writes, internal/proxy (write path only), tests/integration
- docs: ARCH.md (MCP, Write), README.md

## Goal
D0047: agents read and also write (for example create an orçamento). The mirror can write (0029, D0055) and the MCP can read (0028), but the MCP has no write tools. Add task-shaped write tools for the operations the write path supports, through the same write path, so a write from an agent has exactly the same guarantees as a write through the mirror: granted per credential, account and operation (never by default), durable write log, Olist first, never resent when uncertain, replica refreshed after success.

## Acceptance criteria
- [ ] Write tools only for granted write operations; the tool list shows them only to a credential that holds the grant.
- [ ] Annotations: writes without `readOnlyHint`; deletes with `destructiveHint` (D0047: the MCP host asks for confirmation).
- [ ] One write path for the mirror and the MCP: the write orchestration is shared code, not a copy (move it out of `internal/proxy` if needed, as its own change).
- [ ] Idempotency per D0055: each tool call carries or gets a key so that a retried call never writes twice; an uncertain result is reported as uncertain to the agent.
- [ ] Same access log and write log as the mirror.
- [ ] Integration tests with the fake Olist: ungranted write absent, create, update, delete with annotation, retry with same key, uncertain timeout, cross-account isolation.
- [ ] Gate green.

## Log

- XERJ found the mirror orchestration in `internal/proxy/writes.go` and the durable claim in `internal/writes/log.go:46`. The extraction keeps the mirror fingerprint, rate limits, result recording and order read-back.
- The PostgreSQL tests `TestMirrorWrite|TestWriteLog` passed after the extraction.

## Follow-ups

## Result
