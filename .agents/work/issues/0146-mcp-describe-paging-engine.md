# 0146: Authenticated `describe` pagination engine, `$defs` dedup, and `property` selector

- status: done
- agent: agent-3
- branch: issue/0146-mcp-describe-paging-engine
- depends-on: -
- touches: internal/mcp/describe_paging.go, internal/mcp/describe_paging_test.go
- docs: -

## Goal

Implement the self-contained `describe` pagination, `$defs` deduplication, and `property` subsection selection engine for P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`) in dedicated files in `internal/mcp/`, in parallel with `0140` and `0145`, so issue `0143` can wire `describe.go` directly onto a tested engine.

## Acceptance criteria

- [x] **AEAD-authenticated `page` token (`describe_paging.go`):**
  - Reuse the AES-GCM random-nonce AEAD pattern from `internal/query/cursor.go:38-75` with purpose prefix `"describe-page/v1"` in the AAD.
  - AAD binds `("describe-page/v1", credential_id, selector, sorted relations, sorted S, property)`.
  - Sealed payload stores `{"v":1,"mode":"fragments"|"chunks","index":N,"grant_hash":"<sha256>","digest":"<sha256>"}`.
  - Distinct error codes/sentinels: `invalid_page` when AEAD open fails (malformed, tampered `mode`, tampered in-range `index`, wrong credential/selector/relations/accounts/property, or out-of-range index) vs `stale_page` when AEAD opens cleanly but `grant_hash` or canonical `digest` no longer matches.
- [x] **`$defs` and shared subtree deduplication:**
  - Before any paging, deduplicate identical `$defs` and shared schema subtrees so normal schemas fit in one call (matching `describeWriteSchema` in `internal/mcp/write_request.go:128-151`).
- [x] **Bounded `property` subsection selector:**
  - Given a canonical `describe` schema document and a `property` path (e.g. `"fields"`, `"body.estoque"`), extract only that subsection plus its local constraints and transitive `$defs` / referenced root-property targets (returning a clear error for unknown property paths).
- [x] **Wire-byte-bounded stateless pagination (Mode 1 + Mode 2):**
  - Measure encoded wire bytes accounting for `encodeResult` duplication (`StructuredContent` + escaped `Content[0].Text` plus page envelope metadata, `internal/mcp/result.go:17-27`).
  - **Mode 1 (fragments):** Envelope `{"mode":"fragments","page_index":1,"total_pages":N,"next_page":"<token>|null","instruction":"...","metadata":{...},"fragments":[{"pointer":"/properties/...","value":...}],"shared_deps":[{"pointer":"/$defs/...","value":...}],"omitted_relations":[...]}`. `metadata` on page 1 only; `omitted_relations` split across pages if needed; `shared_deps` includes both `$defs` and referenced `#/properties/...` targets (`read_schema.go:95-101`).
  - **Mode 2 (last-resort chunks):** Used only when an indivisible property + transitive `$ref` closure (or oversized account list) exceeds the wire bound. Envelope `{"mode":"chunks","page_index":1,"total_pages":N,"next_page":"<token>|null","instruction":"...","schema_digest":"<hex>","chunk":"<utf8-slice>"}`. Splits strictly on valid UTF-8 code-point boundaries.
- [x] **Tests (`describe_paging_test.go`):**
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

- 2026-12-03: Read plan v11, `cursor.go`, `result.go`, `write_request.go` and `read_schema.go`. XERJ found `cursorScope` and `ReadError`. A temporary probe test (removed) showed that large write schemas put `body` behind `$ref` and `allOf`. The `property` walker follows both, and array `items`.
- Change 1: schema walker, `$defs` and shared-subtree dedup, `property` selector.
- Change 2: page token, Mode 1 and Mode 2 paginator, reconstruction.
- Chunk cuts first used a binary search with a full encode for each probe. The chunk test took 162 s under `-race`. JSON escapes each code point on its own, so `chunkPages` now measures each distinct code point once through `encodeResult` and cuts in one pass.
- At an 8 KiB bound, the write schemas that need pages use Mode 2: `body` and its `$ref` closure are one indivisible property. At 32 KiB all write schemas fit in one reply (`TestDescribeWritePages`).
- The advisor tool was not available (`too_many_requests`) while the line was written.
- Cross-check review (`gpt-6-luna xhigh`, sent by the coordinator): one blocker, no minors. `property` lost a `required` that every `anyOf`/`oneOf` branch states. The same logic also reported a nested name as required when only one parent variant required it. `requiresProperty` now answers over the whole path: all alternatives, or any of `allOf`, `$ref` and the local `required`. The fix is in change 1, which introduced the code. Rebased onto `dev` `f8fafb46` (0145).

## Follow-ups

- 0143: give `describePager` the AEAD of `query.TypedReader` (export it or add seal and open methods in `internal/query`). The engine takes a `cipher.AEAD` and does not copy `newCursorCipher`. `describe` also exists without a typed reader, so decide the key for that case.
- 0143: compute `describeCall.Grants` with the same construction as `cursorScope` for the new grant model of 0140.
- 0143: build the response with the schema keywords at the top level. The current `ReadDescription` nests them under `input_schema`, where the engine does not see `$ref`, dedup or `properties`. For schemas of nested relation paths, rewrite their `#/...` references so that they resolve from the document root.
- 0143: set `wireBytes` (plan: 32 to 48 KiB) after it measures the real roots, and test the bytes of the JSON-RPC reply. The engine bounds the encoded `CallToolResult`, not the JSON-RPC envelope.
- 0143: remove `describeWriteSchema` when `describe` calls `dedupeSchema`.
- Cleanup when the parallel work is merged: `replaceBooleanSchemas` (`tools.go`) has the same list of schema keywords as `eachSubschema`, and `objectInputSchema` the same number-preserving decode as `decodeExact`. Use the shared functions. `describe_paging.go` can also be split: schema tools and paginator.

## Result

All of the engine is in `internal/mcp/describe_paging.go`. Nothing calls it yet. 0143 wires it.

Use:

```go
pager := describePager{cipher: aead, wireBytes: bound}
result, err := pager.reply(response, describeCall{
    Credential: id, Selector: describeSelector{"entity", "orders"},
    Relations: relations, Accounts: effectiveAccounts,
    Property: property, Page: page, Grants: grantHash,
})
```

- `response` is any value that encodes to a JSON object. `properties` and `$defs` are at the top level and each `$ref` is a `#/...` pointer from the root. All other members are page 1 `metadata`, but `omitted_relations` is divided among pages.
- Errors that the caller can correct are `query.ReadError` values: `invalid_page`, `stale_page` and `invalid_arguments` (unknown `property`, or a path of more than 16 names). Map them with `typedReadError`. Other errors are internal.
- `reply` selects `property`, then deduplicates, then returns the whole document if it fits, else one page. A page token binds the purpose `describe-page/v1`, credential, selector, relation set, account set and property. The sealed payload holds mode, page index, grant hash and document digest.
- `property` keeps the argument nesting (`body.estoque`), marks required names (a requirement of an `anyOf`/`oneOf` counts only when every branch states it), joins the declarations of `allOf` and alternatives, and adds referenced definitions. A referenced root property is complete, so array pointers stay valid.
- Mode 1 divides by root property. It also divides an inline object property that exceeds one page: a shell with empty `properties`, then one fragment for each of its properties. Each page holds the targets of its references. Anything else that does not fit makes the whole answer Mode 2.
- `reconstructDescribe` is the merge rule in code. Tests compare its output byte for byte with the unpaged answer.
- Empty `shared_deps` and `omitted_relations`, and `metadata` after page 1, are not in the page.

Known gaps:

- Mode 1 does not divide a property that is a `$ref` or an `allOf` composition (all write bodies). At a bound below its own size, such a write schema uses Mode 2 (the largest was about 18 KiB on the wire in the probe).
- Each call builds all pages again (stateless contract).
- No test uses a real read schema, because `TypedReader` needs PostgreSQL. 0143 must test `invoices`.
