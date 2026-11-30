# Replica parity: inventory and dependency tiers

Developer priority on 2026-11-29: replica parity. This file is the map the coordinator needs to split the work: which upstream data we must replicate, what each record depends on, and in which order the tables can be built.

It is documentation only. It changes no code, no schema and no behaviour.

## Sources and method

- Contract: the pinned OpenAPI document, `.refs/olist-api-v3/swagger.json` (148 paths, 232 operations, 89 `GET`; SHA-256 `5a2bc545…efc66`). The counts and the hash are recorded in `docs/olist-api.md:9`; the operation files cited below come from the `olist-api` corpus, split one file per operation under `olist-api-v3/operations/`.
- Current replica: `internal/storage/migrations/` and `internal/replica/` in this repository.
- Names: `internal/vocabulary` (D0063; `.agents/DECISIONS-INDEX.md:20`). A proposed table name is the vocabulary resource name for the upstream path; where the vocabulary has no row for the upstream name, this file says so.
- Every row cites its source. A citation is `corpus path:line` (the `olist-api` corpus) or a repository path with a line. Nothing here is inferred from a live call: no live call was made.
- The extraction behind section 1 and section 2.2 is in `.agents/work/research/0070/` (`operations.tsv`, one row per `GET` operation, and its `README.md`).

### Kind of a `GET` operation

The kind comes from the route shape, not from the response model, because several documented models disagree with their operation:

- `list`: no path parameter (`/pedidos`).
- `detail`: the path parameter is the last segment (`/pedidos/{idPedido}`).
- `child list`: a literal collection after a path parameter (`/pedidos/{idPedido}/marcadores`, `/produtos/{idProduto}/custos`).
- `child detail`: a path parameter after a literal collection (`/notas/{idNota}/itens/{idItem}`).
- `singleton`: one object for the account, with no identifier (`/info`, `/categorias/todas`).
- `binary`: a document body (`/notas/{idNota}/comprovante`, PDF, PNG or HTML).
- `other`: a document, a link, or a response whose shape the contract does not describe.

Markers: `†` the contract documents no response schema for the operation; `‡` the contract documents a single-record model for a list operation (see Open questions).

### Status

- `replicated`: the response is stored with typed columns for the fields that filters, joins and aggregates need, and the sync keeps it current.
- `partial`: a replica row exists, but part of the response is not stored as typed data. Section 2.4 says what is missing.
- `missing`: no replica row.
- `exclude`: never stored, by decision. Documents are fetched from Olist on each request (D0068, `.agents/DECISIONS-INDEX.md:42`); label URLs expire.

## 1. Every documented `GET` operation

Source column: file under `olist-api-v3/operations/` in the `olist-api` corpus. The file line 1 is the operation heading; the parameter and response details start a few lines below.

| operation ID | path | kind | table today | proposed table | status | source |
| --- | --- | --- | --- | --- | --- | --- |
| `ListarCrmAssuntosAction` | `/crm/assuntos` | list | `crm_subjects` | `crm_subjects` | replicated | get_crm-assuntos.md:1 |
| `ObterCrmAssuntoAction` | `/crm/assuntos/{idAssunto}` | detail | `crm_subjects` | `crm_subjects` | replicated | get_crm-assuntos-idAssunto.md:1 |
| `ListarCrmAssuntoAcoesAction` | `/crm/assuntos/{idAssunto}/acoes` | child list | `crm_actions` | `crm_actions` | replicated | get_crm-assuntos-idAssunto-acoes.md:1 |
| `ObterCrmAssuntoAcaoAction` | `/crm/assuntos/{idAssunto}/acoes/{idAcao}` | child detail | `crm_actions` | `crm_actions` | replicated | get_crm-assuntos-idAssunto-acoes-idAcao.md:1 |
| `ListarCrmAssuntoAnotacoesAction` | `/crm/assuntos/{idAssunto}/anotacoes` | child list | `crm_annotations` | `crm_annotations` | replicated | get_crm-assuntos-idAssunto-anotacoes.md:1 |
| `ListarCrmAssuntoMarcadoresAction` | `/crm/assuntos/{idAssunto}/marcadores` | child list † | `crm_subjects.markers` | `crm_subjects.markers` | replicated | get_crm-assuntos-idAssunto-marcadores.md:1 |
| `ListarCrmEstagiosAction` | `/crm/estagios` | list † | `crm_stages` | `crm_stages` | replicated | get_crm-estagios.md:1 |
| `ObterCrmEstagioAction` | `/crm/estagios/{idEstagio}` | detail | `crm_stages` | `crm_stages` | replicated | get_crm-estagios-idEstagio.md:1 |
| `ListarLancamentosCaixaAction` | `/caixa` | list | `cash_entries` | `cash_entries` | replicated | get_caixa.md:1 |
| `ObterLancamentoCaixaAction` | `/caixa/{idLancamento}` | detail | `cash_entries` + `cash_entry_attachments` | `cash_entries` + `cash_entry_attachments` | replicated | get_caixa-idLancamento.md:1 |
| `ListarArvoreCategoriasAction` | `/categorias/todas` | singleton | none | `product_categories` | replicated | get_categorias-todas.md:1 |
| `ObterCategoriaAction` | `/categorias/{idCategoria}` | detail | none | `product_categories` | replicated | get_categorias-idCategoria.md:1 |
| `ListarCategoriasReceitaDespesaAction` | `/categorias-receita-despesa` | list | `revenue_expense_categories` | `revenue_expense_categories` | replicated | get_categorias-receita-despesa.md:1 |
| `ListarContasBancariasAction` | `/contas-bancarias` | list | `bank_accounts` | `bank_accounts` | replicated | get_contas-bancarias.md:1 |
| `ListarContasFinanceirasAction` | `/contas-financeiras` | list | `financial_accounts` | `financial_accounts` | replicated | get_contas-financeiras.md:1 |
| `ListarContasPagarAction` | `/contas-pagar` | list ‡ | `payables` | `payables` | replicated | get_contas-pagar.md:1 |
| `ObterContaPagarAction` | `/contas-pagar/{idContaPagar}` | detail | `payables` | `payables` | replicated | get_contas-pagar-idContaPagar.md:1 |
| `ObterMarcadoresContaPagarAction` | `/contas-pagar/{idContaPagar}/marcadores` | child list † | `payables.markers` | `payables.markers` | replicated | get_contas-pagar-idContaPagar-marcadores.md:1 |
| `ObterRecebimentosContaPagarAction` | `/contas-pagar/{idContaPagar}/recebimentos` | child list | `payable_receipts` | `payable_receipts` | replicated | get_contas-pagar-idContaPagar-recebimentos.md:1 |
| `ListarContasReceberAction` | `/contas-receber` | list | `receivables` | `receivables` | replicated | get_contas-receber.md:1 |
| `ObterContaReceberAction` | `/contas-receber/{idContaReceber}` | detail | `receivables` | `receivables` | replicated | get_contas-receber-idContaReceber.md:1 |
| `ObterMarcadoresContaReceberAction` | `/contas-receber/{idContaReceber}/marcadores` | child list † | `receivables.markers` | `receivables.markers` | replicated | get_contas-receber-idContaReceber-marcadores.md:1 |
| `ObterRecebimentosContaReceberAction` | `/contas-receber/{idContaReceber}/recebimentos` | child list | `receivable_receipts` | `receivable_receipts` | replicated | get_contas-receber-idContaReceber-recebimentos.md:1 |
| `ListarContatosAction` | `/contatos` | list | `contacts` | `contacts` | replicated | get_contatos.md:1 |
| `ListarTiposDeContatosAction` | `/contatos/tipos` | list | none | `contact_types` | missing | get_contatos-tipos.md:1 |
| `ObterContatoAction` | `/contatos/{idContato}` | detail | `contacts` | `contacts` | partial: contact types only in `raw` (P0083-1) | get_contatos-idContato.md:1 |
| `ListarContatosContatoAction` | `/contatos/{idContato}/pessoas` | child list | `contact_people` | `contact_people` | replicated | get_contatos-idContato-pessoas.md:1 |
| `ObterContatoContatoAction` | `/contatos/{idContato}/pessoas/{idPessoa}` | child detail | `contact_people` | `contact_people` | replicated | get_contatos-idContato-pessoas-idPessoa.md:1 |
| `ObterInfoContaAction` | `/info` | singleton | `company_details` | `company_details` | replicated | get_info.md:1 |
| `ListarDepositosAction` | `/depositos` | list † | `deposits` | `deposits` | partial: reference row only; no list sync | get_depositos.md:1 |
| `ObterDepositoAction` | `/depositos/{idDeposito}` | detail | `deposits` | `deposits` | partial: reference row only; no list sync | get_depositos-idDeposito.md:1 |
| `ListarEstoqueAction` | `/estoque` | list | none | `stock_items` | replicated | get_estoque.md:1 |
| `ObterProdutoEstoqueAction` | `/estoque/{idProduto}` | detail | none | `stock_items` + `stock_item_deposits` | replicated | get_estoque-idProduto.md:1 |
| `ListarLogsMovimentacaoEstoqueAction` | `/estoque/{idProduto}/logs-movimentacao` | child list | none | `stock_movement_logs` | replicated | get_estoque-idProduto-logs-movimentacao.md:1 |
| `ListarAgrupamentosAction` | `/expedicao` | list | `shipments` | `shipments` | replicated | get_expedicao.md:1 |
| `ObterAgrupamentoAction` | `/expedicao/{idAgrupamento}` | detail | `shipments` + `shipment_packages` | `shipments` + `shipment_packages` | replicated | get_expedicao-idAgrupamento.md:1
| `ObterEtiquetasAgrupamentoAction` | `/expedicao/{idAgrupamento}/etiquetas` | other | none | none | exclude: label URLs, expire | get_expedicao-idAgrupamento-etiquetas.md:1 |
| `ObterEtiquetasExpedicaoAgrupamentoAction` | `/expedicao/{idAgrupamento}/expedicao/{idExpedicao}/etiquetas` | other | none | none | exclude: label URLs, expire | get_expedicao-idAgrupamento-expedicao-idExpedicao-etiquetas.md:1 |
| `ListarExtratosBancariosAction` | `/extratos-bancarios` | list | `bank_statements` | `bank_statements` | replicated | get_extratos-bancarios.md:1 |
| `ObterExtratoBancarioAction` | `/extratos-bancarios/{idExtratoBancario}` | detail | `bank_statements` + `bank_statement_movements` | `bank_statements` + `bank_statement_movements` | replicated | get_extratos-bancarios-idExtratoBancario.md:1 |
| `ListarFormasPagamentoAction` | `/formas-pagamento` | list | `payment_types` | `payment_types` | partial: reference row only; no list sync | get_formas-pagamento.md:1 |
| `ObterFormaPagamentoAction` | `/formas-pagamento/{idFormaPagamento}` | detail | `payment_types` | `payment_types` | partial: reference row only; no list sync | get_formas-pagamento-idFormaPagamento.md:1 |
| `ListarFormasRecebimentoAction` | `/formas-recebimento` | list | `receiving_methods` | `receiving_methods` | partial: reference row only; no list sync | get_formas-recebimento.md:1 |
| `ObterFormaRecebimentoAction` | `/formas-recebimento/{idFormaRecebimento}` | detail | `receiving_methods` | `receiving_methods` | partial: reference row only; no list sync | get_formas-recebimento-idFormaRecebimento.md:1 |
| `ListarGruposTagsAction` | `/grupos-tags` | list | none | `tag_groups` | replicated | get_grupos-tags.md:1 |
| `ListarIntermediadoresAction` | `/intermediadores` | list | `intermediaries` | `intermediaries` | replicated | get_intermediadores.md:1 |
| `ObterIntermediadorAction` | `/intermediadores/{idIntermediador}` | detail | `intermediaries` | `intermediaries` | replicated | get_intermediadores-idIntermediador.md:1 |
| `ListarListasDePrecosAction` | `/listas-precos` | list | `price_lists` | `price_lists` | replicated | get_listas-precos.md:1 |
| `ObterListaDePrecosAction` | `/listas-precos/{idListaDePreco}` | detail | `price_lists` | `price_lists` + `price_list_exceptions` | replicated | get_listas-precos-idListaDePreco.md:1 |
| `ListarFormasEnvioAction` | `/formas-envio` | list | `shipping_methods` | `shipping_methods` | partial: reference row only; no list sync | get_formas-envio.md:1 |
| `ObterFormaEnvioAction` | `/formas-envio/{idFormaEnvio}` | detail | `shipping_methods` | `shipping_methods` + `freight_methods` | partial: reference row only; no list sync | get_formas-envio-idFormaEnvio.md:1 |
| `ListarMarcasAction` | `/marcas` | list | none | `brands` | replicated | get_marcas.md:1 |
| `ListarMeiosRecebimentoAction` | `/meios-recebimento` | list | `payment_methods` | `payment_methods` | partial: reference row only; no list sync | get_meios-recebimento.md:1 |
| `ListarNotasFiscaisAction` | `/notas` | list | `invoices` + `invoice_items` | `invoices` + `invoice_items` | replicated | get_notas.md:1 |
| `ObterNotaFiscalAction` | `/notas/{idNota}` | detail | `invoices` + `invoice_items` + `invoice_installments` + `invoice_integrated_payments` | `invoices` + `invoice_items` + `invoice_installments` + `invoice_integrated_payments` | replicated | get_notas-idNota.md:1 |
| `ObterComprovanteNotaFiscalAction` | `/notas/{idNota}/comprovante` | binary | none | none | exclude: document, fetched live (D0068) | get_notas-idNota-comprovante.md:1 |
| `ObterItemNotaFiscalAction` | `/notas/{idNota}/itens/{idItem}` | child detail | `invoice_items` | `invoice_items` | replicated | get_notas-idNota-itens-idItem.md:1 |
| `ObterLinkNotaFiscalAction` | `/notas/{idNota}/link` | other | none | none | exclude: link, fetched live (D0068) | get_notas-idNota-link.md:1 |
| `ObterMarcadoresNotaFiscalAction` | `/notas/{idNota}/marcadores` | child list † | `invoices.markers` | `invoices.markers` | replicated | get_notas-idNota-marcadores.md:1 |
| `ObterXmlNotaFiscalAction` | `/notas/{idNota}/xml` | other | none | none | exclude: document body, fetched live (D0068) | get_notas-idNota-xml.md:1 |
| `ListarOrcamentosAction` | `/orcamentos` | list | none | `quotes` | replicated | get_orcamentos.md:1 |
| `ListarModelosOrcamentoAction` | `/orcamentos/modelos` | list † | none | `quote_templates` + `quote_template_items` | replicated | get_orcamentos-modelos.md:1 |
| `ObterOrcamentoAction` | `/orcamentos/{idOrcamento}` | detail | none | `quotes` + `quote_items` | replicated | get_orcamentos-idOrcamento.md:1 |
| `ListarMarcadoresOrcamentoAction` | `/orcamentos/{idOrcamento}/marcadores` | child list † | none | `quotes.markers` | replicated | get_orcamentos-idOrcamento-marcadores.md:1 |
| `ListarOrdensCompraAction` | `/ordem-compra` | list | `purchase_orders` | `purchase_orders` | replicated | get_ordem-compra.md:1 |
| `ObterOrdemCompraAction` | `/ordem-compra/{idOrdemCompra}` | detail | `purchase_orders` + `purchase_order_items` + `purchase_order_installments` | `purchase_orders` + `purchase_order_items` + `purchase_order_installments` | replicated | get_ordem-compra-idOrdemCompra.md:1 |
| `ObterMarcadoresOrdemCompraAction` | `/ordem-compra/{idOrdemCompra}/marcadores` | child list † | `purchase_orders.markers` | `purchase_orders.markers` | replicated | get_ordem-compra-idOrdemCompra-marcadores.md:1 |
| `ListarOrdemServicoAction` | `/ordem-servico` | list ‡ | `service_orders` | `service_orders` | replicated | get_ordem-servico.md:1 |
| `ObterOrdemServicoAction` | `/ordem-servico/{idOrdemServico}` | detail | `service_orders` | `service_orders` | replicated | get_ordem-servico-idOrdemServico.md:1 |
| `ObterMarcadoresOrdemServicoAction` | `/ordem-servico/{idOrdemServico}/marcadores` | child list † | `service_orders.markers` | `service_orders.markers` | replicated | get_ordem-servico-idOrdemServico-marcadores.md:1 |
| `ListarPedidosAction` | `/pedidos` | list | `orders` | `orders` | replicated | get_pedidos.md:1 |
| `ObterPedidoAction` | `/pedidos/{idPedido}` | detail | `orders` | `orders` + `order_items` + `order_installments` | partial: items money and totals not typed; `created_at` still text | get_pedidos-idPedido.md:1 |
| `ObterMarcadoresPedidoAction` | `/pedidos/{idPedido}/marcadores` | child list † | `orders.markers` | `orders.markers` | replicated | get_pedidos-idPedido-marcadores.md:1 |
| `ListarProdutosAction` | `/produtos` | list | `products` | `products` | replicated | get_produtos.md:1 |
| `ObterProdutoAction` | `/produtos/{idProduto}` | detail | `products` + the eight child tables | `products` + `product_variants` + `product_variant_costs` + `product_costs` + `product_tags` + `product_kit_items` + `product_manufacturing` + `product_attachments` + `product_change_logs` | replicated | get_produtos-idProduto.md:1 |
| `ObterAnexosProdutoAction` | `/produtos/{idProduto}/anexos` | child list † | none | `product_attachments` | replicated | get_produtos-idProduto-anexos.md:1 |
| `ListaCustosProdutoAction` | `/produtos/{idProduto}/custos` | child list | none | `product_costs` | replicated | get_produtos-idProduto-custos.md:1 |
| `ObterProdutoFabricadoAction` | `/produtos/{idProduto}/fabricado` | child detail | none | `product_manufacturing` | replicated | get_produtos-idProduto-fabricado.md:1 |
| `ObterProdutoKitAction` | `/produtos/{idProduto}/kit` | child list † | none | `product_kit_items` | replicated | get_produtos-idProduto-kit.md:1 |
| `ListarLogsAlteracaoProdutoAction` | `/produtos/{idProduto}/logs-alteracao` | child list | none | `product_change_logs` | replicated | get_produtos-idProduto-logs-alteracao.md:1 |
| `ObterTagsProdutoAction` | `/produtos/{idProduto}/tags` | child list | none | `product_tags` | replicated | get_produtos-idProduto-tags.md:1 |
| `ListarProdutoVariacaoCustosAction` | `/produtos/{idProduto}/variacoes/{idVariacao}/custos` | child list | none | `product_variant_costs` | replicated | get_produtos-idProduto-variacoes-idVariacao-custos.md:1 |
| `ListarSeparacaoAction` | `/separacao` | list | none | `picking_orders` | replicated | get_separacao.md:1 |
| `ObterSeparacaoAction` | `/separacao/{idSeparacao}` | detail | none | `picking_orders` + `picking_order_items` | replicated | get_separacao-idSeparacao.md:1 |
| `ListarServicosAction` | `/servicos` | list | `services` | `services` | replicated | get_servicos.md:1 |
| `ObterServicoAction` | `/servicos/{idServico}` | detail | `services` | `services` | replicated | get_servicos-idServico.md:1 |
| `ListarTagsAction` | `/tags` | list | none | `tags` | replicated | get_tags.md:1 |
| `ListarUsuariosAction` | `/usuarios` | list | `users` | `users` | replicated | get_usuarios.md:1 |
| `ListarVendedoresAction` | `/vendedores` | list | `sellers` | `sellers` | partial: reference row only; no list sync | get_vendedores.md:1 |
## 2. Resources to replicate

### 2.0 What the replica does today

The sync keeps orders, receivables, payables, contacts, products, sellers and deposits, and the catalogue lookups of parity group A: contact types, payment types, receiving methods, payment methods and shipping methods. It also fills `receivable_receipts` and `payable_receipts` from their parent details. Each coverage key is the English table name from `internal/replica/registry.go`. Orders, receivables, payables, contacts, products and shipping methods have a detail phase. Each scheduled resource has a `*_scan` table for the two-scan deletion rule.

Fourteen tables hold reference rows: an Olist ID, a name, the full response in `raw` and a `detail_loaded` flag. They come from one array of upstream names in `internal/storage/migrations/008_orders.sql:5`, one table per name (`internal/storage/migrations/008_orders.sql:10`), plus `forma_pagamento` (`internal/storage/migrations/016_payables.sql:1`). D0063 renamed them: `carriers`, `sellers`, `deposits`, `shipping_methods`, `freight_methods`, `price_lists`, `transaction_types`, `intermediaries`, `receiving_methods`, `payment_methods`, `revenue_expense_categories`, `invoices`, `payment_types` (`internal/storage/migrations/023_english_replica_identifiers.sql:2` to `:20`), with `ecommerce` left as it is until 029 renamed it `ecommerce_channels`. Sellers and deposits also have standalone list jobs. The same array also gave `contato` and `produto` that shape; both became full resources with a typed list and detail later (`contacts`, `products`). A reference row is filled on demand from the parent detail through nine detail operations (`internal/sync/order_dependencies.go:11`), and the sync skips it when the row already has `detail_loaded` (`internal/replica/order_references.go:112`).

The order detail writes those references in one pass (`internal/replica/order_references.go:18`). The order items have their own table with a typed product key (`internal/storage/migrations/008_orders.sql:90`).

Parity groups add one registry entry per resource (`internal/replica/registry_*.go`), and a child collection whose list route names its parent is swept per parent: the cycle lists the children of one parent per step, one observation revision covers a parent's collection, and the last page tombstones the children that the collection did not return (`internal/sync/children.go`, `internal/replica/child_collection.go`). Group O fills `crm_actions` and `crm_annotations` this way from `/crm/assuntos/{idAssunto}/acoes` and `/crm/assuntos/{idAssunto}/anotacoes`, and the subject markers arrive from their own route into `crm_subjects.markers`.

The other resources marked `missing` in section 1 have no replica row. The mirror still answers those routes by read-through, so a client does not notice; the replica, and the typed query surface (D0064, `.agents/DECISIONS-INDEX.md:21`), does not cover them.

### 2.1 Resource registry

A proposed table name is the reviewed table name in `internal/vocabulary/overrides.tsv` (the `table` rows, from line 1071). `—` means the contract has no such operation. A name in this file that the vocabulary does not review fails `TestParityNames`.

Migration 023 landed before this file (`internal/storage/migrations/023_english_replica_identifiers.sql:2`), so today's table already carries the proposed name for the five synced resources and the thirteen reference tables. Where the two columns are equal, the work is to give that table typed columns and a sync, not to rename it. The proposed column adds only the child tables that do not exist yet.

| resource | tables today | proposed tables | list operation | detail operation | status |
| --- | --- | --- | --- | --- | --- |
| orders | `orders`, `order_items`, `order_installments`, `orders_scan` | `orders`, `order_items`, `order_installments`, `orders_scan` | `ListarPedidosAction` | `ObterPedidoAction` | partial |
| receivables | `receivables`, `receivable_receipts`, `receivables_scan` | `receivables`, `receivable_receipts`, `receivables_scan` | `ListarContasReceberAction` | `ObterContaReceberAction` | replicated |
| payables | `payables`, `payable_receipts`, `payables_scan` | `payables`, `payable_receipts`, `payables_scan` | `ListarContasPagarAction` | `ObterContaPagarAction` | replicated |
| contacts | `contacts`, `contact_people`, `contacts_scan` | `contacts`, `contact_people`, `contacts_scan` | `ListarContatosAction` | `ObterContatoAction` | partial |
| products | `products`, `product_variants`, `product_variant_costs`, `product_costs`, `product_tags`, `product_kit_items`, `product_attachments`, `product_change_logs`, `product_manufacturing`, `products_scan` | `products`, `product_variants`, `product_variant_costs`, `product_costs`, `product_tags`, `product_kit_items`, `product_attachments`, `product_change_logs`, `product_manufacturing`, `products_scan` | `ListarProdutosAction` | `ObterProdutoAction` | replicated |
| invoices | `invoices` | `invoices`, `invoice_items`, `invoice_installments`, `invoice_integrated_payments` | `ListarNotasFiscaisAction` | `ObterNotaFiscalAction` | replicated |
| product_categories | none | `product_categories` | `ListarArvoreCategoriasAction` (tree, no page) | `ObterCategoriaAction` | replicated |
| brands | none | `brands` | `ListarMarcasAction` | — (the only other route is `PUT`) | replicated |
| tags | none | `tags` | `ListarTagsAction` | — | replicated |
| tag_groups | none | `tag_groups` | `ListarGruposTagsAction` | — | replicated |
| price_lists | `price_lists`, `price_list_exceptions`, `price_lists_scan` | `price_lists`, `price_list_exceptions`, `price_lists_scan` | `ListarListasDePrecosAction` | `ObterListaDePrecosAction` | replicated |
| sellers | `sellers` | `sellers` | `ListarVendedoresAction` | — | partial |
| carriers | `carriers` | `carriers` | — | — | replicated |
| deposits | `deposits` | `deposits` | `ListarDepositosAction` † | `ObterDepositoAction` | partial |
| shipping_methods | `shipping_methods` | `shipping_methods` | `ListarFormasEnvioAction` | `ObterFormaEnvioAction` | replicated |
| freight_methods | `freight_methods` | `freight_methods` | — | — | replicated |
| transaction_types | `transaction_types` | `transaction_types` | — | — | replicated |
| ecommerce_channels | `ecommerce_channels` | `ecommerce_channels` | — | — | replicated |
| payment_types | `payment_types` | `payment_types` | `ListarFormasPagamentoAction` | `ObterFormaPagamentoAction` | replicated |
| receiving_methods | `receiving_methods` | `receiving_methods` | `ListarFormasRecebimentoAction` | `ObterFormaRecebimentoAction` | replicated |
| payment_methods | `payment_methods` | `payment_methods` | `ListarMeiosRecebimentoAction` (no page) | — | replicated |
| intermediaries | `intermediaries` | `intermediaries` | `ListarIntermediadoresAction` | `ObterIntermediadorAction` | replicated |
| revenue_expense_categories | `revenue_expense_categories` | `revenue_expense_categories` | `ListarCategoriasReceitaDespesaAction` | — | replicated |
| stock_items | `stock_items`, `stock_item_deposits`, `stock_movement_logs`, `stock_items_scan` | `stock_items`, `stock_item_deposits`, `stock_movement_logs` | `ListarEstoqueAction` | `ObterProdutoEstoqueAction` | replicated |
| quotes | none | `quotes`, `quote_items`, `quote_templates`, `quote_template_items` | `ListarOrcamentosAction` | `ObterOrcamentoAction` | replicated |
| purchase_orders | `purchase_orders`, `purchase_order_items`, `purchase_order_installments` | `purchase_orders`, `purchase_order_items`, `purchase_order_installments` | `ListarOrdensCompraAction` | `ObterOrdemCompraAction` | replicated |
| service_orders | `service_orders` | `service_orders` | `ListarOrdemServicoAction` ‡ | `ObterOrdemServicoAction` | replicated |
| picking_orders | none | `picking_orders`, `picking_order_items` | `ListarSeparacaoAction` | `ObterSeparacaoAction` | replicated |
| shipments | none | `shipments`, `shipment_packages` | `ListarAgrupamentosAction` | `ObterAgrupamentoAction` | replicated |
| cash_entries | `cash_entries`, `cash_entry_attachments` | `cash_entries`, `cash_entry_attachments` | `ListarLancamentosCaixaAction` | `ObterLancamentoCaixaAction` | replicated |
| bank_statements | `bank_statements`, `bank_statement_movements` | `bank_statements`, `bank_statement_movements` | `ListarExtratosBancariosAction` | `ObterExtratoBancarioAction` | replicated |
| financial_accounts | `financial_accounts` | `financial_accounts` | `ListarContasFinanceirasAction` | — | replicated |
| bank_accounts | `bank_accounts` | `bank_accounts` | `ListarContasBancariasAction` | — | replicated |
| users | `users` | `users` | `ListarUsuariosAction` | — | replicated |
| services | `services` | `services` | `ListarServicosAction` | `ObterServicoAction` | replicated |
| company_details | `company_details` | `company_details` | — | `ObterInfoContaAction` | replicated |
| contact_types | `contact_types` | `contact_types` | `ListarTiposDeContatosAction` | — | replicated |
| crm_subjects | `crm_subjects` | `crm_subjects` | `ListarCrmAssuntosAction` | `ObterCrmAssuntoAction` | replicated |
| crm_stages | `crm_stages` | `crm_stages` | `ListarCrmEstagiosAction` † | `ObterCrmEstagioAction` | replicated |
| crm_actions | `crm_actions` | `crm_actions` | `ListarCrmAssuntoAcoesAction` | `ObterCrmAssuntoAcaoAction` | replicated |
| crm_annotations | `crm_annotations` | `crm_annotations` | `ListarCrmAssuntoAnotacoesAction` | — (the item route documents `PUT` and `DELETE` only) | replicated |

Remarks on the registry:

- A child table name is a reviewed table name (section 2.5). The vocabulary names upstream paths (`orders/items`, `products/variants`) for routes and holds the table names in their own `table` rows, because a route name is not a table name (`orders/items` is the route, `order_items` the table). The only precedent in the schema was `order_items` (`internal/storage/migrations/023_english_replica_identifiers.sql:17`); the naming pass of 0075 fixed every other name before the data issues start.
- `crm_subjects`, `crm_stages`, `crm_actions` and `crm_annotations` are the reviewed table names for the routes `crm/assuntos`, `crm/estagios`, `crm/assuntos/acoes` and `crm/assuntos/anotacoes`. The route names are `crm_records/subjects`, `crm_records/stages`, `crm_records/subjects/actions` and `crm_records/subjects/annotations` (`internal/vocabulary/overrides.tsv:977`, `internal/vocabulary/overrides.tsv:983`, `internal/vocabulary/overrides.tsv:978`, `internal/vocabulary/overrides.tsv:979`). A route name is not a table name, so the four tables have their own rows (section 2.5).
- Product variants have no `GET` route of their own: the only routes are `POST`, `PUT` and `DELETE` (`olist-api-v3/swagger.json`, paths `/produtos/{idProduto}/variacoes` and `/produtos/{idProduto}/variacoes/{idVariacao}`). Variants exist only inside the product detail, so `product_variants` fills from `ObterProdutoAction` and never from a list of its own.
- The same holds for `carriers`, `freight_methods`, `transaction_types` and `ecommerce_channels`: no route returns them, and only a parent response carries them.
- `brands` has no detail route: `/marcas/{idMarca}` documents `PUT` only (`olist-api-v3/swagger.json`).
- `product_categories` has no paged list: `/categorias/todas` returns the whole tree and `/categorias/{idCategoria}` one node; `/categorias` documents `POST` only.
- `payment_methods` returns `itens` with no pagination object (`ListagemMeioRecebimento` has no `paginacao`; the 200 schema of `get_meios-recebimento.md` has a single property `itens`).
- `company_details` is one row per account, from a route with no identifier (`ObterInfoContaAction`, `/info`).

The service order detail stores Olist `totalPecas` in `service_orders.parts_total`. It is a monetary amount.

### 2.2 References

A reference is a field in a response that names another resource. Two facts hold for the whole table and come from the contract itself:

- No reference field is marked `required` in its model. Of 234 reference-bearing fields across the 89 operations, 1 is marked `required`: `itens` of the payment-method response (`olist-api-v3/operations/get_meios-recebimento.md:167`); inside each item, `id` is required too (`olist-api-v3/schemas/MeioRecebimentoResponseModel.md:11`). A sync must accept a response without the reference, and a reference that appears once can be absent the next time.
- The column "always present" reads `no` when the property is documented but not required, and `no, null` when it is also `nullable`.

| resource | field in the response | target | always present | target has a list endpoint | source |
| --- | --- | --- | --- | --- | --- |
| orders | `cliente` | contacts | no | yes | `ObterPedidoModelResponse.md:41` |
| orders | `transportador` | carriers | no | no | `ObterPedidoModelResponse.md:50` |
| orders | `transportador.formaEnvio` | shipping_methods | no | yes | `ObterPedidoModelResponse.md:50` |
| orders | `transportador.formaFrete` | freight_methods | no | no | `ObterPedidoModelResponse.md:50` |
| orders | `vendedor` | sellers | no | yes | `ObterPedidoModelResponse.md:56` |
| orders | `deposito` | deposits | no | yes | `ObterPedidoModelResponse.md:53` |
| orders | `listaPreco` | price_lists | no | yes | `ObterPedidoModelResponse.md:38` |
| orders | `naturezaOperacao` | transaction_types | no | no | `ObterPedidoModelResponse.md:59` |
| orders | `intermediador` | intermediaries | no | yes | `ObterPedidoModelResponse.md:62` |
| orders | `ecommerce` | ecommerce_channels | no | no | `ObterPedidoModelResponse.md:47` |
| orders | `pagamento.formaRecebimento` | receiving_methods | no | yes | `ObterPedidoModelResponse.md:65` |
| orders | `pagamento.meioPagamento` | payment_methods | no | yes (no page) | `ObterPedidoModelResponse.md:65` |
| orders | `pagamento.categoria` | revenue_expense_categories | no | yes | `ObterPedidoModelResponse.md:65` |
| orders | `itens[].produto` | products | no | yes | `ObterPedidoModelResponse.md:68` |
| orders | `notaFiscal`, `idNotaFiscal` | invoices | no, null | yes | `ObterPedidoModelResponse.md:20` |
| orders | `pagamento.parcelas[].formaRecebimento` | receiving_methods | no | yes | `PagamentoResponseModel.md:25` |
| orders | `pagamento.parcelas[].meioPagamento` | payment_methods | no | yes (no page) | `PagamentoResponseModel.md:25` |
| receivables | `cliente` | contacts | no | yes | `ObterContaReceberResponseModel.md:156` |
| receivables | `categoria` | revenue_expense_categories | no | yes | `ObterContaReceberResponseModel.md:159` |
| receivables | `formaRecebimento` | receiving_methods | no | yes | `ObterContaReceberResponseModel.md:162` |
| payables | `contato` (`cliente` in the list) | contacts | no | yes | `ObterContaPagarModelResponse.md:139` |
| payables | `categoria` | revenue_expense_categories | no | yes | `ObterContaPagarModelResponse.md:142` |
| payables | `formaPagamento` | payment_types | no | yes | `ObterContaPagarModelResponse.md:145` |
| contacts | `vendedor` | sellers | no | yes | `ObterContatoModelResponse.md:46` |
| contacts | `listaPreco` | price_lists | no | yes | `ObterContatoModelResponse.md:54` |
| contacts | `tipos[]` | contact_types | no, null | yes | `ObterContatoModelResponse.md:62` |
| contacts | `contatos[]` | contact_people (child of this row) | no, null | yes (`/contatos/{idContato}/pessoas`) | `ObterContatoModelResponse.md:69` |
| products | `produtoPai` | products (same table) | no | yes | `ObterProdutoModelResponse.md:56` |
| products | `categoria` | product_categories | no | yes (tree) | `ObterProdutoModelResponse.md:109` |
| products | `marca` | brands | no | yes | `ObterProdutoModelResponse.md:112` |
| products | `variacoes[]` | product_variants (child of this row) | no | no | `ObterProdutoModelResponse.md:143` |
| products | `kit[]`, `kit[].produto` | products, product_kit_items | no | yes | `ObterProdutoModelResponse.md:149` |
| products | `producao.produtos[].produto` | products | no | yes | `ObterProdutoModelResponse.md:149` |
| products | `tags[]`, `tags[].idGrupoTag` | tags, tag_groups | no, null | yes | `ObterProdutoModelResponse.md:177` |
| products | `custos[]` | product_costs | no, null | yes | `ObterProdutoModelResponse.md:185` |
| products | `fornecedores[]` | unclear: `id` of a supplier, no route to read it | no, null | unclear | `ObterProdutoModelResponse.md:124` |
| invoices | `cliente` | contacts | no | yes | `BaseNotaFiscalModel.md:77` |
| invoices | `vendedor` | sellers | no | yes | `BaseNotaFiscalModel.md:98` |
| invoices | `idFormaEnvio` | shipping_methods | no, null | yes | `BaseNotaFiscalModel.md:101` |
| invoices | `idFormaFrete` | freight_methods | no, null | no | `BaseNotaFiscalModel.md:105` |
| invoices | `idIntermediador` | intermediaries | no, null | yes | `ObterNotaFiscalModelResponse.md:131` |
| invoices | `idNaturezaOperacao` | transaction_types | no, null | no | `ObterNotaFiscalModelResponse.md:135` |
| invoices | `idFormaPagamento` | payment_types | no, null | yes | `ObterNotaFiscalModelResponse.md:139` |
| invoices | `idMeioPagamento` | payment_methods | no, null | yes (no page) | `ObterNotaFiscalModelResponse.md:143` |
| invoices | `itens[].idProduto` | products | no, null | yes | `ObterNotaFiscalModelResponse.md:202` |
| invoices | `ecommerce` | ecommerce_channels | no | no | `ObterNotaFiscalModelResponse.md:202` |
| invoice_installments | `idFormaPagamento`, `idMeioPagamento` | payment_types, payment_methods | yes | yes | `NotaFiscalParcelaModelResponse.md:33` |
| invoices | `origem` (`tipo` + `id`) | orders, purchase_orders, invoices, service_orders, receivables, invoices again (polymorphic) | no, null | see target | `ObterNotaFiscalModelResponse.md:233`, `NotaFiscalOrigemModelResponse.md:19` |
| price_lists | `excecoes[].idProduto` | products | no, null | yes | `ObterListaDePrecosModelResponse.md:18` |
| sellers | `contato` | contacts | no | yes | `ListagemVendedoresModelResponse.md:18` |
| shipping_methods | `formasFrete[]` | freight_methods | no, null | no | `ObterFormaEnvioResponseModel.md:24` |
| tags | `idGrupoTag` | tag_groups | no | yes | `ListagemTagsResponseModel.md:21` |
| stock_items | `idProduto` (the stock row is keyed by the product) | products | no | yes | `ListagemEstoqueItemResponseModel.md:15` |
| stock_items | `depositos[]` | deposits | no | yes | `ListagemEstoqueItemResponseModel.md:15` |
| quotes | `contato` | contacts | no | yes | `ObterOrcamentoModelResponse.md:31` |
| quotes | `listaPreco` | price_lists | no | yes | `ObterOrcamentoModelResponse.md:55` |
| quotes | `naturezaOperacao` | transaction_types | no | no | `ObterOrcamentoModelResponse.md:58` |
| quotes | `vendedor` | sellers | no | yes | `ObterOrcamentoModelResponse.md:61` |
| quotes | `transportador`, `transportador.idFormaEnvio`, `transportador.idFormaFrete` | carriers, shipping_methods, freight_methods | no, null | no, yes, no | `ObterOrcamentoModelResponse.md:67` |
| quotes | `itens[].produto` | products | no | yes | `ObterOrcamentoModelResponse.md:76` |
| purchase_orders | `contato` | contacts | no | yes | `ObterOrdemCompraModelResponse.md:69` |
| purchase_orders | `categoria` | product_categories | no | yes (tree) | `ObterOrdemCompraModelResponse.md:72` |
| purchase_orders | `notaFiscal` | invoices | no | yes | `ObterOrdemCompraModelResponse.md:75` |
| purchase_orders | `itens[].produto` | products | no | yes | `ObterOrdemCompraModelResponse.md:63` |
| purchase_orders | `parcelas[].contaContabil` | unclear: a ledger account, no route to read it | no, null | unclear | `ObterOrdemCompraModelResponse.md` |
| service_orders | `contato`, `vendedor` in the detail, `cliente` in the list | contacts | no | yes | `ObterOrdemServicoModelResponse.md:114`, `ObterOrdemServicoModelResponse.md:117`, `ListagemOrdemServicoResponseModel.md:60` |
| service_orders | `categoria` | revenue_expense_categories | no | yes | `ObterOrdemServicoModelResponse.md:123` |
| service_orders | `formaRecebimento` | receiving_methods | no | yes | `ObterOrdemServicoModelResponse.md:126` |
| service_orders | `idForma` | unclear: shipping method or service type, the model gives no name | no | unclear | `ObterOrdemServicoModelResponse.md:91` |
| service_orders | `idContaContabil` | unclear: a ledger account, no route to read it | no | unclear | `ObterOrdemServicoModelResponse.md:94` |
| service_orders | `idListaPreco`, `idDeposito` | price_lists, deposits | no | yes | `ObterOrdemServicoModelResponse.md:100` |
| picking_orders | `cliente` | contacts | no | yes | `ObterSeparacaoResponseModel.md` |
| picking_orders | `venda` | orders | no | yes | `ObterSeparacaoResponseModel.md:80` |
| picking_orders | `notaFiscal` | invoices | no | yes | `ObterSeparacaoResponseModel.md:83` |
| picking_orders | `formaEnvio` | shipping_methods | no | yes | `ObterSeparacaoResponseModel.md:96` |
| picking_orders | `ecommerce` | ecommerce_channels | no | no | `ObterSeparacaoResponseModel.md` |
| picking_orders | `itens[].produto` | products | no | yes | `ObterSeparacaoResponseModel.md` |
| picking_orders | `idUsuarioEmbalador` | users | no, null | yes | `ObterSeparacaoResponseModel.md:49` |
| picking_orders | `idOrigemVinc` | unclear: no type or name in the model | no, null | unclear | `ListagemSeparacaoResponseModel.md:38` |
| shipments | `formaEnvio` | shipping_methods | no | yes | `ObterAgrupamentoResponseModel.md:21` |
| shipments | `expedicoes[].venda` | orders | no | yes | `ObterAgrupamentoResponseModel.md:24` |
| shipments | `expedicoes[].notaFiscal` | invoices | no | yes | `ObterAgrupamentoResponseModel.md:24` |
| shipments | `expedicoes[].destinatario` | contacts | no | yes | `ObterAgrupamentoResponseModel.md:24` |
| shipments | `expedicoes[].logistica.formaFrete` | freight_methods | no | no | `ObterAgrupamentoResponseModel.md:24` |
| shipments | `expedicoes[].logistica.transportador` | carriers | no | no | `ObterAgrupamentoResponseModel.md:24` |
| shipments | `expedicoes[].idObjeto` | unclear: an object identifier of the carrier, not an Olist resource | no | unclear | `ExpedicaoResponseModel.md:24` |
| cash_entries | `conta` | financial_accounts | no | yes | `ObterLancamentoCaixaResponseModel.md:45` |
| cash_entries | `contato` | contacts | no | yes | `ObterLancamentoCaixaResponseModel.md` |
| cash_entries | `categoria` | revenue_expense_categories | no | yes | `ObterLancamentoCaixaResponseModel.md:42` |
| bank_statements | `conta` | financial_accounts | no | yes | `ObterExtratoBancarioResponseModel.md:23` |
| bank_statements | `movimentacoes[].categoria` | revenue_expense_categories | no | yes | `ObterExtratoBancarioResponseModel.md:26` |
| bank_statements | `movimentacoes[].contato` | contacts | no | yes | `ObterExtratoBancarioResponseModel.md:26` |
| bank_statements | `movimentacoes[].lancamentoCaixa` | cash_entries | no | yes | `ObterExtratoBancarioResponseModel.md:26` |
| crm_subjects | `cliente` | contacts | no, null | yes | `CrmAssuntoResponseBaseModel.md:18` |
| crm_subjects | `estagio` | crm_stages | no, null | yes | `CrmAssuntoResponseBaseModel.md:26` |
| crm_actions | `idUsuario`, `idUsuarioResponsavel` | users | no | yes | `ObterActionModelResponse.md:51` |
| crm_actions | `idContato` | contacts | no, null | yes | `ObterActionModelResponse.md:51` |
| crm_actions | `idAssunto` | crm_subjects | no, null | yes | `ObterActionModelResponse.md:51` |
| bank_accounts | `banco` | no: an embedded bank code (`BancoResponseModel`), not an Olist resource | – | – | `ListagemContasBancariasResponseModel.md:18` |

Cite note: `olist-api-v3/schemas/` prefixes every schema citation in this table and in section 3.1; `olist-api-v3/operations/` prefixes every operation citation.

### 2.3 Incremental sync filters

The contract gives an update-date filter on five list operations, and only those five. The other list operations accept creation-date, issue-date or due-date filters, or none; a date filter on creation does not show a later edit. A resource without an update filter needs periodic full scans (as ARCH.md "Sync" already states, and as P0042-1 accepts for payables, `.agents/PROPOSALS-INDEX.md:23`).

| resource | parameter | value format the Gateway sends | source |
| --- | --- | --- | --- |
| orders | `dataAtualizacao` | `YYYY-MM-DD` (`time.DateOnly`) | `get_pedidos.md:84`, `internal/sync/orders.go:20` |
| contacts | `dataAtualizacao` | `YYYY-MM-DD HH:MM:SS` (`time.DateTime`) | `get_contatos.md:116`, `internal/sync/references.go:24`, `internal/sync/references.go:36` |
| products | `dataAlteracao` | `YYYY-MM-DD HH:MM:SS` (`time.DateTime`) | `get_produtos.md:84`, `internal/sync/references.go:29`, `internal/sync/references.go:36` |
| receivables | `dataAtualizacao` | `YYYY-MM-DD HH:MM:SS` in `America/Sao_Paulo` | `get_contas-receber.md:168`, `internal/replica/financial_accounts.go:18`, `internal/replica/financial_accounts.go:49` |
| stock_items | `dataAlteracao` | unclear: the description gives no format and the Gateway does not use it | `get_estoque.md:24` |

Shared rules for the five resources that already sync, which the new resources must follow or replace with a stated reason:

- The sync sends the filter with a 48 hour overlap and forces a full scan every 24 hours (`internal/sync/cycle.go:25`, `internal/sync/cycle.go:26`, `internal/sync/cycle.go:129`).
- The page size is 100, the documented maximum (`internal/sync/cycle.go:24`).
- A deletion needs two complete scans in a row without the record; an incremental response never proves a deletion.
- The contract does not state the boundary rule of any of these filters (inclusive or exclusive, in which time zone for orders, contacts, products and stock). This is a known gap: P0026-1 covered the predicates of the order list only (`.agents/PROPOSALS-INDEX.md:30`).

List operations with a creation-date filter only, therefore full scan for parity: `/notas` (`dataInicial`, `dataFinal`), `/orcamentos` (`dataInicio`, `dataFim`), `/ordem-compra` (`dataInicial`, `dataFinal`), `/ordem-servico` (`dataInicialEmissao`, `dataFinalEmissao`), `/separacao` (`dataInicial`, `dataFinal`), `/expedicao` (`dataInicial`, `dataFinal`), `/caixa` (`dataInicial`, `dataFinal`), `/extratos-bancarios` (`dataInicial`, `dataFinal`), `/crm/assuntos` (`filtrarPor` + `dataInicial` + `dataFinal`), `/crm/assuntos/{idAssunto}/acoes` (`dataInicial`, `dataFinal`), `/crm/assuntos/{idAssunto}/anotacoes` (`dataInicial`, `dataFinal`) (`olist-api-v3/operations/`, the same files as section 1).

### 2.4 What a partial row lacks

| resource | what is missing | source |
| --- | --- | --- |
| orders | no typed column for the items' money or the totals; `created_at` is still text and `total_value` is one number | `internal/storage/migrations/008_orders.sql:32`, `internal/storage/migrations/023_english_replica_identifiers.sql:69`, `internal/storage/migrations/023_english_replica_identifiers.sql:84` |
| contacts | contact types (`tipos[]`) exist only in `raw`: they are an array, and the reviewed relation names one column (P0083-1). The people are rows of `contact_people` since 0083 | `internal/storage/migrations/029_contact_people.sql`, `internal/vocabulary/overrides.tsv` |
| products | the eight child tables carry the variants (with their grid), their costs, the cost history, tags, kit lines, production lines, attachments and change logs. `fornecedores[]` (no readable target) and `seo` stay in `raw`; the typed columns of the product row are `name`, `sku`, `status`, `type`, and the virtual `price` and `brand` | `internal/storage/migrations/034_product_children.sql`, `internal/storage/migrations/023_english_replica_identifiers.sql:90` |
| products | a kit line and a production line name two products: the parent that carries the list and the component. Both are relations; the parent relation comes first, so `ResourceSpec.ParentColumn` names it, and the read model gives the collection edge to the parent relation only. The two forward edges are told apart by their columns (`parent_product`, `product`) when a table names one target twice (D0073) | `internal/replica/registry_e.go`, `internal/query/read_model.go` |
| products | no list of variants exists upstream, so a variant change appears only through the product update filter `dataAlteracao` | section 2.1 remark |
| the thirteen reference-only resources | id, name, `raw`, `detail_loaded`; no typed columns, no own list sync; a row appears only when a parent detail names it, and the sync does not refresh it after the first load | `internal/storage/migrations/008_orders.sql:10`, `internal/sync/order_dependencies.go:11`, `internal/replica/order_references.go:112` |
| deposits, shipping_methods, payment_types, receiving_methods, payment_methods, intermediaries, revenue_expense_categories, sellers, carriers, freight_methods, transaction_types, ecommerce_channels | as the previous row, and no `dataAtualizacao` or `dataAlteracao` filter exists for them, so a change to a name or a status is found only by a full scan | section 2.3 |

### 2.5 Names

P0070-1 and D0069: the names of the parity work are decided once, before the groups of section 4 start, so ten issues do not edit one review file at the same time. The reviewed data is in `internal/vocabulary/overrides.tsv`:

- a `table` row names one table: kind, the parent table or `-` for a top-level table, the upstream source in quotes, and the reviewed name;
- a `relation` row names one relation: kind, the upstream resource, the reference field in quotes, the reviewed name, and the target table;
- a `field` row names one field by its upstream name, for every field the contract documents, plus `origin_type` and `origin_id` for the polymorphic invoice origin.

Convention (D0069). `TestParityNames` fails on a break and on a table, relation or field of this file that has no row:

- plural English `snake_case` for a table, a child table, a scan table and a relation;
- a child table is `<parent singular>_<child>` and has exactly one relation from its parent (`order_items`, `product_variants`, `invoice_items`, `product_manufacturing`);
- a scan table is `<table>_scan`; it is derived and has no row of its own;
- the foreign-key column of a relation is `<relation>_id` (`customer_id`, `revenue_expense_category_id`, `payment_type_id`);
- a relation name is the singular of its target table (`contact`, `invoice`, `product_category`) or the child table's own name (`items`, `costs`, `receipts`);
- one name for one concept across tables: `contact` everywhere except the order's `customer`, `revenue_expense_category` everywhere, `product` everywhere.

Three names sit outside a rule, each for a stated reason:

- `stock_movement_logs` belongs to the product's stock position, not to one `stock_item` row, so it does not start with `stock_item_`.
- `customer` is the order's contact (`orders.customer_id`), `parent_product` is the parent of a product (`products.parent_product_id`), and `responsible_user` is the second user of a CRM action (`crm_actions.responsible_user_id`). A role name is the existing column, and the concept keeps one name elsewhere.

Thirteen operations remain in the live-shape confirmation set (`†` in section 1): the eight marker routes, `/depositos`, `/crm/estagios`, `/orcamentos/modelos`, `/produtos/{idProduto}/anexos` and `/produtos/{idProduto}/kit`. The list is `undocumentedShapes` in `internal/vocabulary/parity_test.go`. The pinned contract defines an array for `/crm/estagios`. The sync accepts the array and the standard paged response. The coordinator’s 2026-11-29 pilot capture confirmed the array. Pagination on a result with more than one page still needs confirmation.

### 2.6 Live shapes of the undocumented routes

Captured by the coordinator on 2026-11-29 through the pilot Gateway (`/v1`, read credential), keys and JSON types only, no values. 143 GET calls.

`conta` appears in every item. It is the account label that the Gateway adds (multiempresa), not an upstream field. Money fields are JSON numbers (`int` when the value is whole).

| Operation | Route | Shape |
|---|---|---|
| `ListarDepositosAction` | `/depositos` | object `{itens[]}`, no `paginacao`. Item: `id` int, `descricao`, `tipo` string, `padrao`, `desconsideraSaldo`, `possuiReserva` bool |
| `ListarCrmEstagiosAction` | `/crm/estagios` | array. Item: `id` int, `descricao` string, `ordem` int |
| `ObterMarcadoresPedidoAction` | `/pedidos/{id}/marcadores` | array. Item: `descricao` string |
| `ObterMarcadoresContaReceberAction` | `/contas-receber/{id}/marcadores` | array. Item: `descricao` string |
| `ObterMarcadoresNotaFiscalAction` | `/notas/{id}/marcadores` | array. Item: `descricao` string |
| `ObterMarcadoresOrdemCompraAction` | `/ordem-compra/{id}/marcadores` | array. Item: `descricao` string |
| `ListarMarcadoresOrcamentoAction` | `/orcamentos/{id}/marcadores` | array. Item: `descricao`, `cor` string |
| `ObterRecebimentosContaPagarAction` | `/contas-pagar/{id}/recebimentos` | array. Item: `id` int, `idConta` string, `data` string, `tipo` int, `valorPago`, `valorJuro`, `valorDesconto`, `valorAcrescimo`, `valorTaxa` number |
| `ObterRecebimentosContaReceberAction` | `/contas-receber/{id}/recebimentos` | same as the payable receipts |
| `ObterAnexosProdutoAction` | `/produtos/{id}/anexos` | array. Item: `id` int, `url` string, `externo` bool |
| `ObterProdutoKitAction` | `/produtos/{id}/kit` | array. Item: `produto{id int, sku, descricao, tipo string}`, `quantidade` number |

The pinned contract documents both receipt operations as an unpaginated array of `ObterRecebimentosModel` (`olist-api-v3/operations/get_contas-pagar-idContaPagar-recebimentos.md:37`, `olist-api-v3/operations/get_contas-receber-idContaReceber-recebimentos.md:37`). The pilot capture confirms the same keys and JSON types. `idConta` is the parent bill ID. The replica stores it through `receivable_id` or `payable_id`. The sync fetches this array when it fetches the parent detail. A complete empty array is a complete child collection. A missing receipt becomes a tombstone after two complete collections without it.

Still unverified (the pilot account has no data for them):

- `ObterMarcadoresContaPagarAction`: 30 payables, every answer an empty array. Assume the marker item of the other financial routes.
- `ListarModelosOrcamentoAction`: empty array.
- `ListarCrmAssuntoMarcadoresAction`: one CRM subject, empty array.
- `ObterMarcadoresOrdemServicoAction`: the `/ordem-servico` list answered 400 without parameters, so no ID was available (see the `/ordem-servico` contract gap).

## 3. Dependency graph and tiers

### 3.1 Edges

An edge goes from the resource that carries the reference to the resource it names. An edge exists only where the contract documents the field; a filter is not an edge: `/contas-receber` filters on `idVenda` and `idNota` (`get_contas-receber.md:71`), but neither the list nor the detail model returns a sale or an invoice identifier (`ObterContaReceberResponseModel.md`).

| from | to | how many fields |
| --- | --- | --- |
| tags | tag_groups | 1 |
| contacts | contact_types, sellers, price_lists | 3 |
| shipping_methods | freight_methods | 1 |
| products | brands, product_categories, tags, products | 4 |
| sellers | contacts | 1 |
| receivables | contacts, revenue_expense_categories, receiving_methods | 3 |
| payables | contacts, revenue_expense_categories, payment_types | 3 |
| cash_entries | financial_accounts, contacts, revenue_expense_categories | 3 |
| crm_subjects | contacts, crm_stages | 2 |
| crm_actions | users, contacts, crm_subjects | 3 |
| crm_annotations | crm_subjects | 1 |
| price_lists | products | 1 |
| invoices | contacts, sellers, products, shipping_methods, freight_methods, intermediaries, transaction_types, payment_types, payment_methods, ecommerce_channels, and six targets through `origem` | 10 + 1 polymorphic |
| stock_items | products, deposits | 2 |
| bank_statements | financial_accounts, contacts, revenue_expense_categories, cash_entries | 4 |
| invoice_installments | payment_types, payment_methods | 2 |
| orders | contacts, sellers, carriers, deposits, shipping_methods, freight_methods, price_lists, transaction_types, intermediaries, receiving_methods, payment_methods, revenue_expense_categories, invoices, ecommerce_channels, products | 15 |
| quotes | contacts, price_lists, transaction_types, sellers, carriers, shipping_methods, freight_methods, products | 8 |
| purchase_orders | contacts, product_categories, invoices, products | 4 |
| service_orders | contacts, revenue_expense_categories, receiving_methods, shipping_methods (unclear), price_lists, deposits | 6 |
| picking_orders | contacts, orders, invoices, shipping_methods, ecommerce_channels, products, users | 7 |
| shipments | shipping_methods, orders, invoices, contacts, freight_methods, carriers | 6 |

### 3.2 Tiers

Tier 0 has no reference to another replicated resource. Tier N references only resources in tiers below N. This order is the build order for tables: a table in tier N can be filled after every table in the tiers below it exists.

| tier | resources | why the tier |
| --- | --- | --- |
| 0 | company_details, contact_types, payment_types, receiving_methods, payment_methods, freight_methods, carriers, transaction_types, ecommerce_channels, brands, product_categories, tag_groups, revenue_expense_categories, deposits, financial_accounts, bank_accounts, users, services, intermediaries, crm_stages | no reference to another resource; the only values they carry are embedded ones (a bank code, an address, a gateway identifier) |
| 1 | contacts, tags, shipping_methods | contact_types; tag_groups; freight_methods. The seller (2) and price list (3) of a contact are nullable keys that the contact detail fills later |
| 2 | products, sellers, receivables, payables, cash_entries, crm_subjects | products: brands, product_categories, tags (1) + itself; sellers: contacts; receivables: contacts; payables: contacts; cash_entries: contacts; crm_subjects: contacts and crm_stages |
| 3 | price_lists, invoices, stock_items, bank_statements, crm_actions, crm_annotations | price_lists: products (2); invoices: sellers and products (2); stock_items: products (2); bank_statements: cash_entries (2); crm_actions and crm_annotations: crm_subjects (2) |
| 4 | orders, quotes, purchase_orders, service_orders | orders: price_lists and invoices (3); quotes: price_lists (3); purchase_orders: invoices (3); service_orders: price_lists (3) |
| 5 | picking_orders, shipments | orders (4) |

`orders` sits in tier 4 only because of `listaPreco` and `notaFiscal`. A build can take the separate route that the current sync already takes: insert the order row with a null reference, load references afterwards, and keep the foreign key nullable. Then the order table itself can be filled at tier 3, and only the join is late. The dependency is about filled references, not about empty tables.

### 3.3 Cycles

Three cycles exist. Each one needs a named edge to break, and the break must be written in the issue that builds it.

1. `orders` ⇄ `invoices`: `orders` names the invoice (`ObterPedidoModelResponse.md:20`, `ObterPedidoModelResponse.md:177`) and `invoices` names the source of the invoice in `origem`, whose `tipo` can be `venda`, `pedido_compra`, `notafiscal` or `ordemservico` with a string `id` (`ObterNotaFiscalModelResponse.md:233`, `NotaFiscalOrigemModelResponse.md:19`). **Break the edge `invoices` → `orders`** and store `origem` as data (tipo + id text), not as a foreign key: one column would target five tables, and D0067 needs a typed target with a proven foreign key (`.agents/DECISIONS-INDEX.md:22`). The invoice of an order stays a real reference, from the order side.
2. `products` → `products`, through `produtoPai` and `kit[].produto` (`ObterProdutoModelResponse.md:56`, `ObterProdutoModelResponse.md:149`). **Break it by order of write**: insert the product row with a null parent and no kit, then set the links in the same sync pass, after the whole page is stored. A self reference cannot be resolved inside one insert.
3. `product_categories` → `product_categories`, the recursive tree `filhas[]` (`ListarArvoreCategoriasModelResponse.md:25`). **Break it the same way**: insert every node of the tree first with a null parent, then set the parent links, level by order.

No other cycle exists: `picking_orders` and `shipments` reference `orders` and `invoices`, and neither references them back.

## 4. Proposed issue split

The groups below touch disjoint tables, so agents can work on them at the same time. A group appears after the groups it depends on. File overlap is the limit of the parallelism: every group adds rows to `internal/vocabulary/overrides.tsv`, a migration under `internal/storage/migrations/`, and a switch case or a descriptor in `internal/replica`, `internal/sync` and `internal/query`. Proposals P0070-1 (naming) and the existing rule that a change is one reviewable step handle that overlap.

| group | resources and tables | depends on | can run next to |
| --- | --- | --- | --- |
| A. Catalogue lookups | contact_types, payment_types, receiving_methods, payment_methods, shipping_methods, freight_methods, carriers, transaction_types, ecommerce: list sync where a route exists, typed columns for the name and status, and a refresh rule for the four embedded-only resources | – | B, C, D, E |
| B. Product catalogue | brands, product_categories, tag_groups, tags | – | A, C, D, E |
| C. Financial foundations | financial_accounts, bank_accounts, revenue_expense_categories, deposits, users, services, intermediaries, company_details, crm_stages, crm_subjects | – | A, B, D, E |
| D. Contacts completion | contact_people, `contacts` typed columns | – (contacts exists) | A, B, C |
| E. Products completion | product_variants, product_variant_costs, product_costs, product_tags, product_kit_items, product_manufacturing, product_attachments, product_change_logs | B (brands, categories, tags) | A, C, D |
| F. Invoices | invoices, invoice_items, invoice_installments, invoice_integrated_payments, markers column | A, B, C (sellers, products, methods) | E |
| G. Receivables and payables receipts | receivable_receipts, payable_receipts | – (the parents exist) | H |
| H. Stock | stock_items, stock_item_deposits, stock_movement_logs | C (deposits), E (products) | G |
| I. Orders completion | order_installments, typed order columns | F (invoices) | H |
| J. Quotes | quotes, quote_items, quote_templates | A, B, C, F | K, L, M |
| K. Purchase orders | purchase_orders, purchase_order_items | B, F | J, L, M |
| L. Service orders | service_orders | A, C | J, K, M |
| M. Cash and statements | cash_entries, cash_entry_attachments, bank_statements, bank_statement_movements | C | J, K, L |
| N. Picking and shipments | picking_orders, picking_order_items, shipments, shipment_packages | I (orders), F (invoices) | each other (two agents) |
| O. CRM detail | crm_actions, crm_annotations, `crm_subjects` markers | C (users, subjects) | N |

Two notes for the split:

- Group A is the natural first change: it replaces eight reference-only tables with typed tables and it unblocks four other groups. It is also the only group that improves an existing replicated resource (orders, payables, receivables) without touching a parent table.
- Groups J, K, L and M are independent of each other but all add new files in `internal/replica` and `internal/sync` and one line each in the resource switch of `internal/query`. Four agents in parallel there will conflict in those switches; two at a time is safer.

## 5. Open questions

Each item needs an answer before or during the issue that builds it. D0069 answered 1, 4, 5, 6, 7, 8 and 9; this file records the answer in the item.

1. **`/contas-pagar` and `/ordem-servico` document a single record for a list operation.** `get_contas-pagar.md` and `get_ordem-servico.md` return `ListagemContasPagarResponseModel` and `ListagemOrdemServicoResponseModel` with no `itens` and no `paginacao`, while the operation lists. The Gateway already decodes a page (`internal/replica/financial_accounts.go:81`), so the live shape is a page. Question: keep the list behaviour and record the contract gap in `docs/olist-api.md`, or read the two routes as they are documented? `‡`.
2. **Thirteen operations remain in the live-shape confirmation set** for their `200` with `application/json` (the `†` rows of section 1, including all markers, `/depositos`, `/crm/estagios`, `/orcamentos/modelos`, `/produtos/{idProduto}/anexos` and `/kit`). Answered 2026-11-29: the coordinator captured the key structure through the pilot Gateway (section 2.6). Four routes stay unverified because the pilot account has no data for them.
3. **The format of five update filters is only partly known.** The contract gives no format for `dataAtualizacao`, `dataAlteracao` or their boundary rule. The Gateway sends a date for orders and a timestamp for contacts, products and receivables, in three different layouts (section 2.3). Question: is that difference a fact found live, or an inheritance of the order path? The stock filter `dataAlteracao` has no format at all.
4. **`origem` of an invoice is polymorphic** (`NotaFiscalOrigemModelResponse.md:19`): one string `id` for five target types. Question: does the replica store it as data only, and does the query surface expose it as a filterable text pair (`origem_type`, `origem_id`)? That is the edge this file breaks in 3.3.
5. **Four resources have no route of their own**: carriers, freight_methods, transaction_types, ecommerce_channels. Answered by D0069: filled from the parent responses that embed them, with no sync of their own. The refresh rule is the registry's: each parent observation rewrites `raw` in revision order, and a standalone detail marks the row so an embedded summary cannot replace it. The shipping method also embeds a list of freight methods (`formasFrete`): 0077 put the key on `freight_methods.shipping_method_id`, a real column with its index and same-account trigger, because a listed array cannot be one key on the parent and a link table would need table and relation rows that the naming pass did not review. A freight method that leaves the list keeps its row and loses the link, because an order, an invoice or a quote can name it too.
6. **Four reference fields name something the API cannot read**: `fornecedores[].id` of a product, `parcelas[].contaContabil` of a purchase order, `idContaContabil` of a service order, and `idOrigemVinc` of a picking order. Question: are these kept as plain numbers (no foreign key, no join), or dropped from the query surface?
7. **The table names of the CRM group** come from route names (`crm_records/subjects` and the rest). Answered by 0075: the vocabulary has one `table` row per CRM table, `crm_subjects`, `crm_stages`, `crm_actions` and `crm_annotations`, next to the resource rows of the routes (section 2.5).
8. **`ecommerce` has no reviewed resource row.** Answered by 0075: the table is `ecommerce_channels` and the relation is `ecommerce_channel` (section 2.5). A resource row is not added, because no route returns it.
9. **Marker lists are a `markers jsonb` column, not rows**, in the five resources that have them today. Answered by D0069: the column stays, and a child table appears only where a query must filter on a marker. No marker table is named, so a group that needs one proposes it.
10. **No list operation for variants** and **no detail route for brands, payment methods, revenue and expense categories** limit some tables to the parent response. Question: is that accepted as the parity target for those resources (parity of the data, not of the routes)?

11. **`payment_methods` names receiving methods as codes.** `formas` of a payment method is an array of integers, and the contract says the values "correspond to the campo forma of the receiving method listing" (`olist-api-v3/schemas/MeioRecebimentoResponseModel.md:51`). Section 2.2 does not name that edge, so 0077 stores the field in `raw` only. Question: is it a reference that needs a link table and its naming rows, or a code list that stays data?

### 5.1 Pilot response differences found in issue 0093

The coordinator checked the following shapes through the pilot mirror on 2026-11-29.

- `ObterRecebimentosContaReceberAction` returns HTTP 204 with an empty body for an empty collection, including some receivables with a paid status. Nonempty responses have an array of records with `id` and `tipo` integers, `idConta` and `data` strings, and numeric `valorPago`, `valorTaxa`, `valorJuro`, `valorDesconto`, and `valorAcrescimo`. The receipt sync treats HTTP 204 as a complete empty collection for receivables and payables. The payable response remains unconfirmed on the pilot.
- `ListarCrmAssuntosAction` returns `itens[].proximaAcao.data` as a local date-time string with a space separator and no zone (`YYYY-MM-DD HH:MM:SS`). The contract gives a date-only example. The replica stores the calendar date in `next_action_date`.
- `ListarServicosAction` returns `itens[].situacao` as a string. The pilot sent the status word `ATIVO`. The filter contract gives `A` for that state. The replica maps both forms to `active`.
- `ListarArvoreCategoriasAction` documents an object with `id`, `descricao`, and `filhas[]`. The pilot mirror received valid non-object JSON and rejected it. An array of root objects fits the observed error and the data model. The exact upstream shape remains unconfirmed. The replica and mirror share a decoder that accepts an object or an array of roots, and report the top-level JSON type and recognized schema keys when decoding fails.
- `ListarOrdemServicoAction` requires a filter. The pilot plan limits `dataInicialEmissao` to a rolling period of approximately 12 months. Each `situacao` value in the contract worked with pagination. The sync reads every status in one sweep and publishes the list only after all status partitions finish. A record can appear under more than one status filter. The sweep counts each record once and stores its latest list observation. A change in a partition total between pages restarts the sweep and logs a warning. A record must be absent from two complete sweeps before the replica marks it as deleted.

## Live document routes

Send `GET` with the Gateway credential and one `contas` value, for example `/v1/notas/8/xml?contas=empresa_01`. Each request fetches the result from Olist. It uses the account's invoice or shipping read grant and live request budget.

| HTTP path | MCP `read_document` kind |
|---|---|
| `/v1/notas/{idNota}/xml` | `invoice_xml` |
| `/v1/notas/{idNota}/link` | `invoice_link` |
| `/v1/notas/{idNota}/comprovante` | `invoice_proof` |
| `/v1/expedicao/{idAgrupamento}/etiquetas` | `shipment_group_labels` |
| `/v1/expedicao/{idAgrupamento}/expedicao/{idExpedicao}/etiquetas` | `shipment_labels` |

The HTTP proof accepts `format` and `layout` and returns PDF, HTML, or PNG with `Content-Security-Policy: sandbox`. All five HTTP routes send `Cache-Control: no-store` on success. For MCP argument names and the result limit, see [Live documents](mcp.md#live-documents).

## Business fields for MCP predicates

Migration 053 stores `orders.created_at` as a calendar date. The order list supplies `dataCriacao`. The order detail supplies `data`. The parser accepts valid `YYYY-MM-DD` dates. The HTTP mirror uses the original values from the stored responses. Order date filters on the HTTP mirror still go to Olist. The migration stores one count for each affected account in `order_date_migration_counts`. It counts each non-NULL legacy value that the parser cannot convert. The table contains account IDs and counts.

`contacts.tax_id` is the CPF or CNPJ in digits. It is NULL if the length or check digits are invalid. `contacts.tax_id_display` holds the original value. `sellers.cpf` uses `contato.cpfCnpj` from `GET /vendedores` and accepts a valid CPF only. Both keys keep leading zeros and have account-scoped indexes. See `olist-api-v3/schemas/ListagemVendedoresModelResponse.md:18`, `ContatoModelResponse.md:12`, and `BaseContatoModel.md:44` in the `olist-api` corpus.

`products.sku`, `stock_items.sku`, and `stock_items.code` have account-scoped indexes. A blank key becomes NULL. The stock list supplies `sku` and its detail supplies `codigo`. The replica keeps a nonblank key as received. See `olist-api-v3/schemas/ListagemEstoqueItemResponseModel.md:19` and `ObterEstoqueProdutoModelResponse.md:21` in the `olist-api` corpus.

## Sales order item observations

Each order has a separate observation for its `items` collection. A detail response with an `itens` array replaces its items and records the observation in the same transaction. An empty array proves the order has zero items. A missing or null array gives no new proof and leaves the item rows in storage. A change to the parent or a parent tombstone clears the previous proof.

Migration 054 uses the last detail check for existing orders with a current stored array. It queues other live orders for detail sync. The item `line_total` is the exact numeric product of `quantity` and `unit_price` in BRL. A null operand gives a null total. The contract supplies discount at the order level, so the line total is gross. [Olist OpenAPI](https://erp.tiny.com.br/public-api/v3/swagger/swagger.json)

## Calendar-window observations

The list worker proves calendar months in `America/Sao_Paulo`. It starts with the current month, then works back to the oldest date from the whole-list load. Finite requests can queue missing or stale months through `sync.RequestWindows`. One window job per account and resource shares the list lane with the whole sweep. It resumes from the last committed page. If pagination or date checks fail twice for a month, the job splits that month into individual days. Each day needs its own proof.

The verified mappings cover order creation, receivable and payable issue and due dates, invoice issue dates, and the list dates of cash entries, quotes, purchase orders, and service orders. Service orders use every status partition. A record can appear in more than one partition. Each partition must have stable totals and distinct IDs. See the measured date filters in [Live window checks](status.md#live-window-checks-2026-11-30).

`replica_window_coverage` stores each completed generation, its observation time, and its duration. `replica_window_members` holds the records for that window. A member with `misses = 0` is present. A confirmed write or a move between date scopes can invalidate a proof. Two complete absences can retire a record only on a date axis declared immutable. The whole-resource sweep remains responsible for records with unknown or movable dates. A newer positive observation clears the miss. A whole sweep also resolves write fences with an unknown record ID.
