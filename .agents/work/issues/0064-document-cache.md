# 0064: Serve invoice documents through the HTTP mirror

- status: done
- agent: agent-3
- branch: issue/0064-document-cache
- depends-on: -
- touches: internal/proxy (mirror route), internal/storage, internal/admin (if a status view is needed), compose files, docs
- docs: ARCH.md (HTTP API, storage), docs/runbooks

## Goal

Fetch the invoice document from Olist when the client calls `GET /notas/{idNota}/comprovante`. Serve PDF, HTML or PNG through the HTTP mirror. Keep document bytes out of the replica and MCP.

## Acceptance criteria

Changed by the developer on 2026-11-29 (P0064-1): no cache and no S3 client now.

- [x] The HTTP API serves `GET /notas/{idNota}/comprovante` by a fetch from Olist on each request. The documented query parameters (`format`, `layout`) pass through.
- [x] Content-type allowlist (the three documented types), a size limit per document and a timeout on the fetch. A response outside these limits is an explicit error, never a partial body.
- [x] The route follows the policy of the parent module (`Notas Fiscais`, read) and writes one access-log row per request.
- [x] The bytes never enter the replica, the read compiler or an MCP tool result. The MCP URL field comes with the invoice descriptor in 0060 (follow-up), not in this issue.
- [x] Tests with the fake Olist: each allowed type, an oversized document, a disallowed type, a timeout, and an ungranted module.
- [x] If the mirror already serves this route, the issue is the limits, the tests and the docs only. Do not add a second route.

## Log

- 2026-11-29: Stopped before implementation. The backup client is pgBackRest in the PostgreSQL container (`compose.backup.yaml`); `go.mod` has no S3 client. P0064-1 asks for a client and freshness decision. The documented operation also has a `layout` parameter, so the cache key must distinguish layouts. The contract does not specify an HTTP validator or change notification. The typed query surface and invoice descriptor are not yet available (issue 0060). Sources: `olist-api olist-api-v3/operations/get_notas-idNota-comprovante.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`); `compose.backup.yaml:1` and `internal/proxy/request.go:33` (base commit `ef26fa53`).

- 2026-11-29: The catalog already listed the document operation. The mirror rejected it because its response is not JSON. The existing handler now uses the invoice detail grant for the same account. It checks the document query with the catalog, uses the live fetch path, and reports the document operation for access logging. The test fixtures in `tests/integration` verify the route and the persisted log row. Sources: `olistmcp-src internal/catalog/catalog_gen.go:128`, `internal/proxy/request.go:33`, `internal/olist/client.go:133` and `internal/server/observe.go:198` (base commit `ef26fa53`).

## Follow-ups

- Issue 0060 adds the MCP URL field with the invoice descriptor. Use the invoice module read grant when the module policy replaces operation grants.
- The coordinator must update the document-read entry in `ARCH.md` to match P0064-1.

## Result

The HTTP mirror serves `GET /v1/notas/{idNota}/comprovante` with one account that grants `ObterNotaFiscalAction`. The route uses the standard upstream byte and time limits. The Gateway validates the full response before it sends document bytes.

`mise run gate` and `mise run integration` passed. The integration test used fake Olist and PostgreSQL 18. It confirmed one persisted access-log row for the document request.
