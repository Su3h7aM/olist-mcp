# 0075: One naming pass for every replica table, relation and field of the parity work

- status: open
- agent: -
- branch: issue/0075-parity-names
- depends-on: -
- touches: internal/vocabulary (overrides.tsv, generated file, tests), internal/catalog/cataloggen (only if a new row kind is needed), docs/replica-parity.md (proposed names column)
- docs: docs/replica-parity.md

## Goal

P0070-1 and D0069: decide every name once, before the parity groups, so each data issue only uses names and ten agents do not edit one override file at the same time.

## Acceptance criteria

- [ ] The vocabulary has a reviewed table name for each of the 41 resources of `docs/replica-parity.md` section 2 and each child table of section 4 (for example `order_installments`, `product_variants`, `invoice_items`, `stock_movement_logs`), relation names for the 20 edges, and field names for every field those tables expose. CRM tables are `crm_subjects`, `crm_actions`, `crm_annotations`, `crm_stages`. `ecommerce` becomes `ecommerce_channels`.
- [ ] Convention (D0069): plural English `snake_case`; child `<parent singular>_<child plural>`; scan `<table>_scan`; foreign key `<target singular>_id`; one name for one concept across tables (the existing `revenue_expense_category_id`, `customer_id` on orders, `contact_id` elsewhere).
- [ ] A test fails when a table, relation or field named in `docs/replica-parity.md` has no vocabulary row, and on a convention break.
- [ ] `docs/replica-parity.md` "proposed table" column uses exactly these names.
- [ ] `mise run gate` green.

## Notes

- Data only. No migration, no Go outside the vocabulary and its generator.

## Log

## Follow-ups

## Result
