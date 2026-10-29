# Replica sync fetch plan

Source of all endpoint and parameter names: `/tmp/swagger.json`, `paths` entries named in the tables, with query parameter references resolved from `components.parameters`. GET only. `none` means no matching exported writer exists in `internal/replicaingest`, not that fetching is implemented. `?` means no census total. Writers taking an item run once per item; collection writers take the returned items, not the response envelope. No page size or inclusive-boundary behavior is assumed.

## 1. Entities in dependency order

Stages here deliberately group core sales, fiscal, finance and purchasing in Stage 1, unlike the numbered stages in `replica-design.md`. Stubs support references that precede their parents. Nested-only registries such as payment means, freight methods, carriers and sales channels come from their parents, not invented endpoints. Binary and link endpoints are excluded.

| Stage | Swagger GET path | Query parameters: paging and filters | Writer | Census | Detail per record |
| --- | --- | --- | --- | ---: | --- |
| 0 | `/contatos/tipos` | `nome`, `limit`, `offset` | `WriteContactTypeList` | 9 | No documented detail |
| 0 | `/usuarios` | `id`, `nome`, `tipo`, `limit`, `offset` | `WriteDimensionUserList` | 30 | No documented detail |
| 0 | `/depositos` | none | `WriteDepositList` | ? | Yes: `/depositos/{idDeposito}`, `WriteDepositDetail` |
| 0 | `/formas-pagamento` | `nome`, `situacao`, `limit`, `offset` | none | 21 | Yes: `/formas-pagamento/{idFormaPagamento}`, no writer |
| 0 | `/formas-recebimento` | `nome`, `situacao`, `limit`, `offset` | none | 21 | Yes: `/formas-recebimento/{idFormaRecebimento}`, no writer |
| 0 | `/meios-recebimento` | `tipo`, `banco`, `gateway`, `situacao` | `WriteDimensionReceiptMeanList` | ? | No documented detail |
| 0 | `/formas-envio` | `nome`, `tipo`, `situacao`, `limit`, `offset` | none | 8 | Yes: `/formas-envio/{idFormaEnvio}`, no writer |
| 0 | `/intermediadores` | `nome`, `cnpj`, `limit`, `offset` | none | 13 | Yes: `/intermediadores/{idIntermediador}`, no writer |
| 0 | `/categorias/todas` | none | `WriteCategoryTree` | ? | Yes: `/categorias/{idCategoria}`, `WriteCategoryDetail` |
| 0 | `/marcas` | `descricao`, `limit`, `offset` | `WriteBrandList` | 161 | No documented detail |
| 0 | `/tags` | `pesquisa`, `idGrupo`, `limit`, `offset` | `WriteTagList` | 29 | No documented detail |
| 0 | `/grupos-tags` | `pesquisa`, `limit`, `offset` | `WriteTagGroupList` | 5 | No documented detail |
| 0 | `/vendedores` | `nome`, `codigo`, `limit`, `offset` | `WriteSellerList` | 22 | No documented detail |
| 0 | `/listas-precos` | `nome`, `limit`, `offset` | none | 11 | Yes: `/listas-precos/{idListaDePreco}`, no writer |
| 0 | `/contas-bancarias` | `descricao`, `banco`, `orderBy`, `limit`, `offset` | `WriteDimensionBankAccountList` | 4 | No documented detail |
| 0 | `/contas-financeiras` | `descricao`, `situacao`, `orderBy`, `limit`, `offset` | `WriteDimensionFinancialAccountList` | 15 | No documented detail |
| 0 | `/categorias-receita-despesa` | `descricao`, `grupo`, `orderBy`, `limit`, `offset` | none | 71 | No documented detail |
| 0 | `/info` | none | `WriteDimensionAccountInfo` | ? | No documented detail |
| 0 | `/servicos` | `nome`, `codigo`, `situacao`, `orderBy`, `limit`, `offset` | `WriteDimensionServiceList` | 2 | Yes: `/servicos/{idServico}`, `WriteDimensionServiceDetail` |
| 0 | `/crm/estagios` | `descricao`, `limit`, `offset` | `WriteDimensionCRMStageList` | ? | Yes: `/crm/estagios/{idEstagio}`, `WriteDimensionCRMStageDetail` |
| 0 | `/orcamentos/modelos` | none | `WriteQuoteTemplate` | ? | No documented detail |
| 1 | `/contatos` | `nome`, `codigo`, `situacao`, `idVendedor`, `cpfCnpj`, `celular`, `email`, `dataCriacao`, `dataAtualizacao`, `orderBy`, `limit`, `offset` | `WriteContactList` | 17145 | Yes: `/contatos/{idContato}`, `WriteContactDetail` |
| 1 | `/produtos` | `nome`, `codigo`, `gtin`, `situacao`, `dataCriacao`, `dataAlteracao`, `idListaPreco`, `limit`, `offset` | `WriteProductList` | 3046 | Yes: `/produtos/{idProduto}`, `WriteProductDetail` |
| 1 | `/pedidos` | `numero`, `nomeCliente`, `codigoCliente`, `cpfCnpj`, `dataInicial`, `dataFinal`, `dataAtualizacao`, `situacao`, `numeroPedidoEcommerce`, `idVendedor`, `marcadores`, `origemPedido`, `orderBy`, `limit`, `offset` | `WriteOrderList` | 395 | Yes: `/pedidos/{idPedido}`, `WriteOrderDetail` |
| 1 | `/notas` | `tipo`, `numero`, `cpfCnpj`, `dataInicial`, `dataFinal`, `situacao`, `numeroPedidoEcommerce`, `idVendedor`, `idFormaEnvio`, `idVenda`, `marcadores`, `orderBy`, `limit`, `offset` | `WriteInvoiceList` | 1288 | Yes: `/notas/{idNota}`, `WriteInvoiceDetail` |
| 1 | `/ordem-compra` | `numero`, `dataInicial`, `dataFinal`, `marcadores`, `nomeFornecedor`, `codigoFornecedor`, `situacao`, `orderBy`, `limit`, `offset` | none | 1236 | Yes: `/ordem-compra/{idOrdemCompra}`, no writer |
| 1 | `/contas-pagar` | `nomeCliente`, `situacao`, `dataInicialEmissao`, `dataFinalEmissao`, `dataInicialVencimento`, `dataFinalVencimento`, `numeroDocumento`, `marcadores`, `idContato`, `orderBy`, `limit`, `offset` | `WritePayableList` | 1364 | Yes: `/contas-pagar/{idContaPagar}`, `WritePayableDetail` |
| 1 | `/contas-receber` | `nomeCliente`, `situacao`, `dataInicialEmissao`, `dataFinalEmissao`, `dataInicialVencimento`, `dataFinalVencimento`, `numeroDocumento`, `numeroBanco`, `idNota`, `idVenda`, `marcadores`, `dataAtualizacao`, `orderBy`, `limit`, `offset` | `WriteReceivableList` | 818 | Yes: `/contas-receber/{idContaReceber}`, `WriteReceivableDetail` |
| 1 | `/caixa` | `nomeCliente`, `historico`, `dataInicial`, `dataFinal`, `idContaFinanceira`, `idCategoria`, `tipo`, `orderBy`, `limit`, `offset` | `WriteCashList` | 1578 | Yes: `/caixa/{idLancamento}`, `WriteCashDetail` |
| 1 | `/extratos-bancarios` | `arquivo`, `dataInicial`, `dataFinal`, `idContaFinanceira`, `orderBy`, `limit`, `offset` | `WriteCashStatementList` | 0 | Yes: `/extratos-bancarios/{idExtratoBancario}`, `WriteCashStatementDetail` |
| 1 | `/estoque` | `dataAlteracao`, `limit`, `offset` | `WriteStock` | 3046 | No documented detail |
| 1 | `/produtos/{idProduto}/custos` | `dataInicial`, `dataFinal`, `limit`, `offset` | `WriteProductCosts` | ? | Per parent; paginate as documented |
| 1 | `/estoque/{idProduto}/logs-movimentacao` | `dataInicio`, `dataFim`, `tipo`, `idDeposito`, `limit`, `offset` | none | ? | Per parent; paginate as documented |
| 2 | `/orcamentos` | `situacao`, `dataInicio`, `dataFim`, `consulta`, `idVendedor`, `limit`, `offset` | `WriteQuoteList` | 177 | Yes: `/orcamentos/{idOrcamento}`, `WriteQuoteDetail` |
| 2 | `/separacao` | `situacao`, `idFormaEnvio`, `dataInicial`, `dataFinal`, `orderBy`, `limit`, `offset` | `WriteShipmentSeparationList` | 68 | Yes: `/separacao/{idSeparacao}`, `WriteShipmentSeparationDetail` |
| 2 | `/expedicao` | `idFormaEnvio`, `dataInicial`, `dataFinal`, `idPedido`, `idNota`, `orderBy`, `limit`, `offset` | `WriteShipmentGroupList` | 9 | Yes: `/expedicao/{idAgrupamento}`, `WriteShipmentGroupDetail` |
| 2 | `/crm/assuntos` | `situacao`, `estrela`, `arquivado`, `idContato`, `idPessoaContato`, `nomeCliente`, `statusCrm`, `idEstagio`, `assunto`, `filtrarPor`, `dataInicial`, `dataFinal`, `marcadores`, `descricaoAcao`, `idUsuario`, `idUsuarioResponsavel`, `limit`, `offset` | none | 1 | Yes: `/crm/assuntos/{idAssunto}`, no writer |
| 2 | `/ordem-servico` | `nomeCliente`, `situacao`, `dataInicialEmissao`, `dataFinalEmissao`, `numeroOrdemServico`, `marcadores`, `idContato`, `orderBy`, `limit`, `offset` | none | ? | Yes: `/ordem-servico/{idOrdemServico}`, no writer |
| 2 | `/contatos/{idContato}/pessoas` | `limit`, `offset` | none | ? | Per parent; paginate as documented |
| 2 | `/produtos/{idProduto}/tags` | none | none | ? | Per parent; paginate as documented |
| 2 | `/produtos/{idProduto}/anexos` | none | none | ? | Per parent; paginate as documented |
| 2 | `/produtos/{idProduto}/kit` | none | none | ? | Per parent; paginate as documented |
| 2 | `/produtos/{idProduto}/fabricado` | none | none | ? | Per parent; paginate as documented |
| 2 | `/crm/assuntos/{idAssunto}/acoes` | `idUsuario`, `idUsuarioResponsavel`, `dataInicial`, `dataFinal`, `acaoConcluida`, `dataConcluidaInicial`, `dataConcluidaFinal`, `tipoData`, `limit`, `offset` | none | ? | Per parent; paginate as documented |
| 2 | `/crm/assuntos/{idAssunto}/anotacoes` | `dataInicial`, `dataFinal`, `idUsuario`, `orderBy`, `limit`, `offset` | none | ? | Per parent; paginate as documented |
| 2 | `/contas-pagar/{idContaPagar}/recebimentos` | none | `WritePayableReceipts` | ? | Per parent; paginate as documented |
| 2 | `/contas-receber/{idContaReceber}/recebimentos` | none | `WriteReceivableReceipts` | ? | Per parent; paginate as documented |
| 3 | `/produtos/{idProduto}/logs-alteracao` | `limit`, `offset` | none | ? | Per parent; paginate as documented |
| 3 | `/pedidos/{idPedido}/marcadores` | none | none | ? | Per parent; paginate as documented |
| 3 | `/notas/{idNota}/marcadores` | none | none | ? | Per parent; paginate as documented |
| 3 | `/ordem-compra/{idOrdemCompra}/marcadores` | none | none | ? | Per parent; paginate as documented |
| 3 | `/ordem-servico/{idOrdemServico}/marcadores` | none | none | ? | Per parent; paginate as documented |
| 3 | `/crm/assuntos/{idAssunto}/marcadores` | none | none | ? | Per parent; paginate as documented |
| 3 | `/orcamentos/{idOrcamento}/marcadores` | none | `WriteQuoteMarkers` | ? | Per parent; paginate as documented |
| 3 | `/contas-pagar/{idContaPagar}/marcadores` | none | `WritePayableMarkers` | ? | Per parent; paginate as documented |
| 3 | `/contas-receber/{idContaReceber}/marcadores` | none | `WriteReceivableMarkers` | ? | Per parent; paginate as documented |

Detail availability above does not mean every detail is required for an initial skeleton. Fetch contacts as lists first, then detail in the background. Fetch detail for entities with richer detail and children, including invoices and purchase orders even though their lists include items. Do not overwrite detail-only fields or children with list omissions. Fetch stock costs and movement history per product in Stage 1; movement history without dates is documented as recent-only. Stage 3 logs and markers are last. Each per-parent endpoint may require multiple pages. Additional nested item detail `/notas/{idNota}/itens/{idItem}` has no exported writer; its need is an owner question.

Use one account-scoped limiter and `olist.LimitedReader.Get` for each GET. Background 429s trigger `NoteRateLimited`, `OnThrottle` and up to three retries; on-demand 429s and local budget denials return promptly and `olist.RetryAfter` reports the wait. Responses inform `Observe` through the client integration. Persist batch counts and state in `sync_progress` and `sync_event`; log no secrets or personal data. The existing tables do not themselves establish a durable page cursor or watermark, so resumable checkpoints need an explicit implementation. Mark deletions only after a successful complete full pass, never after a filtered or partial pass.

## 2. Per-account request estimate

The design estimates approximately 31,600 core requests plus list pages, including roughly 6,092 initial product cost and movement requests. The earlier 24,500 and 25,500 estimates exclude some work or use different assumptions. Multi-page history, markers, retries and other nested reads add an unknown amount. The census is one account snapshot, not a universal count.

| Period, America/Sao_Paulo | Arithmetic at `X-RateLimit-Limit: 60` | Ideal 31,600-request core time |
| --- | --- | --- |
| Day 06:00-18:00, 50% | 60 × 0.50 = 30/min; 30 × 60 × 12 = 21,600 per 12 h | 31,600 / 30 = 1,053.3 min, about 17.6 h |
| Night 18:00-06:00, 80% | 60 × 0.80 = 48/min; 48 × 60 × 12 = 34,560 per 12 h | 31,600 / 48 = 658.3 min, about 11.0 h; 2,960 requests remain before pages |

These are capacity estimates, not promised throughput. Daytime permits agent reads and incremental lists only, not background enrichment. Other apps, agent reads, 429s and additional pages reduce capacity. The current limiter paces at the ceiling when no agent was active in the prior two minutes, rather than always enforcing the design's target: 36/min day and 54/min night. Resolve this implementation/design mismatch before relying on target compliance. The night queue prioritizes stale records, then orders, products, contacts, finance and logs; on-demand work takes precedence.

## 3. Watermarks

All listed lower-bound semantics, inclusivity, timezone interpretation and ordering are **UNVERIFIED**, unless explicitly stated otherwise. Swagger query parameter names are not proof of at-or-after semantics. Advance a durable watermark only after all pages and writes succeed; replay an overlap and deduplicate by account and remote ID until semantics are confirmed. Use `America/Sao_Paulo` for schedule and the design's documented API clock assumption; date-only values remain dates. The schema and design differ on timestamp storage representation, so do not silently resolve that conflict.

| Swagger GET paths | Resume candidate | Caveat |
| --- | --- | --- |
| `/contatos`, `/pedidos`, `/contas-receber` | `dataAtualizacao` | UNVERIFIED inclusive and whether all child changes advance it. |
| `/produtos`, `/estoque` | `dataAlteracao` | UNVERIFIED inclusive and stock-change coverage. Product `dataCriacao` is not an update watermark. |
| `/contas-pagar`, `/ordem-servico` | `dataInicialEmissao` and `dataFinalEmissao` | UNVERIFIED boundaries; emission dates do not guarantee detection of updates to older rows. |
| `/caixa`, `/notas`, `/ordem-compra`, `/separacao`, `/expedicao`, `/extratos-bancarios`, `/crm/assuntos` | `dataInicial` and `dataFinal` | UNVERIFIED boundaries and which event date is filtered; old records can change. CRM also has `filtrarPor`. |
| `/orcamentos` | `dataInicio`, `dataFim` | UNVERIFIED boundaries and change coverage. |
| `/produtos/{idProduto}/custos` | `dataInicialCustoProduto`, `dataFinalCustoProduto` | Per product; UNVERIFIED boundaries. |
| `/estoque/{idProduto}/logs-movimentacao` | `dataInicio`, `dataFim` | Per product; UNVERIFIED boundaries and earliest history. Explicit windows are necessary for historical coverage. |
| All remaining paths in section 1 | none | No documented update watermark in their query parameters. Use complete scans, or per-parent replay, not an invented filter. |

## 4. Questions for the owner

- What earliest date and window size should movement and service-order backfills use? Default: start at account inception if known, with overlapping bounded windows; otherwise leave history coverage explicitly incomplete.
- Can inclusive bounds, page limits, stable sort order and child-change watermarks be verified? Default: treat all as UNVERIFIED, overlap windows and periodically perform full reconciliation.
- Should detail and nested endpoint coverage include every documented field even where writers are absent? Default: yes, implement missing writers and mark coverage pending until verified; do not report a fetch as ingested.
- What is the canonical timestamp representation? The design calls for offset-bearing RFC 3339, while the schema specifies UTC. Default: UTC RFC 3339 after parsing the assumed São Paulo local clock; retain date-only values as dates. Confirm the observed API date discrepancy.
- Should the limiter always obey 50%/80%, even when no agent is active? Default: yes, align implementation with the design before backfill; preserve the 60%/90% agent ceilings.
- How should persistent cursors, watermarks, event retention and retries across restarts work? Default: commit checkpoints with successful batches, replay safely on restart, and choose a bounded retention period before enabling pruning.
- How should missing or ambiguous identities and incomplete full scans affect deletion? Default: never merge ambiguous identities, and never mark deleted without an authoritative successful full pass.
- What timeout applies to on-demand skeleton enrichment and how should partial results be presented? Default: proposed five seconds, then return skeleton with a queued-enrichment note.
