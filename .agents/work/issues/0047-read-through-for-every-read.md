# 0047: Every API and MCP read answers, and answers show no Gateway internals

- status: done
- agent: agent-1
- branch: issue/0047-read-through-everywhere
- depends-on: 0046
- touches: internal/mcp, internal/query, internal/proxy (read path), internal/replica, internal/sync (coverage), a new shared read-through package, tests/integration, tests/mockolist
- docs: docs/olist-api.md (if a contract fact is used), README (if it describes MCP results)

## Goal
D0058 (developer decision): the HTTP API and the MCP always answer. A read that the replica cannot answer completely goes to Olist through one shared read-through path, is stored in the replica, and is answered. The MCP may not refuse, or answer empty, because the replica is not synchronized yet. Clients never see that a Gateway or a replica exists: no source, no coverage, no sync state, no replica words in errors. ARCH.md "HTTP API", "MCP", "Replica" and "Security" describe the target.

A live MCP test on the pilot found the gaps (report: `/home/su3h7am/Projects/olist-mcp/.agents/scratch/0047-mcp-report.md`, sections 3.1 to 3.3):

- The MCP reads only the replica (`internal/mcp/read.go`, `t.reader.ReadAgent`). `get_order` gives `{"rows":[],"complete":false}` for 172 of 425 orders whose detail is still queued: the same answer as an ID that does not exist. Same for `get_product` and `get_contact`.
- Every result reports `initial_load_done: false, last_sync: null` although the list scans finished long ago (pilot: `replica_coverage` rows stay empty while `jobs.checkpoint` shows `Stage: detail` with `Offset == Total`).
- `complete` is always `false`, so it carries no meaning.

The mirror already reads through on a replica miss (`internal/proxy/replica.go`, `readAccount`). That code is mirror-only today.

## Acceptance criteria
- [x] One read-through path (connector call on the read-through lane, store in the replica, answer) that both the mirror and the MCP use. No second copy of the fetch-and-record logic.
- [x] MCP detail tools: a record that is missing or has no loaded detail is read from Olist, stored and returned. Only an Olist "not found" gives "not found", and that answer is distinct from every other result.
- [x] MCP search and count tools: when the replica is not complete for that account and resource, or a filter needs data the replica does not hold yet, the tool answers from Olist with the equivalent official parameters. A filter without a replica predicate goes read-through, never "filter has no supported replica predicate". When Olist cannot answer (unreachable, rate limit, reauthorization needed), the MCP gives an agent-level error with a stable code and what to do (for example retry after N s); the HTTP API gives what Olist would give.
- [x] Mirror: verify with tests that list and detail routes read through whenever the replica cannot answer completely; fix what does not.
- [x] Remove every Gateway internal from MCP results and errors and from API responses: `coverage`, freshness, data source, replica, table or predicate words. Paging information (more pages follow) stays. Check API response headers and error bodies too.
- [x] Coverage tells the truth internally: list and detail completeness per account and resource, last sync, lag, last error, used by the read path to choose replica or read-through, and shown on the Sync page. The source of each answer (replica or read-through) is recorded in the access log, where the dashboard can show it.
- [x] If the MCP result keeps a `complete` field, it means only "no more pages" and is correct; otherwise remove it.
- [x] Tests with the fake Olist: replica empty, list loaded with details pending, fully loaded; Olist 404; Olist 429 / unreachable; two accounts with the same Olist IDs (isolation). Read-through respects the policy layer (grants, fixed filters) exactly as a replica read does.
- [x] Gate and integration green.

## Notes
- Design is decided (D0058). If the shape of a tool result must change, keep the change small and note it in the log; if it needs a new design choice, write a proposal.
- The other findings of the report (date filters, enum schemas, receivables and stock tools, error codes, tool metadata, account discovery, `instructions`) are not part of this issue. List anything you find on them under Follow-ups.
- Read-through uses budget lane `read-through` (D0057): ahead of sync, behind live.

## Log

- The shared read path reuses the connector and recorder. The Gateway already passes the proxy to the MCP for writes. The proxy can also supply the authorized read operation through that wiring. XERJ: `olistmcp-src internal/proxy/replica.go:27`, `olistmcp-src internal/query/agent.go:88`, `olistmcp-src internal/gateway/gateway.go:115`, `olistmcp-src internal/storage/sync_status.go:30` (indexed commit `7d86ceaa652b`, verified in this workspace).
- XERJ contract references, verified against the canonical schema with SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`: `olist-api olist-api-v3/operations/get_pedidos.md:1`, `get_contatos.md:1`, `get_produtos.md:1`, `get_pedidos-idPedido.md:1`, `get_contatos-idContato.md:1`, `get_produtos-idProduto.md:1`. The list responses use offset paging. Order relation tools apply their IDs to returned customer or item records under the same operation grants. Product price-list reads store product identity and do not set the default list price.
- Storage, server and Gateway wiring record the read source and read-through request count. The Sync and Access log views and the dashboard demo fixtures use these internal fields. These files extend the read change outside the issue's original `touches` list. After issue 0048 took migration 018, this change uses 019 and 020.
- Successful MCP pages keep `complete` with one meaning: no more pages follow. Account errors include a code and action and omit `complete` for that account. An ERP HTTP error received by the mirror keeps its status, body and permitted headers. The mirror uses a local error if the ERP sends no usable response.

## Follow-ups

- The official order, contact and product lists do not guarantee ID order. A cold MCP keyset search can require a full scan. If it reaches the request time or rate limit, it reports an ERP error. An offset cursor could reduce this cost. A cursor change needs a decision before implementation.

## Result

The API mirror and MCP use the same read-through path for missing data and incomplete queries. MCP tools return ERP data, page positions and actionable errors. The dashboard shows list and detail coverage on Sync and the read source on Access log. The contract uses offset paging. Large MCP searches that must preserve ID order can reach the request deadline before they read all pages.

`mise run gate` and `mise run integration` passed on `dev` at `f485fa17`, with PostgreSQL 18 and fake Olist. Migration 020 recovered list observation times for a saved detail-stage checkpoint and a completed sync. It left an unfinished list without a date. Chromium verified the Sync and Access log dialogs at seven widths in light and dark themes, including keyboard open and close on Access log. The dialogs were 343 px wide at 390 px and 672 px at 1920 and 2560 px. No live Olist calls were made.
