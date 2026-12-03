# 0145: JSON-string body unwrap, 4 MiB escaped wire cap, and reviewed destructive table

- status: done
- agent: agent-2
- branch: issue/0145-mcp-write-body-unwrap-destructive
- depends-on: -
- touches: internal/mcp/transport.go, internal/mcp/write_request.go, internal/mcp/write_multipart.go, internal/mcp/write_destructive.tsv, internal/mcp/write_destructive.go, internal/mcp/write_destructive_test.go, internal/mcp/write_body_unwrap_test.go
- docs: -

## Goal

Implement two self-contained P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`) building blocks in parallel with `0140`:
1. **JSON-string `body` unwrap + 4 MiB wire cap / 2 MiB decoded cap:** allow write/delete tools to accept `body` as a JSON string (unwrapped once into raw JSON bytes before entering the existing write pipeline), preserving exact outgoing-request fingerprint equivalence for JSON (`json.Compact`) and multipart (`encodeMultipart`), while enforcing `writes.MaxBodyBytes` (2 MiB) on decoded bytes and allowing a bounded 4 MiB wire cap for escaped string `body` in `internal/mcp/transport.go`.
2. **Reviewed destructive table:** add a reviewed TSV file (`internal/mcp/write_destructive.tsv`) next to `write_descriptions.tsv` classifying every one of the 143 write operations (`destructive`: `true`/`false`) plus a loader and unit test verifying 100% coverage of all 143 operations and module-level aggregation.

## Acceptance criteria

- [x] **Reviewed destructive table (`internal/mcp/write_destructive.tsv` + `write_destructive.go`):**
  - Embedded TSV next to `write_descriptions.tsv` with one row per write operation (`operation_id`, `destructive` bool, brief reason).
  - `destructive = true` for any operation that replaces, removes, cancels, reverses, or deletes state; `false` for additive-only operations.
  - Exported/package helper to query per-operation `destructive` and per-slice/module `destructiveHint` (`true` if any operation in the tool's action set is destructive).
  - Unit test (`write_destructive_test.go`) verifies every one of the 143 write operations in the catalog has exactly one row, no unknown operations exist, and no malformed rows exist.
- [x] **JSON-string `body` unwrap (`internal/mcp/write_request.go`):**
  - When `body` is a JSON string for an action expecting a structured body, unwrap the string once into raw JSON bytes and pass those bytes into the existing write pipeline.
  - JSON requests still pass through `json.Compact` (`write_request.go:276-280`), preserving member order and number spelling so native vs JSON-string inputs produce equal fingerprints iff their `json.Compact` bytes match (reordered keys or different number spelling yield different bytes -> `idempotency_conflict`).
  - Multipart requests still bypass `json.Compact` and pass through `encodeMultipart` (`write_multipart.go:57-119`), so reordered top-level keys in a native or JSON-string multipart body yield identical outgoing request bytes and fingerprint.
  - Unwrapped bytes are strictly bounded by `writes.MaxBodyBytes` (2 MiB).
- [x] **Wire vs decoded size limit (`internal/mcp/transport.go`):**
  - Keep `writes.MaxBodyBytes` (2 MiB) for native JSON object/array bodies and for decoded/unwrapped bytes.
  - Allow a separate bounded wire cap (`maxEscapedBodyBytes = 2 * writes.MaxBodyBytes`, 4 MiB) when `body` is a JSON string in `MaxRequestBodyBytes`, `http.MaxBytesReader`, and `fitsWriteRequest` (`transport.go:39,60,89-102`).
  - Non-write requests above `maxRequestBytes` (16 KiB) continue to fail with HTTP 413 at the transport layer.
- [x] **Tests (`write_body_unwrap_test.go`, `write_destructive_test.go`):**
  - Native vs JSON-string JSON body: identical `json.Compact` bytes produce identical outgoing body/fingerprint; reordered JSON keys produce different bytes; invalid JSON string rejected.
  - Native vs JSON-string multipart body: reordered top-level keys produce identical outgoing multipart bytes/boundary; changed field/file value produces different bytes.
  - Size limits: near-2-MiB JSON body succeeds in both native and escaped JSON-string forms; decoded > 2 MiB rejected; escaped wire string > 4 MiB rejected with HTTP 413; non-write > 16 KiB rejected with HTTP 413.
  - `go test -race ./internal/mcp/...` and `mise run lint` pass.

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11, "`<module>_write` and `<module>_delete`" and "Destructive table").
- Parallelism rule: `0140` is running in parallel and edits `internal/mcp/transport_test.go` and `internal/mcp/writes_test.go`. Do **not** edit `transport_test.go`, `writes_test.go`, or `describe_test.go`; put all new tests in `write_body_unwrap_test.go` and `write_destructive_test.go`.

## Log

- Added the operation classification table and coverage test. Stock updates and service conversion can change existing state. The Olist contract lists them as POST operations.

- Added string body validation, decoded and wire limits, deterministic request tests, and table-based destructive hints.
- `go test -race ./internal/mcp/...` and `mise run lint` passed.

- Applied the coordinator review: shared TSV and JSON-string helpers, three destructive classifications, and an exact 2 MiB boundary test.

## Follow-ups

## Result

Write tools accept native or JSON-string structured bodies and preserve outgoing JSON and multipart bytes for retries. The transport limits native and decoded bodies to 2 MiB and escaped string bodies to 4 MiB. The embedded table classifies all 143 write operations and supplies destructive hints. Escape-heavy near-2-MiB bodies, such as strings using repeated `\u00XX`, can exceed the 4 MiB wire cap and receive HTTP 413.
