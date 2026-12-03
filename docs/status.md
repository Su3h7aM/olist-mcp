# Status

Pending items and blocked steps. Phase progress is in the checkboxes of `PLAN.md`. Issue status is in `.agents/work/issues/` (`mise run board`).

## Blocked

| item | why | owner | issue |
| --- | --- | --- | --- |
| Olist refresh rotation, token error responses, over-limit status code | documented flow is known (`docs/olist-api.md`); these details are not documented and need one live test with an authorized account | developer | 0004 |
| Pilot PostgreSQL 18 to 19 upgrade | needs developer approval and a maintenance window. Use the [volume upgrade runbook](runbooks/gateway-compose.md#upgrade-an-existing-postgresql-18-volume) | coordinator | 0067 |
| Pilot with one real account | needs authorized accounts and real data | developer | 0012 |
| Mirror live write check | needs an authorized account and a disposable orçamento | developer | 0029 |
| Order list filters with unspecified rules (text, markers, update date, `orderBy`) | the paired creation-date test is recorded below. The other filter rules and update input formats remain open (P0026-1) | developer | 0026 |
| Rule of `situacao=atrasadas` on contas a receber (states, due-date boundary, clock) | contract lists the value but not the rule; the fixed filter of the collection partner stays read-through until one live check on the pilot account (P0037-1) | developer | 0037 |
| Live OAuth callback check for an account without `/info` permission (D0087) | needs the deployed change and an authorized account; read the `account authorization failed` log lines if it fails | developer | 0148 |
| Redirect URL for the OAuth callback | needs the public HTTPS host (not defined) | developer | 0006 |
| Public MCP endpoint | local API listener tests cover the configured public Host and Origin. A live tunnel check needs the public HTTPS origin and a Gateway credential | developer | 0028 |
| Timezone used by the Olist API (UTC or America/Sao_Paulo) | dates and instants are documented as free strings with route-specific examples; the field rule is set (calendar dates stay dates, instants keep the offset received), but a live check on an authorized account must confirm how a range filter is interpreted | developer | 0060 |

Issue 0080 records the 2026-11-29 developer decision to keep the seven Olist tag assignments from 0073 and use the application screen for module capabilities.

## Pilot sync checks

- After deployment of 0139, on the pilot account: set a schedule in the account dialog (for example 10% in the next hour and 90% outside it), confirm the Usage page shows the share in effect and its calls per minute, wait for the boundary and confirm the share changes with no restart. Check that the migrated account kept its lower share.
- After deployment of 0135, verify that purchase order list jobs advance past the failed page and publish coverage.

- The pilot plan restricts service-order issue-date filters to a rolling period of approximately 12 months. Each of the eight `situacao` filters returned HTTP 200. After deployment of 0093, verify that the full status sweep publishes coverage.
- Verify the category-tree response shape and the recovery of the four original syncs after deployment of 0093. For a category failure, read the declared cause and JSON shape from the worker log.

## Live window checks, 2026-11-30

Issue 0125 used 214 manual GET requests across two rounds through the pilot HTTP mirror on one account. Olist's rate-limit response header confirmed the source of the successful responses. The checks used explicit `limit` and `offset` and compared IDs in memory. The records below contain only dates, counts and page facts.

`Inclusive` means both endpoint dates were present and moving either bound inward excluded exactly those IDs, unless the row says otherwise. `Date` means `YYYY-MM-DD` bounds and date-only response values. The source time zone was not established by these calendar samples. Use the business calendar specified in D0083 for a verified date field. A complete sample means pagination totals matched the number of unique observed IDs. Offset pagination can miss rows when the source changes during a sweep. The largest complete sample in the table gives a tested size. The provider's maximum window size remains unknown.

| Resource | Olist bounds | Observed field and bounds | Paging and ties | Empty response | Coverage verdict |
| --- | --- | --- | --- | --- | --- |
| Orders | `dataInicial` / `dataFinal` | `dataCriacao`, inclusive date | 32 IDs over 31 days. Two 2-row pages matched the 4-row reference at a tied date in default and `desc` order. | HTTP 200, zero rows and total 0 | Usable for `created_at`. |
| Receivables, issue | `dataInicialEmissao` / `dataFinalEmissao` | `data`, inclusive date. 15 due dates fell outside the 14-day issue window. | 82 IDs over 31 days. Two pages at a tied date matched the combined page in default and `desc` order. | HTTP 200, zero rows and total 0 | Usable for `issue_date`. |
| Receivables, due | `dataInicialVencimento` / `dataFinalVencimento` | `dataVencimento`, inclusive date. 21 issue dates fell outside the 14-day due window. | 90 IDs over 31 days. Two 2-row pages matched the 4-row reference at a tied due date in both modes. `desc` did not sort the wider window by due date. | HTTP 200, zero rows and total 0 | Usable for `due_date`. Due dates can move. |
| Payables, issue | `dataInicialEmissao` / `dataFinalEmissao` | `data`, inclusive date. Seven due dates fell outside the 7-day issue window. | 185 IDs over 31 days in two pages. Split pages matched at a tied date in both modes. | HTTP 200, zero rows and total 0 | Usable for `issue_date`. |
| Payables, due | `dataInicialVencimento` / `dataFinalVencimento` | `dataVencimento`, inclusive date. Eleven issue dates fell outside the 14-day due window. | 151 IDs over 31 days in two pages. Split pages matched at a tied due date in both modes. `desc` did not sort the wider window by due date. | HTTP 200, zero rows and total 0 | Usable for `due_date`. Due dates can move. |
| Invoices | `dataInicial` / `dataFinal` | `dataEmissao`, inclusive date in the 12-day sample. See invoice evidence below. | 32 IDs over 12 days. Two 7-row pages matched the 14-row reference at a tied issue date in both modes. A 31-day window restricted to pending invoices returned 86 distinct IDs. | HTTP 200, zero rows and total 0 | Usable for `issue_date` only. |
| Cash entries | `dataInicial` / `dataFinal` | `data`, inclusive date. 27 accrual dates fell outside the 7-day issue window. | 216 distinct IDs over 31 days in pages of 100, 100 and 16. The total stayed 216. Two 2-row pages matched the 4-row reference at a tied date in both modes. `desc` did not sort the wider window by issue date. | HTTP 200, zero rows and total 0 | Usable for `date`. |
| Bank statements | `dataInicial` / `dataFinal` | Contract candidate `data`. The unfiltered list was empty. | No populated page available. | HTTP 200, zero rows and total 0 | Whole-list proof. A populated account is required. |
| Quotes | `dataInicio` / `dataFim` | `data`, inclusive date. | 14 IDs over 31 days. Two 2-row pages matched the 4-row reference at a tied date in default order. The contract omits `orderBy`. The pilot mirror returned HTTP 400 with `orderBy=desc`. | HTTP 200, zero rows and total 0 | Usable for `date` in default order. |
| Purchase orders | `dataInicial` / `dataFinal` | `data`, inclusive date. 17 of the 30 matched rows in the 5-day sample lacked a valid `dataPrevista`. | 152 IDs over 31 days in two pages. Split pages matched at a tied date in both modes. | HTTP 200, zero rows and total 0 | Calendar-window mapping usable for `date` for the tested range and pagination. |
| Service orders | `dataInicialEmissao` / `dataFinalEmissao` | `data`, inclusive date in the unpartitioned call. | 153 distinct IDs over 31 days in two unpartitioned pages. The union of all eight `situacao` results matched those 153 IDs exactly. `0` returned 153 IDs, `3` returned 115 of the same IDs, and the other six returned zero. Every partition had distinct IDs and stable totals. The 6-day sample matched across a date tie in both sort modes. | HTTP 200, zero rows and total 0 | Usable for `date`. Deduplicate IDs across partitions. |
| Shipments | `dataInicial` / `dataFinal` | One date-only `data` row matched its same-day bounds. Independent lower and upper checks remain open. | One ID over 31 days. The next offset was empty and preserved total 1 in both modes in the same-day window. | HTTP 200, zero rows and total 0 | Whole-list proof. A populated multi-date window with ties is required. |
| Picking orders | `dataInicial` / `dataFinal` | `venda.data` failed as a coverage field. In 31 days, eight of 22 rows lacked it and one was outside the bounds. `dataEmissao` and the calendar part of `dataCriacao` each fit the tested bounds. The actual field and zone remain open. | 22 IDs over 31 days. Small pages matched the combined page in both modes. The tested split had different dates. | HTTP 200, zero rows and total 0 | Whole-list proof. Verify a field that covers every supported origin and use a sample with differing candidate dates. |

Orders and receivables also document `dataAtualizacao`. This single lower-bound filter was outside the paired-window tests and supplies no calendar coverage proof. The contract documents Brasília time for the receivable update filter. The sample contained local `dataAtualizacao` timestamps without offsets.

### Invoice dates

Use `dataInicial` and `dataFinal` for `issue_date` (`dataEmissao`). The contract describes creation dates. The live API returned an incoming invoice in the single-day `dataEmissao` window and omitted it from the single-day `dataInclusao` window. Each page returned eight rows and matched its reported total. Two incoming detail records had different issue and inclusion dates. The 31-day window also included 86 pending invoices (`situacao=1`), which shows that the filter can return invoices before SEFAZ authorization.

The list and detail expose `dataEmissao` as a date. The detail exposes `dataInclusao` as the inclusion timestamp without an offset. SEFAZ authorization in this sample came from the XML. The replica has no authorization date column. On one authorized NF-e, `GET /v1/notas/{idNota}/xml` supplied the issue timestamp in `NFe/infNFe/ide/dhEmi` and the SEFAZ protocol receipt timestamp in `protNFe/infProt/dhRecbto`, both with offsets. All 11 invoices listed with `situacao=6` in Round 2 had the same issue and authorization day. A sample with distinct days is still required to check that case. [Pinned Olist OpenAPI](https://erp.tiny.com.br/public-api/v3/swagger/swagger.json)

## Manual mirror write check

Run this on one authorized Olist account with a disposable orçamento. Use a temporary Gateway credential with the Quotes read, insert/edit and delete capabilities on that account.

1. Send `POST /v1/orcamentos?contas=<slug>` with `Content-Type: application/json` and a new `Idempotency-Key`. Use test data that the account accepts. Save the `200` response with `id` and `numeroProposta`.
2. Repeat the same request and key. Verify the same status, ID and number. In Olist, verify there is one test orçamento. Use `GET /v1/orcamentos/<id>?contas=<slug>` to verify the mirror can read it.
3. Send `DELETE /v1/orcamentos/<id>?contas=<slug>` with a different new key. Verify `204` with an empty body. Repeat the delete with the same key and verify the same response. Confirm in Olist that the record is gone. Revoke the temporary credential.
4. If any write returns `write_uncertain`, check Olist before choosing another key. If creation ran, identify and remove the test record in Olist as part of cleanup. Record the check results without credentials or payload data.


## MCP sandbox validation

On 2026-11-30, issue 0120 ran `mise run sandbox-reset` and `mise run sandbox-check` on `dev` base `029b0c9f` with the sandbox fixes. All 180 checks passed. The run covered 36 MCP read entities, 143 write tools, and the service-order stock effect. The five rows marked `transport only` show the checks available for those operations. No live Olist calls were made.

The developer runs the manual steps on one authorized account. Use disposable records and a new idempotency key for each write. Run each reversal after its matching post. Record results without account data, IDs, payloads, or credentials.

| Tool | Operation | Sandbox result | Date | Manual step |
| --- | --- | --- | --- | --- |
| `read/bank_accounts` | `read entity=bank_accounts` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/bank_statements` | `read entity=bank_statements` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/brands` | `read entity=brands` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/cash_entries` | `read entity=cash_entries` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/company_details` | `read entity=company_details` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/contact_types` | `read entity=contact_types` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/contacts` | `read entity=contacts` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/crm_stages` | `read entity=crm_stages` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/crm_subjects` | `read entity=crm_subjects` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/deposits` | `read entity=deposits` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/financial_accounts` | `read entity=financial_accounts` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/intermediaries` | `read entity=intermediaries` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/invoices` | `read entity=invoices` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/orders` | `read entity=orders` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/payables` | `read entity=payables` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/payment_methods` | `read entity=payment_methods` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/payment_types` | `read entity=payment_types` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/picking_orders` | `read entity=picking_orders` | ok | 2026-11-30 | Use `read` on a known picking order. Check the returned ID and status. |
| `read/price_lists` | `read entity=price_lists` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/product_categories` | `read entity=product_categories` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/products` | `read entity=products` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/purchase_orders` | `read entity=purchase_orders` | ok | 2026-11-30 | Use `read` on a known purchase order. Check the returned ID and one field. |
| `read/quote_templates` | `read entity=quote_templates` | ok | 2026-11-30 | Use `read` on the quote template list. Check one returned ID against Olist. |
| `read/quotes` | `read entity=quotes` | ok | 2026-11-30 | Use `read` on a known quote. Check the returned ID and one field. |
| `read/receivables` | `read entity=receivables` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/receiving_methods` | `read entity=receiving_methods` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/revenue_expense_categories` | `read entity=revenue_expense_categories` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/sellers` | `read entity=sellers` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/service_orders` | `read entity=service_orders` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/services` | `read entity=services` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/shipments` | `read entity=shipments` | ok | 2026-11-30 | Use `read` on a known shipment group. Check the returned ID and one field. |
| `read/shipping_methods` | `read entity=shipping_methods` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/stock_items` | `read entity=stock_items` | ok | 2026-11-30 | Use `read` on a known stock position. Check the product ID and balance. |
| `read/tag_groups` | `read entity=tag_groups` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/tags` | `read entity=tags` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `read/users` | `read entity=users` | ok | 2026-11-30 | Use `read` on a known record. Check the returned ID and one field. |
| `add_bank_statement_movement_entry` | `POST /extratos-bancarios/{idExtratoBancario}/movimentacoes/{idMovimentacao}/lancamento` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_consumer_invoice_xml` | `POST /notas/nota-fiscal-consumidor/xml` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_grouping_sources` | `POST /expedicao/{idAgrupamento}/origens` | ok | 2026-11-30 | Add a disposable source to a test grouping. Read the grouping and confirm the new shipment. |
| `add_invoice_xml` | `POST /notas/xml` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_order_markers` | `POST /pedidos/{idPedido}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_product_attachments` | `POST /produtos/{idProduto}/anexos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_product_cost` | `POST /produtos/{idProduto}/custos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_product_costs` | `POST /produtos/custos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_product_variant_cost` | `POST /produtos/{idProduto}/variacoes/{idVariacao}/custos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_quote_markers` | `POST /orcamentos/{idOrcamento}/marcadores` | ok | 2026-11-30 | Add a marker to a test quote. Read its markers and confirm the new marker. |
| `add_supplier_invoice_xml` | `POST /notas/xml/fornecedor` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `add_variant_costs_in_batch` | `POST /produtos/{idProduto}/variacoes/custos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `archive_crm_subject` | `PUT /crm/assuntos/{idAssunto}/arquivar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `authorize_invoice` | `POST /notas/{idNota}/emitir` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `cancel_invoice` | `POST /notas/{idNota}/cancelar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `cancel_invoice_xml` | `POST /notas/xml/cancelar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `complete_grouping` | `POST /expedicao/{idAgrupamento}/concluir` | ok | 2026-11-30 | Complete a test grouping with pending shipments. Read the grouping and confirm the shipments are complete. |
| `convert_quote_to_order` | `POST /orcamentos/{idOrcamento}/venda` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `convert_service_to_product` | `POST /servicos/{idServico}/transformar-produto` | ok (transport only: success has no product ID or documented relation) | 2026-11-30 | Convert a disposable service. Check the new product in Olist. |
| `create_brand` | `POST /marcas` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_cash_entry` | `POST /caixa` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_category` | `POST /categorias` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_contact` | `POST /contatos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_contact_relation` | `POST /contatos/{idContato}/pessoas` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_crm_stage` | `POST /crm/estagios` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_crm_subject` | `POST /crm/assuntos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_crm_subject_action` | `POST /crm/assuntos/{idAssunto}/acoes` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_crm_subject_annotation` | `POST /crm/assuntos/{idAssunto}/anotacoes` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_grouping` | `POST /expedicao` | ok | 2026-11-30 | Create a grouping from a disposable order. Read the grouping and confirm the order shipment. |
| `create_invoice_entries` | `POST /notas/{idNota}/lancar-contas` | ok | 2026-11-30 | Post a disposable sales invoice. Read the new receivable for that invoice. |
| `create_invoice_markers` | `POST /notas/{idNota}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_invoice_stock_entries` | `POST /notas/{idNota}/lancar-estoque` | ok | 2026-11-30 | Post stock for a disposable invoice. Check the product and deposit balances against its item quantities. |
| `create_order` | `POST /pedidos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_order_invoice` | `POST /pedidos/{idPedido}/gerar-nota-fiscal` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_order_production` | `POST /pedidos/{idPedido}/gerar-ordem-producao` | ok (transport only: no production order GET) | 2026-11-30 | Generate production for a disposable order. Check the production order in Olist. |
| `create_payable` | `POST /contas-pagar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_payable_markers` | `POST /contas-pagar/{idContaPagar}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_price_list` | `POST /listas-precos` | ok | 2026-11-30 | Create a test price list with a known product exception. Read the new price list and confirm the exception. |
| `create_product` | `POST /produtos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_product_tags` | `POST /produtos/{idProduto}/tags` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_product_variant` | `POST /produtos/{idProduto}/variacoes` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_purchase_order` | `POST /ordem-compra` | ok | 2026-11-30 | Create a disposable purchase order. Read the order and confirm the supplier, items, quantities, and prices. |
| `create_purchase_order_entries` | `POST /ordem-compra/{idOrdemCompra}/lancar-contas` | ok (transport only: no source filter or resulting account ID) | 2026-11-30 | Post a disposable purchase order. Check its payable in Olist. |
| `create_purchase_order_markers` | `POST /ordem-compra/{idOrdemCompra}/marcadores` | ok | 2026-11-30 | Add a marker to a disposable purchase order. Read its markers and confirm the new marker. |
| `create_purchase_order_stock_entries` | `POST /ordem-compra/{idOrdemCompra}/lancar-estoque` | ok | 2026-11-30 | Post stock from a disposable purchase order to a test deposit. Confirm the balance increased by the item quantities. |
| `create_quote` | `POST /orcamentos` | ok | 2026-11-30 | Create a disposable quote. Read the quote and confirm its contact, items, and total. |
| `create_receivable` | `POST /contas-receber` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_receivable_markers` | `POST /contas-receber/{idContaReceber}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_service` | `POST /servicos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_service_order` | `POST /ordem-servico` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_service_order_entries` | `POST /ordem-servico/{idOrdemServico}/lancar-contas` | ok (transport only: no source filter or resulting account ID) | 2026-11-30 | Post a disposable service order. Check its receivable in Olist. |
| `create_service_order_markers` | `POST /ordem-servico/{idOrdemServico}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_service_order_stock_entries` | `POST /ordem-servico/{idOrdemServico}/lancar-estoque` | ok (transport only: service-order detail gives no part IDs) | 2026-11-30 | Post a disposable service order with a known part. Check its stock movement in Olist. |
| `create_service_order_stock_entries/stock_effect` | `GET /estoque/{idProduto}` | ok | 2026-11-30 | Read the part stock before and after posting. Check the decrease against the posted quantity. |
| `create_subject_markers` | `POST /crm/assuntos/{idAssunto}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `create_tags` | `POST /tags` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `delete_bank_statement` | `DELETE /extratos-bancarios/{idExtratoBancario}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_cash_entry` | `DELETE /caixa/{idLancamento}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_category` | `DELETE /categorias/{idCategoria}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_contact_relation` | `DELETE /contatos/{idContato}/pessoas/{idPessoa}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_crm_stage` | `DELETE /crm/estagios/{idEstagio}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_crm_subject` | `DELETE /crm/assuntos/{idAssunto}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_crm_subject_action` | `DELETE /crm/assuntos/{idAssunto}/acoes/{idAcao}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_crm_subject_annotation` | `DELETE /crm/assuntos/{idAssunto}/anotacoes/{idAnotacao}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_invoice_markers` | `DELETE /notas/{idNota}/marcadores` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_order_markers` | `DELETE /pedidos/{idPedido}/marcadores` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_payable_markers` | `DELETE /contas-pagar/{idContaPagar}/marcadores` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_product` | `DELETE /produtos/{idProduto}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_product_attachment` | `DELETE /produtos/{idProduto}/anexos` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_product_cost` | `DELETE /produtos/{idProduto}/custos/{idCusto}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_product_price_list` | `DELETE /listas-precos/{idListaDePreco}/produtos/{idProduto}` | ok | 2026-11-30 | Remove a disposable product from a disposable price list. Read the list and check that its exception is gone. |
| `delete_product_tags` | `DELETE /produtos/{idProduto}/tags` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_product_variant` | `DELETE /produtos/{idProduto}/variacoes/{idVariacao}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_product_variant_cost` | `DELETE /produtos/{idProduto}/variacoes/{idVariacao}/custos/{idCusto}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_purchase_order_markers` | `DELETE /ordem-compra/{idOrdemCompra}/marcadores` | ok | 2026-11-30 | Delete the markers from a disposable purchase order. Read the order and confirm the markers are absent. |
| `delete_quote` | `DELETE /orcamentos/{idOrcamento}` | ok | 2026-11-30 | Delete a disposable quote. Confirm its ID is absent from the quote read. |
| `delete_quote_markers` | `DELETE /orcamentos/{idOrcamento}/marcadores` | ok | 2026-11-30 | Delete the markers from a disposable quote. Read the quote and confirm the markers are absent. |
| `delete_receivable_markers` | `DELETE /contas-receber/{idContaReceber}/marcadores` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_service` | `DELETE /servicos/{idServico}` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `delete_service_order_markers` | `DELETE /ordem-servico/{idOrdemServico}/marcadores` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `generate_service_order_invoice` | `POST /ordem-servico/{idOrdemServico}/gerar-nota-fiscal` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `ignore_bank_statement_movement` | `POST /extratos-bancarios/{idExtratoBancario}/movimentacoes/{idMovimentacao}/ignorar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `import_bank_statement` | `POST /extratos-bancarios` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `link_account_to_bank_statement_movement` | `POST /extratos-bancarios/{idExtratoBancario}/movimentacoes/{idMovimentacao}/vinculo-conta` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `one_step_shipping` | `POST /expedicao/etiquetas` | ok | 2026-11-30 | Run one-step shipping for a disposable order. Confirm the grouping, shipment, and labels. |
| `post_order_accounts` | `POST /pedidos/{idPedido}/lancar-contas` | ok | 2026-11-30 | Post a disposable order. Read the new receivable for that order. |
| `post_order_stock` | `POST /pedidos/{idPedido}/lancar-estoque` | ok | 2026-11-30 | Post stock for a disposable sales order. Check the product and deposit balances against its item quantities. |
| `remove_subject_markers` | `DELETE /crm/assuntos/{idAssunto}/marcadores` | ok | 2026-11-30 | Run the write on a disposable record. Read it or its parent and check that the target is absent. |
| `replace_order_items` | `PUT /pedidos/{idPedido}/itens` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `reverse_bank_statement_movement_entry` | `POST /extratos-bancarios/{idExtratoBancario}/movimentacoes/{idMovimentacao}/estornar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `reverse_invoice_entries` | `POST /notas/{idNota}/estornar-contas` | ok | 2026-11-30 | Reverse a sales invoice posted for this check. Read back its receivable and confirm the reversal. |
| `reverse_invoice_stock` | `POST /notas/{idNota}/estornar-estoque` | ok | 2026-11-30 | Reverse stock posted by a disposable invoice. Confirm the product and deposit balances return to their previous values. |
| `reverse_order_accounts` | `POST /pedidos/{idPedido}/estornar-contas` | ok | 2026-11-30 | Reverse an order posted for this check. Read back its receivable and confirm the reversal. |
| `reverse_order_stock` | `POST /pedidos/{idPedido}/estornar-estoque` | ok | 2026-11-30 | Reverse stock posted by a disposable sales order. Confirm the product and deposit balances return to their previous values. |
| `reverse_payable` | `POST /contas-pagar/{idContaPagar}/estornar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `reverse_receivable` | `POST /contas-receber/{idContaReceber}/estornar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `set_order_status` | `PUT /pedidos/{idPedido}/situacao` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `set_quote_status` | `PUT /orcamentos/{idOrcamento}/situacao` | ok | 2026-11-30 | Change the status of a disposable quote. Read the quote and confirm its new status. |
| `settle_payable` | `POST /contas-pagar/{idContaPagar}/baixar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `settle_receivable` | `POST /contas-receber/{idContaReceber}/baixar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `undo_ignore_bank_statement_movement` | `POST /extratos-bancarios/{idExtratoBancario}/movimentacoes/{idMovimentacao}/desfazer-ignorar` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_brand` | `PUT /marcas/{idMarca}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_cash_entry` | `PUT /caixa/{idLancamento}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_category` | `PUT /categorias/{idCategoria}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_contact` | `PUT /contatos/{idContato}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_contact_crm_status` | `PUT /contatos/{idContato}/status-crm` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_contact_relation` | `PUT /contatos/{idContato}/pessoas/{idPessoa}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_crm_stage` | `PUT /crm/estagios/{idEstagio}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_crm_subject` | `PUT /crm/assuntos/{idAssunto}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_crm_subject_action` | `PUT /crm/assuntos/{idAssunto}/acoes/{idAcao}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_crm_subject_annotation` | `PUT /crm/assuntos/{idAssunto}/anotacoes/{idAnotacao}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_crm_subject_star` | `PUT /crm/assuntos/{idAssunto}/estrela` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_grouping_shipment` | `PUT /expedicao/{idAgrupamento}/expedicao/{idExpedicao}` | ok | 2026-11-30 | Change the package weight of a test shipment. Read the grouping and confirm the new weight. |
| `update_invoice_markers` | `PUT /notas/{idNota}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_invoice_tracking_info` | `PUT /notas/{idNota}/despacho` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_manufactured_product` | `PUT /produtos/{idProduto}/fabricado` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_order` | `PUT /pedidos/{idPedido}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_order_markers` | `PUT /pedidos/{idPedido}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_order_tracking` | `PUT /pedidos/{idPedido}/despacho` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_payable` | `PUT /contas-pagar/{idContaPagar}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_payable_markers` | `PUT /contas-pagar/{idContaPagar}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_picking_status` | `PUT /separacao/{idSeparacao}/situacao` | ok | 2026-11-30 | Change the status of a disposable picking order. Read the picking order and confirm its new status. |
| `update_price_list` | `PUT /listas-precos/{idListaDePreco}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_product` | `PUT /produtos/{idProduto}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_product_attachments` | `PUT /produtos/{idProduto}/anexos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_product_cost` | `PUT /produtos/{idProduto}/custos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_product_kit` | `PUT /produtos/{idProduto}/kit` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_product_price` | `PUT /produtos/{idProduto}/preco` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_product_stock` | `POST /estoque/{idProduto}` | ok | 2026-11-30 | Add a known quantity to a disposable product in a test deposit. Confirm the new product and deposit balances. |
| `update_product_tags` | `PUT /produtos/{idProduto}/tags` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_product_variant` | `PUT /produtos/{idProduto}/variacoes/{idVariacao}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_product_variant_cost` | `PUT /produtos/{idProduto}/variacoes/{idVariacao}/custos` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_purchase_order` | `PUT /ordem-compra/{idOrdemCompra}` | ok | 2026-11-30 | Change the notes or expected date of a disposable purchase order. Read the order and confirm the new value. |
| `update_purchase_order_markers` | `PUT /ordem-compra/{idOrdemCompra}/marcadores` | ok | 2026-11-30 | Replace the markers of a disposable purchase order. Read the order and confirm the replacement markers. |
| `update_purchase_order_status` | `PUT /ordem-compra/{idOrdemCompra}/situacao` | ok | 2026-11-30 | Change the status of a disposable purchase order. Read the order and confirm its new status. |
| `update_quote` | `PUT /orcamentos/{idOrcamento}` | ok | 2026-11-30 | Change an item quantity on a disposable quote. Read the quote and confirm the new quantity and total. |
| `update_receivable` | `PUT /contas-receber/{idContaReceber}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_receivable_markers` | `PUT /contas-receber/{idContaReceber}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_service` | `PUT /servicos/{idServico}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_service_order` | `PUT /ordem-servico/{idOrdemServico}` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_service_order_markers` | `PUT /ordem-servico/{idOrdemServico}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_service_order_status` | `PUT /ordem-servico/{idOrdemServico}/situacao` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_subject_markers` | `PUT /crm/assuntos/{idAssunto}/marcadores` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |
| `update_variant_price` | `PUT /produtos/{idProduto}/variacoes/{idVariacao}/preco` | ok | 2026-11-30 | Run the write with test data. Read the affected record and check the change. |

## Open decisions

| item | notes | issue |
| --- | --- | --- |
| Reuse of the `prototype` bookmark | the developer decides keep, archive or delete (D0004) | 0001 |
| Module path `github.com/Su3h7aM/olist-mcp` | assumed from LICENSE and Git user (D0001) | 0001 |
| Is `TESTING.md` coordinator-only? | today sub-agents may add test layers and gate steps to it (issues 0009, 0013); the other governing files are coordinator-only (D0034) | - |
| Olist app budget values | limits are per account and per minute, read and write separately; the plan value of each account is not known, but `X-RateLimit-*` headers report it at run time | 0008 |

## Facts to keep in mind

- Pins (D0048): `mise run outdated` reports every pin that is behind the latest stable release, each read from the file that holds it. It needs the network and is not part of the gate; run it at the start of a round.
- The `mcp-go` XERJ corpus is pinned at `13d3c71f`; D0053 pins the SDK at `v1.8.0`. Move the corpus to `v1.8.0` (`xerjctl ref update mcp-go`, then `.refs/REFERENCES.md`).
- XERJ (D0052): first Codex session must confirm that the `xerj` MCP tools load (`codex mcp list` shows the server as enabled, but does not connect). Claude Code, pi and opencode were checked on 2026-11-28. Open agent sessions need a restart to load the tools.
- Olist API facts with sources: `docs/olist-api.md`.
- Olist limit: per account, per minute, read and write counted separately, shared by all apps of that account. Additional packages exist (+120/+80, +240/+160 per minute). Each account can have at most 5 apps. Source: Olist help center, "Aplicativos API V3 - Configurações e Utilização".
- Olist OpenAPI: canonical `https://erp.tiny.com.br/public-api/v3/swagger/swagger.json` (OpenAPI 3.0.0, version 3.1, server `https://api.tiny.com.br/public-api/v3`, 148 paths). Lists use `limit` (default 100) and `offset`, and return `itens` and `paginacao`. Details in `docs/olist-api.md`.
