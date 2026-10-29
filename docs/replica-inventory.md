# Inventory, cost and movement model

Source: `/tmp/swagger.json` (Olist API v3 schema). Every field named here is read from the schema. None is yet confirmed against the live API; section "Live checks" lists what to verify first.

## What the API exposes

| Endpoint | Shape | What it answers |
| --- | --- | --- |
| `GET /estoque` | paginated list, one item per product | Current balance per product and per deposit (`saldo`, `reservado`, `disponivel`, `desconsiderar`, `localizacao`). Snapshot only. |
| `GET /estoque/{idProduto}` | one product | Same balance, with `depositos[]`. Snapshot only. |
| `GET /estoque/{idProduto}/logs-movimentacao` | paginated, filters `dataInicio`, `dataFim`, `tipo`, `idDeposito` | Every stock movement: `id`, `idProduto`, `idDeposito`, `data`, `tipo` (E entry, S exit, B balance), `quantidade` (unsigned; direction is `tipo`), `preco`, `origem`, `origemDescricao`, `objOrigem` (type of the source document), `idOrigem` (id of the source document), `observacao`, `usuario`. |
| `GET /produtos/{idProduto}/custos` | paginated, filters `dataInicialCustoProduto`, `dataFinalCustoProduto` | Cost history: `data`, `precoCusto`, `precoVenda`, `custoMedio`, `impostosRecuperaveis`, `saldoAnterior`, `saldoAtual`. This is the only endpoint that gives a balance before and after each entry, and the cost at that point. |
| `GET /produtos/{idProduto}/logs-alteracao` | paginated | Audit of product changes: `dataHora`, `acao`, `nomeUsuario`, `origem`, `descricaoOrigem`. Not stock. |
| `GET /ordem-compra`, `GET /ordem-compra/{id}` | paginated list and detail | Purchase orders: `data`, `dataPrevista`, `situacao` (enum), `contato` (supplier), `categoria`, `itens[]` (`produto.id`, `quantidade`, `preco`, `ipi`, `gtin`), `frete`, `pvFrete`, `desconto`, `fretePorConta` (enum), `totalPedidoCompra`, `totalProdutos`, `parcelas[]` (installments with `dataVencimento`, `valor`, `meioPagamento`, `contaContabil`), `notaFiscal` (`numero`, `dataEmissao`, `valor`, `natureza`). |
| `GET /pedidos`, `GET /notas` | sales | Sales lines (`itens[]`, with product, quantity and unit value, verified on five live orders). |

Write endpoints that post stock (`/ordem-compra/{id}/lancar-estoque`, `/notas/{id}/lancar-estoque`, `/pedidos/{id}/lancar-estoque`, and their `estornar` counterparts) are out of scope. The replica is read-only.

## Design

The model keeps three kinds of stock fact apart, because each comes from a different endpoint and answers a different question.

1. **Balance snapshot** (`stock_balance`): the current quantity per product and deposit, as the API reports it at `snapshot_at`. Refreshed by `/estoque`.
2. **Movement** (`stock_movement`): one row per Olist movement. This is the event history. Quantity is always positive, and `movement_type` gives the direction (E, S, B). Each movement points to its product, its deposit, and its source document when Olist gives one.
3. **Cost point** (`product_cost_history`): one row per product and date, from `/custos`. It holds the cost, the sale price, the average cost, and the balance before and after.

Keys: every table has `account_id` in its primary key, and every foreign key is composite with `account_id`.

### Proposed tables

- `stock_balance (account_id, product_id, deposit_id)` PK. Columns: `saldo`, `reservado`, `disponivel` (REAL), `desconsiderar` (INTEGER 0/1), `snapshot_at`. FKs to `products` and `deposits`. Product-level totals (`saldo`, `reservado`, `disponivel`, `localizacao`) are derived from the rows, not stored twice.
- `stock_movement (account_id, id)` PK. Columns: `product_id` (FK), `deposit_id` (FK, nullable when Olist sends none), `movement_type` CHECK IN ('E','S','B'), `quantity` REAL CHECK > 0, `unit_cost_cents` from `preco`, `occurred_at` (UTC RFC 3339 from `data`), `origin_code` (`origem`), `origin_label` (`origemDescricao`), `origin_document_type` (`objOrigem`), `origin_document_id` (`idOrigem`), `note` (`observacao`), `user_name` (`usuario`). The composite FK from the origin to a purchase order, sales order or invoice is added only for the documented origin types, and stays NULL otherwise. Indexes: `(account_id, product_id, occurred_at)`, `(account_id, origin_document_type, origin_document_id)`.
- `product_cost_history (account_id, product_id, recorded_on)` PK, with `recorded_on` taken from `data`. Columns: `cost_cents` (`precoCusto`), `sale_price_cents` (`precoVenda`), `average_cost_cents` (`custoMedio`), `recoverable_taxes_cents` (`impostosRecuperaveis`), `balance_before` (`saldoAnterior`), `balance_after` (`saldoAtual`). If Olist returns more than one row per product per day, the key gains an ordinal column. This is confirmed live, not assumed.
- `purchase_order (account_id, id)` PK. Columns: `supplier_contact_id` (FK to contacts), `category_id` (FK to categories), `order_date`, `expected_date`, `situacao` (enum), `freight_cents`, `freight_paid_by` (enum from `fretePorConta`), `discount_cents`, `products_total_cents`, `order_total_cents`, `order_number`, `invoice_number`, `invoice_date`, `invoice_total_cents`.
- `purchase_order_item (account_id, purchase_order_id, position)` PK, FK to `purchase_order`. Columns: `product_id` (FK), `quantity`, `unit_price_cents`, `ipi_cents`, `gtin`. Olist's item schema has no id field in the schema read, so the key is the position. Confirm live.
- `purchase_order_installment (account_id, purchase_order_id, number)` PK, with `due_date`, `amount_cents`, `payment_method_id`, `accounting_account_id`. The accounting account needs its own registry, and its endpoint still has to be located in the schema.

### Derived facts for reports (deferred)

These are report definitions. They are not built in the replica stage. Storing the facts above is enough to compute them later.

These are computed by queries or views. They are not stored as data from Olist.

- **Times a product was purchased in a month:** count of distinct purchase orders with at least one item for the product, dated in the month. A second definition, from entry movements (`movement_type = 'E'` with origin type purchase order), gives the number of receipts. The two can differ, so the report states which is used.
- **Units purchased in a month:** sum of `purchase_order_item.quantity` by month. Cross-checked against entry movements.
- **Units sold in a month:** sum of exit movements (`movement_type = 'S'`) with origin type sales. A sale can appear as both an order and an invoice. Counting only one source avoids double counting. The choice needs your decision.
- **Purchasing against selling:** units purchased minus units sold, per product and month.
- **Inventory turnover:** cost of units sold divided by average inventory value. Cost of units sold uses `unit_cost_cents` on the exit movement, or the cost point in effect that day. Average inventory value uses balances and cost points over the period. Balances are reconstructed from movements. A reconstructed balance must match `balance_after` in `product_cost_history` and the `saldo` snapshot. Any mismatch is reported, not hidden.
- **Landed cost of a purchase line:** unit price plus IPI, plus the line's share of freight and discount. The share is an allocation. The method is recorded with the report, because Olist does not return an allocated figure.

## Changes to the earlier plan

The design doc put `/estoque/{id}/logs-movimentacao` and `/produtos/{id}/logs-alteracao` in Stage 4, as per-record logs run last. That was wrong for movements. Stock movements and cost history are the basis for purchasing, sales and turnover reports, so they move into the core stages:

- Stage 1 (with products): `/estoque` (list), `/produtos/{id}/custos` (one request per product, about 3,046), and `/estoque/{id}/logs-movimentacao` (one request per product, plus pages where a product has many movements).
- Stage 4 keeps `/produtos/{id}/logs-alteracao` and the markers endpoints.

This adds about 6,000 requests to the backfill and makes the night window longer, see the capacity table in `docs/replica-design.md`.

## Stock posting (Lançar estoque)

Stock posting is a write action. The API exposes it from three documents: an order (`POST /pedidos/{id}/lancar-estoque`), an invoice (`POST /notas/{id}/lancar-estoque`), and a purchase order (`POST /ordem-compra/{id}/lancar-estoque`). Each has a matching action for the payable account (`lancar-contas`). The replica never calls these endpoints.

What the API gives us to read:

- Each stock movement carries its origin: `origem` (channel code), `objOrigem` (document type, values not documented) and `idOrigem` (document id). This is the link from stock to the order, invoice or purchase order that produced it. It is stored as received.
- An invoice carries its origin in `origem`: `tipo` is one of `pedido_compra`, `venda`, `notafiscal`, `ordemservico`, `cobranca` or `devolucao`, with `id`. The replica stores these as `origem_tipo` and `origem_id` on invoices.
- The order, invoice and purchase order responses have no "stock posted" flag in the schema. Whether a document posted stock is known only from the movements that point to it. This needs a live check.
- A purchase order has its own Olist status (`situacao`). Its stock arrival is the entry movement that points to it. Both are stored. Which status means a completed purchase is a business definition, set later.

## Live checks before the schema is final

1. `/estoque/{id}/logs-movimentacao` without `dataInicio` and `dataFim` returns only the most recent movements, as the endpoint's documentation states. Full history therefore needs date windows (`Y-m-d`). Confirm the earliest date the API accepts, and the page-size limit.
2. `preco` on movements is a unit cost, in reais, not a total. Compare on known purchase lines.
3. `objOrigem` and `idOrigem` link entry movements to purchase order ids. Record every distinct `objOrigem` value seen.
4. `/custos` `data` is a date or a timestamp, and whether it has one row per product per day.
5. Purchase order items and invoice items have no id, or they have one. Confirm from a live response.
6. `saldoAnterior` and `saldoAtual` in `/custos` agree with the balances rebuilt from movements for two or three products.
7. The earliest movement date, to see whether history goes back to the start of the account, or only to the date the API was enabled.

The live checks use about 10 to 15 paced requests on two or three products. They are not run yet.

## Open decisions

- Source of truth for units sold: orders or invoices.
- Cost of goods sold: cost point at sale time (recommended), or the average cost at month end.
- Whether to show purchase counts from orders or from receipts.
