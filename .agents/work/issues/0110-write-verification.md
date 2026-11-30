# 0110: Every MCP write verified end to end in the sandbox

- status: in-progress
- agent: agent-3
- branch: issue/0110-write-verification
- depends-on: 0099, 0101
- touches: internal/olistfake, cmd/olist-fake, scripts/sandbox*, docs/sandbox.md, internal/writes and internal/mcp only for defects that the check proves, tests
- docs: docs/sandbox.md, docs/status.md (validation table)

## Goal

Developer, 2026-11-30: every read and write of the MCP validated in the isolated sandbox; the developer then repeats only validated steps on the real account. The first combined run (0101 + 0099) verified 64 of 143 writes. Remaining: 42 unchanged snapshots (the fake records some state transitions without applying them, or the Gateway read-back misses the change), 15 HTTP 404s (invoice links, invoice XML, shipping labels: no payload in the copy), 21 missing read-back targets (resources that 0102 to 0107 add to the replica), 1 `data_not_ready` (fixed by 0100).

## Acceptance criteria

- [ ] For each of the 42 unchanged snapshots: find whether the fake or the Gateway is wrong. Fake: apply the contract's effect (status change, stock post or reversal, markers, account posting) as data-driven behavior. Gateway: fix the read-back or refresh defect in its own package with a test.
- [x] The 15 documents: the fake serves fictional payloads for seeded IDs, as D0075 does for invoice proofs; extend D0075 in the issue log if you need a new form.
- [ ] After 0102 to 0107 land on `dev` (rebase when they do), the 21 read-back targets verify.
- [ ] `mise run sandbox-check` on the final line: 143 of 143 writes `ok` and every read entity `ok`, or each remaining failure listed with a cause that is outside our code (for example a contract operation that cannot have an observable effect), accepted by the coordinator.
- [ ] `docs/status.md` gets a validation table: tool, operation, result, date, and the manual step for the real account (the developer runs those).
- [ ] `mise run gate` green; `mise run integration` green if Go code outside `internal/olistfake` and `cmd/olist-fake` changed.

## Notes

- You built the sandbox in 0101; reuse it. Never point it at the real Olist. Copied data stays under the ignored state directory.
- Parity groups 0102 to 0107 land on `dev` during your work. Rebase when `dev` moves.


## Log

- The pinned contract documents JSON shapes for the invoice link and XML and the two shipping label reads (`olist-api` `olist-api-v3/operations/get_notas-idNota-link.md:1`, `get_notas-idNota-xml.md:1`, `get_expedicao-idAgrupamento-etiquetas.md:1`, and `get_expedicao-idAgrupamento-expedicao-idExpedicao-etiquetas.md:1`, SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). The fake extends D0075 to these four reads. It uses reserved `example.invalid` URLs and fixed XML. Unknown owners return 404.
- Baseline on `400b7116` plus 0099 `e7baad72` passed all 30 reads and verified 64 of 143 writes. The other 79 results were 38 unchanged snapshots, 21 with no read-back target, 15 HTTP 404 responses, four read-back `not_found` results, and one `data_not_ready`. The 404s came from write routes for stock, bank movements, CRM children, a shipment child, picking, product costs, and product price lists. The document GETs are a separate gap.
