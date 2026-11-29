# 0047: Every API and MCP read answers, and answers show no Gateway internals

- status: in-progress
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
- [ ] One read-through path (connector call on the read-through lane, store in the replica, answer) that both the mirror and the MCP use. No second copy of the fetch-and-record logic.
- [ ] MCP detail tools: a record that is missing or has no loaded detail is read from Olist, stored and returned. Only an Olist "not found" gives "not found", and that answer is distinct from every other result.
- [ ] MCP search and count tools: when the replica is not complete for that account and resource, or a filter needs data the replica does not hold yet, the tool answers from Olist with the equivalent official parameters. A filter without a replica predicate goes read-through, never "filter has no supported replica predicate". When Olist cannot answer (unreachable, rate limit, reauthorization needed), the MCP gives an agent-level error with a stable code and what to do (for example retry after N s); the HTTP API gives what Olist would give.
- [ ] Mirror: verify with tests that list and detail routes read through whenever the replica cannot answer completely; fix what does not.
- [ ] Remove every Gateway internal from MCP results and errors and from API responses: `coverage`, freshness, data source, replica, table or predicate words. Paging information (more pages follow) stays. Check API response headers and error bodies too.
- [ ] Coverage tells the truth internally: list and detail completeness per account and resource, last sync, lag, last error, used by the read path to choose replica or read-through, and shown on the Sync page. The source of each answer (replica or read-through) is recorded in the access log, where the dashboard can show it.
- [ ] If the MCP result keeps a `complete` field, it means only "no more pages" and is correct; otherwise remove it.
- [ ] Tests with the fake Olist: replica empty, list loaded with details pending, fully loaded; Olist 404; Olist 429 / unreachable; two accounts with the same Olist IDs (isolation). Read-through respects the policy layer (grants, fixed filters) exactly as a replica read does.
- [ ] Gate and integration green.

## Notes
- Design is decided (D0058). If the shape of a tool result must change, keep the change small and note it in the log; if it needs a new design choice, write a proposal.
- The other findings of the report (date filters, enum schemas, receivables and stock tools, error codes, tool metadata, account discovery, `instructions`) are not part of this issue. List anything you find on them under Follow-ups.
- Read-through uses budget lane `read-through` (D0057): ahead of sync, behind live.

## Log

- The shared read path reuses the connector and recorder. The Gateway already passes the proxy to the MCP for writes. The proxy can also supply the authorized read operation through that wiring. XERJ: `olistmcp-src internal/proxy/replica.go:27`, `olistmcp-src internal/query/agent.go:88`, `olistmcp-src internal/gateway/gateway.go:115`, `olistmcp-src internal/storage/sync_status.go:30` (indexed commit `7d86ceaa652b`, verified in this workspace).

## Follow-ups

## Result
