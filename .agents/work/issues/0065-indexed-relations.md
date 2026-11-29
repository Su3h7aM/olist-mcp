# 0065: Indexed relations and typed columns for the query surface

- status: open
- agent: -
- branch: issue/0065-indexed-relations
- depends-on: -
- touches: internal/storage/migrations, internal/replica, tests
- docs: ARCH.md (replica, by the coordinator after the merge)

## Goal

The replica declares 22 foreign keys and the same-account triggers, but no index covers any of those columns, the 16 reference tables created by the loop in `008_orders.sql` carry only `nome` plus the raw body, and `produto.preco` is a generated `text` column. So the relations exist on paper and the queries cannot use them: today a filter by customer or seller goes through `list_item->'cliente'->'id'` (`internal/query/agent.go:183`), `list_item#>'{vendedor,id}'` (`internal/query/mirror.go:68`) and `list_item->'vendedor'->'id'` (`internal/query/orders.go:91`), which scans the account partition.

D0067 makes a relation a fact of the schema and requires the compiler to use the key.

This issue changes the schema only. The JSON-path predicates disappear when 0060 rewrites the read path, so do not rewrite them here.

## Acceptance criteria

- [ ] An index exists for every declared relation, with `(account_id, <foreign-key column>)` as the leading columns: order to contact, seller, carrier, deposit, shipping method, freight method, price list, operation nature, intermediary, receiving method, payment method, revenue-expense category, invoice and ecommerce; order item to order and to product; receivable to contact, category and receiving method; payable to contact, category and payment method.
- [ ] Typed columns exist on the reference tables for the fields the model exposes, at least for the first slice: contact (name, code, document, status, person type, email, phone) and product (name, SKU, status, price as `numeric`, brand). A money or quantity value is `numeric`, never `text`; `produto.preco` stops being a generated `text` column and the surface reads the numeric one.
- [ ] A startup check and a test assert the four parts of D0067 per relation from `pg_constraint` and `pg_indexes`: foreign key, index with the right leading columns, same-account trigger, typed target table.
- [ ] An integration test measures that a join by contact and by product uses the index (plan contains an index scan, not a sequential scan of the account partition) on a populated fixture.
- [ ] The migration upgrades a populated database without data loss and without rewriting a table; existing tests pass unchanged.
- [ ] No payload path becomes a new index. The JSON body stays the stored upstream body.

## Notes

- The reference tables are created by the loop in `008_orders.sql`; add the columns to that loop and to the existing tables in one migration, or split by table if a rewrite is needed.
- Do not add a relation that Olist does not guarantee: a reference that only appears inside a payload is loaded through the record's dependency list and exposed later, when it has a table.

## Log

## Follow-ups

## Result
