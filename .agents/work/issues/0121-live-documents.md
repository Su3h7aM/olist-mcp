# 0121: Live documents in the HTTP API and the MCP

- status: done
- agent: agent-2
- branch: issue/0121-live-documents
- depends-on: none
- touches: internal/proxy, internal/mcpserver (or the MCP package), internal/catalog (data only), internal/policy (grants, data only), internal/olistfake and the sandbox checker, tests, docs/mcp.md, docs/replica-parity.md
- docs: docs/mcp.md

## Goal

Developer requirement for V1 (2026-11-30): the five Olist routes that the replica does not store (D0068, `internal/sync/testdata/parity_exclusions.tsv`) must be available to clients through BOTH the HTTP API (mirror) and the MCP, as a live fetch from Olist on each request:

- `ObterXmlNotaFiscalAction` `GET /notas/{idNota}/xml`
- `ObterLinkNotaFiscalAction` `GET /notas/{idNota}/link`
- `ObterComprovanteNotaFiscalAction` `GET /notas/{idNota}/comprovante` (binary: PDF, HTML, PNG)
- `ObterEtiquetasAgrupamentoAction` `GET /expedicao/{idAgrupamento}/etiquetas`
- `ObterEtiquetasExpedicaoAgrupamentoAction` (labels of one shipment in a grouping; see the catalog for the path)

Coordinator finding (not fully confirmed): the HTTP proxy has `readDocument` for the proof (D0068). No MCP code names any of the five operations, so the MCP probably cannot reach them. The sandbox check has no row for them.

## Design rules

- Live fetch only, no cache (D0068). Same policy layer as every read: credential grants per module (D0065), account resolution, live rate-limit lane, upstream size and time limits, response validation, `Content-Security-Policy: sandbox` for the proof.
- One mechanism driven by data (catalog or registry), not five handlers. No per-route branches in shared code.
- MCP: expose them in a way that fits the existing tool design (read tool, `describe`, D0077 compact listing). Recommended: one read-only tool for live documents (argument: document kind from an enum built from the data, the owner ID, the account), or a live mode of the read tool if that is cleaner. Text results (XML, link, label URLs) as text; the binary proof as an MCP embedded resource (blob with its media type), within a size limit. If the choice needs a decision beyond this, write a proposal and continue with the recommended option.
- An agent must find them: `describe` and the tool description name them.

## Acceptance criteria

- [x] HTTP API: each of the five routes answers through the mirror with a live fetch (tests with the fake Olist).
- [x] MCP: each of the five is reachable, grant-checked, and returns the document or link (tests).
- [x] Ungranted credential answers like an unknown document; an absent owner answers not found.
- [x] Sandbox checker: one row per document kind, against the fake (the fake already serves fictional documents).
- [x] docs/mcp.md and docs/replica-parity.md say how a client gets them. Gate passes.

## Log

- The catalog assigns invoice and shipping read scopes to the five operations. The proxy already checks the proof media type and uses the live lane. General HTTP JSON reads supplied the four JSON responses before this change.
- P0121-1 records the MCP embedded proof requirement from this brief, which changes the MCP part of D0068.
- Verified `olist-api olist-api-v3/operations/get_notas-idNota-xml.md:1`, `get_notas-idNota-link.md:1`, `get_notas-idNota-comprovante.md:1`, `get_expedicao-idAgrupamento-etiquetas.md:1` and `get_expedicao-idAgrupamento-expedicao-idExpedicao-etiquetas.md:1` (contract SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- Wired the shared reader in `internal/gateway/gateway.go` and corrected the proof description in `docs/olist-api.md`.
- Verified `mcp-go go-sdk/mcp/content.go:302` (`13d3c71f7f58d668d74ed67df680e686e9e09709`) for the embedded resource wire format. The 128 KiB result limit includes base64 and JSON overhead.

## Result

The five HTTP routes and the MCP `read_document` tool use one grant-checked live fetch. The MCP returns XML, invoice links, and label URLs as JSON text. It returns a proof as an embedded resource below the 128 KiB encoded result limit. Use the HTTP proof route for larger documents.

`mise run gate` passed. Five focused race integration tests passed, including `TestLiveDocuments`, which checks both interfaces, discovery, permissions, missing owners, and a new fetch on each request. An isolated run of the sandbox checker printed five successful document rows against fictional owners. The test used loopback servers and the pinned contract.

## Follow-ups

- P0121-1 records the change to D0068 for the coordinator.
