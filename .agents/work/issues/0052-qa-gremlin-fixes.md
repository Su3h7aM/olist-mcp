# 0052: Fixes from the gremlin QA

- status: done
- agent: agent-1
- branch: issue/0052-qa-fixes
- depends-on: 0047, 0051
- touches: internal/writes, internal/proxy (headers, 405, conta tagging), internal/server, internal/mcp/transport.go, internal/web (assets handler, form parsing), tests/integration
- docs: docs/olist-api.md or README (MCP request size limit, if documented)

## Goal
A gremlin QA run (2026-11-29, fake Olist, fictional data) found no crash, auth bypass, cross-account read or leak. It found the problems below. Report with exact reproductions: `/home/su3h7am/Projects/olist-mcp/.agents/scratch/qa-gremlin/REPORT.md` (sections M1 to L7, I1). H1 (internal words in MCP answers) was fixed by 0047.

## Acceptance criteria
- [x] M1: a write whose `Idempotency-Key` is already claimed or finished answers `409 idempotency_conflict` (or the stored result) without waiting for the Olist budget. Only the request that wins the key waits for the budget. Exactly one write still reaches Olist. Test with concurrent duplicates.
- [x] M2: every authenticated HTTP API and MCP response, errors included, carries `Cache-Control: no-store`.
- [x] M3: the MCP does not advertise a capability that the stateless transport cannot serve (`tools.listChanged`), in `initialize` and `server/discover`.
- [x] L1: a dashboard form posted as `multipart/form-data` gets a clear answer (parsed correctly, or `415` with a message), not "Invalid form token".
- [x] L2: a `405` from the mirror lists the methods the route really serves in `Allow`, from the catalog.
- [x] L3: `/assets/` and other asset directories give `404`; only named files are served.
- [x] L5: MCP write tools accept bodies that the mirror accepts (up to the same 2 MiB write limit); read tools keep a small limit. The limits are documented in the tool descriptions or the docs.
- [x] L6: coordinator decision: a detail response of the HTTP API carries `conta` like a list item (one rule: every item the mirror returns carries `conta`).
- [x] L7: an MCP POST with bytes after the JSON-RPC message gives `400`.
- [x] I1: `/v1` and other paths outside the mirror give the same JSON error shape as `/v1/...`.
- [x] Gate and integration green.

## Notes
- L4 (non-loopback listen address) stays as it is: Compose binds the listeners inside the container, and the host publishes them on loopback only (D0042, `docs/runbooks/gateway-compose.md`).
- Clients never see Gateway internals (D0058): new error messages describe the request, not the Gateway.

## Log

- M1: XERJ found `internal/writes/service.go:98` and `internal/writes/log.go:1`. The request claims the durable key before it waits for a token or budget. A confirmed pre-send failure releases the claim so the same request can retry. Exact replays and uncertain results follow D0055. The concurrent regression failed before the fix and passed with the mirror write tests under `-race`.
- M2, L2, L6, I1: XERJ found the shared response code in `internal/proxy/errors.go:45`. The API sets `no-store`, calculates `Allow` from the served catalog operations, adds `conta` to detail records, and gives unknown paths the mirror JSON error. The new HTTP assertions failed before the fix. Proxy and server unit tests, mirror parity tests, and the quote write test passed under `-race`.
- M2, M3, L5, L7: XERJ found `mcp-go go-sdk/mcp/client.go:313` and `go-sdk/mcp/mcp_test.go:4562` (corpus pin `13d3c71f7f58d668d74ed67df680e686e9e09709`). The installed v1.8.0 SDK uses the configured tool capability in both discovery responses and sets its own cache header. The MCP now sends `no-store`, omits `listChanged`, checks the complete JSON message, and shares the mirror's 2 MiB write body limit. The tests failed before the fix and passed under `-race`.
- L1, L3: XERJ found `internal/web/web.go:126` and `internal/web/assets.go:35`. The dashboard returns HTTP 415 with the accepted form type and HTTP 404 for asset directories. Unit checks failed before the fix and passed under `-race`. On the demo at port 8811, Chromium verified keyboard sign-in, asset caching, asset 404s and multipart 415 in Light, Dark and System. The sign-in fields measured 40 px at all seven widths from 390 to 2560 px. The measurements and screenshots are in `.agents/scratch/0052/`. Other dashboard flows were outside this browser check.

## Follow-ups

## Result

The mirror and MCP reject conflicting writes before the budget wait. The concurrent test held both Olist slots, received seven conflicts and recorded one upstream call for the contested key. A retry of the same request replays the stored result when available and gives `write_uncertain` when there is no safe result, as D0055 specifies.

Authenticated API and MCP responses use `Cache-Control: no-store`. Mirror method errors list the served catalog methods, detail records carry `conta`, and unmatched API paths return the mirror JSON error. MCP handshakes omit the tool-list change capability. MCP POST accepts one JSON-RPC message, with 16 KiB for the request outside the `body` of a write tool and 2 MiB for that `body`. The dashboard refuses multipart forms with HTTP 415 and asset directories with HTTP 404.

`mise run gate` passed. `mise run integration` passed against temporary PostgreSQL with fake Olist. The issue line is based on `dev` at `6adaf503`.
