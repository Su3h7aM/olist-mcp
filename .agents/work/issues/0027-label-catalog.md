# 0027: Label catalog for Olist codes

- status: open
- agent: -
- branch: issue/0027-labels
- depends-on: -
- touches: internal/labels/ (new), internal/catalog/cataloggen (if the generator is extended)
- docs: ARCH.md (MCP)

## Goal
The MCP returns labels, not codes (D0051). Build the catalog that maps each coded field to its label.

## Acceptance criteria
- [ ] Generated from the OpenAPI: per schema and field, codes and labels from `x-enumDescriptions`, then from descriptions. Deterministic, committed, checked by the gate (like the catalog).
- [ ] A reviewed override file for codes without a documented label; each entry names its source.
- [ ] API: label lookup by resource, field and code; unknown code returns an explicit unknown with the code.
- [ ] A report lists every enum without a label (the council counted 89 of 190).
- [ ] Gate green.

## Log

## Follow-ups

## Result
