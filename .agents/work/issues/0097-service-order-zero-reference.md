# 0097: Service-order details read the live forms: zero references and decimal commas

- status: done
- agent: coordinator
- branch: issue/0097-service-order-zero-reference
- depends-on: 0096
- touches: internal/replica (service order references, shared numeric cast), tests/integration (service order fixture)
- docs: -

## Goal

Found on the pilot after 0096 (coordinator, 2026-11-30). The service-order detail failed with `invalid service order reference` (`ObterOrdemServicoAction`, HTTP 200, one record ID in the log). On that record `idListaPreco` and `idDeposito` are `0`. Olist writes `0` for an unset price list or deposit, and `serviceOrderIDBody` refused every ID that is not positive.

## Acceptance criteria

- [x] `0` is no reference (NULL foreign key). A negative ID or a non-number stays an error.
- [x] Unit regression; revert-check: it fails on the old code.
- [x] The shared `numeric` cast reads a text number with a decimal comma (`0,00`, `1.234,56`); a JSON number and a text without a comma do not change. Live: `desconto` is `9,9` in all 25 sampled details; the totals have no separator.
- [x] The integration fixture sends `desconto` as `"5,25"` and expects `5.25`; revert-check: `TestServiceOrderSync` fails on the old cast.
- [x] `mise run gate` and `mise run integration` green.

## Log

- 2026-11-30: `serviceOrderIDBody` returns `null` for `0`. Revert-check done: `TestServiceOrderZeroReferenceIsUnset` fails on the old code.
- 2026-11-30: sampled 25 live details (digits masked) before the next pilot run, to find the next failure without a deploy: `desconto` uses a decimal comma, the other numbers and dates are plain. Added `olistNumeric` to the shared cast (checked on PG 19: `0,00`→0.00, `1.234,56`→1234.56, `-12,5`→-12.5, `123.45` and `12` unchanged, empty→NULL).

## Follow-ups

- Other integer references that Olist can send as `0` must use the same rule. Check the other registry groups.

## Result

Service-order details store with no price list or deposit when Olist sends `0`, and `discount` reads the decimal comma. Every typed `numeric` column of every resource gets the same rule.
