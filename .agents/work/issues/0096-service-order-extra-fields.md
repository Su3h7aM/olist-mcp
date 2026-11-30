# 0096: Service orders accept fields that the contract does not document

- status: done
- agent: coordinator
- branch: issue/0096-service-order-extra-fields
- depends-on: 0089, 0094
- touches: internal/replica (service order decoder)
- docs: -

## Goal

Found on the pilot after 0094 (coordinator, 2026-11-30). The service-order list sweep completed (1244 distinct rows), but every detail failed. The 0093 log line: `stage detail; unknown service order field`, `operation_id` `ObterOrdemServicoAction`, `http_status` 200. The 0089 decoder refused any key outside a fixed allowlist. The live detail has `formaPagamento` (null in the sample of 8), which `ObterOrdemServicoModelResponse` does not document. All other contract keys are present.

## Acceptance criteria

- [x] The decoder checks the identity only. Undocumented keys stay in `raw`; typed columns read the documented keys as before.
- [x] Unit regression: a list item and a detail with undocumented keys are accepted. Revert-check: the test fails on the old decoder.
- [x] `mise run gate` and `mise run integration` green.

## Log

- 2026-11-30: removed `serviceOrderListFields`, `serviceOrderDetailFields` and the allowlist loop. A replica must not stop on an added upstream field. Key-only live shape recorded in `.agents/scratch/shapes/0093-shapes.txt` (not versioned).
- Revert-check: `TestServiceOrderAcceptsUndocumentedFields` fails on the old decoder, passes with the fix.

## Follow-ups

- Other decoders with a key allowlist would fail the same way. Search for allowlists in `internal/replica` and make them identity-only, unless a check protects a real ambiguity.

## Result

Service-order details sync on the pilot. `formaPagamento` stays in `raw`.
