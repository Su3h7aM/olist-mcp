# Replica schema

The replica database is created by `migrations/003_replica.sql`. `internal/replica/schema.go` embeds a copy of that file (`003_replica.sql` in the same package) and `Apply` runs it in one transaction. `TableNames` lists every table below, in this order. The migration creates `accounts` itself. There is no JSON payload column. `list_records` reads only `produtos`, `contatos` and `pedidos` (`internal/replicaread`). The other detail resources are not readable from the replica yet. `get_record` serves them with a live fetch and save.

Conventions taken from the migration and from `ParseTimestamp` in `internal/replica/schema.go`:

- Entity tables use `PRIMARY KEY (account_id, id)`.
- `account_info` is the exception: its primary key is `account_id` alone.
- `sync_progress` and `sync_event` are keyed by endpoint, not by an Olist id, and they have no stub columns.
- A foreign key is composite `(account_id, ref)`. A NULL member skips the check for that row.
- Child tables use `ON DELETE CASCADE` where the definition below says so.
- Money columns are `INTEGER` cents. Where the migration declares it, they have `CHECK (col >= 0)`. Quantities are `REAL`. Booleans are `INTEGER` with `CHECK (col IN (0, 1))`.
- `ParseTimestamp` returns a date-only value (`YYYY-MM-DD`) unchanged. Any other value it accepts is stored as RFC 3339 in `America/Sao_Paulo`. An empty input stays empty. An unparseable input is an error; the caller must store NULL and count it.

`Apply` enables `PRAGMA foreign_keys = ON` and refuses to run when any name in `TableNames` already exists. If `sync_progress` already exists and is missing any of `watermark`, `pass_started_at`, `full_completed`, or `pass_rejected`, `Apply` stops. Those four names are `requiredSyncProgressColumns`. The project does not upgrade an older database in place.

Column definitions below are the migration text with comments removed and whitespace collapsed. The column name is the first token.

## Tables

### accounts

| Column | Definition |
| --- | --- |
| `id` | `id TEXT PRIMARY KEY` |

### contact_types

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `perfil_contato` | `perfil_contato INTEGER CHECK (perfil_contato IN (0, 1, 2, 3, 4, 5))` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### users

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `email` | `email TEXT` |
| `email_comunicacao` | `email_comunicacao TEXT` |
| `tipo` | `tipo TEXT CHECK (tipo IN ('vendedor', '', 'contador'))` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### deposits

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `padrao` | `padrao INTEGER CHECK (padrao IN (0, 1))` |
| `desconsidera_saldo` | `desconsidera_saldo INTEGER CHECK (desconsidera_saldo IN (0, 1))` |
| `possui_reserva` | `possui_reserva INTEGER CHECK (possui_reserva IN (0, 1))` |
| `tipo` | `tipo TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### payment_methods

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('1', '2'))` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### receipt_methods

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('1', '2'))` |
| `forma` | `forma INTEGER CHECK (forma IN (0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 23, 24, 18))` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### receipt_means

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `tipo` | `tipo TEXT CHECK (tipo IN ('banco', 'gateway'))` |
| `situacao` | `situacao INTEGER CHECK (situacao IN (1, 2))` |
| `detalhe_tipo` | `detalhe_tipo TEXT CHECK (detalhe_tipo IN ('banco', 'gateway'))` |
| `detalhe_descricao` | `detalhe_descricao TEXT` |
| `detalhe_banco` | `detalhe_banco TEXT CHECK (detalhe_banco IN ('001', '033', '041', '104', '104_SIGCB', '237', '341', '399', '748', '756', '004', '422', '136', '091', '197', '077', '509', '509_GUEST', 'OUTRO'))` |
| `detalhe_gateway` | `detalhe_gateway INTEGER CHECK (detalhe_gateway IN (1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 99))` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### receipt_mean_forms

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `receipt_mean_id` | `receipt_mean_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `value` | `value INTEGER` |

- `PRIMARY KEY (account_id, receipt_mean_id, position)`
- `FOREIGN KEY (account_id, receipt_mean_id) REFERENCES receipt_means(account_id, id) ON DELETE CASCADE`

### payment_means

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### shipping_gateways

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### shipping_methods

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('1', '2'))` |
| `tipo` | `tipo TEXT CHECK (tipo IN ('0','1','2','3','4','5','6','7','8','9','10','11','12','13','14','15','16','17','18','19','20','21','22','23','24','25','26','27','28','29','30','31','32','33','34','35'))` |
| `gateway_id` | `gateway_id INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, gateway_id) REFERENCES shipping_gateways(account_id, id)`

### freight_methods

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### operation_natures

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### carriers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### intermediaries

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `cnpj` | `cnpj TEXT` |
| `canal_venda` | `canal_venda TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### sales_channels

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `canal_venda` | `canal_venda TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### categories

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `caminho_completo` | `caminho_completo TEXT` |
| `parent_id` | `parent_id INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, parent_id) REFERENCES categories(account_id, id)`

### revenue_expense_categories

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `grupo` | `grupo TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### brands

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### tag_groups

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### tags

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `grupo` | `grupo TEXT` |
| `tag_group_id` | `tag_group_id INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, tag_group_id) REFERENCES tag_groups(account_id, id)`

### bank_accounts

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `banco_codigo` | `banco_codigo TEXT` |
| `banco_descricao` | `banco_descricao TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### financial_accounts

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('A', 'I'))` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### sellers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('B', 'A', 'I', 'E'))` |
| `contact_id` | `contact_id INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### contacts

There is one contacts table; contact types live in contact_types, linked by contact_type_links; the contatos resource is every contact, and the Olist GET /contatos endpoint has no type filter.

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `codigo` | `codigo TEXT` |
| `nome` | `nome TEXT` |
| `fantasia` | `fantasia TEXT` |
| `cpf_cnpj` | `cpf_cnpj TEXT` |
| `rg` | `rg TEXT` |
| `inscricao_estadual` | `inscricao_estadual TEXT` |
| `inscricao_municipal` | `inscricao_municipal TEXT` |
| `email` | `email TEXT` |
| `email_nfe` | `email_nfe TEXT` |
| `celular` | `celular TEXT` |
| `telefone` | `telefone TEXT` |
| `telefone_adicional` | `telefone_adicional TEXT` |
| `site` | `site TEXT` |
| `tipo_pessoa` | `tipo_pessoa TEXT CHECK (tipo_pessoa IN ('J', 'F', 'E', 'X'))` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('B', 'A', 'I', 'E'))` |
| `status_crm` | `status_crm TEXT CHECK (status_crm IN ('L', 'P', 'C', 'I'))` |
| `seller_id` | `seller_id INTEGER` |
| `endereco_logradouro` | `endereco_logradouro TEXT` |
| `endereco_numero` | `endereco_numero TEXT` |
| `endereco_complemento` | `endereco_complemento TEXT` |
| `endereco_bairro` | `endereco_bairro TEXT` |
| `endereco_municipio` | `endereco_municipio TEXT` |
| `endereco_uf` | `endereco_uf TEXT` |
| `endereco_cep` | `endereco_cep TEXT` |
| `endereco_pais` | `endereco_pais TEXT` |
| `endereco_cobranca_logradouro` | `endereco_cobranca_logradouro TEXT` |
| `endereco_cobranca_numero` | `endereco_cobranca_numero TEXT` |
| `endereco_cobranca_complemento` | `endereco_cobranca_complemento TEXT` |
| `endereco_cobranca_bairro` | `endereco_cobranca_bairro TEXT` |
| `endereco_cobranca_municipio` | `endereco_cobranca_municipio TEXT` |
| `endereco_cobranca_uf` | `endereco_cobranca_uf TEXT` |
| `endereco_cobranca_cep` | `endereco_cobranca_cep TEXT` |
| `endereco_cobranca_pais` | `endereco_cobranca_pais TEXT` |
| `cpf_mae` | `cpf_mae TEXT` |
| `cpf_pai` | `cpf_pai TEXT` |
| `nome_mae` | `nome_mae TEXT` |
| `nome_pai` | `nome_pai TEXT` |
| `data_nascimento` | `data_nascimento TEXT` |
| `estado_civil` | `estado_civil INTEGER CHECK (estado_civil IN (1, 2, 3, 4, 5))` |
| `naturalidade` | `naturalidade TEXT` |
| `profissao` | `profissao TEXT` |
| `sexo` | `sexo TEXT CHECK (sexo IN ('masculino', 'feminino'))` |
| `limite_credito_cents` | `limite_credito_cents INTEGER CHECK (limite_credito_cents >= 0)` |
| `regime_tributario` | `regime_tributario INTEGER CHECK (regime_tributario IN (1, 2, 3, 4))` |
| `observacoes` | `observacoes TEXT` |
| `observacoes_do_contato` | `observacoes_do_contato TEXT` |
| `data_criacao` | `data_criacao TEXT` |
| `data_atualizacao` | `data_atualizacao TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, seller_id) REFERENCES sellers(account_id, id)`

### contact_persons

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `contact_id` | `contact_id INTEGER NOT NULL` |
| `person_id` | `person_id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `email` | `email TEXT` |
| `telefone` | `telefone TEXT` |
| `ramal` | `ramal TEXT` |
| `setor` | `setor TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, contact_id, person_id)`
- `FOREIGN KEY (account_id, contact_id) REFERENCES contacts(account_id, id) ON DELETE CASCADE`

### contact_type_links

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `contact_id` | `contact_id INTEGER NOT NULL` |
| `type_id` | `type_id INTEGER NOT NULL` |

- `PRIMARY KEY (account_id, contact_id, type_id)`
- `FOREIGN KEY (account_id, contact_id) REFERENCES contacts(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, type_id) REFERENCES contact_types(account_id, id)`

### products

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `sku` | `sku TEXT` |
| `gtin` | `gtin TEXT` |
| `descricao` | `descricao TEXT` |
| `descricao_complementar` | `descricao_complementar TEXT` |
| `tipo` | `tipo TEXT CHECK (tipo IN ('K', 'S', 'V', 'F', 'M'))` |
| `tipo_variacao` | `tipo_variacao TEXT CHECK (tipo_variacao IN ('N', 'P', 'V'))` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('A', 'I', 'E'))` |
| `unidade` | `unidade TEXT` |
| `unidade_por_caixa` | `unidade_por_caixa TEXT` |
| `ncm` | `ncm TEXT` |
| `origem` | `origem TEXT CHECK (origem IN ('0', '4', '5', '3', '8', '1', '6', '2', '7'))` |
| `codigo_lista_servicos` | `codigo_lista_servicos TEXT` |
| `garantia` | `garantia TEXT` |
| `observacoes` | `observacoes TEXT` |
| `categoria_id` | `categoria_id INTEGER` |
| `marca_id` | `marca_id INTEGER` |
| `produto_pai_id` | `produto_pai_id INTEGER` |
| `preco_cents` | `preco_cents INTEGER CHECK (preco_cents >= 0)` |
| `preco_custo_cents` | `preco_custo_cents INTEGER CHECK (preco_custo_cents >= 0)` |
| `preco_custo_medio_cents` | `preco_custo_medio_cents INTEGER CHECK (preco_custo_medio_cents >= 0)` |
| `preco_promocional_cents` | `preco_promocional_cents INTEGER CHECK (preco_promocional_cents >= 0)` |
| `estoque_controlar` | `estoque_controlar INTEGER CHECK (estoque_controlar IN (0, 1))` |
| `estoque_dias_preparacao` | `estoque_dias_preparacao INTEGER` |
| `estoque_localizacao` | `estoque_localizacao TEXT` |
| `estoque_maximo` | `estoque_maximo REAL` |
| `estoque_minimo` | `estoque_minimo REAL` |
| `estoque_quantidade` | `estoque_quantidade REAL` |
| `estoque_sob_encomenda` | `estoque_sob_encomenda INTEGER CHECK (estoque_sob_encomenda IN (0, 1))` |
| `dimensao_altura` | `dimensao_altura REAL` |
| `dimensao_comprimento` | `dimensao_comprimento REAL` |
| `dimensao_diametro` | `dimensao_diametro REAL` |
| `dimensao_largura` | `dimensao_largura REAL` |
| `dimensao_peso_bruto` | `dimensao_peso_bruto REAL` |
| `dimensao_peso_liquido` | `dimensao_peso_liquido REAL` |
| `dimensao_quantidade_volumes` | `dimensao_quantidade_volumes INTEGER` |
| `dimensao_embalagem_id` | `dimensao_embalagem_id INTEGER` |
| `dimensao_embalagem_tipo` | `dimensao_embalagem_tipo INTEGER CHECK (dimensao_embalagem_tipo IN (0, 1, 2, 3))` |
| `dimensao_embalagem_descricao` | `dimensao_embalagem_descricao TEXT` |
| `seo_descricao` | `seo_descricao TEXT` |
| `seo_link_video` | `seo_link_video TEXT` |
| `seo_slug` | `seo_slug TEXT` |
| `seo_titulo` | `seo_titulo TEXT` |
| `tributacao_classe_ipi` | `tributacao_classe_ipi TEXT` |
| `tributacao_gtin_embalagem` | `tributacao_gtin_embalagem TEXT` |
| `tributacao_valor_ipi_fixo_cents` | `tributacao_valor_ipi_fixo_cents INTEGER CHECK (tributacao_valor_ipi_fixo_cents >= 0)` |
| `data_criacao` | `data_criacao TEXT` |
| `data_alteracao` | `data_alteracao TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, categoria_id) REFERENCES categories(account_id, id)`
- `FOREIGN KEY (account_id, marca_id) REFERENCES brands(account_id, id)`
- `FOREIGN KEY (account_id, produto_pai_id) REFERENCES products(account_id, id)`

### product_seo_keywords

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `keyword` | `keyword TEXT` |

- `PRIMARY KEY (account_id, product_id, position)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`

### product_cost_history

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `recorded_on` | `recorded_on TEXT NOT NULL` |
| `cost_cents` | `cost_cents INTEGER CHECK (cost_cents >= 0)` |
| `sale_price_cents` | `sale_price_cents INTEGER CHECK (sale_price_cents >= 0)` |
| `average_cost_cents` | `average_cost_cents INTEGER CHECK (average_cost_cents >= 0)` |
| `recoverable_taxes_cents` | `recoverable_taxes_cents INTEGER CHECK (recoverable_taxes_cents >= 0)` |
| `balance_before` | `balance_before REAL` |
| `balance_after` | `balance_after REAL` |

- `PRIMARY KEY (account_id, product_id, recorded_on)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`

### product_suppliers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `supplier_contact_id` | `supplier_contact_id INTEGER` |
| `supplier_nome` | `supplier_nome TEXT` |
| `codigo_produto_no_fornecedor` | `codigo_produto_no_fornecedor TEXT` |

- `PRIMARY KEY (account_id, product_id, position)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, supplier_contact_id) REFERENCES contacts(account_id, id)`

### product_variations

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `variation_id` | `variation_id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `sku` | `sku TEXT` |
| `gtin` | `gtin TEXT` |
| `preco_cents` | `preco_cents INTEGER CHECK (preco_cents >= 0)` |
| `preco_custo_cents` | `preco_custo_cents INTEGER CHECK (preco_custo_cents >= 0)` |
| `preco_custo_medio_cents` | `preco_custo_medio_cents INTEGER CHECK (preco_custo_medio_cents >= 0)` |
| `preco_promocional_cents` | `preco_promocional_cents INTEGER CHECK (preco_promocional_cents >= 0)` |
| `estoque_controlar` | `estoque_controlar INTEGER CHECK (estoque_controlar IN (0, 1))` |
| `estoque_dias_preparacao` | `estoque_dias_preparacao INTEGER` |
| `estoque_localizacao` | `estoque_localizacao TEXT` |
| `estoque_maximo` | `estoque_maximo REAL` |
| `estoque_minimo` | `estoque_minimo REAL` |
| `estoque_quantidade` | `estoque_quantidade REAL` |
| `estoque_sob_encomenda` | `estoque_sob_encomenda INTEGER CHECK (estoque_sob_encomenda IN (0, 1))` |

- `PRIMARY KEY (account_id, product_id, variation_id)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`

### variation_grades

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `variation_id` | `variation_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `chave` | `chave TEXT` |
| `valor` | `valor TEXT` |

- `PRIMARY KEY (account_id, product_id, variation_id, position)`
- `FOREIGN KEY (account_id, product_id, variation_id) REFERENCES product_variations(account_id, product_id, variation_id) ON DELETE CASCADE`

### product_kit_items

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `component_product_id` | `component_product_id INTEGER` |
| `quantidade` | `quantidade REAL` |

- `PRIMARY KEY (account_id, product_id, position)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, component_product_id) REFERENCES products(account_id, id)`

### product_production_items

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `component_product_id` | `component_product_id INTEGER` |
| `quantidade` | `quantidade REAL` |

- `PRIMARY KEY (account_id, product_id, position)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, component_product_id) REFERENCES products(account_id, id)`

### product_production_steps

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `etapa` | `etapa TEXT` |

- `PRIMARY KEY (account_id, product_id, position)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`

### product_attachments

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `attachment_id` | `attachment_id INTEGER NOT NULL` |
| `externo` | `externo INTEGER CHECK (externo IN (0, 1))` |
| `url` | `url TEXT` |

- `PRIMARY KEY (account_id, product_id, attachment_id)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`

### product_tags

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `tag_id` | `tag_id INTEGER NOT NULL` |
| `tag_nome` | `tag_nome TEXT` |
| `tag_group_id` | `tag_group_id INTEGER` |
| `tag_group_nome` | `tag_group_nome TEXT` |

- `PRIMARY KEY (account_id, product_id, tag_id)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, tag_id) REFERENCES tags(account_id, id)`
- `FOREIGN KEY (account_id, tag_group_id) REFERENCES tag_groups(account_id, id)`

### stock_balance

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `deposit_id` | `deposit_id INTEGER NOT NULL` |
| `saldo` | `saldo REAL` |
| `reservado` | `reservado REAL` |
| `disponivel` | `disponivel REAL` |
| `desconsiderar` | `desconsiderar INTEGER CHECK (desconsiderar IN (0, 1))` |
| `snapshot_at` | `snapshot_at TEXT` |

- `PRIMARY KEY (account_id, product_id, deposit_id)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, deposit_id) REFERENCES deposits(account_id, id)`

### price_lists

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `acrescimo_desconto` | `acrescimo_desconto REAL` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### price_list_exceptions

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `price_list_id` | `price_list_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `codigo` | `codigo TEXT` |
| `product_id` | `product_id INTEGER` |
| `preco_cents` | `preco_cents INTEGER CHECK (preco_cents >= 0)` |
| `preco_promocional_cents` | `preco_promocional_cents INTEGER CHECK (preco_promocional_cents >= 0)` |

- `PRIMARY KEY (account_id, price_list_id, position)`
- `FOREIGN KEY (account_id, price_list_id) REFERENCES price_lists(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`

### services

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome` | `nome TEXT` |
| `codigo` | `codigo TEXT` |
| `codigo_lista_servicos` | `codigo_lista_servicos TEXT` |
| `descricao` | `descricao TEXT` |
| `descricao_complementar` | `descricao_complementar TEXT` |
| `nbs` | `nbs TEXT` |
| `observacoes` | `observacoes TEXT` |
| `preco_cents` | `preco_cents INTEGER CHECK (preco_cents >= 0)` |
| `situacao` | `situacao TEXT` |
| `tipo_item_sped` | `tipo_item_sped TEXT` |
| `unidade` | `unidade TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### crm_stages

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `ordem` | `ordem INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### quote_templates

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome_modelo` | `nome_modelo TEXT` |
| `numero_proposta` | `numero_proposta TEXT` |
| `data` | `data TEXT` |
| `data_proximo_contato` | `data_proximo_contato TEXT` |
| `situacao` | `situacao TEXT` |
| `contato_id` | `contato_id INTEGER` |
| `vendedor_id` | `vendedor_id INTEGER` |
| `lista_preco_id` | `lista_preco_id INTEGER` |
| `natureza_operacao_id` | `natureza_operacao_id INTEGER` |
| `transportador_id` | `transportador_id INTEGER` |
| `transportador_forma_envio_id` | `transportador_forma_envio_id INTEGER` |
| `transportador_forma_frete_id` | `transportador_forma_frete_id INTEGER` |
| `endereco_alternativo_bairro` | `endereco_alternativo_bairro TEXT` |
| `endereco_alternativo_cep` | `endereco_alternativo_cep TEXT` |
| `endereco_alternativo_complemento` | `endereco_alternativo_complemento TEXT` |
| `endereco_alternativo_cpf_cnpj` | `endereco_alternativo_cpf_cnpj TEXT` |
| `endereco_alternativo_endereco` | `endereco_alternativo_endereco TEXT` |
| `endereco_alternativo_endereco_nro` | `endereco_alternativo_endereco_nro TEXT` |
| `endereco_alternativo_fone` | `endereco_alternativo_fone TEXT` |
| `endereco_alternativo_id_origem` | `endereco_alternativo_id_origem INTEGER` |
| `endereco_alternativo_ie` | `endereco_alternativo_ie TEXT` |
| `endereco_alternativo_municipio` | `endereco_alternativo_municipio TEXT` |
| `endereco_alternativo_nome_destinatario` | `endereco_alternativo_nome_destinatario TEXT` |
| `endereco_alternativo_tipo` | `endereco_alternativo_tipo TEXT` |
| `endereco_alternativo_tipo_pessoa` | `endereco_alternativo_tipo_pessoa TEXT CHECK (endereco_alternativo_tipo_pessoa IN ('J', 'F', 'E', 'X'))` |
| `endereco_alternativo_uf` | `endereco_alternativo_uf TEXT` |
| `condicoes_comerciais_tipo` | `condicoes_comerciais_tipo TEXT CHECK (condicoes_comerciais_tipo IN ('Nenhuma', 'Parcelas', 'Texto livre'))` |
| `condicoes_comerciais_texto_livre` | `condicoes_comerciais_texto_livre TEXT` |
| `condicoes_gerais_data_prevista_entrega` | `condicoes_gerais_data_prevista_entrega TEXT` |
| `condicoes_gerais_descricao_prazo_entrega` | `condicoes_gerais_descricao_prazo_entrega TEXT` |
| `condicoes_gerais_validade` | `condicoes_gerais_validade INTEGER` |
| `extras_desconto_cents` | `extras_desconto_cents INTEGER CHECK (extras_desconto_cents >= 0)` |
| `extras_descricao` | `extras_descricao TEXT` |
| `extras_frete_cents` | `extras_frete_cents INTEGER CHECK (extras_frete_cents >= 0)` |
| `extras_peso_bruto` | `extras_peso_bruto REAL` |
| `extras_peso_liq` | `extras_peso_liq REAL` |
| `extras_total_cents` | `extras_total_cents INTEGER CHECK (extras_total_cents >= 0)` |
| `valor_subtotal_cents` | `valor_subtotal_cents INTEGER CHECK (valor_subtotal_cents >= 0)` |
| `valor_total_cents` | `valor_total_cents INTEGER CHECK (valor_total_cents >= 0)` |
| `introducao` | `introducao TEXT` |
| `observacao` | `observacao TEXT` |
| `assinatura_responsavel` | `assinatura_responsavel TEXT` |
| `assinatura_saudacao` | `assinatura_saudacao TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, vendedor_id) REFERENCES sellers(account_id, id)`
- `FOREIGN KEY (account_id, lista_preco_id) REFERENCES price_lists(account_id, id)`
- `FOREIGN KEY (account_id, natureza_operacao_id) REFERENCES operation_natures(account_id, id)`
- `FOREIGN KEY (account_id, transportador_id) REFERENCES carriers(account_id, id)`
- `FOREIGN KEY (account_id, transportador_forma_envio_id) REFERENCES shipping_methods(account_id, id)`
- `FOREIGN KEY (account_id, transportador_forma_frete_id) REFERENCES freight_methods(account_id, id)`

### quote_template_items

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `template_id` | `template_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `product_id` | `product_id INTEGER` |
| `quantidade` | `quantidade REAL` |
| `valor_unitario_cents` | `valor_unitario_cents INTEGER CHECK (valor_unitario_cents >= 0)` |
| `descr_complementar` | `descr_complementar TEXT` |
| `prazo_disponibilidade` | `prazo_disponibilidade INTEGER` |

- `PRIMARY KEY (account_id, template_id, position)`
- `FOREIGN KEY (account_id, template_id) REFERENCES quote_templates(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`

### quote_template_payment_days

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `template_id` | `template_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `dia` | `dia TEXT` |

- `PRIMARY KEY (account_id, template_id, position)`
- `FOREIGN KEY (account_id, template_id) REFERENCES quote_templates(account_id, id) ON DELETE CASCADE`

### quote_template_payment_notes

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `template_id` | `template_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `obs` | `obs TEXT` |

- `PRIMARY KEY (account_id, template_id, position)`
- `FOREIGN KEY (account_id, template_id) REFERENCES quote_templates(account_id, id) ON DELETE CASCADE`

### quotes

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `nome_modelo` | `nome_modelo TEXT` |
| `numero_proposta` | `numero_proposta TEXT` |
| `data` | `data TEXT` |
| `data_proximo_contato` | `data_proximo_contato TEXT` |
| `situacao` | `situacao TEXT` |
| `contato_id` | `contato_id INTEGER` |
| `vendedor_id` | `vendedor_id INTEGER` |
| `lista_preco_id` | `lista_preco_id INTEGER` |
| `natureza_operacao_id` | `natureza_operacao_id INTEGER` |
| `transportador_id` | `transportador_id INTEGER` |
| `transportador_forma_envio_id` | `transportador_forma_envio_id INTEGER` |
| `transportador_forma_frete_id` | `transportador_forma_frete_id INTEGER` |
| `endereco_alternativo_bairro` | `endereco_alternativo_bairro TEXT` |
| `endereco_alternativo_cep` | `endereco_alternativo_cep TEXT` |
| `endereco_alternativo_complemento` | `endereco_alternativo_complemento TEXT` |
| `endereco_alternativo_cpf_cnpj` | `endereco_alternativo_cpf_cnpj TEXT` |
| `endereco_alternativo_endereco` | `endereco_alternativo_endereco TEXT` |
| `endereco_alternativo_endereco_nro` | `endereco_alternativo_endereco_nro TEXT` |
| `endereco_alternativo_fone` | `endereco_alternativo_fone TEXT` |
| `endereco_alternativo_id_origem` | `endereco_alternativo_id_origem INTEGER` |
| `endereco_alternativo_ie` | `endereco_alternativo_ie TEXT` |
| `endereco_alternativo_municipio` | `endereco_alternativo_municipio TEXT` |
| `endereco_alternativo_nome_destinatario` | `endereco_alternativo_nome_destinatario TEXT` |
| `endereco_alternativo_tipo` | `endereco_alternativo_tipo TEXT` |
| `endereco_alternativo_tipo_pessoa` | `endereco_alternativo_tipo_pessoa TEXT CHECK (endereco_alternativo_tipo_pessoa IN ('J', 'F', 'E', 'X'))` |
| `endereco_alternativo_uf` | `endereco_alternativo_uf TEXT` |
| `condicoes_comerciais_tipo` | `condicoes_comerciais_tipo TEXT CHECK (condicoes_comerciais_tipo IN ('Nenhuma', 'Parcelas', 'Texto livre'))` |
| `condicoes_comerciais_texto_livre` | `condicoes_comerciais_texto_livre TEXT` |
| `condicoes_gerais_data_prevista_entrega` | `condicoes_gerais_data_prevista_entrega TEXT` |
| `condicoes_gerais_descricao_prazo_entrega` | `condicoes_gerais_descricao_prazo_entrega TEXT` |
| `condicoes_gerais_validade` | `condicoes_gerais_validade INTEGER` |
| `extras_desconto_cents` | `extras_desconto_cents INTEGER CHECK (extras_desconto_cents >= 0)` |
| `extras_descricao` | `extras_descricao TEXT` |
| `extras_frete_cents` | `extras_frete_cents INTEGER CHECK (extras_frete_cents >= 0)` |
| `extras_peso_bruto` | `extras_peso_bruto REAL` |
| `extras_peso_liq` | `extras_peso_liq REAL` |
| `extras_total_cents` | `extras_total_cents INTEGER CHECK (extras_total_cents >= 0)` |
| `valor_subtotal_cents` | `valor_subtotal_cents INTEGER CHECK (valor_subtotal_cents >= 0)` |
| `valor_total_cents` | `valor_total_cents INTEGER CHECK (valor_total_cents >= 0)` |
| `introducao` | `introducao TEXT` |
| `observacao` | `observacao TEXT` |
| `assinatura_responsavel` | `assinatura_responsavel TEXT` |
| `assinatura_saudacao` | `assinatura_saudacao TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, vendedor_id) REFERENCES sellers(account_id, id)`
- `FOREIGN KEY (account_id, lista_preco_id) REFERENCES price_lists(account_id, id)`
- `FOREIGN KEY (account_id, natureza_operacao_id) REFERENCES operation_natures(account_id, id)`
- `FOREIGN KEY (account_id, transportador_id) REFERENCES carriers(account_id, id)`
- `FOREIGN KEY (account_id, transportador_forma_envio_id) REFERENCES shipping_methods(account_id, id)`
- `FOREIGN KEY (account_id, transportador_forma_frete_id) REFERENCES freight_methods(account_id, id)`

### quote_items

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `quote_id` | `quote_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `product_id` | `product_id INTEGER` |
| `quantidade` | `quantidade REAL` |
| `valor_unitario_cents` | `valor_unitario_cents INTEGER CHECK (valor_unitario_cents >= 0)` |
| `descr_complementar` | `descr_complementar TEXT` |
| `prazo_disponibilidade` | `prazo_disponibilidade INTEGER` |

- `PRIMARY KEY (account_id, quote_id, position)`
- `FOREIGN KEY (account_id, quote_id) REFERENCES quotes(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`

### quote_payment_days

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `quote_id` | `quote_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `dia` | `dia TEXT` |

- `PRIMARY KEY (account_id, quote_id, position)`
- `FOREIGN KEY (account_id, quote_id) REFERENCES quotes(account_id, id) ON DELETE CASCADE`

### quote_payment_notes

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `quote_id` | `quote_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `obs` | `obs TEXT` |

- `PRIMARY KEY (account_id, quote_id, position)`
- `FOREIGN KEY (account_id, quote_id) REFERENCES quotes(account_id, id) ON DELETE CASCADE`

### quote_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `quote_id` | `quote_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `cor` | `cor TEXT` |

- `PRIMARY KEY (account_id, quote_id, position)`
- `FOREIGN KEY (account_id, quote_id) REFERENCES quotes(account_id, id) ON DELETE CASCADE`

### invoices

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `numero` | `numero TEXT` |
| `serie` | `serie TEXT` |
| `tipo` | `tipo TEXT CHECK (tipo IN ('E', 'S'))` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('1','2','3','4','5','6','7','8','9','10'))` |
| `finalidade` | `finalidade TEXT CHECK (finalidade IN ('1','2','3','4','5','6','7','8','9','10'))` |
| `regime_tributario` | `regime_tributario INTEGER CHECK (regime_tributario IN (1, 2, 3, 4))` |
| `data_emissao` | `data_emissao TEXT` |
| `data_inclusao` | `data_inclusao TEXT` |
| `data_prevista` | `data_prevista TEXT` |
| `cliente_id` | `cliente_id INTEGER` |
| `vendedor_id` | `vendedor_id INTEGER` |
| `transportador_nome` | `transportador_nome TEXT` |
| `transportador_cpf_cnpj` | `transportador_cpf_cnpj TEXT` |
| `transportador_endereco` | `transportador_endereco TEXT` |
| `transportador_ie` | `transportador_ie TEXT` |
| `transportador_municipio` | `transportador_municipio TEXT` |
| `transportador_uf` | `transportador_uf TEXT` |
| `codigo_rastreamento` | `codigo_rastreamento TEXT` |
| `url_rastreamento` | `url_rastreamento TEXT` |
| `frete_por_conta` | `frete_por_conta TEXT` |
| `forma_envio_id` | `forma_envio_id INTEGER` |
| `forma_frete_id` | `forma_frete_id INTEGER` |
| `forma_pagamento_id` | `forma_pagamento_id INTEGER` |
| `meio_pagamento_id` | `meio_pagamento_id INTEGER` |
| `intermediador_id` | `intermediador_id INTEGER` |
| `natureza_operacao_id` | `natureza_operacao_id INTEGER` |
| `ecommerce_id` | `ecommerce_id INTEGER` |
| `ecommerce_numero_pedido_canal_venda` | `ecommerce_numero_pedido_canal_venda TEXT` |
| `ecommerce_numero_pedido_ecommerce` | `ecommerce_numero_pedido_ecommerce TEXT` |
| `endereco_entrega_bairro` | `endereco_entrega_bairro TEXT` |
| `endereco_entrega_cep` | `endereco_entrega_cep TEXT` |
| `endereco_entrega_complemento` | `endereco_entrega_complemento TEXT` |
| `endereco_entrega_cpf_cnpj` | `endereco_entrega_cpf_cnpj TEXT` |
| `endereco_entrega_endereco` | `endereco_entrega_endereco TEXT` |
| `endereco_entrega_inscricao_estadual` | `endereco_entrega_inscricao_estadual TEXT` |
| `endereco_entrega_municipio` | `endereco_entrega_municipio TEXT` |
| `endereco_entrega_nome_destinatario` | `endereco_entrega_nome_destinatario TEXT` |
| `endereco_entrega_numero` | `endereco_entrega_numero TEXT` |
| `endereco_entrega_pais` | `endereco_entrega_pais TEXT` |
| `endereco_entrega_telefone` | `endereco_entrega_telefone TEXT` |
| `endereco_entrega_tipo_pessoa` | `endereco_entrega_tipo_pessoa TEXT` |
| `endereco_entrega_uf` | `endereco_entrega_uf TEXT` |
| `condicao_pagamento` | `condicao_pagamento TEXT` |
| `base_icms_cents` | `base_icms_cents INTEGER CHECK (base_icms_cents >= 0)` |
| `base_icms_st_cents` | `base_icms_st_cents INTEGER CHECK (base_icms_st_cents >= 0)` |
| `percentual_icms_partilha_destino` | `percentual_icms_partilha_destino REAL` |
| `peso_bruto` | `peso_bruto REAL` |
| `peso_liquido` | `peso_liquido REAL` |
| `qtd_volumes` | `qtd_volumes INTEGER` |
| `chave_acesso` | `chave_acesso TEXT` |
| `observacoes` | `observacoes TEXT` |
| `origem_id` | `origem_id TEXT` |
| `origem_tipo` | `origem_tipo TEXT CHECK (origem_tipo IN ('pedido_compra', 'venda', 'notafiscal', 'ordemservico', 'cobranca', 'devolucao'))` |
| `tipo_nota_credito` | `tipo_nota_credito TEXT` |
| `tipo_nota_debito` | `tipo_nota_debito TEXT` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |
| `valor_base_diferimento_cents` | `valor_base_diferimento_cents INTEGER CHECK (valor_base_diferimento_cents >= 0)` |
| `valor_desconto_cents` | `valor_desconto_cents INTEGER CHECK (valor_desconto_cents >= 0)` |
| `valor_faturado_cents` | `valor_faturado_cents INTEGER CHECK (valor_faturado_cents >= 0)` |
| `valor_frete_cents` | `valor_frete_cents INTEGER CHECK (valor_frete_cents >= 0)` |
| `valor_ipi_devolvido_cents` | `valor_ipi_devolvido_cents INTEGER CHECK (valor_ipi_devolvido_cents >= 0)` |
| `valor_icms_cents` | `valor_icms_cents INTEGER CHECK (valor_icms_cents >= 0)` |
| `valor_icms_st_cents` | `valor_icms_st_cents INTEGER CHECK (valor_icms_st_cents >= 0)` |
| `valor_ipi_cents` | `valor_ipi_cents INTEGER CHECK (valor_ipi_cents >= 0)` |
| `valor_issqn_cents` | `valor_issqn_cents INTEGER CHECK (valor_issqn_cents >= 0)` |
| `valor_nota_com_impostos_cents` | `valor_nota_com_impostos_cents INTEGER CHECK (valor_nota_com_impostos_cents >= 0)` |
| `valor_outras_cents` | `valor_outras_cents INTEGER CHECK (valor_outras_cents >= 0)` |
| `valor_produtos_cents` | `valor_produtos_cents INTEGER CHECK (valor_produtos_cents >= 0)` |
| `valor_seguro_cents` | `valor_seguro_cents INTEGER CHECK (valor_seguro_cents >= 0)` |
| `valor_servicos_cents` | `valor_servicos_cents INTEGER CHECK (valor_servicos_cents >= 0)` |
| `valor_total_bci_bscbs_cents` | `valor_total_bci_bscbs_cents INTEGER CHECK (valor_total_bci_bscbs_cents >= 0)` |
| `valor_total_cbs_cents` | `valor_total_cbs_cents INTEGER CHECK (valor_total_cbs_cents >= 0)` |
| `valor_total_ibs_uf_cents` | `valor_total_ibs_uf_cents INTEGER CHECK (valor_total_ibs_uf_cents >= 0)` |
| `valor_total_icms_fcp_destino_cents` | `valor_total_icms_fcp_destino_cents INTEGER CHECK (valor_total_icms_fcp_destino_cents >= 0)` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, cliente_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, vendedor_id) REFERENCES sellers(account_id, id)`
- `FOREIGN KEY (account_id, forma_envio_id) REFERENCES shipping_methods(account_id, id)`
- `FOREIGN KEY (account_id, forma_frete_id) REFERENCES freight_methods(account_id, id)`
- `FOREIGN KEY (account_id, forma_pagamento_id) REFERENCES payment_methods(account_id, id)`
- `FOREIGN KEY (account_id, meio_pagamento_id) REFERENCES payment_means(account_id, id)`
- `FOREIGN KEY (account_id, intermediador_id) REFERENCES intermediaries(account_id, id)`
- `FOREIGN KEY (account_id, natureza_operacao_id) REFERENCES operation_natures(account_id, id)`
- `FOREIGN KEY (account_id, ecommerce_id) REFERENCES sales_channels(account_id, id)`

### invoice_items

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `invoice_id` | `invoice_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `item_id` | `item_id INTEGER` |
| `product_id` | `product_id INTEGER` |
| `codigo` | `codigo TEXT` |
| `descricao` | `descricao TEXT` |
| `cfop` | `cfop TEXT` |
| `natureza_operacao` | `natureza_operacao TEXT` |
| `ncm` | `ncm TEXT` |
| `unidade` | `unidade TEXT` |
| `quantidade` | `quantidade REAL` |
| `valor_unitario_cents` | `valor_unitario_cents INTEGER CHECK (valor_unitario_cents >= 0)` |
| `valor_total_cents` | `valor_total_cents INTEGER CHECK (valor_total_cents >= 0)` |
- `PRIMARY KEY (account_id, invoice_id, position)`
- `FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`
- Non-null item IDs are unique per account and invoice.

### invoice_item_details

| Column | Definition |
| --- | --- |
| `account_id` | `account_id                        TEXT NOT NULL` |
| `invoice_id` | `invoice_id                        INTEGER NOT NULL` |
| `item_id` | `item_id INTEGER NOT NULL` |
| `codigo` | `codigo                            TEXT` |
| `descricao` | `descricao                         TEXT` |
| `cfop` | `cfop                              TEXT` |
| `natureza_operacao` | `natureza_operacao                 TEXT` |
| `ncm` | `ncm                               TEXT` |
| `unidade` | `unidade                           TEXT` |
| `quantidade` | `quantidade                        REAL` |
| `valor_unitario_cents` | `valor_unitario_cents              INTEGER CHECK (valor_unitario_cents >= 0)` |
| `valor_total_cents` | `valor_total_cents                 INTEGER CHECK (valor_total_cents >= 0)` |
| `product_id` | `product_id                        INTEGER` |
| `tipo` | `tipo                              TEXT CHECK (tipo IN ('P', 'S'))` |
| `peso_bruto` | `peso_bruto                        REAL` |
| `peso_liq` | `peso_liq                          REAL` |
| `info_adicional` | `info_adicional                    TEXT` |
| `obs` | `obs                               TEXT` |
| `origem` | `origem                            TEXT` |
| `numero_pedido_compra` | `numero_pedido_compra              TEXT` |
| `numero_item_pedido_compra` | `numero_item_pedido_compra         INTEGER` |
| `gtin` | `gtin                              TEXT` |
| `gtin_embalagem` | `gtin_embalagem                    TEXT` |
| `valor_frete_cents` | `valor_frete_cents                 INTEGER CHECK (valor_frete_cents >= 0)` |
| `valor_total_com_impostos_cents` | `valor_total_com_impostos_cents    INTEGER CHECK (valor_total_com_impostos_cents >= 0)` |
| `cofins_valor_imposto_cents` | `cofins_valor_imposto_cents        INTEGER CHECK (cofins_valor_imposto_cents >= 0)` |
| `pis_valor_imposto_cents` | `pis_valor_imposto_cents           INTEGER CHECK (pis_valor_imposto_cents >= 0)` |
| `ipi_valor_imposto_cents` | `ipi_valor_imposto_cents           INTEGER CHECK (ipi_valor_imposto_cents >= 0)` |
| `icms_valor_imposto_cents` | `icms_valor_imposto_cents          INTEGER CHECK (icms_valor_imposto_cents >= 0)` |
| `simples_valor_imposto_cents` | `simples_valor_imposto_cents       INTEGER CHECK (simples_valor_imposto_cents >= 0)` |
| `ibscbsis_c_class_trib` | `ibscbsis_c_class_trib             TEXT` |
| `ibscbsis_cst` | `ibscbsis_cst                      TEXT` |
| `ibscbsis_valor_cbs_cents` | `ibscbsis_valor_cbs_cents          INTEGER CHECK (ibscbsis_valor_cbs_cents >= 0)` |
| `ibscbsis_valor_ibs_uf_cents` | `ibscbsis_valor_ibs_uf_cents       INTEGER CHECK (ibscbsis_valor_ibs_uf_cents >= 0)` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |
- `PRIMARY KEY (account_id, invoice_id, item_id)`
- `FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`

### invoice_installments

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `invoice_id` | `invoice_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `dias` | `dias INTEGER` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |
| `observacoes` | `observacoes TEXT` |
| `forma_pagamento_ref` | `forma_pagamento_ref TEXT` |
| `meio_pagamento_ref` | `meio_pagamento_ref TEXT` |

- `PRIMARY KEY (account_id, invoice_id, position)`
- `FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE`

### invoice_integrated_payments

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `invoice_id` | `invoice_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `tipo_pagamento` | `tipo_pagamento INTEGER` |
| `codigo_bandeira` | `codigo_bandeira INTEGER` |
| `codigo_autorizacao` | `codigo_autorizacao TEXT` |
| `cnpj_intermediador` | `cnpj_intermediador TEXT` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |

- `PRIMARY KEY (account_id, invoice_id, position)`
- `FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE`

### invoice_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `invoice_id` | `invoice_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |

- `PRIMARY KEY (account_id, invoice_id, position)`
- `FOREIGN KEY (account_id, invoice_id) REFERENCES invoices(account_id, id) ON DELETE CASCADE`

### orders

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `numero_pedido` | `numero_pedido INTEGER` |
| `situacao` | `situacao INTEGER CHECK (situacao IN (8, 0, 3, 4, 1, 7, 5, 6, 10, 2, 9))` |
| `origem_pedido` | `origem_pedido INTEGER CHECK (origem_pedido IN (0, 1))` |
| `data` | `data TEXT` |
| `data_entrega` | `data_entrega TEXT` |
| `data_envio` | `data_envio TEXT` |
| `data_faturamento` | `data_faturamento TEXT` |
| `data_prevista` | `data_prevista TEXT` |
| `data_criacao` | `data_criacao TEXT` |
| `cliente_id` | `cliente_id INTEGER` |
| `vendedor_id` | `vendedor_id INTEGER` |
| `deposito_id` | `deposito_id INTEGER` |
| `ecommerce_id` | `ecommerce_id INTEGER` |
| `ecommerce_numero_pedido_canal_venda` | `ecommerce_numero_pedido_canal_venda TEXT` |
| `ecommerce_numero_pedido_ecommerce` | `ecommerce_numero_pedido_ecommerce TEXT` |
| `intermediador_id` | `intermediador_id INTEGER` |
| `lista_preco_id` | `lista_preco_id INTEGER` |
| `natureza_operacao_id` | `natureza_operacao_id INTEGER` |
| `transportador_id` | `transportador_id INTEGER` |
| `transportador_codigo_rastreamento` | `transportador_codigo_rastreamento TEXT` |
| `transportador_url_rastreamento` | `transportador_url_rastreamento TEXT` |
| `transportador_frete_por_conta` | `transportador_frete_por_conta TEXT CHECK (transportador_frete_por_conta IN ('R', 'D', 'T', '3', '4', 'S'))` |
| `transportador_forma_envio_id` | `transportador_forma_envio_id INTEGER` |
| `transportador_forma_frete_id` | `transportador_forma_frete_id INTEGER` |
| `pagamento_condicao` | `pagamento_condicao TEXT` |
| `pagamento_categoria_id` | `pagamento_categoria_id INTEGER` |
| `pagamento_forma_recebimento_id` | `pagamento_forma_recebimento_id INTEGER` |
| `pagamento_meio_pagamento_id` | `pagamento_meio_pagamento_id INTEGER` |
| `endereco_entrega_bairro` | `endereco_entrega_bairro TEXT` |
| `endereco_entrega_cep` | `endereco_entrega_cep TEXT` |
| `endereco_entrega_complemento` | `endereco_entrega_complemento TEXT` |
| `endereco_entrega_cpf_cnpj` | `endereco_entrega_cpf_cnpj TEXT` |
| `endereco_entrega_endereco` | `endereco_entrega_endereco TEXT` |
| `endereco_entrega_inscricao_estadual` | `endereco_entrega_inscricao_estadual TEXT` |
| `endereco_entrega_municipio` | `endereco_entrega_municipio TEXT` |
| `endereco_entrega_nome_destinatario` | `endereco_entrega_nome_destinatario TEXT` |
| `endereco_entrega_numero` | `endereco_entrega_numero TEXT` |
| `endereco_entrega_pais` | `endereco_entrega_pais TEXT` |
| `endereco_entrega_telefone` | `endereco_entrega_telefone TEXT` |
| `endereco_entrega_tipo_pessoa` | `endereco_entrega_tipo_pessoa TEXT` |
| `endereco_entrega_uf` | `endereco_entrega_uf TEXT` |
| `nota_id` | `nota_id INTEGER` |
| `nota_numero` | `nota_numero TEXT` |
| `nota_serie` | `nota_serie TEXT` |
| `nota_chave_acesso` | `nota_chave_acesso TEXT` |
| `nota_data_emissao` | `nota_data_emissao TEXT` |
| `nota_hora_emissao` | `nota_hora_emissao TEXT` |
| `nota_situacao` | `nota_situacao TEXT CHECK (nota_situacao IN ('1','2','3','4','5','6','7','8','9','10'))` |
| `nota_valor_cents` | `nota_valor_cents INTEGER CHECK (nota_valor_cents >= 0)` |
| `id_nota_fiscal` | `id_nota_fiscal INTEGER` |
| `numero_ordem_compra` | `numero_ordem_compra TEXT` |
| `observacoes` | `observacoes TEXT` |
| `observacoes_internas` | `observacoes_internas TEXT` |
| `valor_desconto_cents` | `valor_desconto_cents INTEGER CHECK (valor_desconto_cents >= 0)` |
| `valor_frete_cents` | `valor_frete_cents INTEGER CHECK (valor_frete_cents >= 0)` |
| `valor_frete_pago_empresa_cents` | `valor_frete_pago_empresa_cents INTEGER CHECK (valor_frete_pago_empresa_cents >= 0)` |
| `valor_outras_despesas_cents` | `valor_outras_despesas_cents INTEGER CHECK (valor_outras_despesas_cents >= 0)` |
| `valor_total_pedido_cents` | `valor_total_pedido_cents INTEGER CHECK (valor_total_pedido_cents >= 0)` |
| `valor_total_produtos_cents` | `valor_total_produtos_cents INTEGER CHECK (valor_total_produtos_cents >= 0)` |
| `valor_text` | `valor_text TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, cliente_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, vendedor_id) REFERENCES sellers(account_id, id)`
- `FOREIGN KEY (account_id, deposito_id) REFERENCES deposits(account_id, id)`
- `FOREIGN KEY (account_id, ecommerce_id) REFERENCES sales_channels(account_id, id)`
- `FOREIGN KEY (account_id, intermediador_id) REFERENCES intermediaries(account_id, id)`
- `FOREIGN KEY (account_id, lista_preco_id) REFERENCES price_lists(account_id, id)`
- `FOREIGN KEY (account_id, natureza_operacao_id) REFERENCES operation_natures(account_id, id)`
- `FOREIGN KEY (account_id, transportador_id) REFERENCES carriers(account_id, id)`
- `FOREIGN KEY (account_id, transportador_forma_envio_id) REFERENCES shipping_methods(account_id, id)`
- `FOREIGN KEY (account_id, transportador_forma_frete_id) REFERENCES freight_methods(account_id, id)`
- `FOREIGN KEY (account_id, pagamento_categoria_id) REFERENCES revenue_expense_categories(account_id, id)`
- `FOREIGN KEY (account_id, pagamento_forma_recebimento_id) REFERENCES receipt_methods(account_id, id)`
- `FOREIGN KEY (account_id, pagamento_meio_pagamento_id) REFERENCES payment_means(account_id, id)`
- `FOREIGN KEY (account_id, nota_id) REFERENCES invoices(account_id, id)`
- `FOREIGN KEY (account_id, id_nota_fiscal) REFERENCES invoices(account_id, id)`

### order_items

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `order_id` | `order_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `product_id` | `product_id INTEGER` |
| `quantidade` | `quantidade REAL` |
| `valor_unitario_cents` | `valor_unitario_cents INTEGER CHECK (valor_unitario_cents >= 0)` |
| `info_adicional` | `info_adicional TEXT` |

- `PRIMARY KEY (account_id, order_id, position)`
- `FOREIGN KEY (account_id, order_id) REFERENCES orders(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`

### order_installments

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `order_id` | `order_id INTEGER NOT NULL` |
| `installment` | `installment INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `dias` | `dias INTEGER` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |
| `observacoes` | `observacoes TEXT` |
| `forma_recebimento_id` | `forma_recebimento_id INTEGER` |
| `meio_pagamento_id` | `meio_pagamento_id INTEGER` |
| `transacao_id_externo` | `transacao_id_externo TEXT` |
| `transacao_id_pagamento_externo` | `transacao_id_pagamento_externo TEXT` |

- `PRIMARY KEY (account_id, order_id, installment)`
- `FOREIGN KEY (account_id, order_id) REFERENCES orders(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, forma_recebimento_id) REFERENCES receipt_methods(account_id, id)`
- `FOREIGN KEY (account_id, meio_pagamento_id) REFERENCES payment_means(account_id, id)`

### order_integrated_payments

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `order_id` | `order_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `tipo_pagamento` | `tipo_pagamento INTEGER` |
| `codigo_bandeira` | `codigo_bandeira INTEGER` |
| `codigo_autorizacao` | `codigo_autorizacao TEXT` |
| `cnpj_intermediador` | `cnpj_intermediador TEXT` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |

- `PRIMARY KEY (account_id, order_id, position)`
- `FOREIGN KEY (account_id, order_id) REFERENCES orders(account_id, id) ON DELETE CASCADE`

### order_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `order_id` | `order_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |

- `PRIMARY KEY (account_id, order_id, position)`
- `FOREIGN KEY (account_id, order_id) REFERENCES orders(account_id, id) ON DELETE CASCADE`

### separations

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `data_criacao` | `data_criacao TEXT` |
| `data_checkout` | `data_checkout TEXT` |
| `data_emissao` | `data_emissao TEXT` |
| `data_separacao` | `data_separacao TEXT` |
| `situacao` | `situacao INTEGER CHECK (situacao IN (1, 2, 3, 4))` |
| `situacao_checkout` | `situacao_checkout INTEGER CHECK (situacao_checkout IN (1, 2))` |
| `situacao_origem` | `situacao_origem INTEGER` |
| `cliente_id` | `cliente_id INTEGER` |
| `ecommerce_id` | `ecommerce_id INTEGER` |
| `forma_envio_id` | `forma_envio_id INTEGER` |
| `forma_frete` | `forma_frete TEXT` |
| `nota_id` | `nota_id INTEGER` |
| `nota_numero` | `nota_numero INTEGER` |
| `nota_data_emissao` | `nota_data_emissao TEXT` |
| `nota_situacao` | `nota_situacao INTEGER CHECK (nota_situacao IN (1, 2, 3, 4, 5, 6, 7, 8, 9, 10))` |
| `venda_id` | `venda_id INTEGER` |
| `venda_numero` | `venda_numero INTEGER` |
| `venda_data` | `venda_data TEXT` |
| `venda_situacao` | `venda_situacao INTEGER CHECK (venda_situacao IN (8, 0, 3, 4, 1, 7, 5, 6, 10, 2, 9))` |
| `obj_origem` | `obj_origem TEXT` |
| `obj_origem_vinc` | `obj_origem_vinc TEXT` |
| `id_origem_vinc` | `id_origem_vinc INTEGER` |
| `usuario_embalador_id` | `usuario_embalador_id INTEGER` |
| `volumes` | `volumes TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, cliente_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, ecommerce_id) REFERENCES sales_channels(account_id, id)`
- `FOREIGN KEY (account_id, forma_envio_id) REFERENCES shipping_methods(account_id, id)`
- `FOREIGN KEY (account_id, nota_id) REFERENCES invoices(account_id, id)`
- `FOREIGN KEY (account_id, venda_id) REFERENCES orders(account_id, id)`
- `FOREIGN KEY (account_id, usuario_embalador_id) REFERENCES users(account_id, id)`

### separation_items

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `separation_id` | `separation_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `product_id` | `product_id INTEGER` |
| `quantidade` | `quantidade REAL` |
| `info_adicional` | `info_adicional TEXT` |
| `localizacao` | `localizacao TEXT` |
| `unidade` | `unidade TEXT` |

- `PRIMARY KEY (account_id, separation_id, position)`
- `FOREIGN KEY (account_id, separation_id) REFERENCES separations(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`

### shipment_groups

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `identificacao` | `identificacao TEXT` |
| `data` | `data TEXT` |
| `forma_envio_id` | `forma_envio_id INTEGER` |
| `quantidade_objetos` | `quantidade_objetos INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, forma_envio_id) REFERENCES shipping_methods(account_id, id)`

### shipment_items

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `group_id` | `group_id INTEGER NOT NULL` |
| `expedition_id` | `expedition_id INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `data_emissao` | `data_emissao TEXT` |
| `situacao` | `situacao TEXT` |
| `tipo_objeto` | `tipo_objeto TEXT` |
| `id_objeto` | `id_objeto INTEGER` |
| `destinatario_id` | `destinatario_id INTEGER` |
| `nota_id` | `nota_id INTEGER` |
| `venda_id` | `venda_id INTEGER` |
| `logistica_codigo_rastreio` | `logistica_codigo_rastreio TEXT` |
| `logistica_url_rastreio` | `logistica_url_rastreio TEXT` |
| `logistica_valor_declarado_cents` | `logistica_valor_declarado_cents INTEGER CHECK (logistica_valor_declarado_cents >= 0)` |
| `logistica_possui_aviso_recebimento` | `logistica_possui_aviso_recebimento INTEGER CHECK (logistica_possui_aviso_recebimento IN (0, 1))` |
| `logistica_possui_valor_declarado` | `logistica_possui_valor_declarado INTEGER CHECK (logistica_possui_valor_declarado IN (0, 1))` |
| `logistica_transportador_id` | `logistica_transportador_id INTEGER` |
| `logistica_forma_frete_id` | `logistica_forma_frete_id INTEGER` |
| `volume_altura` | `volume_altura REAL` |
| `volume_comprimento` | `volume_comprimento REAL` |
| `volume_diametro` | `volume_diametro REAL` |
| `volume_largura` | `volume_largura REAL` |
| `volume_peso_bruto` | `volume_peso_bruto REAL` |
| `volume_quantidade_volumes` | `volume_quantidade_volumes INTEGER` |
| `volume_embalagem_id` | `volume_embalagem_id INTEGER` |
| `volume_embalagem_tipo` | `volume_embalagem_tipo INTEGER CHECK (volume_embalagem_tipo IN (0, 1, 2, 3))` |
| `volume_embalagem_descricao` | `volume_embalagem_descricao TEXT` |

- `PRIMARY KEY (account_id, group_id, expedition_id)`
- `FOREIGN KEY (account_id, group_id) REFERENCES shipment_groups(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, destinatario_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, nota_id) REFERENCES invoices(account_id, id)`
- `FOREIGN KEY (account_id, venda_id) REFERENCES orders(account_id, id)`
- `FOREIGN KEY (account_id, logistica_transportador_id) REFERENCES carriers(account_id, id)`
- `FOREIGN KEY (account_id, logistica_forma_frete_id) REFERENCES freight_methods(account_id, id)`

### crm_cases

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `assunto` | `assunto TEXT` |
| `data` | `data TEXT` |
| `data_atualizacao` | `data_atualizacao TEXT` |
| `arquivado` | `arquivado INTEGER CHECK (arquivado IN (0, 1))` |
| `estrela` | `estrela INTEGER CHECK (estrela IN (0, 1))` |
| `cliente_id` | `cliente_id INTEGER` |
| `cliente_nome` | `cliente_nome TEXT` |
| `cliente_codigo` | `cliente_codigo TEXT` |
| `cliente_cpf_cnpj` | `cliente_cpf_cnpj TEXT` |
| `cliente_email` | `cliente_email TEXT` |
| `cliente_telefone` | `cliente_telefone TEXT` |
| `cliente_celular` | `cliente_celular TEXT` |
| `cliente_fantasia` | `cliente_fantasia TEXT` |
| `cliente_rg` | `cliente_rg TEXT` |
| `cliente_inscricao_estadual` | `cliente_inscricao_estadual TEXT` |
| `cliente_status_crm` | `cliente_status_crm TEXT CHECK (cliente_status_crm IN ('L', 'P', 'C', 'I'))` |
| `cliente_tipo_pessoa` | `cliente_tipo_pessoa TEXT CHECK (cliente_tipo_pessoa IN ('J', 'F', 'E', 'X'))` |
| `cliente_endereco_logradouro` | `cliente_endereco_logradouro TEXT` |
| `cliente_endereco_numero` | `cliente_endereco_numero TEXT` |
| `cliente_endereco_complemento` | `cliente_endereco_complemento TEXT` |
| `cliente_endereco_bairro` | `cliente_endereco_bairro TEXT` |
| `cliente_endereco_municipio` | `cliente_endereco_municipio TEXT` |
| `cliente_endereco_uf` | `cliente_endereco_uf TEXT` |
| `cliente_endereco_cep` | `cliente_endereco_cep TEXT` |
| `cliente_endereco_pais` | `cliente_endereco_pais TEXT` |
| `cliente_pessoa_nome` | `cliente_pessoa_nome TEXT` |
| `cliente_pessoa_email` | `cliente_pessoa_email TEXT` |
| `cliente_pessoa_telefone` | `cliente_pessoa_telefone TEXT` |
| `cliente_pessoa_ramal` | `cliente_pessoa_ramal TEXT` |
| `cliente_pessoa_departamento` | `cliente_pessoa_departamento TEXT` |
| `estagio_id` | `estagio_id INTEGER` |
| `proxima_acao_descricao` | `proxima_acao_descricao TEXT` |
| `proxima_acao_data` | `proxima_acao_data TEXT` |
| `proxima_acao_tipo` | `proxima_acao_tipo TEXT CHECK (proxima_acao_tipo IN ('D', 'Q', 'E', 'N'))` |
| `total_acoes` | `total_acoes INTEGER` |
| `total_anotacoes` | `total_anotacoes INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, cliente_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, estagio_id) REFERENCES crm_stages(account_id, id)`

### crm_actions

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `case_id` | `case_id INTEGER NOT NULL` |
| `action_id` | `action_id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `data` | `data TEXT` |
| `data_criacao` | `data_criacao TEXT` |
| `data_concluida` | `data_concluida TEXT` |
| `acao_concluida` | `acao_concluida INTEGER CHECK (acao_concluida IN (0, 1))` |
| `tipo_data` | `tipo_data TEXT CHECK (tipo_data IN ('D', 'Q', 'E', 'N'))` |
| `usuario_id` | `usuario_id INTEGER` |
| `responsavel_id` | `responsavel_id INTEGER` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, case_id, action_id)`
- `FOREIGN KEY (account_id, case_id) REFERENCES crm_cases(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, usuario_id) REFERENCES users(account_id, id)`
- `FOREIGN KEY (account_id, responsavel_id) REFERENCES users(account_id, id)`

### crm_notes

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `case_id` | `case_id INTEGER NOT NULL` |
| `note_id` | `note_id INTEGER NOT NULL` |
| `anotacao` | `anotacao TEXT` |
| `data` | `data TEXT` |
| `usuario_id` | `usuario_id INTEGER` |

- `PRIMARY KEY (account_id, case_id, note_id)`
- `FOREIGN KEY (account_id, case_id) REFERENCES crm_cases(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, usuario_id) REFERENCES users(account_id, id)`

### crm_case_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `case_id` | `case_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `cor` | `cor TEXT` |

- `PRIMARY KEY (account_id, case_id, position)`
- `FOREIGN KEY (account_id, case_id) REFERENCES crm_cases(account_id, id) ON DELETE CASCADE`

### payables

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `data_vencimento` | `data_vencimento TEXT` |
| `data_competencia` | `data_competencia TEXT` |
| `data_liquidacao` | `data_liquidacao TEXT` |
| `historico` | `historico TEXT` |
| `numero_documento` | `numero_documento TEXT` |
| `serie_documento` | `serie_documento TEXT` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |
| `saldo_cents` | `saldo_cents INTEGER CHECK (saldo_cents >= 0)` |
| `juros_cents` | `juros_cents INTEGER CHECK (juros_cents >= 0)` |
| `multa_cents` | `multa_cents INTEGER CHECK (multa_cents >= 0)` |
| `valor_pago_cents` | `valor_pago_cents INTEGER CHECK (valor_pago_cents >= 0)` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('aberto', 'cancelada', 'pago', 'parcial', 'prevista', 'atrasadas', 'emissao'))` |
| `dia_vencimento` | `dia_vencimento INTEGER` |
| `dia_semana_vencimento` | `dia_semana_vencimento INTEGER CHECK (dia_semana_vencimento IN (0, 1, 2, 3, 4, 5, 6))` |
| `ocorrencia` | `ocorrencia TEXT CHECK (ocorrencia IN ('U', 'W', 'Q', 'M', 'T', 'S', 'A', 'P'))` |
| `quantidade_parcelas` | `quantidade_parcelas INTEGER` |
| `contato_id` | `contato_id INTEGER` |
| `categoria_id` | `categoria_id INTEGER` |
| `forma_pagamento_id` | `forma_pagamento_id INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id)`
- `FOREIGN KEY (account_id, forma_pagamento_id) REFERENCES payment_methods(account_id, id)`

### payable_receipts

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `payable_id` | `payable_id INTEGER NOT NULL` |
| `receipt_id` | `receipt_id INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `id_conta` | `id_conta TEXT` |
| `tipo` | `tipo INTEGER` |
| `valor_pago_cents` | `valor_pago_cents INTEGER CHECK (valor_pago_cents >= 0)` |
| `valor_acrescimo_cents` | `valor_acrescimo_cents INTEGER CHECK (valor_acrescimo_cents >= 0)` |
| `valor_desconto_cents` | `valor_desconto_cents INTEGER CHECK (valor_desconto_cents >= 0)` |
| `valor_juro_cents` | `valor_juro_cents INTEGER CHECK (valor_juro_cents >= 0)` |
| `valor_taxa_cents` | `valor_taxa_cents INTEGER CHECK (valor_taxa_cents >= 0)` |

- `PRIMARY KEY (account_id, payable_id, receipt_id)`
- `FOREIGN KEY (account_id, payable_id) REFERENCES payables(account_id, id) ON DELETE CASCADE`

### payable_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `payable_id` | `payable_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |

- `PRIMARY KEY (account_id, payable_id, position)`
- `FOREIGN KEY (account_id, payable_id) REFERENCES payables(account_id, id) ON DELETE CASCADE`

### receivables

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `data_vencimento` | `data_vencimento TEXT` |
| `data_competencia` | `data_competencia TEXT` |
| `data_liquidacao` | `data_liquidacao TEXT` |
| `data_atualizacao` | `data_atualizacao TEXT` |
| `historico` | `historico TEXT` |
| `numero_documento` | `numero_documento TEXT` |
| `serie_documento` | `serie_documento TEXT` |
| `numero_banco` | `numero_banco TEXT` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |
| `saldo_cents` | `saldo_cents INTEGER CHECK (saldo_cents >= 0)` |
| `juros_cents` | `juros_cents INTEGER CHECK (juros_cents >= 0)` |
| `multa_cents` | `multa_cents INTEGER CHECK (multa_cents >= 0)` |
| `valor_pago_cents` | `valor_pago_cents INTEGER CHECK (valor_pago_cents >= 0)` |
| `taxa_cents` | `taxa_cents INTEGER CHECK (taxa_cents >= 0)` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('aberto', 'cancelada', 'pago', 'parcial', 'prevista', 'atrasadas', 'emissao'))` |
| `dia_vencimento` | `dia_vencimento INTEGER` |
| `dia_semana_vencimento` | `dia_semana_vencimento INTEGER CHECK (dia_semana_vencimento IN (0, 1, 2, 3, 4, 5, 6))` |
| `ocorrencia` | `ocorrencia TEXT CHECK (ocorrencia IN ('U', 'W', 'Q', 'M', 'T', 'S', 'A', 'P'))` |
| `quantidade_parcelas` | `quantidade_parcelas INTEGER` |
| `quantidade_parcelas_antecipadas` | `quantidade_parcelas_antecipadas INTEGER` |
| `link_boleto` | `link_boleto TEXT` |
| `contato_id` | `contato_id INTEGER` |
| `categoria_id` | `categoria_id INTEGER` |
| `forma_recebimento_id` | `forma_recebimento_id INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id)`
- `FOREIGN KEY (account_id, forma_recebimento_id) REFERENCES receipt_methods(account_id, id)`

### receivable_receipts

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `receivable_id` | `receivable_id INTEGER NOT NULL` |
| `receipt_id` | `receipt_id INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `id_conta` | `id_conta TEXT` |
| `tipo` | `tipo INTEGER` |
| `valor_pago_cents` | `valor_pago_cents INTEGER CHECK (valor_pago_cents >= 0)` |
| `valor_acrescimo_cents` | `valor_acrescimo_cents INTEGER CHECK (valor_acrescimo_cents >= 0)` |
| `valor_desconto_cents` | `valor_desconto_cents INTEGER CHECK (valor_desconto_cents >= 0)` |
| `valor_juro_cents` | `valor_juro_cents INTEGER CHECK (valor_juro_cents >= 0)` |
| `valor_taxa_cents` | `valor_taxa_cents INTEGER CHECK (valor_taxa_cents >= 0)` |

- `PRIMARY KEY (account_id, receivable_id, receipt_id)`
- `FOREIGN KEY (account_id, receivable_id) REFERENCES receivables(account_id, id) ON DELETE CASCADE`

### receivable_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `receivable_id` | `receivable_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |

- `PRIMARY KEY (account_id, receivable_id, position)`
- `FOREIGN KEY (account_id, receivable_id) REFERENCES receivables(account_id, id) ON DELETE CASCADE`

### cash_entries

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `data_competencia` | `data_competencia TEXT` |
| `historico` | `historico TEXT` |
| `tipo` | `tipo TEXT CHECK (tipo IN ('D', 'C', 'S'))` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |
| `conta_id` | `conta_id INTEGER` |
| `contato_id` | `contato_id INTEGER` |
| `categoria_id` | `categoria_id INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, conta_id) REFERENCES financial_accounts(account_id, id)`
- `FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id)`

### cash_attachments

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `entry_id` | `entry_id INTEGER NOT NULL` |
| `attachment_id` | `attachment_id INTEGER NOT NULL` |
| `externo` | `externo INTEGER CHECK (externo IN (0, 1))` |
| `url` | `url TEXT` |

- `PRIMARY KEY (account_id, entry_id, attachment_id)`
- `FOREIGN KEY (account_id, entry_id) REFERENCES cash_entries(account_id, id) ON DELETE CASCADE`

### cash_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `entry_id` | `entry_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |

- `PRIMARY KEY (account_id, entry_id, position)`
- `FOREIGN KEY (account_id, entry_id) REFERENCES cash_entries(account_id, id) ON DELETE CASCADE`

### bank_statements

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `arquivo` | `arquivo TEXT` |
| `conta_id` | `conta_id INTEGER` |
| `total_lancamentos` | `total_lancamentos INTEGER` |
| `total_lancamentos_conciliados` | `total_lancamentos_conciliados INTEGER` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, conta_id) REFERENCES financial_accounts(account_id, id)`

### statement_movements

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `statement_id` | `statement_id INTEGER NOT NULL` |
| `movement_id` | `movement_id INTEGER NOT NULL` |
| `data` | `data TEXT` |
| `historico` | `historico TEXT` |
| `tipo` | `tipo TEXT CHECK (tipo IN ('D', 'C', 'S'))` |
| `valor_cents` | `valor_cents INTEGER CHECK (valor_cents >= 0)` |
| `situacao` | `situacao INTEGER CHECK (situacao IN (0, 1, 2, 3))` |
| `contato_id` | `contato_id INTEGER` |
| `categoria_id` | `categoria_id INTEGER` |
| `lancamento_caixa_id` | `lancamento_caixa_id INTEGER` |

- `PRIMARY KEY (account_id, statement_id, movement_id)`
- `FOREIGN KEY (account_id, statement_id) REFERENCES bank_statements(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id)`
- `FOREIGN KEY (account_id, lancamento_caixa_id) REFERENCES cash_entries(account_id, id)`

### accounting_accounts

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`

### purchase_order

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `order_number` | `order_number TEXT` |
| `numero_pedido` | `numero_pedido TEXT` |
| `order_date` | `order_date TEXT` |
| `expected_date` | `expected_date TEXT` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('0', '1', '2', '3'))` |
| `supplier_contact_id` | `supplier_contact_id INTEGER` |
| `category_id` | `category_id INTEGER` |
| `freight_cents` | `freight_cents INTEGER CHECK (freight_cents >= 0)` |
| `pv_frete_cents` | `pv_frete_cents INTEGER CHECK (pv_frete_cents >= 0)` |
| `freight_paid_by` | `freight_paid_by TEXT CHECK (freight_paid_by IN ('R', 'D', 'T', '3', '4', 'S'))` |
| `discount_text` | `discount_text TEXT` |
| `products_total_cents` | `products_total_cents INTEGER CHECK (products_total_cents >= 0)` |
| `order_total_cents` | `order_total_cents INTEGER CHECK (order_total_cents >= 0)` |
| `observacoes` | `observacoes TEXT` |
| `observacoes_internas` | `observacoes_internas TEXT` |
| `invoice_id` | `invoice_id INTEGER` |
| `invoice_number` | `invoice_number TEXT` |
| `invoice_nature` | `invoice_nature TEXT` |
| `invoice_date` | `invoice_date TEXT` |
| `invoice_total_cents` | `invoice_total_cents INTEGER CHECK (invoice_total_cents >= 0)` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, supplier_contact_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, category_id) REFERENCES categories(account_id, id)`

### purchase_order_item

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `purchase_order_id` | `purchase_order_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `product_id` | `product_id INTEGER` |
| `quantity` | `quantity REAL` |
| `unit_price_cents` | `unit_price_cents INTEGER CHECK (unit_price_cents >= 0)` |
| `ipi_cents` | `ipi_cents INTEGER CHECK (ipi_cents >= 0)` |
| `gtin` | `gtin TEXT` |

- `PRIMARY KEY (account_id, purchase_order_id, position)`
- `FOREIGN KEY (account_id, purchase_order_id) REFERENCES purchase_order(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`

### purchase_order_installment

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `purchase_order_id` | `purchase_order_id INTEGER NOT NULL` |
| `number` | `number INTEGER NOT NULL` |
| `installment_id` | `installment_id INTEGER` |
| `due_date` | `due_date TEXT` |
| `days` | `days INTEGER` |
| `amount_cents` | `amount_cents INTEGER CHECK (amount_cents >= 0)` |
| `notes` | `notes TEXT` |
| `payment_method` | `payment_method TEXT CHECK (payment_method IN ('1','2','3','4','5','10','11','12','13','14','15','16','17','18','19','20','90','99'))` |
| `accounting_account_id` | `accounting_account_id INTEGER` |

- `PRIMARY KEY (account_id, purchase_order_id, number)`
- `FOREIGN KEY (account_id, purchase_order_id) REFERENCES purchase_order(account_id, id) ON DELETE CASCADE`
- `FOREIGN KEY (account_id, accounting_account_id) REFERENCES accounting_accounts(account_id, id)`

### purchase_order_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `order_id` | `order_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |

- `PRIMARY KEY (account_id, order_id, position)`
- `FOREIGN KEY (account_id, order_id) REFERENCES purchase_order(account_id, id) ON DELETE CASCADE`

### service_orders

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `numero_ordem_servico` | `numero_ordem_servico TEXT` |
| `data` | `data TEXT` |
| `data_prevista` | `data_prevista TEXT` |
| `data_conclusao` | `data_conclusao TEXT` |
| `situacao` | `situacao TEXT CHECK (situacao IN ('4', '3', '0', '2', '1', '5', '6', '7'))` |
| `contato_id` | `contato_id INTEGER` |
| `vendedor_id` | `vendedor_id INTEGER` |
| `categoria_id` | `categoria_id INTEGER` |
| `forma_recebimento_id` | `forma_recebimento_id INTEGER` |
| `id_forma` | `id_forma INTEGER` |
| `deposito_id` | `deposito_id INTEGER` |
| `lista_preco_id` | `lista_preco_id INTEGER` |
| `id_conta_contabil` | `id_conta_contabil INTEGER` |
| `id_local_prestacao` | `id_local_prestacao TEXT` |
| `desconto` | `desconto TEXT` |
| `total_ordem_servico` | `total_ordem_servico TEXT` |
| `total_pecas` | `total_pecas TEXT` |
| `total_servicos` | `total_servicos TEXT` |
| `alq_comissao` | `alq_comissao REAL` |
| `vlr_comissao_cents` | `vlr_comissao_cents INTEGER CHECK (vlr_comissao_cents >= 0)` |
| `tecnico` | `tecnico TEXT` |
| `orcado` | `orcado INTEGER CHECK (orcado IN (0, 1))` |
| `orcar` | `orcar INTEGER CHECK (orcar IN (0, 1))` |
| `equipamento` | `equipamento TEXT` |
| `equipamento_serie` | `equipamento_serie TEXT` |
| `descricao_problema` | `descricao_problema TEXT` |
| `observacoes` | `observacoes TEXT` |
| `observacoes_internas` | `observacoes_internas TEXT` |
| `observacoes_servico` | `observacoes_servico TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |
| `detail_state` | `detail_state TEXT NOT NULL DEFAULT 'list' CHECK (detail_state IN ('list', 'detail'))` |
| `detail_synced_at` | `detail_synced_at TEXT` |
| `list_seen_at` | `list_seen_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, contato_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, vendedor_id) REFERENCES contacts(account_id, id)`
- `FOREIGN KEY (account_id, categoria_id) REFERENCES revenue_expense_categories(account_id, id)`
- `FOREIGN KEY (account_id, forma_recebimento_id) REFERENCES receipt_methods(account_id, id)`
- `FOREIGN KEY (account_id, deposito_id) REFERENCES deposits(account_id, id)`
- `FOREIGN KEY (account_id, lista_preco_id) REFERENCES price_lists(account_id, id)`

### service_order_markers

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `order_id` | `order_id INTEGER NOT NULL` |
| `position` | `position INTEGER NOT NULL` |
| `descricao` | `descricao TEXT` |

- `PRIMARY KEY (account_id, order_id, position)`
- `FOREIGN KEY (account_id, order_id) REFERENCES service_orders(account_id, id) ON DELETE CASCADE`

### product_change_logs

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `log_id` | `log_id INTEGER NOT NULL` |
| `acao` | `acao TEXT` |
| `data_hora` | `data_hora TEXT` |
| `descricao_origem` | `descricao_origem TEXT` |
| `origem` | `origem TEXT` |
| `nome_usuario` | `nome_usuario TEXT` |

- `PRIMARY KEY (account_id, product_id, log_id)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id) ON DELETE CASCADE`

### stock_movement

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `id` | `id INTEGER NOT NULL` |
| `product_id` | `product_id INTEGER NOT NULL` |
| `deposit_id` | `deposit_id INTEGER` |
| `movement_type` | `movement_type TEXT CHECK (movement_type IN ('E', 'S', 'B'))` |
| `quantity` | `quantity REAL CHECK (quantity > 0)` |
| `unit_cost_cents` | `unit_cost_cents INTEGER CHECK (unit_cost_cents >= 0)` |
| `occurred_at` | `occurred_at TEXT` |
| `origin_code` | `origin_code TEXT` |
| `origin_label` | `origin_label TEXT` |
| `origin_document_type` | `origin_document_type TEXT` |
| `origin_document_id` | `origin_document_id INTEGER` |
| `note` | `note TEXT` |
| `user_name` | `user_name TEXT` |
| `is_stub` | `is_stub INTEGER NOT NULL DEFAULT 0 CHECK (is_stub IN (0, 1))` |
| `synced_at` | `synced_at TEXT` |
| `deleted_at` | `deleted_at TEXT` |

- `PRIMARY KEY (account_id, id)`
- `FOREIGN KEY (account_id, product_id) REFERENCES products(account_id, id)`
- `FOREIGN KEY (account_id, deposit_id) REFERENCES deposits(account_id, id)`

### account_info

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT PRIMARY KEY REFERENCES accounts(id)` |
| `cpf_cnpj` | `cpf_cnpj TEXT` |
| `email` | `email TEXT` |
| `razao_social` | `razao_social TEXT` |
| `fantasia` | `fantasia TEXT` |
| `fone` | `fone TEXT` |
| `inscricao_estadual` | `inscricao_estadual TEXT` |
| `regime_tributario` | `regime_tributario INTEGER CHECK (regime_tributario IN (1, 2, 3, 4))` |
| `endereco_empresa_logradouro` | `endereco_empresa_logradouro TEXT` |
| `endereco_empresa_numero` | `endereco_empresa_numero TEXT` |
| `endereco_empresa_complemento` | `endereco_empresa_complemento TEXT` |
| `endereco_empresa_bairro` | `endereco_empresa_bairro TEXT` |
| `endereco_empresa_municipio` | `endereco_empresa_municipio TEXT` |
| `endereco_empresa_uf` | `endereco_empresa_uf TEXT` |
| `endereco_empresa_cep` | `endereco_empresa_cep TEXT` |
| `endereco_empresa_pais` | `endereco_empresa_pais TEXT` |
| `synced_at` | `synced_at TEXT` |

### sync_progress

| Column | Definition |
| --- | --- |
| `account_id` | `account_id TEXT NOT NULL REFERENCES accounts(id)` |
| `endpoint` | `endpoint TEXT NOT NULL` |
| `stage` | `stage INTEGER` |
| `state` | `state TEXT NOT NULL CHECK (state IN ('pending', 'running', 'paused', 'done', 'error'))` |
| `expected_total` | `expected_total INTEGER` |
| `rows_done` | `rows_done INTEGER NOT NULL DEFAULT 0` |
| `stubs_pending` | `stubs_pending INTEGER NOT NULL DEFAULT 0` |
| `watermark` | `watermark TEXT` |
| `pass_started_at` | `pass_started_at TEXT` |
| `full_completed` | `full_completed INTEGER NOT NULL DEFAULT 0` |
| `pass_rejected` | `pass_rejected INTEGER NOT NULL DEFAULT 0` |
| `last_success_at` | `last_success_at TEXT` |
| `last_error` | `last_error TEXT` |
| `next_attempt_at` | `next_attempt_at TEXT` |
| `updated_at` | `updated_at TEXT` |

- `PRIMARY KEY (account_id, endpoint)`

### sync_event

| Column | Definition |
| --- | --- |
| `id` | `id INTEGER PRIMARY KEY AUTOINCREMENT` |
| `account_id` | `account_id TEXT REFERENCES accounts(id)` |
| `endpoint` | `endpoint TEXT` |
| `kind` | `kind TEXT` |
| `fetched` | `fetched INTEGER` |
| `written` | `written INTEGER` |
| `stubbed` | `stubbed INTEGER` |
| `rejected` | `rejected INTEGER` |
| `requests` | `requests INTEGER` |
| `rate_remaining` | `rate_remaining INTEGER` |
| `duration_ms` | `duration_ms INTEGER` |
| `message` | `message TEXT` |
| `created_at` | `created_at TEXT` |

## Indexes

- `contacts_by_tax_id` on `contacts` (account_id, cpf_cnpj)
- `products_by_sku` on `products` (account_id, sku)
- `orders_by_number` on `orders` (account_id, numero_pedido)
- `stock_movement_by_product_time` on `stock_movement` (account_id, product_id, occurred_at)
- `stock_movement_by_origin` on `stock_movement` (account_id, origin_document_type, origin_document_id)
- `sync_event_by_account_time` on `sync_event` (account_id, created_at)

## Embedded customer snapshots and current limitations

`orders` and `invoices` store the documented customer snapshot in `cliente_*` columns independently of the referenced contact. Invoice seller names are stored in `vendedor_nome`. List and detail payloads update carried snapshot members; an absent member preserves its previous value and an explicit null clears it. Snapshot values never update contacts.

Invoice list and detail writes replace `invoice_items` atomically, keyed by account, invoice and position; nullable item IDs are accepted and non-null IDs are unique per invoice. The independently fetched `invoice_item_details` rows are not deleted when the parent item array is replaced. This schema is not yet a complete mirror of all documented embedded objects.

Purchase-order documents keep contact snapshot fields in `purchase_order.contato_*`, category name/path in `categoria_nome` and `categoria_caminho_completo`, and product SKU and description in `purchase_order_item.produto_sku` and `produto_descricao`. Contact and product stubs are created only by account-scoped ID; snapshots do not update those entity rows. Purchase-order completeness remains interim; installment number is used as the current child key.
