# 0144: `<module>_write`/`_delete` tools, JSON-string unwrap, docs, sandbox checker, and cutover gates

- status: open
- agent: -
- branch: issue/0144-mcp-module-writes-cutover
- depends-on: 0142, 0143
- touches: internal/mcp/, cmd/sandbox-check/, docs/mcp.md, docs/, tests/
- docs: docs/mcp.md, README.md

## Goal

Implement Steps 4 and 5 of P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`): wire `<module>_write` and `<module>_delete` handlers (validation order, JSON-string `body` unwrap with 4 MiB wire / 2 MiB decoded caps, outgoing-request fingerprint replay parity for JSON and multipart, bounded unused-argument errors, audit attribution), remove legacy tools (`read`, `read_document`, 143 individual write tools), update docs/profiles/sandbox checker, and prepare/run pre-cutover verification gates.

## Acceptance criteria

- [ ] **Write & delete handlers:** Follow Steps 1–5 validation order (grant resolution before per-action/body validation, unified selector/account refusals, bounded top-level accepted-argument list + `describe` call on unused arguments). Cross-module effect warnings preserved in both listings and `describe {action}`.
- [ ] **JSON-string `body` unwrap & size caps:** Unwrap JSON-string `body` once into raw JSON bytes; preserve existing outgoing-request fingerprint (`json.Compact` for JSON, `encodeMultipart` for multipart) so existing write-log entries replay across cutover. Enforce `writes.MaxBodyBytes` (2 MiB) on decoded bytes and allow 4 MiB wire cap for escaped string `body` in `internal/mcp/transport.go:39,60,89-102`; test near-2-MiB native and escaped forms, decoded >2 MiB rejection, escaped >4 MiB rejection, and HTTP 413 transport exception (>16 KiB non-write).
- [ ] **Audit attribution:** Handlers set `report.OperationID` and `report.Route = spec.name` after Step 3; cross-module writes attribute audit to resolved `OperationID` and calling module's fixed filters only.
- [ ] **Legacy tool removal & sandbox checker:** Remove legacy `read`, `read_document`, and 143 individual write tools; update `sandbox-check` and all integration tests to the 56-tool surface.
- [ ] **Docs & profiles:** Update `docs/mcp.md` (old-to-new map, hierarchical grants, cursor-scope rule, `<relation>_id` existence-probing security note, key-scoped idempotence, per-account aggregates, reconnect/refresh after any grant change, recommended profiles, runnable examples) and `README.md`.
- [ ] **Pre-cutover gates recorded in issue log:** Small-model evaluation task set (on final measured listing, including paged `describe` task and `document` string/object asymmetry) and client check (pilot + strict-schema client, prompt rate, `idempotentHint` retry behavior, token measurement).

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11) for complete write/delete rules, test matrix, and pre-cutover gate criteria.
- Wait for `0142` and `0143` to merge before starting.

## Log

## Follow-ups

## Result
