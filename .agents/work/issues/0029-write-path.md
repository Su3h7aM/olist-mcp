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

## Follow-ups

## Result
