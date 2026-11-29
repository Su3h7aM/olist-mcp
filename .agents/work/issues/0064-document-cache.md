# 0064: Binary documents are served from a local cache, not from a tool result

- status: open
- agent: -
- branch: issue/0064-document-cache
- depends-on: -
- touches: internal/proxy (mirror route), internal/storage, internal/admin (if a status view is needed), compose files, docs
- docs: ARCH.md (HTTP API, storage), docs/runbooks

## Goal

Some documented GETs return a file, not data: `GET /notas/{idNota}/comprovante` returns `application/pdf`, `text/html` or `image/png` (verified in the pinned spec). A tool result must not carry a PDF: it is not a query answer, it is a document, and an agent cannot use it.

The Gateway already uses an S3-compatible store for backups (D0054). Reuse that store as a document cache.

## Acceptance criteria

- [ ] The HTTP API serves the document from the cache when present; on a miss it fetches from Olist, stores it, and serves it.
- [ ] The cache key includes account, document type and Olist ID, plus the content type; a rewritten document is refetched, not served stale (the Olist response is written after a successful fetch, and a change in the source invalidates the entry).
- [ ] The MCP returns a URL to the Gateway route for a document, never the bytes, in a field named for the document. Tool result size is unchanged.
- [ ] The route follows the same policy as the parent module (`Notas Fiscais`, read) and leaves one access-log row per request, with cache hit or miss.
- [ ] Failure of the cache does not fail the request: a cache write failure is logged and the document is served from the fetch.
- [ ] Size limit per document, content-type allowlist (the three documented types), and a timeout on the fetch.
- [ ] Tests with the fake Olist: miss then hit, a changed document, an oversized document, a cache write failure, and an ungranted module.

## Notes

- Do not add a new dependency if the existing S3 client covers it; the store settings come from configuration like the backup ones (D0043).
- The bytes never pass through the read compiler; documents are not part of the query surface.

## Log

## Follow-ups

## Result
