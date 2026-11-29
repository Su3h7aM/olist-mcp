# 0080: Each module offers only the capabilities that Olist gives it

- status: done
- agent: agent-1
- branch: issue/0080-module-capabilities
- depends-on: 0073
- touches: internal/catalog (modules.json, modules.go, tests), internal/policy, internal/admin, internal/web (credential grant screen), internal/storage/migrations, docs/status.md
- docs: ARCH.md (security; coordinator)

## Goal

D0065 makes the module plus the capability (read, insert/edit, delete) the unit of permission. 0073 offers all three capabilities for every module. The Olist application screen ("Permissões do aplicativo", developer reference PDF, 2026-11-29) shows that many modules have fewer:

- Read, insert/edit and delete: `contacts`, `products`, `invoices`, `shipping`, `orders`, `categories`, `services`, `crm`, `quotes`, `cash`, `bank_statements`.
- Read and insert/edit: `picking`, `brands`, `stock`, `price_lists`, `receivables`, `payables`, `service_orders`, `purchase_orders`, `ads`.
- Read only: `shipping_methods`, `payment_methods`, `intermediaries`, `account_information`, `triggers`, `receiving_methods`, `users`, `deposits`.

The developer also decided (2026-11-29) that the seven tags that 0073 marked unverified keep their assignment by logic (where the data is used and which module is closest): Vendedores → `users` (a seller is a user with `tipo: "vendedor"`), Categorias de receita e despesa and Contas Financeiras → `cash`, Contas Bancárias → `bank_statements`, Tags de Produtos and Grupos de Tags → `products`, Meios de recebimento → `receiving_methods`. They are no longer "unverified".

## Acceptance criteria

- [x] `modules.json` gives each module its capability set (the list above, data only). The loader rejects a module without capabilities and an unknown capability.
- [x] Every catalog operation maps to a capability that its module has. A test fails when an operation maps to a capability the module lacks. The five parent-edit routes use the insert/edit overrides that the coordinator approved. Any new mismatch fails the test.
- [x] The credential screen offers only the capabilities of each module. A grant request for a capability the module lacks is rejected by the policy layer, not only hidden in the UI.
- [x] A migration deletes stored grants for capabilities that a module lacks. It never adds or widens a grant; a test proves it.
- [x] `unverified_tags` is removed from `modules.json` and its loader code; the "Manual module permission check (0073)" section of `docs/status.md` is replaced by one line that names this decision.
- [x] Dashboard change follows `.agents/skills/dashboard-ui/SKILL.md` and passes `.agents/skills/dashboard-ui-review/SKILL.md`.
- [x] `mise run gate` and `mise run integration` green.

## Log

The coordinator decided on 2026-11-29 that these five DELETE routes use insert/edit. They remove a marker or a product from a price list and thus edit the parent record. Olist offers no delete capability for their modules. The catalog records an override for each operation.

- `DELETE /contas-pagar/{idContaPagar}/marcadores` (payables)
- `DELETE /contas-receber/{idContaReceber}/marcadores` (receivables)
- `DELETE /listas-precos/{idListaDePreco}/produtos/{idProduto}` (price_lists)
- `DELETE /ordem-compra/{idOrdemCompra}/marcadores` (purchase_orders)
- `DELETE /ordem-servico/{idOrdemServico}/marcadores` (service_orders)

The catalog and policy changes follow `olistmcp-src internal/catalog/modules.go:41`, `internal/admin/grants.go:56`, `internal/admin/credentials.go:109` and `internal/policy/policy.go:47` (index commit `d22e244ffa08`, checked in this workspace).

The Olist API corpus confirms the route methods, paths and tags. References at line 1, OpenAPI SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`:

- `olist-api olist-api-v3/operations/delete_contas-pagar-idContaPagar-marcadores.md:1`
- `olist-api olist-api-v3/operations/delete_contas-receber-idContaReceber-marcadores.md:1`
- `olist-api olist-api-v3/operations/delete_listas-precos-idListaDePreco-produtos-idProduto.md:1`
- `olist-api olist-api-v3/operations/delete_ordem-compra-idOrdemCompra-marcadores.md:1`
- `olist-api olist-api-v3/operations/delete_ordem-servico-idOrdemServico-marcadores.md:1`

The OpenAPI does not give the permissions of these routes. The mapping follows the coordinator decision. A live Olist account was not used.

`tests/integration/grants_migration_test.go` extends the existing migration test. It compares the stored grants and filters. For each reassigned route, it tests an insert/edit grant without the old delete grant and one with an invalid filter on the old delete route. The migration removes those insert/edit grants to prevent new access.

Chromium showed the credential editor in both system palettes from 390 to 2560 px. There was no horizontal overflow. At 390 px, the editor card was 343 px wide. At 1440 px and above, it was 1024 px wide. Save access was 40 px high. Space changed a checkbox, Escape closed the editor dialog, and scope controls rendered with JavaScript off. Light, Dark and System choices persisted after a reload. No console errors occurred. The review covered the affected editor. It did not sample paint frames or measure contrast.

## Follow-ups

## Result

The catalog defines each module's capabilities. The credential editor uses the catalog, and policy rejects a grant for a capability the module does not offer. Migration 028 removes unsupported grants. It retains insert/edit grants in the five affected modules only when the same credential and account already had unrestricted access to the reassigned operation.

`mise run gate` and `mise run integration` passed on the line based on `904c39e4`. The integration suite ran for 190.455 seconds against a disposable database.
