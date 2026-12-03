# 0146: Authenticated `describe` pagination engine, `$defs` dedup, and `property` selector

- status: in-progress
- agent: agent-3
- branch: issue/0146-mcp-describe-paging-engine
- depends-on: -
- touches: internal/mcp/describe_paging.go, internal/mcp/describe_paging_test.go
- docs: -

## Goal

Implement the self-contained `describe` pagination, `$defs` deduplication, and `property` subsection selection engine for P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`) in dedicated files in `internal/mcp/`, in parallel with `0140` and `0145`, so issue `0143` can wire `describe.go` directly onto a tested engine.

## Acceptance criteria

- [ ] **AEAD-authenticated `page` token (`describe_paging.go`):**
  - Reuse the AES-GCM random-nonce AEAD pattern from `internal/query/cursor.go:38-75` with purpose prefix `"describe-page/v1"` in the AAD.
  - AAD binds `("describe-page/v1", credential_id, selector, sorted relations, sorted S, property)`.
  - Sealed payload stores `{"v":1,"mode":"fragments"|"chunks","index":N,"grant_hash":"<sha256>","digest":"<sha256>"}`.
  - Distinct error codes/sentinels: `invalid_page` when AEAD open fails (malformed, tampered `mode`, tampered in-range `index`, wrong credential/selector/relations/accounts/property, or out-of-range index) vs `stale_page` when AEAD opens cleanly but `grant_hash` or canonical `digest` no longer matches.
- [ ] **`$defs` and shared subtree deduplication:**
  - Before any paging, deduplicate identical `$defs` and shared schema subtrees so normal schemas fit in one call (matching `describeWriteSchema` in `internal/mcp/write_request.go:128-151`).
- [ ] **Bounded `property` subsection selector:**
  - Given a canonical `describe` schema document and a `property` path (e.g. `"fields"`, `"body.estoque"`), extract only that subsection plus its local constraints and transitive `$defs` / referenced root-property targets (returning a clear error for unknown property paths).
- [ ] **Wire-byte-bounded stateless pagination (Mode 1 + Mode 2):**
  - Measure encoded wire bytes accounting for `encodeResult` duplication (`StructuredContent` + escaped `Content[0].Text` plus page envelope metadata, `internal/mcp/result.go:17-27`).
  - **Mode 1 (fragments):** Envelope `{"mode":"fragments","page_index":1,"total_pages":N,"next_page":"<token>|null","instruction":"...","metadata":{...},"fragments":[{"pointer":"/properties/...","value":...}],"shared_deps":[{"pointer":"/$defs/...","value":...}],"omitted_relations":[...]}`. `metadata` on page 1 only; `omitted_relations` split across pages if needed; `shared_deps` includes both `$defs` and referenced `#/properties/...` targets (`read_schema.go:95-101`).
  - **Mode 2 (last-resort chunks):** Used only when an indivisible property + transitive `$ref` closure (or oversized account list) exceeds the wire bound. Envelope `{"mode":"chunks","page_index":1,"total_pages":N,"next_page":"<token>|null","instruction":"...","schema_digest":"<hex>","chunk":"<utf8-slice>"}`. Splits strictly on valid UTF-8 code-point boundaries.
- [ ] **Tests (`describe_paging_test.go`):**
  - Unpaged passthrough when under wire bound.
  - `$defs` deduplication reduces repeated subtrees without changing semantics.
  - `property` subsection extraction (top-level property, nested `body.<prop>`, transitive `$defs`, unknown path error).
  - Full canonical reconstruction tests (rebuilding the exact unpaged canonical JSON from pages) for:
    - Mode 1: duplicate `shared_deps` deduplication, conflicting `shared_deps` error detection, `#/properties/...` refs, paged `omitted_relations`.
    - Mode 2: indivisible oversized property with `$ref` and cyclic `$ref`, oversized account list, multi-byte non-ASCII UTF-8 text (Portuguese accents/emojis) split across chunk boundaries.
  - AEAD `page` token validation: tampered bytes, altered `mode`, altered in-range `index`, changed `relations`/`accounts`/`credential`/`property` -> `invalid_page`; changed `grant_hash` or canonical response `digest` -> `stale_page`.
  - Wire-byte measurement confirms every encoded page (`encodeResult` dual-copy) stays within the configured wire bound.
  - `go test -race ./internal/mcp/...` and `mise run lint` pass.

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11, "Shared `describe`" and "Wire byte bound and executable stateless pagination contract").
- Parallelism rule: stay strictly inside new files `internal/mcp/describe_paging.go` and `internal/mcp/describe_paging_test.go`. Do **not** edit `describe.go`, `describe_test.go`, `transport.go`, `write_request.go`, or any file outside `touches:`.

## Log

## Follow-ups

## Result
