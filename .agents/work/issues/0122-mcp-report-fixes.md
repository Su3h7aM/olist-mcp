# 0122: MCP read fixes from the agent usage report

- status: done
- agent: agent-1
- branch: issue/0122-mcp-report-fixes
- depends-on: none
- touches: internal/query, internal/mcp, internal/replica (field flags and read-surface data only), internal/policy (empty account list only), internal/catalog (parameter descriptions only), tests, docs/mcp.md
- docs: docs/mcp.md

## Goal

An agent used the MCP on the pilot (report and two reviews in `.agents/scratch/report-review/`: `relatorio-mcp-olist.md`, `gpt-6.2-sol.md`, `sonnet-5.5.md`, `comparison.md`). Fix the defects that need no new design. Decision D0082 (text in the brief) applies; items 1 to 3 of it are in scope here. Do not add date filters, sort, period groups or new entities (issue 0123).

## Acceptance criteria

- [x] `query_limit` messages state which limit failed, its value, and the action: group overflow ("more than N groups; raise `limit` up to 25 or add a filter"), missing collection limit, the row budget with the permitted limit, a limit above the maximum. One shared message builder.
- [x] `data_not_ready` names the field or measure that needs data still loading, and its hint is valid for the request shape (no "select a known ID" for an aggregate). No sync or coverage state in the result (D0058, D0064).
- [x] `describe` marks detail-only fields, states the default `limit`, that `has_more` (D0082) is the more-rows signal, when `fields` is required, and gives one short `match` example on `include`.
- [x] Every page has `has_more` (boolean). `total` is not added here.
- [x] Money: every monetary column has the `money` flag (at least service order `service_total`, `service_order_total`, `discount`; order item `unit_price`; purchase order `discount`, `freight`, `product_total`, `total`; quote amounts and item price). Check that product cost `current_balance` is money and not a quantity in the contract. Money sums return 2 fixed decimals. A test fails when a registry column whose contract field is a monetary amount has no flag (choose a reliable rule; document it).
- [x] `id` with `where` and no matching record: `not_found` text says no record matches the ID and the filters. A grant filter stays hidden.
- [x] `accounts: []` gives `invalid_arguments`.
- [x] Unknown entity in `read` or `describe`: an error code and the list of entities the caller can read (no "Call describe" loop, no text-only "schema unavailable").
- [x] `olist_updated_at` leaves every read result and schema (D0082 item 2).
- [x] MCP argument descriptions that come from catalog parameters are English.
- [x] A child collection with more rows than its limit: first a failing test that proves the reported defect (the whole read fails). Then the collection returns up to its limit with its own `has_more`, like a root page. If this needs a design choice beyond that, write a proposal and continue with the rest.
- [x] `docs/mcp.md` updated. Gate green; focused integration tests green.

## Notes

- Error text in ASD-STE100 English, one action per message.
- Reuse the existing error and schema builders (`internal/query/plan.go`, `execute.go`, `read_schema.go`, `arguments.go`, `internal/mcp/describe.go`). No per-entity branches; registry data only.

## Log

- Audited all public `numeric` columns. `TestReadMoneyFlags` uses the upstream paths and a reviewed list of quantities, rates, and dimensions. The PostgreSQL parity check requires each public numeric column to have registry metadata.
- Confirmed the product and variant cost fields map to `saldoAtual` and `saldoAnterior`. The OpenAPI contract and the Olist cost-history API reference give numeric types without a unit. Kept the existing BRL classification because the sources do not confirm a unit change.
- XERJ references read for the registry audit: `olistmcp-src internal/replica/registry_l.go:31`, `internal/replica/registry_n.go:51`, `internal/replica/registry_k.go:69`, `internal/replica/registry_e.go:47`, `internal/replica/invoice_collections.go:21`, and `internal/olistfake/postings.go:135` (base `8ab0dd33`). Service-order parts use the existing fake's interpretation of `totalPecas` as the total value of parts. The pinned OpenAPI declares a string and gives no unit.
- Olist contract references: `olist-api olist-api-v3/schemas/ListagemProdutoCustosResponseModel.md:1`, `ObterOrdemServicoModelResponse.md:35`, `OrdemCompraItemModelResponse.md:1`, `LogisticaExpedicaoResponseModel.md:1`, and `ServicosModelResponse.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
- Reproduced the child overflow in `TestMCPCompactDiscovery` before the SQL change. The read returned `query_limit` with zero rows. Now each collection returns a page object and keeps the parent row. Root record pages keep their cursor. Collection pages use the requested limit and the existing parent-relative order.
- XERJ references for read behavior: `olistmcp-src internal/query/plan.go:72`, `internal/query/execute.go:122`, `internal/query/compile.go:136`, `internal/query/extent.go:122`, `tests/integration/mcp_discovery_test.go:181` and `tests/integration/mcp_typed_read_test.go:68` (base `8ab0dd33`).
- The `describe` relation path uses an array of names from the root. A collection has `default_limit: null` because its limit is required. The root schema keeps its existing include definitions. Invoice proof parameter descriptions follow `olist-api olist-api-v3/operations/get_notas-idNota-comprovante.md:37` (same SHA-256).

- The merge suite found two more readers of the old collection array. The purchase installment and quote tests now assert the child page format. XERJ references for `readMCP`, `sendMCP`, and `ReadActions` covered the HTTP helper and direct reader calls.
- `services.price` is a stored generated column (`internal/storage/migrations/027_financial_account_foundations.sql:71`). The money metadata made both list and detail store paths include it in writes (`internal/replica/typed_fields.go:190`, XERJ base `8ab0dd33`). The registry now marks it as generated so PostgreSQL calculates it and the MCP still formats it as BRL. `TestFinancialFoundationsSync` passed three isolated runs after the fix.

## Result

Root and collection pages include `has_more`. An included collection is a `rows` and `has_more` object. `describe` lists relations and detail-only fields and accepts a relation path. Read errors identify limit values, pending fields and measures, and allowed entities. Money sums have two decimal places. `docs/mcp.md` documents the wire format and the limits.

`mise run gate` passed on `dev` base `445fc73f51bd`. The full PostgreSQL integration suite passed in both workers. The four tests that failed on the first merge run passed after the fixes. The tests used separate disposable PostgreSQL containers and fake Olist data.

## Follow-ups

- Confirm the units for product cost `saldoAtual` and `saldoAnterior` and service order `totalPecas` with Olist. The pinned contract does not specify these units.
