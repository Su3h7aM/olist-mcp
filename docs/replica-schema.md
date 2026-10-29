# Replica schema: Olist field to column mapping

Source: `/tmp/swagger.json` (Olist API v3 schema), resolved by hand: `$ref`
and `allOf` followed for every response model below. Every field name below
is a JSON path in that file. `migrations/003_replica.sql` is the DDL;
`internal/replica/schema.go` applies it. Tables are created in dependency
order: a referenced table always comes first.

Notation in the mapping tables:

- **M2C** — money in reais becomes INTEGER cents (round half away from zero;
  a missing or invalid value is NULL, never zero). All `*_cents` columns
  carry `CHECK (col >= 0)`.
- **D** — timestamp parsed by `replica.ParseTimestamp` (single zone
  constant `America/Sao_Paulo`, unverified; see "Timezone" in
  `docs/replica-design.md`) and stored as UTC TEXT RFC 3339.
  A date-only value (`Y-m-d`) stays DATE text with no zone applied.
- **B** — boolean becomes INTEGER with `CHECK (x IN (0,1))`.
- **Q** — quantity stays REAL.
- **E(x)** — enumeration with a `CHECK` holding the documented values.
- **R(table)** — nested object with its own id; stored as a composite
  foreign key `(account_id, ref) REFERENCES table(account_id, id)`.
  A NULL member disables the check for that row.
- **I(prefix_)** — nested object without an id (addresses, totals blocks);
  inlined with a column prefix.
- **S** — string copied as TEXT.

Standard columns, not repeated per table below: every entity/registry
table has `account_id TEXT NOT NULL REFERENCES accounts(id)`,
`is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0,1))`,
`synced_at TEXT`, `deleted_at TEXT`, and primary key
`(account_id, id)` where `id` is the Olist integer id. Every table listed
under "Entities with a detail endpoint" additionally carries
`detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN
('list','detail'))`, `detail_synced_at TEXT`, `list_seen_at TEXT`
(the enrichment model: a list pass writes skeletons, a detail fetch
completes them; see "Enrichment model" in `docs/replica-design.md`).

Child tables (arrays inside a parent) have primary key
`(account_id, parent_id, position)` or a documented natural key, and a
composite FK to the parent with `ON DELETE CASCADE`. A detail write
replaces a parent's children in one transaction; a list-only write never
touches children.

The `accounts` table itself is defined in `migrations/001_mirror.sql` and
is referenced, never recreated.

## Registry and reference (Stage 0)

### contact_types — GET /contatos/tipos

Contact kind registry (9 rows in the census).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| perfilContato | perfil_contato | INTEGER | E(0,1,2,3,4,5) |

### users — GET /usuarios

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| email | email | TEXT | S |
| emailComunicacao | email_comunicacao | TEXT | S |
| tipo | tipo | TEXT | E('vendedor','','contador'); empty string is documented |

### deposits — GET /depositos, GET /depositos/{idDeposito}

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| descricao | descricao | TEXT | S |
| padrao | padrao | INTEGER | B |
| desconsideraSaldo | desconsidera_saldo | INTEGER | B |
| possuiReserva | possui_reserva | INTEGER | B |
| tipo | tipo | TEXT | S, no enum documented |

### payment_methods — GET /formas-pagamento, GET /formas-pagamento/{idFormaPagamento}

`situacao` is documented as a string holding 1/2.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| situacao | situacao | TEXT | E('1','2') |

### receipt_methods — GET /formas-recebimento, GET /formas-recebimento/{idFormaRecebimento}

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| situacao | situacao | TEXT | E('1','2') |
| forma | forma | INTEGER | E(0..15,23,24,18) |

### receipt_means — GET /meios-recebimento

`detalhes` is a `oneOf` discriminated by `tipo`; both arms inline to one
column set. `formas[]` order kept via position.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| tipo | tipo | TEXT | E('banco','gateway') |
| situacao | situacao | INTEGER | E(1,2) |
| detalhes.tipo | detalhe_tipo | TEXT | E('banco','gateway') |
| detalhes.descricao | detalhe_descricao | TEXT | S |
| detalhes.banco | detalhe_banco | TEXT | E('001','033','041','104','104_SIGCB','237','341','399','748','756','004','422','136','091','197','077','509','509_GUEST','OUTRO') |
| detalhes.gateway | detalhe_gateway | INTEGER | E(1..19,99) |

Child: **receipt_mean_forms** — `formas[]` → `(account_id,
receipt_mean_id, position)`, `value INTEGER`.

### payment_means — nested only, no endpoint

`pagamento.meioPagamento` and `parcelas[].meioPagamento`
(MeioPagamentoResponseModel: id, nome). No list/detail endpoint of its
own; rows start as stubs.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S; stub name when a parent carries one |

### shipping_gateways — nested only, no endpoint

Gateway named by GET /formas-envio (GatewayLogisticoResponseModel).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |

### shipping_methods — GET /formas-envio, GET /formas-envio/{idFormaEnvio}

The detail adds `formasFrete[]`
(FormaFreteModel: codigo, codigoExterno, id, nome, tipoEntrega
E(0,1,2,3,4,5,6)). Those freight rows populate **freight_methods**
below; the per-method extra codes are not stored (see Excluded).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| situacao | situacao | TEXT | E('1','2') |
| tipo | tipo | TEXT | E('0'..'35') |
| gatewayLogistico.id | gateway_id | INTEGER | R(shipping_gateways) |

### freight_methods — nested only, no endpoint

Referenced as `formaFrete` (FormaFreteResponseModel: id, nome) on
shipping-method details, orders, invoices, separations and expedition
logistics. No endpoint of its own; rows start as stubs.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |

### operation_natures — nested only, no endpoint

Referenced as `naturezaOperacao` (NaturezaOperacaoResponseModel: id,
nome). No endpoint of its own; rows start as stubs.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |

### carriers — nested only, no endpoint

Referenced as `transportador` (TransportadorResponseModel: id, nome).
No endpoint of its own; rows start as stubs. Shipment tracking columns
live on the referencing tables.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |

### intermediaries — GET /intermediadores, GET /intermediadores/{idIntermediador}

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| cnpj | cnpj | TEXT | S |
| canalVenda | canal_venda | TEXT | S |

### sales_channels — nested only, no endpoint

The `ecommerce` object on orders, invoices and separations
(EcommerceResponseModel). No endpoint of its own; rows start as stubs.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| canalVenda | canal_venda | TEXT | S |

Document numbers (`numeroPedidoCanalVenda`, `numeroPedidoEcommerce`)
live on the referencing order/invoice rows, not here.

### categories — GET /categorias/todas, GET /categorias/{idCategoria}

Tree: `filhas[]` recurses into the same shape; the parent link is a
self FK. `caminhoCompleto` arrives on CategoriaResponseModel
(detail and order/purchase nests).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| descricao | descricao | TEXT | S |
| caminhoCompleto | caminho_completo | TEXT | S |
| parent | parent_id | INTEGER | self R(categories), NULL at the root |

### revenue_expense_categories — GET /categorias-receita-despesa

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| descricao | descricao | TEXT | S |
| grupo | grupo | TEXT | S |

### brands — GET /marcas

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| descricao | descricao | TEXT | S |

### tag_groups — GET /grupos-tags

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |

### tags — GET /tags

`grupo` is a free-text label; `idGrupoTag` links tag_groups.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| grupo | grupo | TEXT | S |
| idGrupoTag | tag_group_id | INTEGER | R(tag_groups) |

### bank_accounts — GET /contas-bancarias

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| descricao | descricao | TEXT | S |
| banco.codigo | banco_codigo | TEXT | I, S |
| banco.descricao | banco_descricao | TEXT | I, S |

### financial_accounts — GET /contas-financeiras

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| descricao | descricao | TEXT | S |
| situacao | situacao | TEXT | E('A','I') |

### accounting_accounts — nested only, no endpoint

Referenced as `contaContabil` (ContaContabilModel: id only) on
purchase-order installments. No list endpoint and no name in the
schema, so rows start as stubs; confirm live which endpoint, if any,
names them.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| (none carried) | descricao | TEXT | NULL until a naming endpoint is confirmed |

## Master: contacts, sellers, products, stock (Stage 1)

### sellers — GET /vendedores

`contato` nests the contact record (ContatoModelResponse). The
contacts↔sellers nesting is circular, so the cycle is broken here:
`contacts.seller_id` carries the enforced composite FK while
`sellers.contact_id` stays an unenforced INTEGER (documented, no silent
second FK).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| situacao | situacao | TEXT | E('B','A','I','E') |
| contato.id | contact_id | INTEGER | unenforced; circularity break, see above |

### contacts — GET /contatos, GET /contatos/{idContato}

Has a detail endpoint (enrichment columns). List and detail share the
layout; the detail adds the second column group. `endereco` and
`enderecoCobranca` (EnderecoModel) are id-less and inlined.
`vendedor` nests VendedorResponseModel (id, nome).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| codigo | codigo | TEXT | S |
| nome | nome | TEXT | S |
| fantasia | fantasia | TEXT | S |
| cpfCnpj | cpf_cnpj | TEXT | S, indexed per account |
| rg | rg | TEXT | S |
| inscricaoEstadual | inscricao_estadual | TEXT | S |
| inscricaoMunicipal | inscricao_municipal | TEXT | detail only, S |
| email | email | TEXT | S |
| emailNfe | email_nfe | TEXT | detail only, S |
| celular | celular | TEXT | S |
| telefone | telefone | TEXT | S |
| telefoneAdicional | telefone_adicional | TEXT | detail only, S |
| site | site | TEXT | detail only, S |
| tipoPessoa | tipo_pessoa | TEXT | E('J','F','E','X') |
| situacao | situacao | TEXT | E('B','A','I','E') |
| statusCrm | status_crm | TEXT | E('L','P','C','I') |
| vendedor.id | seller_id | INTEGER | R(sellers) |
| endereco.endereco | endereco_logradouro | TEXT | I, S |
| endereco.numero | endereco_numero | TEXT | I, S |
| endereco.complemento | endereco_complemento | TEXT | I, S |
| endereco.bairro | endereco_bairro | TEXT | I, S |
| endereco.municipio | endereco_municipio | TEXT | I, S |
| endereco.uf | endereco_uf | TEXT | I, S |
| endereco.cep | endereco_cep | TEXT | I, S |
| endereco.pais | endereco_pais | TEXT | I, S |
| enderecoCobranca.* | endereco_cobranca_* | TEXT | detail only, I, same 8 columns |
| cpfMae / cpfPai | cpf_mae / cpf_pai | TEXT | detail only, S |
| nomeMae / nomePai | nome_mae / nome_pai | TEXT | detail only, S |
| dataNascimento | data_nascimento | TEXT | detail only, D (DATE) |
| estadoCivil | estado_civil | INTEGER | detail only, E(1,2,3,4,5) |
| naturalidade | naturalidade | TEXT | detail only, S |
| profissao | profissao | TEXT | detail only, S |
| sexo | sexo | TEXT | detail only, E('masculino','feminino') |
| limiteCredito | limite_credito_cents | INTEGER | detail only, M2C |
| regimeTributario | regime_tributario | INTEGER | detail only, E(1,2,3,4) |
| observacoes | observacoes | TEXT | detail only, S |
| observacoesDoContato | observacoes_do_contato | TEXT | detail only, S |
| dataCriacao | data_criacao | TEXT | D |
| dataAtualizacao | data_atualizacao | TEXT | D |

Children:

- **contact_persons** — GET /contatos/{idContato}/pessoas (also nested as
  `contatos[]`; PessoaContatoModel). PK `(account_id, contact_id,
  person_id)`; `nome, email, telefone, ramal, setor` as TEXT. Has its own
  detail endpoint, so it carries the enrichment columns.
- **contact_type_links** — nested `tipos[]` (TipoContatoModel). PK
  `(account_id, contact_id, type_id)` with FKs to contacts (cascade) and
  contact_types.

### products — GET /produtos, GET /produtos/{idProduto}

Has a detail endpoint (enrichment columns). `precoCustoMedio` and the
collections below arrive only in the detail. Id-less objects inlined:
`estoque` (EstoqueProdutoResponseModel), `dimensoes`
(DimensoesProdutoResponseModel, embalagem id-less too), `seo`
(SeoProdutoModelResponse), `tributacao` (TributacaoProdutoResponseModel).
`origem` is documented as a string holding integer codes.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| sku | sku | TEXT | S, indexed per account |
| gtin | gtin | TEXT | S |
| descricao | descricao | TEXT | S |
| descricaoComplementar | descricao_complementar | TEXT | S |
| tipo | tipo | TEXT | E('K','S','V','F','M') |
| tipoVariacao | tipo_variacao | TEXT | E('N','P','V') |
| situacao | situacao | TEXT | E('A','I','E') |
| unidade | unidade | TEXT | S |
| unidadePorCaixa | unidade_por_caixa | TEXT | S |
| ncm | ncm | TEXT | S |
| origem | origem | TEXT | E('0','4','5','3','8','1','6','2','7') |
| codigoListaServicos | codigo_lista_servicos | TEXT | S |
| garantia | garantia | TEXT | S |
| observacoes | observacoes | TEXT | S |
| categoria.id | categoria_id | INTEGER | R(categories) |
| marca.id | marca_id | INTEGER | R(brands) |
| produtoPai.id | produto_pai_id | INTEGER | self R(products) |
| precos.preco | preco_cents | INTEGER | M2C |
| precos.precoCusto | preco_custo_cents | INTEGER | M2C |
| precos.precoCustoMedio | preco_custo_medio_cents | INTEGER | detail only, M2C |
| precos.precoPromocional | preco_promocional_cents | INTEGER | M2C |
| estoque.controlar | estoque_controlar | INTEGER | B |
| estoque.diasPreparacao | estoque_dias_preparacao | INTEGER | S→INTEGER |
| estoque.localizacao | estoque_localizacao | TEXT | S |
| estoque.maximo / minimo / quantidade | estoque_maximo / minimo / quantidade | REAL | Q |
| estoque.sobEncomenda | estoque_sob_encomenda | INTEGER | B |
| dimensoes.altura / comprimento / diametro / largura | dimensao_* | REAL | Q |
| dimensoes.pesoBruto / pesoLiquido | dimensao_peso_bruto / liquido | REAL | Q |
| dimensoes.quantidadeVolumes | dimensao_quantidade_volumes | INTEGER | S→INTEGER |
| dimensoes.embalagem.id / tipo / descricao | dimensao_embalagem_id / tipo / descricao | INTEGER / INTEGER E(0,1,2,3) / TEXT | I |
| seo.descricao / linkVideo / slug / titulo | seo_* | TEXT | I, S |
| tributacao.classeIPI / gtinEmbalagem | tributacao_classe_ipi / gtin_embalagem | TEXT | I, S |
| tributacao.valorIPIFixo | tributacao_valor_ipi_fixo_cents | INTEGER | I, M2C |
| dataCriacao / dataAlteracao | data_criacao / data_alteracao | TEXT | D |

Children:

- **product_seo_keywords** — `seo.keywords[]` → `(account_id, product_id,
  position)`, `keyword TEXT`.
- **product_cost_history** — GET /produtos/{idProduto}/custos (also nested
  as `custos[]`). PK `(account_id, product_id, recorded_on)` from `data`
  (D); `precoCusto→cost_cents`, `precoVenda→sale_price_cents`,
  `custoMedio→average_cost_cents`,
  `impostosRecuperaveis→recoverable_taxes_cents` (all M2C),
  `saldoAnterior→balance_before`, `saldoAtual→balance_after` (Q).
  Confirm live whether more than one row per product per day exists.
- **product_suppliers** — nested `fornecedores[]` → `(account_id,
  product_id, position)`; `id→supplier_contact_id` R(contacts),
  `nome→supplier_nome`, `codigoProdutoNoFornecedor`.
- **product_variations** — nested `variacoes[]`, PK `(account_id,
  product_id, variation_id)`; `descricao, sku, gtin` S; `precos.*` M2C;
  the 7 `estoque.*` columns mirror products. No detail GET exists for a
  variation (only PUT/DELETE), so no enrichment columns; confirm live.
- **variation_grades** — `variacoes[].grade[]` (GradeVariacaoRequestModel)
  → `(account_id, product_id, variation_id, position)`, `chave, valor`.
- **product_kit_items** — GET /produtos/{idProduto}/kit (also nested as
  `kit[]`) → `(account_id, product_id, position)`;
  `produto.id→component_product_id` R(products), `quantidade` Q.
- **product_production_items** — GET /produtos/{idProduto}/fabricado
  (also `producao.produtos[]`); same shape as kit items.
- **product_production_steps** — `producao.etapas[]` → `(account_id,
  product_id, position)`, `etapa TEXT`.
- **product_attachments** — GET /produtos/{idProduto}/anexos (also nested
  as `anexos[]`) → PK `(account_id, product_id, attachment_id)`;
  `externo` B, `url` S.
- **product_tags** — GET /produtos/{idProduto}/tags (also nested as
  `tags[]`; TagProdutoModelResponse) → PK `(account_id, product_id,
  tag_id)`; `tag_id` R(tags); `nome→tag_nome`;
  `idGrupoTag→tag_group_id` R(tag_groups); `nomeGrupoTag`.

### stock_balance — GET /estoque, GET /estoque/{idProduto}

Balance snapshot: one row per product and deposit from `depositos[]`
(DepositoModel: `id→deposit_id` R(deposits), `nome→nome`,
`empresa`, `saldo→saldo`, `reservado`, `disponivel` Q,
`desconsiderar` B). Product-level totals in the list payload are
derived from these rows, not stored twice; product `localizacao`
lives on `products.estoque_localizacao`. Top-level `sku, nome`
identify the product row for stub creation.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| idProduto | product_id | INTEGER | R(products), part of PK |
| depositos[].id | deposit_id | INTEGER | R(deposits), part of PK |
| snapshot time | snapshot_at | TEXT | D, write time of the /estoque pass |

### price_lists — GET /listas-precos, GET /listas-precos/{idListaDePreco}

Has a detail endpoint (enrichment columns); the detail adds `excecoes`.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| descricao | descricao | TEXT | S |
| acrescimoDesconto | acrescimo_desconto | REAL | adjustment factor, NOT money |

Child: **price_list_exceptions** — `excecoes` is documented as a single
object, not an array, but modelled as a single-row child table so the
product reference keeps its composite FK: `(account_id, price_list_id,
position)`; `codigo` S; `idProduto→product_id` R(products);
`preco→preco_cents`, `precoPromocional→preco_promocional_cents` M2C.

### services — GET /servicos, GET /servicos/{idServico}

The detail carries only id/codigo/descricao; the list shape is the full
record, which is what is mapped. `situacao` has no documented enum.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nome | nome | TEXT | S |
| codigo | codigo | TEXT | S |
| codigoListaServicos | codigo_lista_servicos | TEXT | S |
| descricao | descricao | TEXT | S |
| descricaoComplementar | descricao_complementar | TEXT | S |
| nbs | nbs | TEXT | S |
| observacoes | observacoes | TEXT | S |
| preco | preco_cents | INTEGER | M2C |
| situacao | situacao | TEXT | S, no enum documented |
| tipoItemSped | tipo_item_sped | TEXT | S |
| unidade | unidade | TEXT | S |

### crm_stages — GET /crm/estagios

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| descricao | descricao | TEXT | S |
| ordem | ordem | INTEGER | S→INTEGER |

## Quotes, invoices, orders (Stage 2)

### quote_templates — GET /orcamentos/modelos

Same shape as GET /orcamentos/{id} plus `nomeModelo`. Both share the
layout documented on **quotes** below; template rows add `nome_modelo`.
`valorUnitario` in template items is documented as a string and parsed
to cents. `condicoesComerciais.parcelas.{dias,obs}[]` are string arrays.

Children: **quote_template_items** (`itens[]`: `produto.id→product_id`
R(products), `quantidade` Q, `valorUnitario→valor_unitario_cents` M2C
from string, `descrComplementarOrc`, `prazoDisponibilidade`),
**quote_template_payment_days** (`parcelas.dias[]→dia`),
**quote_template_payment_notes** (`parcelas.obs[]→obs`).

### quotes — GET /orcamentos, GET /orcamentos/{idOrcamento}

Has a detail endpoint (enrichment columns). List and detail share the
template layout minus `nomeModelo` on the detail (kept NULLable for
list-sourced values). `transportador` carries id/idFormaEnvio/idFormaFrete
only. Address/condition/extra/signature blocks are id-less and inlined.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| nomeModelo | nome_modelo | TEXT | list/modelos only, S |
| numeroProposta | numero_proposta | TEXT | S |
| data | data | TEXT | D (DATE) |
| dataProximoContato | data_proximo_contato | TEXT | D (DATE) |
| situacao | situacao | TEXT | S, no enum documented |
| contato.id | contato_id | INTEGER | R(contacts) |
| vendedor.id | vendedor_id | INTEGER | R(sellers) |
| listaPreco.id | lista_preco_id | INTEGER | R(price_lists) |
| naturezaOperacao.id | natureza_operacao_id | INTEGER | R(operation_natures) |
| transportador.id | transportador_id | INTEGER | R(carriers) |
| transportador.idFormaEnvio | transportador_forma_envio_id | INTEGER | R(shipping_methods) |
| transportador.idFormaFrete | transportador_forma_frete_id | INTEGER | R(freight_methods) |
| enderecoAlternativo.* | endereco_alternativo_* | TEXT/INTEGER | I; 15 cols incl. `tipoPessoa` E('J','F','E','X') |
| condicoesComerciais.tipo | condicoes_comerciais_tipo | TEXT | E('Nenhuma','Parcelas','Texto livre') |
| condicoesComerciais.textoLivre | condicoes_comerciais_texto_livre | TEXT | S |
| condicoesGerais.dataPrevistaEntrega | condicoes_gerais_data_prevista_entrega | TEXT | D (DATE) |
| condicoesGerais.descricaoPrazoEntrega | condicoes_gerais_descricao_prazo_entrega | TEXT | S |
| condicoesGerais.validade | condicoes_gerais_validade | INTEGER | S→INTEGER |
| extras.desconto | extras_desconto_cents | INTEGER | M2C |
| extras.descricao | extras_descricao | TEXT | S |
| extras.frete | extras_frete_cents | INTEGER | M2C |
| extras.pesoBruto / pesoLiq | extras_peso_bruto / liq | REAL | Q |
| extras.total | extras_total_cents | INTEGER | M2C |
| valorSubtotal / valorTotal | valor_subtotal_cents / valor_total_cents | INTEGER | M2C |
| introducao / observacao | introducao / observacao | TEXT | S |
| assinatura.responsavel / saudacao | assinatura_responsavel / saudacao | TEXT | I, S |

Children: **quote_items** (`itens[]`: `valorUnitario` is a number here,
M2C), **quote_payment_days**, **quote_payment_notes** (same shapes as the
template children), **quote_markers** — GET
/orcamentos/{idOrcamento}/marcadores (ListarMarcadoresResponseModel:
`descricao` plus `cor`, unlike the other marker endpoints).

### invoices — GET /notas, GET /notas/{idNota}

Has a detail endpoint (enrichment columns). The list already includes
`itens[]`. The detail adds tax totals, `parcelas[]`,
`pagamentosIntegrados[]` and `marcadores`. `enderecoEntrega`
(NotaFiscalEnderecoEntregaModel) and `transportador`
(NotaFiscalTransportadorModelResponse, no id) are id-less and inlined.
`origem` (NotaFiscalOrigemModelResponse: string id plus enum tipo).
`situacao`/`finalidade` are documented as strings holding integer codes.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| numero / serie | numero / serie | TEXT | S |
| tipo | tipo | TEXT | E('E','S') |
| situacao | situacao | TEXT | E('1'..'10') |
| finalidade | finalidade | TEXT | E('1'..'10') |
| regimeTributario | regime_tributario | INTEGER | E(1,2,3,4) |
| dataEmissao / dataInclusao / dataPrevista | data_* | TEXT | D |
| cliente.id | cliente_id | INTEGER | R(contacts) |
| vendedor.id | vendedor_id | INTEGER | R(sellers) |
| transportador.nome / cpfCnpj / endereco / ie / municipio / uf | transportador_* | TEXT | I, S (no id) |
| codigoRastreamento / urlRastreamento | codigo_rastreamento / url_rastreamento | TEXT | S |
| fretePorConta | frete_por_conta | TEXT | S, no enum documented |
| idFormaEnvio | forma_envio_id | INTEGER | R(shipping_methods) |
| idFormaFrete | forma_frete_id | INTEGER | R(freight_methods) |
| idFormaPagamento | forma_pagamento_id | INTEGER | R(payment_methods) |
| idMeioPagamento | meio_pagamento_id | INTEGER | R(payment_means) |
| idIntermediador | intermediador_id | INTEGER | R(intermediaries) |
| idNaturezaOperacao | natureza_operacao_id | INTEGER | R(operation_natures) |
| ecommerce.id | ecommerce_id | INTEGER | R(sales_channels) |
| ecommerce.numeroPedidoCanalVenda / numeroPedidoEcommerce | ecommerce_numero_* | TEXT | S |
| enderecoEntrega.* | endereco_entrega_* | TEXT | I, 13 cols, S |
| condicaoPagamento | condicao_pagamento | TEXT | S |
| origem.id / origem.tipo | origem_id / origem_tipo | TEXT | S / E('pedido_compra','venda','notafiscal','ordemservico','cobranca','devolucao') |
| tipoNotaCredito / tipoNotaDebito | tipo_nota_credito / debito | TEXT | S |
| chaveAcesso / observacoes | chave_acesso / observacoes | TEXT | S |
| qtdVolumes | qtd_volumes | INTEGER | S→INTEGER |
| pesoBruto / pesoLiquido | peso_bruto / liquido | REAL | Q |
| percentualICMSPartilhaDestino | percentual_icms_partilha_destino | REAL | percentage, NOT money |
| baseIcms / baseIcmsSt / valor* | *_cents | INTEGER | M2C (23 money columns) |

Children:

- **invoice_items** — `itens[]`, PK `(account_id, invoice_id, item_id)`
  from `idItem`. GET /notas/{idNota}/itens/{idItem} adds the tax
  breakdowns and fulfilment fields. `idProduto→product_id` R(products);
  `codigo, descricao, cfop, naturezaOperacao, ncm, unidade` S;
  `quantidade` Q; `tipo` E('P','S'); `valorUnitario/valorTotal`,
  `valorFrete`, `valorTotalComImpostos` M2C; `pesoBruto/pesoLiq` Q;
  `infoAdicional, obs, origem, numeroPedidoCompra, gtin, gtinEmbalagem` S;
  `numeroItemPedidoCompra` INTEGER; tax nests (`cofins, pis, ipi, icms,
  simples`, each only `valorImposto`) M2C; `ibsCbsIs` inline:
  `cClassTribIbsCbs→ibscbsis_c_class_trib`, `cstIbsCbs→ibscbsis_cst`,
  `valorImpostoCbs/valorImpostoIbsUf` M2C. Has its own detail endpoint,
  so it carries the enrichment columns.
- **invoice_installments** — detail `parcelas[]` →
  `(account_id, invoice_id, position)`; `data` D; `dias` INTEGER;
  `valor→valor_cents` M2C; `observacoes` S. `idFormaPagamento` and
  `idMeioPagamento` are documented as **strings**, not integer ids, so
  they stay `forma_pagamento_ref / meio_pagamento_ref TEXT` with no FK
  (swagger contradicts the registry assumption; followed the swagger).
- **invoice_integrated_payments** — detail `pagamentosIntegrados[]`:
  `tipoPagamento, codigoBandeira` INTEGER; `codigoAutorizacao,
  cnpjIntermediador` S; `valor→valor_cents` M2C.
- **invoice_markers** — GET /notas/{idNota}/marcadores
  (ObterMarcadorResponseModel: `descricao` only).

### orders — GET /pedidos, GET /pedidos/{idPedido}

Has a detail endpoint (enrichment columns). The detail adds datas,
`deposito`, `enderecoEntrega`, `intermediador`, `itens`, `listaPreco`,
`naturezaOperacao`, `notaFiscal`, `observacoes`, `pagamento`,
`pagamentosIntegrados` and totals. `valor` in the list payload is a
string total kept as `valor_text`. `notaFiscal` nests
NotaFiscalPedidoResponseModel (its own id plus document fields).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| numeroPedido | numero_pedido | INTEGER | S→INTEGER |
| situacao | situacao | INTEGER | E(8,0,3,4,1,7,5,6,10,2,9) |
| origemPedido | origem_pedido | INTEGER | E(0,1) |
| data / dataEntrega / dataEnvio / dataFaturamento / dataPrevista / dataCriacao | data* | TEXT | D |
| cliente.id | cliente_id | INTEGER | R(contacts) |
| vendedor.id | vendedor_id | INTEGER | R(sellers) |
| deposito.id | deposito_id | INTEGER | R(deposits) |
| ecommerce.id | ecommerce_id | INTEGER | R(sales_channels) |
| ecommerce.numeroPedidoCanalVenda / numeroPedidoEcommerce | ecommerce_numero_* | TEXT | S |
| intermediador.id | intermediador_id | INTEGER | R(intermediaries) |
| listaPreco.id | lista_preco_id | INTEGER | R(price_lists) |
| naturezaOperacao.id | natureza_operacao_id | INTEGER | R(operation_natures) |
| transportador.id | transportador_id | INTEGER | R(carriers) |
| transportador.codigoRastreamento / urlRastreamento | transportador_codigo_rastreamento / url | TEXT | S |
| transportador.fretePorConta | transportador_frete_por_conta | TEXT | E('R','D','T','3','4','S') |
| transportador.formaEnvio.id | transportador_forma_envio_id | INTEGER | R(shipping_methods) |
| transportador.formaFrete.id | transportador_forma_frete_id | INTEGER | R(freight_methods) |
| pagamento.condicaoPagamento | pagamento_condicao | TEXT | S |
| pagamento.categoria.id | pagamento_categoria_id | INTEGER | R(revenue_expense_categories) |
| pagamento.formaRecebimento.id | pagamento_forma_recebimento_id | INTEGER | R(receipt_methods) |
| pagamento.meioPagamento.id | pagamento_meio_pagamento_id | INTEGER | R(payment_means) |
| enderecoEntrega.* | endereco_entrega_* | TEXT | I, 13 cols, S |
| notaFiscal.id | nota_id | INTEGER | R(invoices) |
| notaFiscal.numero / serie / chaveAcesso / dataEmissao / horaEmissao | nota_numero / serie / chave_acesso / data_emissao / hora_emissao | TEXT | I, S |
| notaFiscal.situacao | nota_situacao | TEXT | E('1'..'10') (string codes) |
| notaFiscal.valor | nota_valor_cents | INTEGER | M2C |
| idNotaFiscal | id_nota_fiscal | INTEGER | R(invoices) |
| numeroOrdemCompra | numero_ordem_compra | TEXT | S |
| observacoes / observacoesInternas | observacoes / observacoes_internas | TEXT | detail only, S |
| valorDesconto / valorFrete / valorFretePagoEmpresa / valorOutrasDespesas / valorTotalPedido / valorTotalProdutos | *_cents | INTEGER | M2C |
| valor (list) | valor_text | TEXT | string total, kept verbatim |

Children:

- **order_items** — detail `itens[]` → `(account_id, order_id,
  position)`; `produto.id→product_id` R(products); `quantidade` Q;
  `valorUnitario→valor_unitario_cents` M2C; `infoAdicional` S.
- **order_installments** — detail `pagamento.parcelas[]` →
  `(account_id, order_id, installment)` keyed by array order;
  `data` D; `dias` INTEGER; `valor→valor_cents` M2C; `observacoes` S;
  `formaRecebimento.id→forma_recebimento_id` R(receipt_methods);
  `meioPagamento.id→meio_pagamento_id` R(payment_means);
  `transacao.idExterno / idPagamentoExterno` → `transacao_id_externo /
  transacao_id_pagamento_externo` S.
- **order_integrated_payments** — detail `pagamentosIntegrados[]`: same
  shape as the invoice child.
- **order_markers** — GET /pedidos/{idPedido}/marcadores
  (`descricao` only).

### separations — GET /separacao, GET /separacao/{idSeparacao}

Has a detail endpoint (enrichment columns). `notaFiscal` and `venda`
nest id references (SeparacaoNotaResponseModel,
SeparacaoVendaResponseModel). `formaFrete` on the detail is a plain
string (unlike the list, which nests nothing further).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| dataCriacao / dataCheckout / dataEmissao / dataSeparacao | data_* | TEXT | D |
| situacao | situacao | INTEGER | list E('1','2','3','4') as strings; detail E(1,2,3,4) as ints; stored INTEGER E(1,2,3,4) |
| situacaoCheckout | situacao_checkout | INTEGER | detail only, E(1,2) |
| situacaoOrigem | situacao_origem | INTEGER | detail only, S→INTEGER |
| cliente.id | cliente_id | INTEGER | R(contacts) |
| ecommerce.id | ecommerce_id | INTEGER | R(sales_channels) |
| formaEnvio.id | forma_envio_id | INTEGER | R(shipping_methods) |
| formaFrete | forma_frete | TEXT | detail only, S (no id) |
| notaFiscal.id / numero / dataEmissao / situacao | nota_id R(invoices) / nota_numero / nota_data_emissao D / nota_situacao E(1..10) | mixed | I |
| venda.id / numero / data / situacao | venda_id R(orders) / venda_numero / venda_data D / venda_situacao E(8,0,3,4,1,7,5,6,10,2,9) | mixed | I |
| objOrigem / objOrigemVinc / idOrigemVinc | obj_origem / obj_origem_vinc / id_origem_vinc | TEXT/TEXT/INTEGER | detail: objOrigem; list: *Vinc |
| idUsuarioEmbalador | usuario_embalador_id | INTEGER | detail only, R(users) |
| volumes | volumes | TEXT | detail only, S |

Child: **separation_items** — detail `itens[]` → `(account_id,
separation_id, position)`; `produto.id→product_id` R(products);
`quantidade` Q; `infoAdicional, localizacao, unidade` S.

### shipment_groups — GET /expedicao, GET /expedicao/{idAgrupamento}

Has a detail endpoint (enrichment columns). The list row is one
agrupamento; the detail adds `expedicoes[]`.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| identificacao | identificacao | TEXT | S |
| data | data | TEXT | D |
| formaEnvio.id | forma_envio_id | INTEGER | R(shipping_methods) |
| quantidadeObjetos | quantidade_objetos | INTEGER | S→INTEGER |

Child: **shipment_items** — `expedicoes[]`, PK `(account_id, group_id,
expedition_id)`; `data, dataEmissao` D; `situacao, tipoObjeto` S (no
enums documented); `idObjeto` INTEGER; `destinatario.id→destinatario_id`
R(contacts); `notaFiscal.id→nota_id` R(invoices);
`venda.id→venda_id` R(orders); `logistica.*` inline:
`codigoRastreio, urlRastreio` S, `valorDeclarado→valor_declarado_cents`
M2C, `possuiAvisoRecebimento, possuiValorDeclarado` B,
`transportador.id→logistica_transportador_id` R(carriers),
`formaFrete.id→logistica_forma_frete_id` R(freight_methods);
`volume.*` inline: `altura, comprimento, diametro, largura, pesoBruto` Q,
`quantidadeVolumes` INTEGER, `embalagem.id/tipo/descricao`
(tipo E(0,1,2,3)).

## CRM cases (Stage 2)

### crm_cases — GET /crm/assuntos, GET /crm/assuntos/{idAssunto}

Has a detail endpoint (enrichment columns). The detail adds
`acoesRecentes`/`anotacoesRecentes`, covered by the children below.
`cliente` (CrmClienteResumoModel), `estagio`
(CrmAssuntoEstagioResponseModel) and `proximaAcao` (CrmProximaAcaoModel)
are id-carrying nests.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| assunto | assunto | TEXT | S |
| data / dataAtualizacao | data / data_atualizacao | TEXT | D |
| arquivado / estrela | arquivado / estrela | INTEGER | B |
| cliente.id | cliente_id | INTEGER | R(contacts) |
| cliente.nome / codigo / cpfCnpj / email / telefone / celular / fantasia / rg / inscricaoEstadual | cliente_* | TEXT | I, S |
| cliente.statusCrm | cliente_status_crm | TEXT | I, E('L','P','C','I') |
| cliente.tipoPessoa | cliente_tipo_pessoa | TEXT | I, E('J','F','E','X') |
| cliente.endereco.* | cliente_endereco_* | TEXT | I, 8 cols, S |
| cliente.pessoaContato.nome / email / telefone / ramal / departamento | cliente_pessoa_* | TEXT | I, S |
| estagio.id | estagio_id | INTEGER | R(crm_stages) |
| proximaAcao.descricao / data / tipo | proxima_acao_descricao / data / tipo | TEXT | I; tipo E('D','Q','E','N') |
| totalAcoes / totalAnotacoes | total_acoes / total_anotacoes | INTEGER | S→INTEGER |

Children:

- **crm_actions** — GET /crm/assuntos/{idAssunto}/acoes, PK
  `(account_id, case_id, action_id)`; `descricao` S; `data,
  dataCriacao, dataConcluida` D; `acaoConcluida→acao_concluida` B;
  `tipoData→tipo_data` E('D','Q','E','N');
  `idUsuario.id→usuario_id` R(users);
  `idUsuarioResponsavel.id→responsavel_id` R(users). Has its own detail
  endpoint, so it carries the enrichment columns.
- **crm_notes** — GET /crm/assuntos/{idAssunto}/anotacoes, PK
  `(account_id, case_id, note_id)`; `anotacao` S; `data` D;
  `usuario.id→usuario_id` R(users, CrmUsuarioResumoModel).
  No detail GET exists for a note (only PUT/DELETE), so no enrichment
  columns.
- **crm_case_markers** — GET /crm/assuntos/{idAssunto}/marcadores
  (MarcadorAssuntoResponseModel: `descricao` plus `cor`).

## Finance and purchasing (Stage 3)

### payables — GET /contas-pagar, GET /contas-pagar/{idContaPagar}

Has a detail endpoint (enrichment columns). The list nests `cliente`
and the detail nests `contato`; both are the same contact reference.
The list/detail `marcadores` field is undocumented (empty schema), so
markers come only from the dedicated endpoint.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| data / dataVencimento / dataCompetencia / dataLiquidacao | data* | TEXT | D |
| historico | historico | TEXT | S |
| numeroDocumento / serieDocumento | numero_documento / serie_documento | TEXT | S |
| valor / saldo / juros / multa / valorPago | *_cents | INTEGER | M2C |
| situacao | situacao | TEXT | E('aberto','cancelada','pago','parcial','prevista','atrasadas','emissao') |
| diaVencimento | dia_vencimento | INTEGER | S→INTEGER |
| diaSemanaVencimento | dia_semana_vencimento | INTEGER | E(0,1,2,3,4,5,6) |
| ocorrencia | ocorrencia | TEXT | E('U','W','Q','M','T','S','A','P') |
| quantidadeParcelas | quantidade_parcelas | INTEGER | S→INTEGER |
| contato.id / cliente.id | contato_id | INTEGER | R(contacts) |
| categoria.id | categoria_id | INTEGER | R(revenue_expense_categories) |
| formaPagamento.id | forma_pagamento_id | INTEGER | R(payment_methods) |

Children: **payable_receipts** — GET
/contas-pagar/{idContaPagar}/recebimentos (ObterRecebimentosModel), PK
`(account_id, payable_id, receipt_id)` from `id`; `data` D;
`idConta→id_conta` TEXT (documented as a string: no FK);
`tipo` INTEGER;
`valorPago/valorAcrescimo/valorDesconto/valorJuro/valorTaxa→*_cents`
M2C. **payable_markers** — GET
/contas-pagar/{idContaPagar}/marcadores (`descricao` only).

### receivables — GET /contas-receber, GET /contas-receber/{idContaReceber}

Has a detail endpoint (enrichment columns). Same layout as payables
plus the columns below, and `formaRecebimento` instead of
`formaPagamento`.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| (all payable columns) | (same names) | (same) | same mapping |
| dataAtualizacao | data_atualizacao | TEXT | D |
| numeroBanco | numero_banco | TEXT | S |
| quantidadeParcelasAntecipadas | quantidade_parcelas_antecipadas | INTEGER | S→INTEGER |
| taxa | taxa_cents | INTEGER | M2C |
| linkBoleto | link_boleto | TEXT | S |
| formaRecebimento.id | forma_recebimento_id | INTEGER | R(receipt_methods) |

Children: **receivable_receipts** and **receivable_markers**, same
shapes and endpoints as the payable children.

### cash_entries — GET /caixa, GET /caixa/{idLancamento}

Has a detail endpoint (enrichment columns). The detail adds `anexos`,
`categoria` and `marcadores`. `tipo` documents D (saida), C
(entrada), S (saldo).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| data / dataCompetencia | data / data_competencia | TEXT | D |
| historico | historico | TEXT | S |
| tipo | tipo | TEXT | E('D','C','S') |
| valor | valor_cents | INTEGER | M2C |
| conta.id | conta_id | INTEGER | R(financial_accounts) |
| contato.id | contato_id | INTEGER | R(contacts) |
| categoria.id | categoria_id | INTEGER | R(revenue_expense_categories) |

Children: **cash_attachments** (detail `anexos[]`, PK `(account_id,
entry_id, attachment_id)`; `externo` B, `url` S); **cash_markers**
(detail `marcadores[]`, `descricao` only).

### bank_statements — GET /extratos-bancarios, GET /extratos-bancarios/{idExtratoBancario}

Has a detail endpoint (enrichment columns). The detail adds
`movimentacoes[]`. `valor` is always positive; `tipo` carries the sign.
`lancamentoCaixa` carries only the reconciled entry id.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| data | data | TEXT | D |
| arquivo | arquivo | TEXT | S |
| conta.id | conta_id | INTEGER | R(financial_accounts) |
| totalLancamentos | total_lancamentos | INTEGER | S→INTEGER |
| totalLancamentosConciliados | total_lancamentos_conciliados | INTEGER | S→INTEGER |

Child: **statement_movements** — `movimentacoes[]`, PK `(account_id,
statement_id, movement_id)`; `data` D; `historico` S;
`tipo` E('D','C','S'); `valor→valor_cents` M2C;
`situacao` E(0,1,2,3); `contato.id→contato_id` R(contacts);
`categoria.id→categoria_id` R(revenue_expense_categories);
`lancamentoCaixa.id→lancamento_caixa_id` R(cash_entries).

### purchase_order — GET /ordem-compra, GET /ordem-compra/{idOrdemCompra}

Has a detail endpoint (enrichment columns). The list already includes
`itens[]`; the detail adds `numeroPedido` and `parcelas[]`. `desconto`
is documented as a string and stays TEXT (the inventory doc calls for
`discount_cents`; the swagger wins). `categoria` nests
CategoriaResponseModel (id, nome, caminhoCompleto). The `notaFiscal`
object references a purchase invoice that may never appear in /notas,
so `invoice_id` stays an unenforced INTEGER.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| numero | order_number | TEXT | list field, S |
| numeroPedido | numero_pedido | TEXT | detail field, S |
| data | order_date | TEXT | D (DATE) |
| dataPrevista | expected_date | TEXT | D (DATE) |
| situacao | situacao | TEXT | E('0','1','2','3') (string codes) |
| contato.id | supplier_contact_id | INTEGER | R(contacts); the supplier |
| categoria.id | category_id | INTEGER | R(categories) |
| frete | freight_cents | INTEGER | M2C |
| pvFrete | pv_frete_cents | INTEGER | extra documented field, M2C |
| fretePorConta | freight_paid_by | TEXT | E('R','D','T','3','4','S') |
| desconto | discount_text | TEXT | string in the schema, kept verbatim |
| totalPedidoCompra | order_total_cents | INTEGER | M2C |
| totalProdutos | products_total_cents | INTEGER | M2C |
| observacoes / observacoesInternas | observacoes / observacoes_internas | TEXT | S |
| notaFiscal.id | invoice_id | INTEGER | unenforced; may not exist in invoices |
| notaFiscal.numero / natureza / dataEmissao / valor | invoice_number / nature / date D / invoice_total_cents M2C | mixed | I; valor parsed from string |

Children:

- **purchase_order_item** — `itens[]`: the item schema carries no id,
  so the key is the position (confirm live). `produto.id→product_id`
  R(products); `quantidade→quantity` Q; `preco→unit_price_cents` M2C;
  `ipi→ipi_cents` M2C; `gtin` S. PK `(account_id, purchase_order_id,
  position)`.
- **purchase_order_installment** — detail `parcelas[]`, keyed by
  `numero` (confirm live; the payload also carries `id`, kept as the
  plain column `installment_id`). `dataVencimento→due_date` D;
  `dias→days` INTEGER; `valor→amount_cents` M2C;
  `observacoes→notes` S; `meioPagamento→payment_method`
  E('1','2','3','4','5','10','11','12','13','14','15','16','17','18',
  '19','20','90','99'); `contaContabil.id→accounting_account_id`
  R(accounting_accounts).
- **purchase_order_markers** — GET
  /ordem-compra/{idOrdemCompra}/marcadores (`descricao` only).

### service_orders — GET /ordem-servico, GET /ordem-servico/{idOrdemServico}

Has a detail endpoint (enrichment columns). The GET detail carries no
service-item or parts arrays (those exist only on the write models,
which the replica never maps), and money totals plus `desconto` arrive
as strings, so they stay TEXT. The detail nests `contato` and
`vendedor`, both as contact records (the request model nests a seller
object instead; the GET wins).

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key |
| numeroOrdemServico | numero_ordem_servico | TEXT | S |
| data / dataPrevista / dataConclusao | data* | TEXT | D |
| situacao | situacao | TEXT | E('4','3','0','2','1','5','6','7') (string codes) |
| contato.id | contato_id | INTEGER | R(contacts) |
| vendedor.id | vendedor_id | INTEGER | R(contacts); contact record on GET |
| categoria.id | categoria_id | INTEGER | R(revenue_expense_categories) |
| formaRecebimento.id | forma_recebimento_id | INTEGER | R(receipt_methods) |
| idForma | id_forma | INTEGER | S→INTEGER, undocumented reference |
| idDeposito | deposito_id | INTEGER | R(deposits) |
| idListaPreco | lista_preco_id | INTEGER | R(price_lists) |
| idContaContabil | id_conta_contabil | INTEGER | no registry behind it; unenforced |
| idLocalPrestacao | id_local_prestacao | TEXT | S |
| desconto | desconto | TEXT | string in the schema, kept verbatim |
| totalOrdemServico / totalPecas / totalServicos | total_ordem_servico / pecas / servicos | TEXT | strings in the schema, kept verbatim |
| alqComissao | alq_comissao | REAL | percentage, NOT money |
| vlrComissao | vlr_comissao_cents | INTEGER | M2C |
| tecnico | tecnico | TEXT | S |
| orcado / orcar | orcado / orcar | INTEGER | B |
| equipamento / equipamentoSerie | equipamento / equipamento_serie | TEXT | S |
| descricaoProblema | descricao_problema | TEXT | S |
| observacoes / observacoesInternas / observacoesServico | observacoes* | TEXT | S |

Child: **service_order_markers** — GET
/ordem-servico/{idOrdemServico}/marcadores (`descricao` only).

## Logs, account info, sync state (Stage 4 + runtime)

### product_change_logs — GET /produtos/{idProduto}/logs-alteracao

The GET response documents only pagination (`PaginatedResultModel`);
the row shape below is the best-effort mapping of the unreferenced
`LogAlteracaoProdutoResponseModel` component (confirm live). Not an
entity detail fetch, so no enrichment columns.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| idProduto | product_id | INTEGER | R(products), part of PK |
| id | log_id | INTEGER | part of PK |
| dataHora | data_hora | TEXT | D; described as ISO 8601, no offset |
| acao | acao | TEXT | S |
| nomeUsuario | nome_usuario | TEXT | S |
| origem | origem | TEXT | S |
| descricaoOrigem | descricao_origem | TEXT | S |

### stock_movement — GET /estoque/{idProduto}/logs-movimentacao

The GET response documents only pagination; the row shape is the
`LogMovimentacaoEstoqueResponseModel` component (confirm live). One row
per Olist movement (the event history from
`docs/replica-inventory.md`). `quantidade` is always positive and
`movement_type` gives the direction. No FK trails the origin document:
`objOrigem` values are undocumented (inventory live check), so
`origin_document_type/id` stay unlinked until the values are mapped.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| id | id | INTEGER | key within the account |
| idProduto | product_id | INTEGER | NOT NULL, R(products) |
| idDeposito | deposit_id | INTEGER | NULL when Olist sends none, R(deposits) |
| tipo | movement_type | TEXT | E('E','S','B') |
| quantidade | quantity | REAL | Q, CHECK (quantity > 0) |
| preco | unit_cost_cents | INTEGER | M2C; confirm live it is a unit cost in reais |
| data | occurred_at | TEXT | D |
| origem | origin_code | TEXT | S |
| origemDescricao | origin_label | TEXT | S |
| objOrigem | origin_document_type | TEXT | S, unlinked until values are mapped |
| idOrigem | origin_document_id | INTEGER | S→INTEGER, unlinked |
| observacao | note | TEXT | S |
| usuario | user_name | TEXT | S |

Indexes: `(account_id, product_id, occurred_at)` for rebuilds,
`(account_id, origin_document_type, origin_document_id)` for receipt
cross-checks.

### account_info — GET /info

A single object per account with no id of its own, so the primary key is
`account_id` alone: the one deliberate exception to the
`(account_id, id)` rule. `enderecoEmpresa` (EnderecoModel) is id-less
and inlined. No list/detail levels, so no enrichment columns.

| Olist field | Column | Type | Note |
| --- | --- | --- | --- |
| (account) | account_id | TEXT | PK, R(accounts) |
| cpfCnpj | cpf_cnpj | TEXT | S |
| email | email | TEXT | S |
| razaoSocial | razao_social | TEXT | S |
| fantasia | fantasia | TEXT | S |
| fone | fone | TEXT | S |
| inscricaoEstadual | inscricao_estadual | TEXT | S |
| regimeTributario | regime_tributario | INTEGER | E(1,2,3,4) |
| enderecoEmpresa.* | endereco_empresa_* | TEXT | I, 8 cols, S |

### sync_progress — runtime, no Olist endpoint

One row per account and endpoint: what is done and what is left
("Sync log and progress" in `docs/replica-design.md`). Keyed by
endpoint name, not by Olist id, so it carries no entity key or stub
columns. `state` CHECK (`pending, running, paused, done, error`).
`expected_total` NULL when Olist reports no total. `last_error` holds
error text only, never secrets.

| Column | Type | Purpose |
| --- | --- | --- |
| account_id | TEXT | R(accounts), part of PK |
| endpoint | TEXT | e.g. `/pedidos`, part of PK |
| stage | INTEGER | design-doc stage 0..4 |
| state | TEXT | E('pending','running','paused','done','error') |
| expected_total | INTEGER | NULL when Olist reports none |
| rows_done | INTEGER | DEFAULT 0 |
| stubs_pending | INTEGER | stub rows still needing detail |
| last_success_at | TEXT | D |
| last_error | TEXT | error text only, no secrets |
| next_attempt_at | TEXT | D |
| updated_at | TEXT | D |

### sync_event — runtime, no Olist endpoint

Append-only event log: one row per batch or state change. Counts and
error text only; never secrets or personal data. Pruned by age;
`AUTOINCREMENT id` is a log sequence, not an Olist id.
Indexed `(account_id, created_at)`.

| Column | Type | Purpose |
| --- | --- | --- |
| id | INTEGER | PK AUTOINCREMENT, log sequence |
| account_id | TEXT | R(accounts) |
| endpoint | TEXT | e.g. `/pedidos/{idPedido}` |
| kind | TEXT | e.g. batch, state change |
| fetched / written / stubbed / rejected | INTEGER | counts incl. mapper rejections |
| requests | INTEGER | HTTP requests used |
| rate_remaining | INTEGER | rate-limit headroom seen, NULL when absent |
| duration_ms | INTEGER | batch duration |
| message | TEXT | short text, no secrets or personal data |
| created_at | TEXT | D |

## Deliberately excluded

Write-only endpoints are never mapped: POST/PUT/DELETE shapes
(`Criar*`/`Atualizar*` request models), `/pedidos/{id}/situacao`,
`/lancar-contas`, `/lancar-estoque`, `/estornar-*`, `/baixar`,
`/emitir`, `/cancelar`, `/despacho`, `/gerar-*`, `/vinculo-conta`,
`/ignorar`, `/desfazer-ignorar`, `/transformar-produto`,
`/arquivar`, `/estrela`, `/concluir`, `/origens`, and the stock write
endpoints (`/ordem-compra/{id}/lancar-estoque`,
`/notas/{id}/lancar-estoque`, `/pedidos/{id}/lancar-estoque` and the
`estornar` counterparts).

Binary and link endpoints carry no column data: `/notas/{id}/xml`,
`/notas/{id}/comprovante`, `/notas/{id}/link`,
`/notas/nota-fiscal-consumidor/xml`, `/notas/xml`,
`/notas/xml/cancelar`, `/notas/xml/fornecedor`, and every `etiquetas`
endpoint (`/expedicao/etiquetas`,
`/expedicao/{idAgrupamento}/etiquetas`,
`/expedicao/{idAgrupamento}/expedicao/{idExpedicao}/etiquetas`).
Their `urls[]` payloads (ObterEtiquetasResponseModel) are therefore not
stored; see decision 10 in `docs/replica-design.md`.

Documented fields with no column, and why:

- `GET /formas-envio/{id} formasFrete[]`: only `id`/`nome` populate
  **freight_methods**; per-method `codigo`, `codigoExterno` and
  `tipoEntrega` have no consumer and are not stored.
- Order `valor` (string total in the list payload): kept verbatim as
  `valor_text`; invoice list totals map to money columns.
- Purchase `desconto`, service-order `desconto`, `totalOrdemServico`,
  `totalPecas`, `totalServicos`, purchase `notaFiscal.valor`:
  documented as strings; kept as TEXT, never silently cast.
- Invoice `parcelas[].idFormaPagamento/idMeioPagamento`: documented as
  strings, not integer ids; kept as TEXT refs with no FK.
- Payable/receivable `recebimentos[].idConta`: documented as a string;
  kept as TEXT with no FK.
- List/detail `marcadores` fields on contas-pagar/receber: undocumented
  (empty schema); markers come only from the dedicated endpoints.
- `notaFiscal` on the order list payload: only the detail nests it;
  list-only writes never touch the `nota_*` columns.

## Deviations from the design docs (swagger wins)

1. `account_info` uses PK `(account_id)` alone: `/info` returns one
   object per account with no id. Deliberate exception to the
   `(account_id, id)` rule.
2. `sellers.contact_id` is an unenforced INTEGER: contact and seller
   details nest each other, so one direction cannot carry a composite
   FK. `contacts.seller_id` carries the enforced FK instead.
3. `price_list_exceptions` models the single `excecoes` object as a
   single-row child table so the product reference keeps its FK.
4. `invoice_installments` keeps string refs, and purchase `desconto` /
   service totals stay TEXT: the swagger documents strings, so no
   integer FK or money conversion is assumed.
5. `purchase_order` keeps the extra documented fields the inventory
   model omits (`numero` vs `numeroPedido`, `pvFrete`, `observacoes`,
   the `notaFiscal` block): every documented field maps somewhere.
6. Log tables (`product_change_logs`, `stock_movement`) map component
   schemas the GET responses do not reference (pagination only);
   coverage is best-effort until confirmed live.
7. `desconto` on purchase orders stays TEXT (`discount_text`) although
   `docs/replica-inventory.md` proposes `discount_cents`: the swagger
   documents a string.
8. Product-level stock totals are not stored: `stock_balance` holds only
   per-deposit rows and totals are derived, per the inventory model.
9. All timestamps go through the one `ParseTimestamp` function with the
   single zone constant `America/Sao_Paulo`, marked unverified; see
   "Timezone" in `docs/replica-design.md`. Date-only fields stay DATE
   text with no zone applied.
