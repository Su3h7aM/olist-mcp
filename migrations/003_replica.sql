-- Replica schema (stage 0-N): relational mirror of Olist's read API.
-- One file, dependency order: every referenced table is created first.
-- The replica is its own database, so this file creates the accounts parent
-- those foreign keys need.
-- Conventions (see docs/replica-design.md):
--   * every entity table: PRIMARY KEY (account_id, id), Olist integer id.
--   * every registry/entity table carries is_stub, synced_at, deleted_at.
--   * every foreign key is composite (account_id, ref_id); a NULL member
--     disables the check for that row, so nullable references stay nullable.
--   * money INTEGER cents (CHECK >= 0), quantities REAL,
--     booleans INTEGER CHECK IN (0,1), dates TEXT RFC 3339 with the America/Sao_Paulo offset.
--   * child tables: PRIMARY KEY (account_id, parent_id, position) or a
--     natural key, with a composite FK to the parent ON DELETE CASCADE.

CREATE TABLE accounts (id TEXT PRIMARY KEY);

PRAGMA foreign_keys = ON;

-- ---------------------------------------------------------------------------
-- Stage 0: shared registry. Referenced from several domains, defined once.
-- ---------------------------------------------------------------------------

-- GET /contatos/tipos. perfilContato documents integer codes 0-5.
CREATE TABLE contact_types (
    account_id    TEXT NOT NULL REFERENCES accounts(id),
    id            INTEGER NOT NULL,
    nome          TEXT,
    perfil_contato INTEGER CHECK (perfil_contato IN (0, 1, 2, 3, 4, 5)),
    is_stub       INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at     TEXT,
    deleted_at    TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /usuarios.
CREATE TABLE users (
    account_id        TEXT NOT NULL REFERENCES accounts(id),
    id                INTEGER NOT NULL,
    nome              TEXT,
    email             TEXT,
    email_comunicacao TEXT,
    tipo              TEXT CHECK (tipo IN ('vendedor', '', 'contador')),
    is_stub           INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at         TEXT,
    deleted_at        TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /depositos and GET /depositos/{idDeposito}.
CREATE TABLE deposits (
    account_id        TEXT NOT NULL REFERENCES accounts(id),
    id                INTEGER NOT NULL,
    descricao         TEXT,
    padrao            INTEGER CHECK (padrao IN (0, 1)),
    desconsidera_saldo INTEGER CHECK (desconsidera_saldo IN (0, 1)),
    possui_reserva    INTEGER CHECK (possui_reserva IN (0, 1)),
    tipo              TEXT,
    is_stub           INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at         TEXT,
    deleted_at        TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /formas-pagamento (list) and GET /formas-pagamento/{idFormaPagamento}.
-- situacao is documented as a string holding 1 (habilitada) or 2.
CREATE TABLE payment_methods (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    situacao   TEXT CHECK (situacao IN ('1', '2')),
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /formas-recebimento (list) and GET /formas-recebimento/{idFormaRecebimento}.
CREATE TABLE receipt_methods (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    situacao   TEXT CHECK (situacao IN ('1', '2')),
    forma      INTEGER CHECK (forma IN (0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 23, 24, 18)),
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /meios-recebimento. detalhes is a oneOf discriminated by tipo.
CREATE TABLE receipt_means (
    account_id      TEXT NOT NULL REFERENCES accounts(id),
    id              INTEGER NOT NULL,
    nome            TEXT,
    tipo            TEXT CHECK (tipo IN ('banco', 'gateway')),
    situacao        INTEGER CHECK (situacao IN (1, 2)),
    detalhe_tipo    TEXT CHECK (detalhe_tipo IN ('banco', 'gateway')),
    detalhe_descricao TEXT,
    detalhe_banco   TEXT CHECK (detalhe_banco IN ('001', '033', '041', '104', '104_SIGCB', '237', '341', '399', '748', '756', '004', '422', '136', '091', '197', '077', '509', '509_GUEST', 'OUTRO')),
    detalhe_gateway INTEGER CHECK (detalhe_gateway IN (1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 99)),
    is_stub         INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at       TEXT,
    deleted_at      TEXT,
    PRIMARY KEY (account_id, id)
);
-- Child of receipt_means: formas[] integer array, order kept via position.
CREATE TABLE receipt_mean_forms (
    account_id    TEXT NOT NULL,
    receipt_mean_id INTEGER NOT NULL,
    position      INTEGER NOT NULL,
    value         INTEGER,
    PRIMARY KEY (account_id, receipt_mean_id, position),
    FOREIGN KEY (account_id, receipt_mean_id) REFERENCES receipt_means(account_id, id) ON DELETE CASCADE
);
-- Referenced as pagamento.meioPagamento and parcelas[].meioPagamento
-- (MeioPagamentoResponseModel: id, nome). No list endpoint of its own.
CREATE TABLE payment_means (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- Gateway named inside GET /formas-envio responses; no endpoint of its own.
CREATE TABLE shipping_gateways (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /formas-envio (list) and GET /formas-envio/{idFormaEnvio} (adds formasFrete).
CREATE TABLE shipping_methods (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    situacao   TEXT CHECK (situacao IN ('1', '2')),
    tipo       TEXT CHECK (tipo IN ('0','1','2','3','4','5','6','7','8','9','10','11','12','13','14','15','16','17','18','19','20','21','22','23','24','25','26','27','28','29','30','31','32','33','34','35')),
    gateway_id INTEGER,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, gateway_id) REFERENCES shipping_gateways(account_id, id)
);
-- Referenced as formaFrete (FormaFreteResponseModel: id, nome). Own detail
-- rows arrive nested in GET /formas-envio/{id} and order/invoice payloads.
CREATE TABLE freight_methods (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- Referenced as naturezaOperacao (NaturezaOperacaoResponseModel: id, nome).
-- No endpoint of its own.
CREATE TABLE operation_natures (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- Referenced as transportador (TransportadorResponseModel: id, nome, ...).
-- No endpoint of its own.
CREATE TABLE carriers (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /intermediadores and GET /intermediadores/{idIntermediador}.
CREATE TABLE intermediaries (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    cnpj       TEXT,
    canal_venda TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- The ecommerce object on orders, invoices and separations
-- (EcommerceResponseModel: id, nome, canalVenda, ...). No endpoint of its own.
CREATE TABLE sales_channels (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    canal_venda TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /categorias/todas: a tree; filhas[] recurse into the same shape.
CREATE TABLE categories (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    descricao  TEXT,
    caminho_completo TEXT,
    parent_id  INTEGER,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, parent_id) REFERENCES categories(account_id, id)
);
-- GET /categorias-receita-despesa.
CREATE TABLE revenue_expense_categories (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    descricao  TEXT,
    grupo      TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /marcas.
CREATE TABLE brands (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    descricao  TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /grupos-tags.
CREATE TABLE tag_groups (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    nome       TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /tags. grupo is a free-text label; idGrupoTag links tag_groups.
CREATE TABLE tags (
    account_id   TEXT NOT NULL REFERENCES accounts(id),
    id           INTEGER NOT NULL,
    nome         TEXT,
    grupo        TEXT,
    tag_group_id INTEGER,
    is_stub      INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at    TEXT,
    deleted_at   TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, tag_group_id) REFERENCES tag_groups(account_id, id)
);
-- GET /contas-bancarias.
CREATE TABLE bank_accounts (
    account_id     TEXT NOT NULL REFERENCES accounts(id),
    id             INTEGER NOT NULL,
    descricao      TEXT,
    banco_codigo   TEXT,
    banco_descricao TEXT,
    is_stub        INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at      TEXT,
    deleted_at     TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /contas-financeiras.
CREATE TABLE financial_accounts (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    descricao  TEXT,
    situacao   TEXT CHECK (situacao IN ('A', 'I')),
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- ---------------------------------------------------------------------------
-- Sellers reference contacts and contacts reference sellers (both detail
-- payloads nest the other side). The cycle is broken here: sellers is
-- created first and its contact_id stays an unenforced INTEGER, while
-- contacts.seller_id below carries the enforced composite foreign key.
-- ---------------------------------------------------------------------------

-- GET /vendedores. contato nests the contact record (id plus display fields).
CREATE TABLE sellers (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    situacao   TEXT CHECK (situacao IN ('B', 'A', 'I', 'E')),
    contact_id INTEGER,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /contatos (list) and GET /contatos/{idContato} (detail adds cpfMae,
-- cpfPai, dataNascimento, emailNfe, enderecoCobranca, estadoCivil,
-- inscricaoMunicipal, limiteCredito, naturalidade, nomeMae, nomePai,
-- observacoes, observacoesDoContato, profissao, regimeTributario, sexo, site,
-- telefoneAdicional). endereco/enderecoCobranca are id-less and inlined.
CREATE TABLE contacts (
    account_id                 TEXT NOT NULL REFERENCES accounts(id),
    id                         INTEGER NOT NULL,
    codigo                     TEXT,
    nome                       TEXT,
    fantasia                   TEXT,
    cpf_cnpj                   TEXT,
    rg                         TEXT,
    inscricao_estadual         TEXT,
    inscricao_municipal        TEXT,
    email                      TEXT,
    email_nfe                  TEXT,
    celular                    TEXT,
    telefone                   TEXT,
    telefone_adicional         TEXT,
    site                       TEXT,
    tipo_pessoa                TEXT CHECK (tipo_pessoa IN ('J', 'F', 'E', 'X')),
    situacao                   TEXT CHECK (situacao IN ('B', 'A', 'I', 'E')),
    status_crm                 TEXT CHECK (status_crm IN ('L', 'P', 'C', 'I')),
    seller_id                  INTEGER,
    endereco_logradouro        TEXT,
    endereco_numero            TEXT,
    endereco_complemento       TEXT,
    endereco_bairro            TEXT,
    endereco_municipio         TEXT,
    endereco_uf                TEXT,
    endereco_cep               TEXT,
    endereco_pais              TEXT,
    endereco_cobranca_logradouro TEXT,
    endereco_cobranca_numero   TEXT,
    endereco_cobranca_complemento TEXT,
    endereco_cobranca_bairro   TEXT,
    endereco_cobranca_municipio TEXT,
    endereco_cobranca_uf       TEXT,
    endereco_cobranca_cep      TEXT,
    endereco_cobranca_pais     TEXT,
    cpf_mae                    TEXT,
    cpf_pai                    TEXT,
    nome_mae                   TEXT,
    nome_pai                   TEXT,
    data_nascimento            TEXT,
    estado_civil               INTEGER CHECK (estado_civil IN (1, 2, 3, 4, 5)),
    naturalidade               TEXT,
    profissao                  TEXT,
    sexo                       TEXT CHECK (sexo IN ('masculino', 'feminino')),
    limite_credito_cents       INTEGER CHECK (limite_credito_cents >= 0),
    regime_tributario          INTEGER CHECK (regime_tributario IN (1, 2, 3, 4)),
    observacoes                TEXT,
    observacoes_do_contato     TEXT,
    data_criacao               TEXT,
    data_atualizacao           TEXT,
    is_stub                    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at                  TEXT,
    deleted_at                 TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, seller_id) REFERENCES sellers(account_id, id)
);CREATE INDEX contacts_by_tax_id ON contacts(account_id, cpf_cnpj);

-- GET /contatos/{idContato}/pessoas (also nested as contatos[] in both
-- contact payloads; PessoaContatoModel carries its own id).
CREATE TABLE contact_persons (
    account_id TEXT NOT NULL,
    contact_id INTEGER NOT NULL,
    person_id  INTEGER NOT NULL,
    nome       TEXT,
    email      TEXT,
    telefone   TEXT,
    ramal      TEXT,
    setor      TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, contact_id, person_id),
    FOREIGN KEY (account_id, contact_id) REFERENCES contacts(account_id, id) ON DELETE CASCADE
);
-- tipos[] nested in both contact payloads (TipoContatoModel: id, descricao).
CREATE TABLE contact_type_links (
    account_id    TEXT NOT NULL,
    contact_id    INTEGER NOT NULL,
    type_id       INTEGER NOT NULL,
    PRIMARY KEY (account_id, contact_id, type_id),
    FOREIGN KEY (account_id, contact_id) REFERENCES contacts(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, type_id) REFERENCES contact_types(account_id, id)
);
-- ---------------------------------------------------------------------------
-- Stage 1: products and stock.
-- ---------------------------------------------------------------------------

-- GET /produtos (list) and GET /produtos/{idProduto} (detail adds anexos,
-- categoria, custos, dimensoes, estoque control, fornecedores, kit, marca,
-- ncm, observacoes, origem, producao, produtoPai, seo, tags, tributacao,
-- variacoes). precos, estoque, dimensoes, seo and tributacao are id-less
-- and inlined; precoCustoMedio arrives only in the detail payload.
CREATE TABLE products (
    account_id                      TEXT NOT NULL REFERENCES accounts(id),
    id                              INTEGER NOT NULL,
    sku                             TEXT,
    gtin                            TEXT,
    descricao                       TEXT,
    descricao_complementar          TEXT,
    tipo                            TEXT CHECK (tipo IN ('K', 'S', 'V', 'F', 'M')),
    tipo_variacao                   TEXT CHECK (tipo_variacao IN ('N', 'P', 'V')),
    situacao                        TEXT CHECK (situacao IN ('A', 'I', 'E')),
    unidade                         TEXT,
    unidade_por_caixa               TEXT,
    ncm                             TEXT,
    origem                          TEXT CHECK (origem IN ('0', '4', '5', '3', '8', '1', '6', '2', '7')),
    codigo_lista_servicos           TEXT,
    garantia                        TEXT,
    observacoes                     TEXT,
    categoria_id                    INTEGER,
    marca_id                        INTEGER,
    produto_pai_id                  INTEGER,
    preco_cents                     INTEGER CHECK (preco_cents >= 0),
    preco_custo_cents               INTEGER CHECK (preco_custo_cents >= 0),
    preco_custo_medio_cents         INTEGER CHECK (preco_custo_medio_cents >= 0),
    preco_promocional_cents         INTEGER CHECK (preco_promocional_cents >= 0),
    estoque_controlar               INTEGER CHECK (estoque_controlar IN (0, 1)),
    estoque_dias_preparacao         INTEGER,
    estoque_localizacao             TEXT,
    estoque_maximo                  REAL,
    estoque_minimo                  REAL,
    estoque_quantidade              REAL,
    estoque_sob_encomenda           INTEGER CHECK (estoque_sob_encomenda IN (0, 1)),
    dimensao_altura                 REAL,
    dimensao_comprimento            REAL,
    dimensao_diametro               REAL,
    dimensao_largura                REAL,
    dimensao_peso_bruto             REAL,
    dimensao_peso_liquido           REAL,
    dimensao_quantidade_volumes     INTEGER,
    dimensao_embalagem_id           INTEGER,
    dimensao_embalagem_tipo         INTEGER CHECK (dimensao_embalagem_tipo IN (0, 1, 2, 3)),
    dimensao_embalagem_descricao    TEXT,
    seo_descricao                   TEXT,
    seo_link_video                  TEXT,
    seo_slug                        TEXT,
    seo_titulo                      TEXT,
    tributacao_classe_ipi           TEXT,
    tributacao_gtin_embalagem       TEXT,
    tributacao_valor_ipi_fixo_cents INTEGER CHECK (tributacao_valor_ipi_fixo_cents >= 0),
    data_criacao                    TEXT,
    data_alteracao                  TEXT,
    is_stub                         INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at                       TEXT,
    deleted_at                      TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, categoria_id) REFERENCES categories(account_id, id),
    FOREIGN KEY (account_id, marca_id) REFERENCES brands(account_id, id),
    FOREIGN KEY (account_id, produto_pai_id) REFERENCES products(account_id, id)
);CREATE INDEX products_by_sku ON products(account_id, sku);

-- seo.keywords[] string array on the product detail.
CREATE TABLE product_seo_keywords (
    account_id TEXT NOT NULL,
    product_id INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    keyword    TEXT,
    PRIMARY KEY (account_id, product_id, position),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE
);
-- GET /produtos/{idProduto}/custos (also nested as custos[] in the detail).
-- GET /produtos/{idProduto}/custos (also nested as custos[] in the product
-- detail). One row per product and date; confirm live whether Olist ever
-- returns more than one row per product per day (then the key gains an
-- ordinal column).
CREATE TABLE product_cost_history (
    account_id              TEXT NOT NULL,
    product_id              INTEGER NOT NULL,
    recorded_on             TEXT NOT NULL,
    cost_cents              INTEGER CHECK (cost_cents >= 0),
    sale_price_cents        INTEGER CHECK (sale_price_cents >= 0),
    average_cost_cents      INTEGER CHECK (average_cost_cents >= 0),
    recoverable_taxes_cents INTEGER CHECK (recoverable_taxes_cents >= 0),
    balance_before          REAL,
    balance_after           REAL,
    PRIMARY KEY (account_id, product_id, recorded_on),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE
);
-- fornecedores[] nested in the product detail (id references contacts).
CREATE TABLE product_suppliers (
    account_id                    TEXT NOT NULL,
    product_id                    INTEGER NOT NULL,
    position                      INTEGER NOT NULL,
    supplier_contact_id           INTEGER,
    supplier_nome                 TEXT,
    codigo_produto_no_fornecedor  TEXT,
    PRIMARY KEY (account_id, product_id, position),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, supplier_contact_id) REFERENCES contacts(account_id, id)
);
-- variacoes[] nested in the product detail; each variation has its own id.
CREATE TABLE product_variations (
    account_id                  TEXT NOT NULL,
    product_id                  INTEGER NOT NULL,
    variation_id                INTEGER NOT NULL,
    descricao                   TEXT,
    sku                         TEXT,
    gtin                        TEXT,
    preco_cents                 INTEGER CHECK (preco_cents >= 0),
    preco_custo_cents           INTEGER CHECK (preco_custo_cents >= 0),
    preco_custo_medio_cents     INTEGER CHECK (preco_custo_medio_cents >= 0),
    preco_promocional_cents     INTEGER CHECK (preco_promocional_cents >= 0),
    estoque_controlar           INTEGER CHECK (estoque_controlar IN (0, 1)),
    estoque_dias_preparacao     INTEGER,
    estoque_localizacao         TEXT,
    estoque_maximo              REAL,
    estoque_minimo              REAL,
    estoque_quantidade          REAL,
    estoque_sob_encomenda       INTEGER CHECK (estoque_sob_encomenda IN (0, 1)),
    PRIMARY KEY (account_id, product_id, variation_id),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE
);
-- grade[] on each variation (GradeVariacaoRequestModel: chave, valor).
CREATE TABLE variation_grades (
    account_id   TEXT NOT NULL,
    product_id   INTEGER NOT NULL,
    variation_id INTEGER NOT NULL,
    position     INTEGER NOT NULL,
    chave        TEXT,
    valor        TEXT,
    PRIMARY KEY (account_id, product_id, variation_id, position),
    FOREIGN KEY (account_id, product_id, variation_id) REFERENCES product_variations(account_id, product_id, variation_id) ON DELETE CASCADE
);
-- GET /produtos/{idProduto}/kit (also nested as kit[] in the detail).
CREATE TABLE product_kit_items (
    account_id         TEXT NOT NULL,
    product_id         INTEGER NOT NULL,
    position           INTEGER NOT NULL,
    component_product_id INTEGER,
    component_sku      TEXT,
    component_descricao TEXT,
    component_tipo     TEXT CHECK (component_tipo IN ('P', 'S')),
    quantidade         REAL,
    PRIMARY KEY (account_id, product_id, position),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, component_product_id) REFERENCES products(account_id, id)
);
-- GET /produtos/{idProduto}/fabricado (also nested as producao.produtos[]).
CREATE TABLE product_production_items (
    account_id         TEXT NOT NULL,
    product_id         INTEGER NOT NULL,
    position           INTEGER NOT NULL,
    component_product_id INTEGER,
    component_sku      TEXT,
    component_descricao TEXT,
    component_tipo     TEXT CHECK (component_tipo IN ('P', 'S')),
    quantidade         REAL,
    PRIMARY KEY (account_id, product_id, position),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, component_product_id) REFERENCES products(account_id, id)
);
-- producao.etapas[] string array nested in the product detail.
CREATE TABLE product_production_steps (
    account_id TEXT NOT NULL,
    product_id INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    etapa      TEXT,
    PRIMARY KEY (account_id, product_id, position),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE
);
-- GET /produtos/{idProduto}/anexos (also nested as anexos[] in the detail).
CREATE TABLE product_attachments (
    account_id    TEXT NOT NULL,
    product_id    INTEGER NOT NULL,
    attachment_id INTEGER NOT NULL,
    externo       INTEGER CHECK (externo IN (0, 1)),
    url           TEXT,
    PRIMARY KEY (account_id, product_id, attachment_id),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE
);
-- GET /produtos/{idProduto}/tags (also nested as tags[] in the detail).
CREATE TABLE product_tags (
    account_id    TEXT NOT NULL,
    product_id    INTEGER NOT NULL,
    tag_id        INTEGER NOT NULL,
    tag_nome      TEXT,
    tag_group_id  INTEGER,
    tag_group_nome TEXT,
    PRIMARY KEY (account_id, product_id, tag_id),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, tag_id) REFERENCES tags(account_id, id),
    FOREIGN KEY (account_id, tag_group_id) REFERENCES tag_groups(account_id, id)
);
-- GET /estoque/{idProduto}: independently reported product totals.
CREATE TABLE stock_totals (
    account_id TEXT NOT NULL,
    product_id INTEGER NOT NULL,
    saldo REAL,
    reservado REAL,
    disponivel REAL,
    synced_at TEXT,
    PRIMARY KEY (account_id, product_id),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE
);
-- GET /estoque (list) and GET /estoque/{idProduto}: one row per product and deposit.
CREATE TABLE stock_balance (
    account_id    TEXT NOT NULL,
    product_id    INTEGER NOT NULL,
    deposit_id    INTEGER NOT NULL,
    saldo         REAL,
    reservado     REAL,
    disponivel    REAL,
    desconsiderar INTEGER CHECK (desconsiderar IN (0, 1)),
    empresa       TEXT,
    snapshot_at   TEXT,
    PRIMARY KEY (account_id, product_id, deposit_id),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, deposit_id) REFERENCES deposits(account_id, id)
);
-- GET /listas-precos and GET /listas-precos/{idListaDePreco} (adds excecoes).
CREATE TABLE price_lists (
    account_id         TEXT NOT NULL REFERENCES accounts(id),
    id                 INTEGER NOT NULL,
    descricao          TEXT,
    acrescimo_desconto REAL,
    is_stub            INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at          TEXT,
    deleted_at         TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- excecoes is documented as a single object on the price-list detail, not
-- an array; it is modelled as a single-row child table so the product
-- reference keeps its composite foreign key.
CREATE TABLE price_list_exceptions (
    account_id              TEXT NOT NULL,
    price_list_id           INTEGER NOT NULL,
    position                INTEGER NOT NULL,
    codigo                  TEXT,
    product_id              INTEGER,
    preco_cents             INTEGER CHECK (preco_cents >= 0),
    preco_promocional_cents INTEGER CHECK (preco_promocional_cents >= 0),
    PRIMARY KEY (account_id, price_list_id, position),
    FOREIGN KEY (account_id, price_list_id) REFERENCES price_lists(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)
);
-- GET /servicos and GET /servicos/{idServico} (detail carries only
-- id/codigo/descricao; the list shape is the full record).
CREATE TABLE services (
    account_id            TEXT NOT NULL REFERENCES accounts(id),
    id                    INTEGER NOT NULL,
    nome                  TEXT,
    codigo                TEXT,
    codigo_lista_servicos TEXT,
    descricao             TEXT,
    descricao_complementar TEXT,
    nbs                   TEXT,
    observacoes           TEXT,
    preco_cents           INTEGER CHECK (preco_cents >= 0),
    situacao              TEXT,
    tipo_item_sped        TEXT,
    unidade               TEXT,
    is_stub               INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at             TEXT,
    deleted_at            TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- GET /crm/estagios.
CREATE TABLE crm_stages (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    descricao  TEXT,
    ordem      INTEGER,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id)
);
-- ---------------------------------------------------------------------------
-- Stage 2: quotes and quote templates, invoices, orders.
-- Invoices are created before orders so order invoice references enforce.
-- ---------------------------------------------------------------------------

-- GET /orcamentos/modelos. Same shape as GET /orcamentos/{id} plus
-- nomeModelo; both share the column layout documented on quotes.
CREATE TABLE quote_templates (
    account_id                                  TEXT NOT NULL REFERENCES accounts(id),
    id                                          INTEGER NOT NULL,
    nome_modelo                                 TEXT,
    numero_proposta                             TEXT,
    data                                        TEXT,
    data_proximo_contato                        TEXT,
    situacao                                    TEXT,
    contato_id                                  INTEGER,
    vendedor_id                                 INTEGER,
    lista_preco_id                              INTEGER,
    natureza_operacao_id                        INTEGER,
    transportador_id                            INTEGER,
    transportador_forma_envio_id                INTEGER,
    transportador_forma_frete_id                INTEGER,
    endereco_alternativo_bairro                 TEXT,
    endereco_alternativo_cep                   TEXT,
    endereco_alternativo_complemento            TEXT,
    endereco_alternativo_cpf_cnpj              TEXT,
    endereco_alternativo_endereco               TEXT,
    endereco_alternativo_endereco_nro           TEXT,
    endereco_alternativo_fone                  TEXT,
    endereco_alternativo_id_origem             INTEGER,
    endereco_alternativo_ie                    TEXT,
    endereco_alternativo_municipio              TEXT,
    endereco_alternativo_nome_destinatario      TEXT,
    endereco_alternativo_tipo                  TEXT,
    endereco_alternativo_tipo_pessoa            TEXT CHECK (endereco_alternativo_tipo_pessoa IN ('J', 'F', 'E', 'X')),
    endereco_alternativo_uf                    TEXT,
    condicoes_comerciais_tipo                  TEXT CHECK (condicoes_comerciais_tipo IN ('Nenhuma', 'Parcelas', 'Texto livre')),
    condicoes_comerciais_texto_livre           TEXT,
    condicoes_gerais_data_prevista_entrega     TEXT,
    condicoes_comerciais_parcelas_condicao     TEXT,
    condicoes_gerais_descricao_prazo_entrega   TEXT,
    condicoes_gerais_validade                 INTEGER,
    extras_desconto_cents                      INTEGER CHECK (extras_desconto_cents >= 0),
    extras_descricao                            TEXT,
    extras_frete_cents                         INTEGER CHECK (extras_frete_cents >= 0),
    extras_peso_bruto                          REAL,
    extras_peso_liq                            REAL,
    extras_total_cents                         INTEGER CHECK (extras_total_cents >= 0),
    valor_subtotal_cents                       INTEGER CHECK (valor_subtotal_cents >= 0),
    valor_total_cents                          INTEGER CHECK (valor_total_cents >= 0),
    introducao                                  TEXT,
    observacao                                  TEXT,
    assinatura_responsavel                     TEXT,
    assinatura_saudacao                         TEXT,
    is_stub                                     INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at                                   TEXT,
    deleted_at                                  TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, vendedor_id) REFERENCES sellers(account_id, id),
    FOREIGN KEY (account_id, lista_preco_id) REFERENCES price_lists(account_id, id),
    FOREIGN KEY (account_id, natureza_operacao_id) REFERENCES operation_natures(account_id, id),
    FOREIGN KEY (account_id, transportador_id) REFERENCES carriers(account_id, id),
    FOREIGN KEY (account_id, transportador_forma_envio_id) REFERENCES shipping_methods(account_id, id),
    FOREIGN KEY (account_id, transportador_forma_frete_id) REFERENCES freight_methods(account_id, id)
);
-- itens[] on a quote template (valorUnitario is documented as a string).
CREATE TABLE quote_template_items (
    account_id               TEXT NOT NULL,
    template_id              INTEGER NOT NULL,
    position                 INTEGER NOT NULL,
    product_id               INTEGER,
    quantidade               REAL,
    valor_unitario_cents     INTEGER CHECK (valor_unitario_cents >= 0),
    descr_complementar       TEXT,
    prazo_disponibilidade    INTEGER,
    PRIMARY KEY (account_id, template_id, position),
    FOREIGN KEY (account_id, template_id) REFERENCES quote_templates(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)
);
-- condicoesComerciais.parcelas.dias[] and .obs[] string arrays.
CREATE TABLE quote_template_payment_days (
    account_id  TEXT NOT NULL,
    template_id INTEGER NOT NULL,
    position    INTEGER NOT NULL,
    dia         TEXT,
    PRIMARY KEY (account_id, template_id, position),
    FOREIGN KEY (account_id, template_id) REFERENCES quote_templates(account_id, id) ON DELETE CASCADE
);
CREATE TABLE quote_template_payment_notes (
    account_id  TEXT NOT NULL,
    template_id INTEGER NOT NULL,
    position    INTEGER NOT NULL,
    obs         TEXT,
    PRIMARY KEY (account_id, template_id, position),
    FOREIGN KEY (account_id, template_id) REFERENCES quote_templates(account_id, id) ON DELETE CASCADE
);
-- GET /orcamentos (list) and GET /orcamentos/{idOrcamento} (detail adds
-- assinatura, condicoes, enderecoAlternativo, extras, itens, listaPreco,
-- naturezaOperacao, transportador, valores, vendedor). Column layout is
-- shared with quote_templates, minus nomeModelo on the detail payload.
CREATE TABLE quotes (
    account_id                                  TEXT NOT NULL REFERENCES accounts(id),
    id                                          INTEGER NOT NULL,
    nome_modelo                                 TEXT,
    numero_proposta                             TEXT,
    data                                        TEXT,
    data_proximo_contato                        TEXT,
    situacao                                    TEXT,
    contato_id                                  INTEGER,
    vendedor_id                                 INTEGER,
    lista_preco_id                              INTEGER,
    natureza_operacao_id                        INTEGER,
    transportador_id                            INTEGER,
    transportador_forma_envio_id                INTEGER,
    transportador_forma_frete_id                INTEGER,
    endereco_alternativo_bairro                 TEXT,
    endereco_alternativo_cep                   TEXT,
    endereco_alternativo_complemento            TEXT,
    endereco_alternativo_cpf_cnpj              TEXT,
    endereco_alternativo_endereco               TEXT,
    endereco_alternativo_endereco_nro           TEXT,
    endereco_alternativo_fone                  TEXT,
    endereco_alternativo_id_origem             INTEGER,
    endereco_alternativo_ie                    TEXT,
    endereco_alternativo_municipio              TEXT,
    endereco_alternativo_nome_destinatario      TEXT,
    endereco_alternativo_tipo                  TEXT,
    endereco_alternativo_tipo_pessoa            TEXT CHECK (endereco_alternativo_tipo_pessoa IN ('J', 'F', 'E', 'X')),
    endereco_alternativo_uf                    TEXT,
    condicoes_comerciais_tipo                  TEXT CHECK (condicoes_comerciais_tipo IN ('Nenhuma', 'Parcelas', 'Texto livre')),
    condicoes_comerciais_texto_livre           TEXT,
    condicoes_comerciais_parcelas_condicao     TEXT,
    condicoes_gerais_data_prevista_entrega     TEXT,
    condicoes_gerais_descricao_prazo_entrega   TEXT,
    condicoes_gerais_validade                 INTEGER,
    extras_desconto_cents                      INTEGER CHECK (extras_desconto_cents >= 0),
    extras_descricao                            TEXT,
    extras_frete_cents                         INTEGER CHECK (extras_frete_cents >= 0),
    extras_peso_bruto                          REAL,
    extras_peso_liq                            REAL,
    extras_total_cents                         INTEGER CHECK (extras_total_cents >= 0),
    valor_subtotal_cents                       INTEGER CHECK (valor_subtotal_cents >= 0),
    valor_total_cents                          INTEGER CHECK (valor_total_cents >= 0),
    introducao                                  TEXT,
    observacao                                  TEXT,
    assinatura_responsavel                     TEXT,
    assinatura_saudacao                         TEXT,
    is_stub                                     INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at                                   TEXT,
    deleted_at                                  TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, vendedor_id) REFERENCES sellers(account_id, id),
    FOREIGN KEY (account_id, lista_preco_id) REFERENCES price_lists(account_id, id),
    FOREIGN KEY (account_id, natureza_operacao_id) REFERENCES operation_natures(account_id, id),
    FOREIGN KEY (account_id, transportador_id) REFERENCES carriers(account_id, id),
    FOREIGN KEY (account_id, transportador_forma_envio_id) REFERENCES shipping_methods(account_id, id),
    FOREIGN KEY (account_id, transportador_forma_frete_id) REFERENCES freight_methods(account_id, id)
);
-- itens[] on a quote (valorUnitario is a number here).
CREATE TABLE quote_items (
    account_id            TEXT NOT NULL,
    quote_id              INTEGER NOT NULL,
    position              INTEGER NOT NULL,
    product_id            INTEGER,
    quantidade            REAL,
    valor_unitario_cents  INTEGER CHECK (valor_unitario_cents >= 0),
    descr_complementar    TEXT,
    prazo_disponibilidade INTEGER,
    PRIMARY KEY (account_id, quote_id, position),
    FOREIGN KEY (account_id, quote_id) REFERENCES quotes(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)
);
CREATE TABLE quote_payment_days (
    account_id TEXT NOT NULL,
    quote_id   INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    dia        TEXT,
    PRIMARY KEY (account_id, quote_id, position),
    FOREIGN KEY (account_id, quote_id) REFERENCES quotes(account_id, id) ON DELETE CASCADE
);
CREATE TABLE quote_payment_notes (
    account_id TEXT NOT NULL,
    quote_id   INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    obs        TEXT,
    PRIMARY KEY (account_id, quote_id, position),
    FOREIGN KEY (account_id, quote_id) REFERENCES quotes(account_id, id) ON DELETE CASCADE
);
-- GET /orcamentos/{idOrcamento}/marcadores (cor plus descricao, unlike the
-- other marker endpoints which carry descricao only).
CREATE TABLE quote_markers (
    account_id TEXT NOT NULL,
    quote_id   INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    descricao  TEXT,
    cor        TEXT,
    PRIMARY KEY (account_id, quote_id, position),
    FOREIGN KEY (account_id, quote_id) REFERENCES quotes(account_id, id) ON DELETE CASCADE
);
-- GET /notas (list already includes itens[]) and GET /notas/{idNota}
-- (detail adds impostos, parcelas, pagamentosIntegrados, marcadores and
-- totals). enderecoEntrega and the transportador object carry no id and
-- are inlined. GET /notas/{idNota}/itens/{idItem} adds per-item tax
-- breakdowns and fulfilment fields.
CREATE TABLE invoices (

    cliente_nome TEXT,
    cliente_codigo TEXT,
    cliente_fantasia TEXT,
    cliente_tipo_pessoa TEXT,
    cliente_cpf_cnpj TEXT,
    cliente_inscricao_estadual TEXT,
    cliente_rg TEXT,
    cliente_telefone TEXT,
    cliente_celular TEXT,
    cliente_email TEXT,
    cliente_endereco_endereco TEXT,
    cliente_endereco_numero TEXT,
    cliente_endereco_complemento TEXT,
    cliente_endereco_bairro TEXT,
    cliente_endereco_municipio TEXT,
    cliente_endereco_cep TEXT,
    cliente_endereco_uf TEXT,
    cliente_endereco_pais TEXT,
    vendedor_nome TEXT,
    account_id                        TEXT NOT NULL REFERENCES accounts(id),
    id                                INTEGER NOT NULL,
    link                              TEXT,
    numero                            TEXT,
    serie                             TEXT,
    tipo                              TEXT CHECK (tipo IN ('E', 'S')),
    situacao                          TEXT CHECK (situacao IN ('1','2','3','4','5','6','7','8','9','10')),
    finalidade                        TEXT CHECK (finalidade IN ('1','2','3','4','5','6','7','8','9','10')),
    regime_tributario                 INTEGER CHECK (regime_tributario IN (1, 2, 3, 4)),
    data_emissao                      TEXT,
    data_inclusao                     TEXT,
    data_prevista                     TEXT,
    cliente_id                        INTEGER,
    vendedor_id                       INTEGER,
    transportador_nome                TEXT,
    transportador_cpf_cnpj            TEXT,
    transportador_endereco            TEXT,
    transportador_ie                  TEXT,
    transportador_municipio           TEXT,
    transportador_uf                  TEXT,
    codigo_rastreamento               TEXT,
    url_rastreamento                  TEXT,
    frete_por_conta                   TEXT,
    forma_envio_id                    INTEGER,
    forma_frete_id                    INTEGER,
    forma_pagamento_id                INTEGER,
    meio_pagamento_id                 INTEGER,
    intermediador_id                  INTEGER,
    natureza_operacao_id              INTEGER,
    ecommerce_id                      INTEGER,
    ecommerce_nome                    TEXT,
    ecommerce_canal_venda             TEXT,
    ecommerce_numero_pedido_canal_venda TEXT,
    ecommerce_numero_pedido_ecommerce TEXT,
    endereco_entrega_bairro           TEXT,
    endereco_entrega_cep             TEXT,
    endereco_entrega_complemento      TEXT,
    endereco_entrega_cpf_cnpj        TEXT,
    endereco_entrega_endereco         TEXT,
    endereco_entrega_inscricao_estadual TEXT,
    endereco_entrega_municipio        TEXT,
    endereco_entrega_nome_destinatario TEXT,
    endereco_entrega_numero           TEXT,
    endereco_entrega_pais            TEXT,
    endereco_entrega_telefone         TEXT,
    endereco_entrega_tipo_pessoa      TEXT,
    endereco_entrega_uf              TEXT,
    condicao_pagamento                TEXT,
    base_icms_cents                   INTEGER CHECK (base_icms_cents >= 0),
    base_icms_st_cents                INTEGER CHECK (base_icms_st_cents >= 0),
    percentual_icms_partilha_destino  REAL,
    peso_bruto                        REAL,
    peso_liquido                      REAL,
    qtd_volumes                       INTEGER,
    chave_acesso                      TEXT,
    observacoes                       TEXT,
    origem_id                         TEXT,
    origem_tipo                       TEXT CHECK (origem_tipo IN ('pedido_compra', 'venda', 'notafiscal', 'ordemservico', 'cobranca', 'devolucao')),
    tipo_nota_credito                 TEXT,
    tipo_nota_debito                  TEXT,
    valor_cents                       INTEGER CHECK (valor_cents >= 0),
    valor_base_diferimento_cents      INTEGER CHECK (valor_base_diferimento_cents >= 0),
    valor_desconto_cents              INTEGER CHECK (valor_desconto_cents >= 0),
    valor_faturado_cents              INTEGER CHECK (valor_faturado_cents >= 0),
    valor_frete_cents                 INTEGER CHECK (valor_frete_cents >= 0),
    valor_ipi_devolvido_cents         INTEGER CHECK (valor_ipi_devolvido_cents >= 0),
    valor_icms_cents                  INTEGER CHECK (valor_icms_cents >= 0),
    valor_icms_st_cents               INTEGER CHECK (valor_icms_st_cents >= 0),
    valor_ipi_cents                   INTEGER CHECK (valor_ipi_cents >= 0),
    valor_issqn_cents                 INTEGER CHECK (valor_issqn_cents >= 0),
    valor_nota_com_impostos_cents     INTEGER CHECK (valor_nota_com_impostos_cents >= 0),
    valor_outras_cents                INTEGER CHECK (valor_outras_cents >= 0),
    valor_produtos_cents              INTEGER CHECK (valor_produtos_cents >= 0),
    valor_seguro_cents                INTEGER CHECK (valor_seguro_cents >= 0),
    valor_servicos_cents              INTEGER CHECK (valor_servicos_cents >= 0),
    valor_total_bci_bscbs_cents       INTEGER CHECK (valor_total_bci_bscbs_cents >= 0),
    valor_total_cbs_cents             INTEGER CHECK (valor_total_cbs_cents >= 0),
    valor_total_ibs_uf_cents          INTEGER CHECK (valor_total_ibs_uf_cents >= 0),
    valor_total_icms_fcp_destino_cents INTEGER CHECK (valor_total_icms_fcp_destino_cents >= 0),
    is_stub                           INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at                         TEXT,
    deleted_at                        TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, cliente_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, vendedor_id) REFERENCES sellers(account_id, id),
    FOREIGN KEY (account_id, forma_envio_id) REFERENCES shipping_methods(account_id, id),
    FOREIGN KEY (account_id, forma_frete_id) REFERENCES freight_methods(account_id, id),
    FOREIGN KEY (account_id, forma_pagamento_id) REFERENCES payment_methods(account_id, id),
    FOREIGN KEY (account_id, meio_pagamento_id) REFERENCES payment_means(account_id, id),
    FOREIGN KEY (account_id, intermediador_id) REFERENCES intermediaries(account_id, id),
    FOREIGN KEY (account_id, natureza_operacao_id) REFERENCES operation_natures(account_id, id),
    FOREIGN KEY (account_id, ecommerce_id) REFERENCES sales_channels(account_id, id)
);
-- Invoice items are positional because idItem is nullable.
CREATE TABLE invoice_items (
    account_id TEXT NOT NULL,
    invoice_id INTEGER NOT NULL,
    position INTEGER NOT NULL,
    item_id INTEGER,
    product_id INTEGER,
    codigo TEXT,
    descricao TEXT,
    cfop TEXT,
    natureza_operacao TEXT,
    ncm TEXT,
    unidade TEXT,
    quantidade REAL,
    valor_unitario_cents INTEGER CHECK (valor_unitario_cents >= 0),
    valor_total_cents INTEGER CHECK (valor_total_cents >= 0),
    PRIMARY KEY (account_id, invoice_id, position),
    FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)
);
CREATE UNIQUE INDEX invoice_items_remote_id ON invoice_items(account_id, invoice_id, item_id) WHERE item_id IS NOT NULL;
-- Independently fetched item details survive replacement of the parent item array.
CREATE TABLE invoice_item_details (
    account_id                        TEXT NOT NULL,
    invoice_id                        INTEGER NOT NULL,
    item_id INTEGER NOT NULL,
    codigo                            TEXT,
    descricao                         TEXT,
    cfop                              TEXT,
    natureza_operacao                 TEXT,
    ncm                               TEXT,
    unidade                           TEXT,
    quantidade                        REAL,
    valor_unitario_cents              INTEGER CHECK (valor_unitario_cents >= 0),
    valor_total_cents                 INTEGER CHECK (valor_total_cents >= 0),
    product_id                        INTEGER,
    tipo                              TEXT CHECK (tipo IN ('P', 'S')),
    peso_bruto                        REAL,
    peso_liq                          REAL,
    info_adicional                    TEXT,
    obs                               TEXT,
    origem                            TEXT,
    numero_pedido_compra              TEXT,
    numero_item_pedido_compra         INTEGER,
    gtin                              TEXT,
    gtin_embalagem                    TEXT,
    valor_frete_cents                 INTEGER CHECK (valor_frete_cents >= 0),
    valor_total_com_impostos_cents    INTEGER CHECK (valor_total_com_impostos_cents >= 0),
    cofins_valor_imposto_cents        INTEGER CHECK (cofins_valor_imposto_cents >= 0),
    pis_valor_imposto_cents           INTEGER CHECK (pis_valor_imposto_cents >= 0),
    ipi_valor_imposto_cents           INTEGER CHECK (ipi_valor_imposto_cents >= 0),
    icms_valor_imposto_cents          INTEGER CHECK (icms_valor_imposto_cents >= 0),
    simples_valor_imposto_cents       INTEGER CHECK (simples_valor_imposto_cents >= 0),
    ibscbsis_c_class_trib             TEXT,
    ibscbsis_cst                      TEXT,
    ibscbsis_valor_cbs_cents          INTEGER CHECK (ibscbsis_valor_cbs_cents >= 0),
    ibscbsis_valor_ibs_uf_cents       INTEGER CHECK (ibscbsis_valor_ibs_uf_cents >= 0),
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, invoice_id, item_id),
    FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)
);
-- parcelas[] on the invoice detail. idFormaPagamento and idMeioPagamento
-- are documented as strings (not integer ids), so they stay TEXT with no
-- foreign key; see docs/replica-schema.md.
CREATE TABLE invoice_installments (
    account_id           TEXT NOT NULL,
    invoice_id           INTEGER NOT NULL,
    position             INTEGER NOT NULL,
    data                 TEXT,
    dias                 INTEGER,
    valor_cents          INTEGER CHECK (valor_cents >= 0),
    observacoes          TEXT,
    forma_pagamento_ref  TEXT,
    meio_pagamento_ref   TEXT,
    PRIMARY KEY (account_id, invoice_id, position),
    FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE
);
-- pagamentosIntegrados[] on the invoice detail.
CREATE TABLE invoice_integrated_payments (
    account_id         TEXT NOT NULL,
    invoice_id         INTEGER NOT NULL,
    position           INTEGER NOT NULL,
    tipo_pagamento     INTEGER,
    codigo_bandeira    INTEGER,
    codigo_autorizacao TEXT,
    cnpj_intermediador TEXT,
    valor_cents        INTEGER CHECK (valor_cents >= 0),
    PRIMARY KEY (account_id, invoice_id, position),
    FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE
);
-- GET /notas/{idNota}/marcadores (ObterMarcadorResponseModel: descricao).
CREATE TABLE invoice_markers (
    account_id TEXT NOT NULL,
    invoice_id INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    descricao  TEXT,
    cor        TEXT,
    PRIMARY KEY (account_id, invoice_id, position),
    FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE
);
-- GET /pedidos (list) and GET /pedidos/{idPedido} (detail adds datas,
-- deposito, enderecoEntrega, intermediador, itens, listaPreco,
-- naturezaOperacao, notaFiscal, observacoes, pagamento, pagamentosIntegrados
-- and totals). notaFiscal nests NotaFiscalPedidoResponseModel.
CREATE TABLE orders (

    ecommerce_nome TEXT,
    ecommerce_canal_venda TEXT,
    vendedor_nome TEXT,
    transportador_nome TEXT,
    transportador_forma_envio_nome TEXT,
    transportador_forma_frete_nome TEXT,
    pagamento_forma_recebimento_nome TEXT,
    pagamento_meio_pagamento_nome TEXT,
    pagamento_categoria_descricao TEXT,
    cliente_nome TEXT,
    cliente_codigo TEXT,
    cliente_fantasia TEXT,
    cliente_tipo_pessoa TEXT,
    cliente_cpf_cnpj TEXT,
    cliente_inscricao_estadual TEXT,
    cliente_rg TEXT,
    cliente_telefone TEXT,
    cliente_celular TEXT,
    cliente_email TEXT,
    cliente_endereco_endereco TEXT,
    cliente_endereco_numero TEXT,
    cliente_endereco_complemento TEXT,
    cliente_endereco_bairro TEXT,
    cliente_endereco_municipio TEXT,
    cliente_endereco_cep TEXT,
    cliente_endereco_uf TEXT,
    cliente_endereco_pais TEXT,
    account_id                            TEXT NOT NULL REFERENCES accounts(id),
    id                                    INTEGER NOT NULL,
    numero_pedido                         INTEGER,
    situacao                              INTEGER CHECK (situacao IN (8, 0, 3, 4, 1, 7, 5, 6, 10, 2, 9)),
    origem_pedido                         INTEGER CHECK (origem_pedido IN (0, 1)),
    data                                  TEXT,
    data_entrega                          TEXT,
    data_envio                            TEXT,
    data_faturamento                      TEXT,
    data_prevista                         TEXT,
    data_criacao                          TEXT,
    cliente_id                            INTEGER,
    vendedor_id                           INTEGER,
    deposito_id                           INTEGER,
    ecommerce_id                          INTEGER,
    ecommerce_numero_pedido_canal_venda   TEXT,
    ecommerce_numero_pedido_ecommerce     TEXT,
    intermediador_id                      INTEGER,
    lista_preco_id                        INTEGER,
    natureza_operacao_id                  INTEGER,
    transportador_id                      INTEGER,
    transportador_codigo_rastreamento     TEXT,
    transportador_url_rastreamento        TEXT,
    transportador_frete_por_conta         TEXT CHECK (transportador_frete_por_conta IN ('R', 'D', 'T', '3', '4', 'S')),
    transportador_forma_envio_id          INTEGER,
    transportador_forma_frete_id          INTEGER,
    pagamento_condicao                    TEXT,
    pagamento_categoria_id                INTEGER,
    pagamento_forma_recebimento_id        INTEGER,
    pagamento_meio_pagamento_id           INTEGER,
    endereco_entrega_bairro               TEXT,
    endereco_entrega_cep                 TEXT,
    endereco_entrega_complemento          TEXT,
    endereco_entrega_cpf_cnpj            TEXT,
    endereco_entrega_endereco             TEXT,
    endereco_entrega_inscricao_estadual   TEXT,
    endereco_entrega_municipio            TEXT,
    endereco_entrega_nome_destinatario    TEXT,
    endereco_entrega_numero               TEXT,
    endereco_entrega_pais                TEXT,
    endereco_entrega_telefone             TEXT,
    endereco_entrega_tipo_pessoa          TEXT,
    endereco_entrega_uf                  TEXT,
    nota_id                               INTEGER,
    nota_numero                           TEXT,
    nota_serie                            TEXT,
    nota_chave_acesso                     TEXT,
    nota_data_emissao                     TEXT,
    nota_hora_emissao                     TEXT,
    nota_situacao                         TEXT CHECK (nota_situacao IN ('1','2','3','4','5','6','7','8','9','10')),
    nota_valor_cents                      INTEGER CHECK (nota_valor_cents >= 0),
    id_nota_fiscal                        INTEGER,
    numero_ordem_compra                   TEXT,
    observacoes                           TEXT,
    observacoes_internas                  TEXT,
    valor_desconto_cents                  INTEGER CHECK (valor_desconto_cents >= 0),
    valor_frete_cents                     INTEGER CHECK (valor_frete_cents >= 0),
    valor_frete_pago_empresa_cents        INTEGER CHECK (valor_frete_pago_empresa_cents >= 0),
    valor_outras_despesas_cents           INTEGER CHECK (valor_outras_despesas_cents >= 0),
    valor_total_pedido_cents              INTEGER CHECK (valor_total_pedido_cents >= 0),
    valor_total_produtos_cents            INTEGER CHECK (valor_total_produtos_cents >= 0),
    valor_text                            TEXT,
    is_stub                               INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at                             TEXT,
    deleted_at                            TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, cliente_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, vendedor_id) REFERENCES sellers(account_id, id),
    FOREIGN KEY (account_id, deposito_id) REFERENCES deposits(account_id, id),
    FOREIGN KEY (account_id, ecommerce_id) REFERENCES sales_channels(account_id, id),
    FOREIGN KEY (account_id, intermediador_id) REFERENCES intermediaries(account_id, id),
    FOREIGN KEY (account_id, lista_preco_id) REFERENCES price_lists(account_id, id),
    FOREIGN KEY (account_id, natureza_operacao_id) REFERENCES operation_natures(account_id, id),
    FOREIGN KEY (account_id, transportador_id) REFERENCES carriers(account_id, id),
    FOREIGN KEY (account_id, transportador_forma_envio_id) REFERENCES shipping_methods(account_id, id),
    FOREIGN KEY (account_id, transportador_forma_frete_id) REFERENCES freight_methods(account_id, id),
    FOREIGN KEY (account_id, pagamento_categoria_id) REFERENCES revenue_expense_categories(account_id, id),
    FOREIGN KEY (account_id, pagamento_forma_recebimento_id) REFERENCES receipt_methods(account_id, id),
    FOREIGN KEY (account_id, pagamento_meio_pagamento_id) REFERENCES payment_means(account_id, id),
    FOREIGN KEY (account_id, nota_id) REFERENCES invoices(account_id, id),
    FOREIGN KEY (account_id, id_nota_fiscal) REFERENCES invoices(account_id, id)
);CREATE INDEX orders_by_number ON orders(account_id, numero_pedido);

-- itens[] on the order detail.
CREATE TABLE order_items (

    produto_sku TEXT,
    produto_descricao TEXT,
    produto_tipo TEXT,
    account_id         TEXT NOT NULL,
    order_id           INTEGER NOT NULL,
    position           INTEGER NOT NULL,
    product_id         INTEGER,
    quantidade         REAL,
    valor_unitario_cents INTEGER CHECK (valor_unitario_cents >= 0),
    info_adicional     TEXT,
    PRIMARY KEY (account_id, order_id, position),
    FOREIGN KEY (account_id, order_id) REFERENCES orders(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)
);
-- pagamento.parcelas[] on the order detail, with per-installment
-- formaRecebimento, meioPagamento and transacao (external payment ids).
CREATE TABLE order_installments (

    forma_recebimento_nome TEXT,
    meio_pagamento_nome TEXT,
    account_id                 TEXT NOT NULL,
    order_id                   INTEGER NOT NULL,
    installment                INTEGER NOT NULL,
    data                       TEXT,
    dias                       INTEGER,
    valor_cents                INTEGER CHECK (valor_cents >= 0),
    observacoes                TEXT,
    forma_recebimento_id       INTEGER,
    meio_pagamento_id          INTEGER,
    transacao_id_externo       TEXT,
    transacao_id_pagamento_externo TEXT,
    PRIMARY KEY (account_id, order_id, installment),
    FOREIGN KEY (account_id, order_id) REFERENCES orders(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, forma_recebimento_id) REFERENCES receipt_methods(account_id, id),
    FOREIGN KEY (account_id, meio_pagamento_id) REFERENCES payment_means(account_id, id)
);
-- pagamentosIntegrados[] on the order detail.
CREATE TABLE order_integrated_payments (
    account_id         TEXT NOT NULL,
    order_id           INTEGER NOT NULL,
    position           INTEGER NOT NULL,
    tipo_pagamento     INTEGER,
    codigo_bandeira    INTEGER,
    codigo_autorizacao TEXT,
    cnpj_intermediador TEXT,
    valor_cents        INTEGER CHECK (valor_cents >= 0),
    PRIMARY KEY (account_id, order_id, position),
    FOREIGN KEY (account_id, order_id) REFERENCES orders(account_id, id) ON DELETE CASCADE
);
-- GET /pedidos/{idPedido}/marcadores (ObterMarcadorResponseModel: descricao).
CREATE TABLE order_markers (
    account_id TEXT NOT NULL,
    order_id   INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    descricao  TEXT,
    PRIMARY KEY (account_id, order_id, position),
    FOREIGN KEY (account_id, order_id) REFERENCES orders(account_id, id) ON DELETE CASCADE
);
-- GET /separacao (list) and GET /separacao/{idSeparacao} (detail adds
-- formaFrete, idUsuarioEmbalador, itens, objOrigem, situacaoCheckout,
-- situacaoOrigem and volumes). notaFiscal and venda nest id references.
CREATE TABLE separations (
    account_id          TEXT NOT NULL REFERENCES accounts(id),
    id                  INTEGER NOT NULL,
    data_criacao        TEXT,
    data_checkout       TEXT,
    data_emissao        TEXT,
    data_separacao      TEXT,
    situacao            INTEGER CHECK (situacao IN (1, 2, 3, 4)),
    situacao_checkout   INTEGER CHECK (situacao_checkout IN (1, 2)),
    situacao_origem     INTEGER,
    cliente_id          INTEGER,
    ecommerce_id        INTEGER,
    forma_envio_id      INTEGER,
    forma_frete         TEXT,
    nota_id             INTEGER,
    nota_numero         INTEGER,
    nota_data_emissao   TEXT,
    nota_situacao       INTEGER CHECK (nota_situacao IN (1, 2, 3, 4, 5, 6, 7, 8, 9, 10)),
    venda_id            INTEGER,
    venda_numero        INTEGER,
    venda_data          TEXT,
    venda_situacao      INTEGER CHECK (venda_situacao IN (8, 0, 3, 4, 1, 7, 5, 6, 10, 2, 9)),
    obj_origem          TEXT,
    obj_origem_vinc     TEXT,
    id_origem_vinc      INTEGER,
    usuario_embalador_id INTEGER,
    volumes             TEXT,
    is_stub             INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at           TEXT,
    deleted_at          TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, cliente_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, ecommerce_id) REFERENCES sales_channels(account_id, id),
    FOREIGN KEY (account_id, forma_envio_id) REFERENCES shipping_methods(account_id, id),
    FOREIGN KEY (account_id, nota_id) REFERENCES invoices(account_id, id),
    FOREIGN KEY (account_id, venda_id) REFERENCES orders(account_id, id),
    FOREIGN KEY (account_id, usuario_embalador_id) REFERENCES users(account_id, id)
);
-- itens[] on the separation detail.
CREATE TABLE separation_items (
    account_id     TEXT NOT NULL,
    separation_id  INTEGER NOT NULL,
    position       INTEGER NOT NULL,
    product_id     INTEGER,
    quantidade     REAL,
    info_adicional TEXT,
    localizacao    TEXT,
    unidade        TEXT,
    PRIMARY KEY (account_id, separation_id, position),
    FOREIGN KEY (account_id, separation_id) REFERENCES separations(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)
);
-- GET /expedicao (list, one row per agrupamento) and
-- GET /expedicao/{idAgrupamento} (adds expedicoes[]). formaEnvio nests
-- FormaEnvioResponseModel (id, nome).
CREATE TABLE shipment_groups (
    account_id      TEXT NOT NULL REFERENCES accounts(id),
    id              INTEGER NOT NULL,
    identificacao   TEXT,
    data            TEXT,
    forma_envio_id  INTEGER,
    quantidade_objetos INTEGER,
    is_stub         INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at       TEXT,
    deleted_at      TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, forma_envio_id) REFERENCES shipping_methods(account_id, id)
);
-- expedicoes[] on the shipment-group detail. logistica and volume are
-- id-less and inlined; destinatario, notaFiscal and venda nest references.
CREATE TABLE shipment_items (
    account_id                              TEXT NOT NULL,
    group_id                                INTEGER NOT NULL,
    expedition_id                           INTEGER NOT NULL,
    data                                    TEXT,
    data_emissao                            TEXT,
    situacao                                TEXT,
    tipo_objeto                             TEXT,
    id_objeto                               INTEGER,
    destinatario_id                         INTEGER,
    nota_id                                 INTEGER,
    venda_id                                INTEGER,
    logistica_codigo_rastreio               TEXT,
    logistica_url_rastreio                  TEXT,
    logistica_valor_declarado_cents         INTEGER CHECK (logistica_valor_declarado_cents >= 0),
    logistica_possui_aviso_recebimento      INTEGER CHECK (logistica_possui_aviso_recebimento IN (0, 1)),
    logistica_possui_valor_declarado        INTEGER CHECK (logistica_possui_valor_declarado IN (0, 1)),
    logistica_transportador_id              INTEGER,
    logistica_forma_frete_id                INTEGER,
    volume_altura                           REAL,
    volume_comprimento                      REAL,
    volume_diametro                         REAL,
    volume_largura                          REAL,
    volume_peso_bruto                       REAL,
    volume_quantidade_volumes               INTEGER,
    volume_embalagem_id                     INTEGER,
    volume_embalagem_tipo                   INTEGER CHECK (volume_embalagem_tipo IN (0, 1, 2, 3)),
    volume_embalagem_descricao              TEXT,
    PRIMARY KEY (account_id, group_id, expedition_id),
    FOREIGN KEY (account_id, group_id) REFERENCES shipment_groups(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, destinatario_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, nota_id) REFERENCES invoices(account_id, id),
    FOREIGN KEY (account_id, venda_id) REFERENCES orders(account_id, id),
    FOREIGN KEY (account_id, logistica_transportador_id) REFERENCES carriers(account_id, id),
    FOREIGN KEY (account_id, logistica_forma_frete_id) REFERENCES freight_methods(account_id, id)
);
-- Label URLs returned by the shipment group and shipment label endpoints.
CREATE TABLE shipment_group_labels (
    account_id TEXT NOT NULL,
    shipment_group_id INTEGER NOT NULL,
    position INTEGER NOT NULL,
    url TEXT,
    PRIMARY KEY (account_id, shipment_group_id, position),
    FOREIGN KEY (account_id, shipment_group_id) REFERENCES shipment_groups(account_id, id) ON DELETE CASCADE
);
CREATE TABLE shipment_labels (
    account_id TEXT NOT NULL,
    shipment_group_id INTEGER NOT NULL,
    shipment_id INTEGER NOT NULL,
    position INTEGER NOT NULL,
    url TEXT,
    PRIMARY KEY (account_id, shipment_group_id, shipment_id, position),
    FOREIGN KEY (account_id, shipment_group_id) REFERENCES shipment_groups(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, shipment_group_id, shipment_id) REFERENCES shipment_items(account_id, group_id, expedition_id) ON DELETE CASCADE
);
-- GET /crm/assuntos (list) and GET /crm/assuntos/{idAssunto} (detail adds
-- acoesRecentes and anotacoesRecentes, covered by crm_actions/notes).
-- cliente, estagio and proximaAcao are id-carrying nested objects and map
-- to references plus display columns.
CREATE TABLE crm_cases (
    account_id                  TEXT NOT NULL REFERENCES accounts(id),
    id                          INTEGER NOT NULL,
    assunto                     TEXT,
    data                        TEXT,
    data_atualizacao            TEXT,
    arquivado                   INTEGER CHECK (arquivado IN (0, 1)),
    estrela                     INTEGER CHECK (estrela IN (0, 1)),
    cliente_id                  INTEGER,
    cliente_nome                TEXT,
    cliente_codigo              TEXT,
    cliente_cpf_cnpj            TEXT,
    cliente_email               TEXT,
    cliente_telefone            TEXT,
    cliente_celular             TEXT,
    cliente_fantasia            TEXT,
    cliente_rg                  TEXT,
    cliente_inscricao_estadual  TEXT,
    cliente_status_crm          TEXT CHECK (cliente_status_crm IN ('L', 'P', 'C', 'I')),
    cliente_tipo_pessoa         TEXT CHECK (cliente_tipo_pessoa IN ('J', 'F', 'E', 'X')),
    cliente_endereco_logradouro TEXT,
    cliente_endereco_numero     TEXT,
    cliente_endereco_complemento TEXT,
    cliente_endereco_bairro     TEXT,
    cliente_endereco_municipio  TEXT,
    cliente_endereco_uf         TEXT,
    cliente_endereco_cep        TEXT,
    cliente_endereco_pais       TEXT,
    cliente_pessoa_nome         TEXT,
    cliente_pessoa_email        TEXT,
    cliente_pessoa_telefone     TEXT,
    cliente_pessoa_ramal        TEXT,
    cliente_pessoa_departamento TEXT,
    estagio_id                  INTEGER,
    proxima_acao_descricao      TEXT,
    proxima_acao_data           TEXT,
    proxima_acao_tipo           TEXT CHECK (proxima_acao_tipo IN ('D', 'Q', 'E', 'N')),
    total_acoes                 INTEGER,
    total_anotacoes             INTEGER,
    is_stub                     INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at                   TEXT,
    deleted_at                  TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, cliente_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, estagio_id) REFERENCES crm_stages(account_id, id)
);
-- GET /crm/assuntos/{idAssunto}/acoes (each row has its own id; usuario
-- and responsavel reference users).
CREATE TABLE crm_actions (
    account_id       TEXT NOT NULL,
    case_id          INTEGER NOT NULL,
    action_id        INTEGER NOT NULL,
    contact_id       INTEGER,
    descricao        TEXT,
    data             TEXT,
    data_criacao     TEXT,
    data_concluida   TEXT,
    acao_concluida   INTEGER CHECK (acao_concluida IN (0, 1)),
    tipo_data        TEXT CHECK (tipo_data IN ('D', 'Q', 'E', 'N')),
    usuario_id       INTEGER,
    responsavel_id   INTEGER,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, case_id, action_id),
    FOREIGN KEY (account_id, case_id) REFERENCES crm_cases(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, contact_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, usuario_id) REFERENCES users(account_id, id),
    FOREIGN KEY (account_id, responsavel_id) REFERENCES users(account_id, id)
);
-- GET /crm/assuntos/{idAssunto}/anotacoes (each row has its own id).
CREATE TABLE crm_notes (
    account_id TEXT NOT NULL,
    case_id    INTEGER NOT NULL,
    note_id    INTEGER NOT NULL,
    anotacao   TEXT,
    data       TEXT,
    usuario_id INTEGER,
    PRIMARY KEY (account_id, case_id, note_id),
    FOREIGN KEY (account_id, case_id) REFERENCES crm_cases(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, usuario_id) REFERENCES users(account_id, id)
);
-- GET /crm/assuntos/{idAssunto}/marcadores (descricao plus cor).
CREATE TABLE crm_case_markers (
    account_id TEXT NOT NULL,
    case_id    INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    descricao  TEXT,
    cor        TEXT,
    PRIMARY KEY (account_id, case_id, position),
    FOREIGN KEY (account_id, case_id) REFERENCES crm_cases(account_id, id) ON DELETE CASCADE
);
-- ---------------------------------------------------------------------------
-- Stage 3: finance and purchasing.
-- ---------------------------------------------------------------------------

-- GET /contas-pagar (list) and GET /contas-pagar/{idContaPagar} (detail
-- adds categoria, contato, datas, formaPagamento, juros, multa, ocorrencia,
-- parcelas and valorPago). The list nests cliente and the detail nests
-- contato; both are the same contact reference. The list/detail
-- marcadores field is undocumented, so markers come only from the
-- dedicated marcadores endpoints.
CREATE TABLE payables (
    account_id             TEXT NOT NULL REFERENCES accounts(id),
    id                     INTEGER NOT NULL,
    data                   TEXT,
    data_vencimento        TEXT,
    data_competencia       TEXT,
    data_liquidacao        TEXT,
    historico              TEXT,
    numero_documento       TEXT,
    serie_documento        TEXT,
    valor_cents            INTEGER CHECK (valor_cents >= 0),
    saldo_cents            INTEGER CHECK (saldo_cents >= 0),
    juros_cents            INTEGER CHECK (juros_cents >= 0),
    multa_cents            INTEGER CHECK (multa_cents >= 0),
    valor_pago_cents       INTEGER CHECK (valor_pago_cents >= 0),
    situacao               TEXT CHECK (situacao IN ('aberto', 'cancelada', 'pago', 'parcial', 'prevista', 'atrasadas', 'emissao')),
    dia_vencimento         INTEGER,
    dia_semana_vencimento  INTEGER CHECK (dia_semana_vencimento IN (0, 1, 2, 3, 4, 5, 6)),
    ocorrencia             TEXT CHECK (ocorrencia IN ('U', 'W', 'Q', 'M', 'T', 'S', 'A', 'P')),
    quantidade_parcelas    INTEGER,
    contato_id             INTEGER,
    categoria_id           INTEGER,
    forma_pagamento_id     INTEGER,
    is_stub                INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at              TEXT,
    deleted_at             TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id),
    FOREIGN KEY (account_id, forma_pagamento_id) REFERENCES payment_methods(account_id, id)
);
-- GET /contas-pagar/{idContaPagar}/recebimentos (idConta is documented
-- as a string, so it stays TEXT with no foreign key).
CREATE TABLE payable_receipts (
    account_id        TEXT NOT NULL,
    payable_id        INTEGER NOT NULL,
    receipt_id        INTEGER NOT NULL,
    data              TEXT,
    id_conta          TEXT,
    tipo              INTEGER,
    valor_pago_cents  INTEGER CHECK (valor_pago_cents >= 0),
    valor_acrescimo_cents INTEGER CHECK (valor_acrescimo_cents >= 0),
    valor_desconto_cents INTEGER CHECK (valor_desconto_cents >= 0),
    valor_juro_cents  INTEGER CHECK (valor_juro_cents >= 0),
    valor_taxa_cents  INTEGER CHECK (valor_taxa_cents >= 0),
    PRIMARY KEY (account_id, payable_id, receipt_id),
    FOREIGN KEY (account_id, payable_id) REFERENCES payables(account_id, id) ON DELETE CASCADE
);
-- GET /contas-pagar/{idContaPagar}/marcadores.
CREATE TABLE payable_markers (
    account_id TEXT NOT NULL,
    payable_id INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    descricao  TEXT,
    PRIMARY KEY (account_id, payable_id, position),
    FOREIGN KEY (account_id, payable_id) REFERENCES payables(account_id, id) ON DELETE CASCADE
);
-- GET /contas-receber (list) and GET /contas-receber/{idContaReceber}.
-- Same layout as payables plus numeroBanco, quantidadeParcelasAntecipadas,
-- taxa and linkBoleto, and formaRecebimento instead of formaPagamento.
CREATE TABLE receivables (
    account_id             TEXT NOT NULL REFERENCES accounts(id),
    id                     INTEGER NOT NULL,
    data                   TEXT,
    data_vencimento        TEXT,
    data_competencia       TEXT,
    data_liquidacao        TEXT,
    data_atualizacao       TEXT,
    historico              TEXT,
    numero_documento       TEXT,
    serie_documento        TEXT,
    numero_banco           TEXT,
    valor_cents            INTEGER CHECK (valor_cents >= 0),
    saldo_cents            INTEGER CHECK (saldo_cents >= 0),
    juros_cents            INTEGER CHECK (juros_cents >= 0),
    multa_cents            INTEGER CHECK (multa_cents >= 0),
    valor_pago_cents       INTEGER CHECK (valor_pago_cents >= 0),
    taxa_cents             INTEGER CHECK (taxa_cents >= 0),
    situacao               TEXT CHECK (situacao IN ('aberto', 'cancelada', 'pago', 'parcial', 'prevista', 'atrasadas', 'emissao')),
    dia_vencimento         INTEGER,
    dia_semana_vencimento  INTEGER CHECK (dia_semana_vencimento IN (0, 1, 2, 3, 4, 5, 6)),
    ocorrencia             TEXT CHECK (ocorrencia IN ('U', 'W', 'Q', 'M', 'T', 'S', 'A', 'P')),
    quantidade_parcelas    INTEGER,
    quantidade_parcelas_antecipadas INTEGER,
    link_boleto            TEXT,
    contato_id             INTEGER,
    categoria_id           INTEGER,
    forma_recebimento_id   INTEGER,
    is_stub                INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at              TEXT,
    deleted_at             TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id),
    FOREIGN KEY (account_id, forma_recebimento_id) REFERENCES receipt_methods(account_id, id)
);
-- GET /contas-receber/{idContaReceber}/recebimentos.
CREATE TABLE receivable_receipts (
    account_id        TEXT NOT NULL,
    receivable_id     INTEGER NOT NULL,
    receipt_id        INTEGER NOT NULL,
    data              TEXT,
    id_conta          TEXT,
    tipo              INTEGER,
    valor_pago_cents  INTEGER CHECK (valor_pago_cents >= 0),
    valor_acrescimo_cents INTEGER CHECK (valor_acrescimo_cents >= 0),
    valor_desconto_cents INTEGER CHECK (valor_desconto_cents >= 0),
    valor_juro_cents  INTEGER CHECK (valor_juro_cents >= 0),
    valor_taxa_cents  INTEGER CHECK (valor_taxa_cents >= 0),
    PRIMARY KEY (account_id, receivable_id, receipt_id),
    FOREIGN KEY (account_id, receivable_id) REFERENCES receivables(account_id, id) ON DELETE CASCADE
);
-- GET /contas-receber/{idContaReceber}/marcadores.
CREATE TABLE receivable_markers (
    account_id    TEXT NOT NULL,
    receivable_id INTEGER NOT NULL,
    position      INTEGER NOT NULL,
    descricao     TEXT,
    PRIMARY KEY (account_id, receivable_id, position),
    FOREIGN KEY (account_id, receivable_id) REFERENCES receivables(account_id, id) ON DELETE CASCADE
);
-- GET /caixa (list) and GET /caixa/{idLancamento} (detail adds anexos,
-- categoria and marcadores). tipo documents D (saida), C (entrada) and
-- S (saldo).
CREATE TABLE cash_entries (
    account_id   TEXT NOT NULL REFERENCES accounts(id),
    id           INTEGER NOT NULL,
    data         TEXT,
    data_competencia TEXT,
    historico    TEXT,
    tipo         TEXT CHECK (tipo IN ('D', 'C', 'S')),
    valor_cents  INTEGER CHECK (valor_cents >= 0),
    conta_id     INTEGER,
    contato_id   INTEGER,
    categoria_id INTEGER,
    is_stub      INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at    TEXT,
    deleted_at   TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, conta_id) REFERENCES financial_accounts(account_id, id),
    FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id)
);
-- anexos[] on the cash-entry detail.
CREATE TABLE cash_attachments (
    account_id    TEXT NOT NULL,
    entry_id      INTEGER NOT NULL,
    attachment_id INTEGER NOT NULL,
    externo       INTEGER CHECK (externo IN (0, 1)),
    url           TEXT,
    PRIMARY KEY (account_id, entry_id, attachment_id),
    FOREIGN KEY (account_id, entry_id) REFERENCES cash_entries(account_id, id) ON DELETE CASCADE
);
-- marcadores[] on the cash-entry detail.
CREATE TABLE cash_markers (
    account_id TEXT NOT NULL,
    entry_id   INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    descricao  TEXT,
    PRIMARY KEY (account_id, entry_id, position),
    FOREIGN KEY (account_id, entry_id) REFERENCES cash_entries(account_id, id) ON DELETE CASCADE
);
-- GET /extratos-bancarios (list) and GET /extratos-bancarios/{idExtrato}.
CREATE TABLE bank_statements (
    account_id              TEXT NOT NULL REFERENCES accounts(id),
    id                      INTEGER NOT NULL,
    data                    TEXT,
    arquivo                 TEXT,
    conta_id                INTEGER,
    total_lancamentos       INTEGER,
    total_lancamentos_conciliados INTEGER,
    is_stub                 INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at               TEXT,
    deleted_at              TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, conta_id) REFERENCES financial_accounts(account_id, id)
);
-- movimentacoes[] on the statement detail. valor is always positive; tipo
-- carries the sign. lancamentoCaixa carries only the reconciled entry id.
CREATE TABLE statement_movements (
    account_id         TEXT NOT NULL,
    statement_id       INTEGER NOT NULL,
    movement_id        INTEGER NOT NULL,
    data               TEXT,
    historico          TEXT,
    tipo               TEXT CHECK (tipo IN ('D', 'C', 'S')),
    valor_cents        INTEGER CHECK (valor_cents >= 0),
    situacao           INTEGER CHECK (situacao IN (0, 1, 2, 3)),
    contato_id         INTEGER,
    categoria_id       INTEGER,
    lancamento_caixa_id INTEGER,
    PRIMARY KEY (account_id, statement_id, movement_id),
    FOREIGN KEY (account_id, statement_id) REFERENCES bank_statements(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id),
    FOREIGN KEY (account_id, lancamento_caixa_id) REFERENCES cash_entries(account_id, id)
);
-- GET /ordem-compra (list already includes itens[]) and
-- GET /ordem-compra/{idOrdemCompra} (detail adds numeroPedido and
-- parcelas[]). categoria nests CategoriaResponseModel (id, nome,
-- caminhoCompleto). desconto is documented as a string. The notaFiscal
-- object references a purchase invoice that may never appear in /notas,
-- so its id stays an unenforced INTEGER.
-- Accounting accounts referenced as contaContabil (ContaContabilModel carries
-- id only) on purchase-order installments. No list endpoint and no name in
-- the schema, so rows start as stubs; confirm live which endpoint, if any,
-- names them.
CREATE TABLE accounting_accounts (
    account_id TEXT NOT NULL REFERENCES accounts(id),
    id         INTEGER NOT NULL,
    descricao  TEXT,
    is_stub    INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at  TEXT,
    deleted_at TEXT,
    PRIMARY KEY (account_id, id)
);

-- GET /ordem-compra (list already includes itens[]) and
-- GET /ordem-compra/{idOrdemCompra} (detail adds numeroPedido and
-- parcelas[]). desconto and notaFiscal.valor arrive as strings and stay
-- TEXT. categoria nests CategoriaResponseModel. The purchase invoice object
-- references a purchase invoice that may never appear in /notas, so its id
-- stays an unenforced INTEGER.
CREATE TABLE purchase_order (

    categoria_nome TEXT,
    categoria_caminho_completo TEXT,
    contato_nome TEXT,
    contato_codigo TEXT,
    contato_fantasia TEXT,
    contato_tipo_pessoa TEXT,
    contato_cpf_cnpj TEXT,
    contato_inscricao_estadual TEXT,
    contato_rg TEXT,
    contato_telefone TEXT,
    contato_celular TEXT,
    contato_email TEXT,
    contato_endereco_endereco TEXT,
    contato_endereco_numero TEXT,
    contato_endereco_complemento TEXT,
    contato_endereco_bairro TEXT,
    contato_endereco_municipio TEXT,
    contato_endereco_cep TEXT,
    contato_endereco_uf TEXT,
    contato_endereco_pais TEXT,
    account_id           TEXT NOT NULL REFERENCES accounts(id),
    id                   INTEGER NOT NULL,
    order_number         TEXT,
    numero_pedido        TEXT,
    order_date           TEXT,
    expected_date        TEXT,
    situacao             TEXT CHECK (situacao IN ('0', '1', '2', '3')),
    supplier_contact_id  INTEGER,
    category_id          INTEGER,
    freight_cents        INTEGER CHECK (freight_cents >= 0),
    pv_frete_cents       INTEGER CHECK (pv_frete_cents >= 0),
    freight_paid_by      TEXT CHECK (freight_paid_by IN ('R', 'D', 'T', '3', '4', 'S')),
    discount_text        TEXT,
    products_total_cents INTEGER CHECK (products_total_cents >= 0),
    order_total_cents    INTEGER CHECK (order_total_cents >= 0),
    observacoes          TEXT,
    observacoes_internas TEXT,
    invoice_id           INTEGER,
    invoice_number       TEXT,
    invoice_nature       TEXT,
    invoice_date         TEXT,
    invoice_total_cents  INTEGER CHECK (invoice_total_cents >= 0),
    is_stub              INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at            TEXT,
    deleted_at           TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, supplier_contact_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, category_id) REFERENCES categories(account_id, id)
);
-- itens[] on the purchase order.
-- itens[] on the purchase order. The item schema carries no id, so the key
-- is the position; confirm live.
CREATE TABLE purchase_order_item (

    produto_sku TEXT,
    produto_descricao TEXT,
    account_id        TEXT NOT NULL,
    purchase_order_id INTEGER NOT NULL,
    position          INTEGER NOT NULL,
    product_id        INTEGER,
    produto_tipo      TEXT CHECK (produto_tipo IN ('P', 'S')),
    quantity          REAL,
    unit_price_cents  INTEGER CHECK (unit_price_cents >= 0),
    ipi_cents         INTEGER CHECK (ipi_cents >= 0),
    gtin              TEXT,
    PRIMARY KEY (account_id, purchase_order_id, position),
    FOREIGN KEY (account_id, purchase_order_id) REFERENCES purchase_order(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)
);
-- parcelas[] on the purchase-order detail. meioPagamento is an integer
-- code enum; contaContabil carries only an id with no registry behind it.
-- parcelas[] on the purchase-order detail, keyed by numero (confirm live;
-- the payload also carries id, kept as a plain column). meioPagamento is an
-- integer code enum; contaContabil references accounting_accounts.
CREATE TABLE purchase_order_installment (
    account_id            TEXT NOT NULL,
    purchase_order_id     INTEGER NOT NULL,
    number                INTEGER NOT NULL,
    installment_id        INTEGER,
    due_date              TEXT,
    days                  INTEGER,
    amount_cents          INTEGER CHECK (amount_cents >= 0),
    notes                 TEXT,
    payment_method        TEXT CHECK (payment_method IN ('1','2','3','4','5','10','11','12','13','14','15','16','17','18','19','20','90','99')),
    accounting_account_id INTEGER,
    PRIMARY KEY (account_id, purchase_order_id, number),
    FOREIGN KEY (account_id, purchase_order_id) REFERENCES purchase_order(account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, accounting_account_id) REFERENCES accounting_accounts(account_id, id)
);
-- GET /ordem-compra/{idOrdemCompra}/marcadores.
CREATE TABLE purchase_order_markers (
    account_id TEXT NOT NULL,
    order_id   INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    descricao  TEXT,
    PRIMARY KEY (account_id, order_id, position),
    FOREIGN KEY (account_id, order_id) REFERENCES purchase_order(account_id, id) ON DELETE CASCADE
);
-- GET /ordem-servico (list) and GET /ordem-servico/{idOrdemServico}.
-- The GET detail carries no service-item or parts arrays (those exist
-- only on the write models, which the replica never maps), and money
-- totals plus desconto arrive as strings, so they stay TEXT. The detail
-- nests contato and vendedor, both as contact records.
CREATE TABLE service_orders (
    account_id              TEXT NOT NULL REFERENCES accounts(id),
    id                      INTEGER NOT NULL,
    numero_ordem_servico    TEXT,
    data                    TEXT,
    data_prevista           TEXT,
    data_conclusao          TEXT,
    situacao                TEXT CHECK (situacao IN ('4', '3', '0', '2', '1', '5', '6', '7')),
    contato_id              INTEGER,
    vendedor_id             INTEGER,
    categoria_id            INTEGER,
    forma_recebimento_id    INTEGER,
    id_forma                INTEGER,
    deposito_id             INTEGER,
    lista_preco_id          INTEGER,
    id_conta_contabil       INTEGER,
    id_local_prestacao      TEXT,
    desconto                TEXT,
    total_ordem_servico     TEXT,
    total_pecas             TEXT,
    total_servicos          TEXT,
    alq_comissao            REAL,
    vlr_comissao_cents      INTEGER CHECK (vlr_comissao_cents >= 0),
    tecnico                 TEXT,
    orcado                  INTEGER CHECK (orcado IN (0, 1)),
    orcar                   INTEGER CHECK (orcar IN (0, 1)),
    equipamento             TEXT,
    equipamento_serie       TEXT,
    descricao_problema      TEXT,
    observacoes             TEXT,
    observacoes_internas    TEXT,
    observacoes_servico     TEXT,
    is_stub                 INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at               TEXT,
    deleted_at              TEXT,
    detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail')),
    detail_synced_at TEXT,
    list_seen_at TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, vendedor_id) REFERENCES contacts(account_id, id),
    FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id),
    FOREIGN KEY (account_id, forma_recebimento_id) REFERENCES receipt_methods(account_id, id),
    FOREIGN KEY (account_id, deposito_id) REFERENCES deposits(account_id, id),
    FOREIGN KEY (account_id, lista_preco_id) REFERENCES price_lists(account_id, id)
);
-- GET /ordem-servico/{idOrdemServico}/marcadores.
CREATE TABLE service_order_markers (
    account_id TEXT NOT NULL,
    order_id   INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    descricao  TEXT,
    PRIMARY KEY (account_id, order_id, position),
    FOREIGN KEY (account_id, order_id) REFERENCES service_orders(account_id, id) ON DELETE CASCADE
);
-- ---------------------------------------------------------------------------
-- Stage 4: per-record logs and account info.
-- ---------------------------------------------------------------------------

-- GET /produtos/{idProduto}/logs-alteracao. The GET response documents
-- only pagination; the row shape below is the best-effort mapping of the
-- LogAlteracaoProdutoResponseModel component (acao, dataHora,
-- descricaoOrigem, id, nomeUsuario, origem). See docs/replica-schema.md.
CREATE TABLE product_change_logs (
    account_id       TEXT NOT NULL,
    product_id       INTEGER NOT NULL,
    log_id           INTEGER NOT NULL,
    acao             TEXT,
    data_hora        TEXT,
    descricao_origem TEXT,
    origem           TEXT,
    nome_usuario     TEXT,
    PRIMARY KEY (account_id, product_id, log_id),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE
);
-- GET /estoque/{idProduto}/logs-movimentacao. Same pagination-only
-- caveat; the row shape is the LogMovimentacaoEstoqueResponseModel
-- component (data, id, idDeposito, idOrigem, idProduto, objOrigem,
-- observacao, origem, origemDescricao, preco, quantidade, tipo, usuario).
-- GET /estoque/{idProduto}/logs-movimentacao. One row per Olist movement
-- (the event history); quantity is always positive and movement_type gives
-- the direction. No FK trails the origin document: objOrigem values are not
-- documented in the schema (live check), so origin_document_type/id stay
-- unlinked until the values are mapped.
CREATE TABLE stock_movement (
    account_id           TEXT NOT NULL REFERENCES accounts(id),
    id                   INTEGER NOT NULL,
    product_id           INTEGER NOT NULL,
    deposit_id           INTEGER,
    movement_type        TEXT CHECK (movement_type IN ('E', 'S', 'B')),
    quantity             REAL CHECK (quantity > 0),
    unit_cost_cents      INTEGER CHECK (unit_cost_cents >= 0),
    occurred_at          TEXT,
    origin_code          TEXT,
    origin_label         TEXT,
    origin_document_type TEXT,
    origin_document_id   INTEGER,
    note                 TEXT,
    user_name            TEXT,
    is_stub              INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1)),
    synced_at            TEXT,
    deleted_at           TEXT,
    PRIMARY KEY (account_id, id),
    FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id),
    FOREIGN KEY (account_id, deposit_id) REFERENCES deposits(account_id, id)
);
CREATE INDEX stock_movement_by_product_time ON stock_movement(account_id, product_id, occurred_at);
CREATE INDEX stock_movement_by_origin ON stock_movement(account_id, origin_document_type, origin_document_id);
-- GET /info. A single object per account with no id of its own, so the
-- primary key is account_id alone (the one deliberate exception to the
-- (account_id, id) rule). enderecoEmpresa is id-less and inlined.
CREATE TABLE account_info (
    account_id               TEXT PRIMARY KEY REFERENCES accounts(id),
    cpf_cnpj                 TEXT,
    email                    TEXT,
    razao_social             TEXT,
    fantasia                 TEXT,
    fone                     TEXT,
    inscricao_estadual       TEXT,
    regime_tributario        INTEGER CHECK (regime_tributario IN (1, 2, 3, 4)),
    endereco_empresa_logradouro TEXT,
    endereco_empresa_numero  TEXT,
    endereco_empresa_complemento TEXT,
    endereco_empresa_bairro  TEXT,
    endereco_empresa_municipio TEXT,
    endereco_empresa_uf      TEXT,
    endereco_empresa_cep     TEXT,
    endereco_empresa_pais    TEXT,
    synced_at                TEXT
);
-- ---------------------------------------------------------------------------
-- Sync log and progress (docs/replica-design.md "Sync log and progress").
-- Backed by the database so the admin dashboard and the CLI read the
-- same facts. These two tables are keyed by endpoint name, not by Olist
-- integer id, so they do not carry the entity-table (account_id, id)
-- key or stub columns.
-- ---------------------------------------------------------------------------

-- One row per account and endpoint: what is done and what is left.
CREATE TABLE sync_progress (
    account_id     TEXT NOT NULL REFERENCES accounts(id),
    endpoint       TEXT NOT NULL,
    stage          INTEGER,
    state          TEXT NOT NULL CHECK (state IN ('pending', 'running', 'paused', 'done', 'error')),
    expected_total INTEGER,
    rows_done      INTEGER NOT NULL DEFAULT 0,
    stubs_pending  INTEGER NOT NULL DEFAULT 0,
    -- Remote update time for the next filter, after subtracting overlap.
    watermark TEXT,
    pass_started_at TEXT,
    full_completed INTEGER NOT NULL DEFAULT 0,
    pass_rejected INTEGER NOT NULL DEFAULT 0,
    last_success_at TEXT,
    last_error     TEXT,
    next_attempt_at TEXT,
    updated_at     TEXT,
    PRIMARY KEY (account_id, endpoint)
);
-- Append-only event log: one row per batch or state change. Counts and
-- error text only; never secrets or personal data.
CREATE TABLE sync_event (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id     TEXT REFERENCES accounts(id),
    endpoint       TEXT,
    kind           TEXT,
    fetched        INTEGER,
    written        INTEGER,
    stubbed        INTEGER,
    rejected       INTEGER,
    requests       INTEGER,
    rate_remaining INTEGER,
    duration_ms    INTEGER,
    message        TEXT,
    created_at     TEXT
);CREATE INDEX sync_event_by_account_time ON sync_event(account_id, created_at);
