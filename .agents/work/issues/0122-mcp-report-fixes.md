# 0122: MCP read fixes from the agent usage report

- status: in-progress
- agent: agent-1
- branch: issue/0122-mcp-report-fixes
- depends-on: none
- touches: internal/query, internal/mcp, internal/replica (field flags and read-surface data only), internal/policy (empty account list only), internal/catalog (parameter descriptions only), tests, docs/mcp.md
- docs: docs/mcp.md

## Goal

An agent used the MCP on the pilot (report and two reviews in `.agents/scratch/report-review/`: `relatorio-mcp-olist.md`, `gpt-6.2-sol.md`, `sonnet-5.5.md`, `comparison.md`). Fix the defects that need no new design. Decision D0082 (text in the brief) applies; items 1 to 3 of it are in scope here. Do not add date filters, sort, period groups or new entities (issue 0123).

## Acceptance criteria

- [ ] `query_limit` messages state which limit failed, its value, and the action: group overflow ("more than N groups; raise `limit` up to 25 or add a filter"), missing collection limit, the row budget with the permitted limit, a limit above the maximum. One shared message builder.
- [ ] `data_not_ready` names the field or measure that needs data still loading, and its hint is valid for the request shape (no "select a known ID" for an aggregate). No sync or coverage state in the result (D0058, D0064).
- [ ] `describe` marks detail-only fields, states the default `limit`, that `has_more` (D0082) is the more-rows signal, when `fields` is required, and gives one short `match` example on `include`.
- [ ] Every page has `has_more` (boolean). `total` is not added here.
- [ ] Money: every monetary column has the `money` flag (at least service order `service_total`, `service_order_total`, `discount`; order item `unit_price`; purchase order `discount`, `freight`, `product_total`, `total`; quote amounts and item price). Check that product cost `current_balance` is money and not a quantity in the contract. Money sums return 2 fixed decimals. A test fails when a registry column whose contract field is a monetary amount has no flag (choose a reliable rule; document it).
- [ ] `id` with `where` and no matching record: `not_found` text says no record matches the ID and the filters. A grant filter stays hidden.
- [ ] `accounts: []` gives `invalid_arguments`.
- [ ] Unknown entity in `read` or `describe`: an error code and the list of entities the caller can read (no "Call describe" loop, no text-only "schema unavailable").
- [ ] `olist_updated_at` leaves every read result and schema (D0082 item 2).
- [ ] MCP argument descriptions that come from catalog parameters are English.
- [ ] A child collection with more rows than its limit: first a failing test that proves the reported defect (the whole read fails). Then the collection returns up to its limit with its own `has_more`, like a root page. If this needs a design choice beyond that, write a proposal and continue with the rest.
- [ ] `docs/mcp.md` updated. Gate green; focused integration tests green.

## Notes

- Error text in ASD-STE100 English, one action per message.
- Reuse the existing error and schema builders (`internal/query/plan.go`, `execute.go`, `read_schema.go`, `arguments.go`, `internal/mcp/describe.go`). No per-entity branches; registry data only.

## Log

- Audited all public `numeric` columns. `TestReadMoneyFlags` uses the upstream paths and a reviewed list of quantities, rates, and dimensions. The PostgreSQL parity check requires each public numeric column to have registry metadata.
- Confirmed the product and variant cost fields map to `saldoAtual` and `saldoAnterior`. The OpenAPI contract and the Olist cost-history API reference give numeric types without a unit. Kept the existing BRL classification because the sources do not confirm a unit change.
- XERJ references read for the registry audit: `olistmcp-src internal/replica/registry_l.go:31`, `internal/replica/registry_n.go:51`, `internal/replica/registry_k.go:69`, `internal/replica/registry_e.go:47`, `internal/replica/invoice_collections.go:21`, and `internal/olistfake/postings.go:135` (base `8ab0dd33`). Service-order parts use the existing fake's interpretation of `totalPecas` as the total value of parts. The pinned OpenAPI declares a string and gives no unit.
- Olist contract references: `olist-api olist-api-v3/schemas/ListagemProdutoCustosResponseModel.md:1`, `ObterOrdemServicoModelResponse.md:35`, `OrdemCompraItemModelResponse.md:1`, `LogisticaExpedicaoResponseModel.md:1`, and `ServicosModelResponse.md:1` (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`).
