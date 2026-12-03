# 0143: `<module>_read` tools, documents, unified refusals, and enhanced `describe`

- status: open
- agent: -
- branch: issue/0143-mcp-module-reads-describe
- depends-on: 0140, 0141, 0142
- touches: internal/mcp/, internal/query/, internal/proxy/, tests/integration/
- docs: docs/mcp.md

## Goal

Implement Step 3 of P0140 (D0086, `.agents/scratch/mcp-modules/plan.md`): wire `<module>_read` handlers (with route guard before `DisallowUnknownFields`, nested `document` object on `invoices_read`/`shipping_read`, singleton `account_information_read` rule, whole-query account eligibility universe `S`, and unified public refusals) and upgrade `describe` with `entity`/`action`/`document`/`relations`/`property`, `$defs` deduplication, root-specific hints, and AEAD-authenticated Mode 1/Mode 2 stateless pagination.

## Acceptance criteria

- [ ] **Route guard & validation order (Steps 1–5):** Resolve selector (`entity` or `document.kind`) and accounts against tool module and grants before `TypedReader.Read` runs `DisallowUnknownFields()`. Unknown, denied, and wrong-module selectors return the exact same public refusal listing only valid granted values for that tool plus the neutral hint. Mask `deniedReadModule` in query/dimension/nested-match paths as the same bounded `invalidArgument` refusal; keep real reason in audit log. Pass only the calling module's granted entity slice to error helpers (`typed_request.go:49-50`); dedicated error for `id` on `order_items`.
- [ ] **Documents in `<module>_read`:** `invoices_read` (`invoice_xml`, `invoice_link`, `invoice_proof`) and `shipping_read` (`shipment_group_labels`, `shipment_labels`) accept `entity` OR `document` (never both) checked at Step 2. Fake-server parity tests for all 5 document kinds.
- [ ] **Account selection & eligibility universe `S`:** Default omitted `accounts` applies only to list/aggregate reads and `describe`; known-ID reads and documents require 1 explicit account; singleton `account_information_read` follows `policy.go:66-77,101-103` (tested for omitted 1-account, omitted 2+-accounts, single, multiple). Whole-query intersection refusal returns `eligible_accounts` subset or bounded empty-intersection refusal without leaking accounts outside `S`.
- [ ] **Enhanced `describe`:** Supports exactly one selector (`entity`, `action`, `document`), `relations` (entity-only), `accounts`, `property` bounded subsection selector, and `page`. Preserves full metadata parity, mandatory cross-module `effects` notes on actions, root-specific hints with generated runnable `include` examples, `$defs` deduplication, measured wire bound (32–48 KiB), AEAD-authenticated `page` token reusing `internal/query/cursor.go:38-75` with `"describe-page/v1"` AAD and `invalid_page` vs `stale_page` separation, Mode 1 fragments + Mode 2 chunks with full reconstruction tests.
- [ ] **Audit alignment:** Handlers set `report.OperationID` and `report.Route = spec.name` after Step 3; `internal/proxy` audit route attribution stays aligned; dashboard report filters accept old and new route names.

## Notes

- Read `.agents/scratch/mcp-modules/plan.md` (v11) for complete `describe` envelopes, merge/reconstruction rules, and test matrix.
- Wait for `0140`, `0141`, and `0142` to merge before starting.

## Log

## Follow-ups

## Result
