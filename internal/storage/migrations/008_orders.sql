-- References from order responses can be less complete than a resource detail.
DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY[
  'contato', 'produto', 'transportador', 'vendedor', 'deposito', 'forma_envio', 'forma_frete',
  'lista_preco', 'natureza_operacao', 'intermediador', 'forma_recebimento',
  'meio_pagamento', 'categoria_receita_despesa', 'nota_fiscal', 'ecommerce'
 ] LOOP
  EXECUTE format('CREATE TABLE replica.%I (
   id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
   account_id uuid NOT NULL REFERENCES accounts(id),
   olist_id bigint NOT NULL CHECK (olist_id > 0),
   nome text,
   detail_loaded boolean NOT NULL DEFAULT false,
   raw jsonb NOT NULL,
   synced_at timestamptz NOT NULL DEFAULT now(),
   olist_updated_at timestamptz,
   deleted_at timestamptz,
   revision bigint NOT NULL,
   UNIQUE (account_id, olist_id)
  )', resource);
  IF resource = 'contato' THEN
   ALTER TABLE replica.contato ADD COLUMN codigo text, ADD COLUMN cpf_cnpj text;
  ELSIF resource = 'produto' THEN
   ALTER TABLE replica.produto ADD COLUMN sku text;
  END IF;
  PERFORM replica.protect_table(format('replica.%I', resource)::regclass);
 END LOOP;
END $$;

CREATE TABLE replica.pedido (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 contato_id bigint REFERENCES replica.contato(id),
 transportador_id bigint REFERENCES replica.transportador(id),
 vendedor_id bigint REFERENCES replica.vendedor(id),
 deposito_id bigint REFERENCES replica.deposito(id),
 forma_envio_id bigint REFERENCES replica.forma_envio(id),
 forma_frete_id bigint REFERENCES replica.forma_frete(id),
 lista_preco_id bigint REFERENCES replica.lista_preco(id),
 natureza_operacao_id bigint REFERENCES replica.natureza_operacao(id),
 intermediador_id bigint REFERENCES replica.intermediador(id),
 forma_recebimento_id bigint REFERENCES replica.forma_recebimento(id),
 meio_pagamento_id bigint REFERENCES replica.meio_pagamento(id),
 categoria_receita_despesa_id bigint REFERENCES replica.categoria_receita_despesa(id),
 nota_fiscal_id bigint REFERENCES replica.nota_fiscal(id),
 ecommerce_id bigint REFERENCES replica.ecommerce(id),
 numero bigint,
 situacao bigint,
 origem bigint,
 valor numeric,
 data_criacao text,
 numero_ecommerce text,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 detail jsonb,
 markers jsonb,
 markers_revision bigint,
 detail_pending boolean NOT NULL DEFAULT false,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);
SELECT replica.protect_table('replica.pedido');
SELECT replica.protect_reference('replica.pedido', 'contato_id');
SELECT replica.protect_reference('replica.pedido', 'transportador_id');
SELECT replica.protect_reference('replica.pedido', 'vendedor_id');
SELECT replica.protect_reference('replica.pedido', 'deposito_id');
SELECT replica.protect_reference('replica.pedido', 'forma_envio_id');
SELECT replica.protect_reference('replica.pedido', 'forma_frete_id');
SELECT replica.protect_reference('replica.pedido', 'lista_preco_id');
SELECT replica.protect_reference('replica.pedido', 'natureza_operacao_id');
SELECT replica.protect_reference('replica.pedido', 'intermediador_id');
SELECT replica.protect_reference('replica.pedido', 'forma_recebimento_id');
SELECT replica.protect_reference('replica.pedido', 'meio_pagamento_id');
SELECT replica.protect_reference('replica.pedido', 'categoria_receita_despesa_id');
SELECT replica.protect_reference('replica.pedido', 'nota_fiscal_id');
SELECT replica.protect_reference('replica.pedido', 'ecommerce_id');
CREATE INDEX pedido_list_position ON replica.pedido (account_id, list_position);
CREATE INDEX pedido_detail_pending ON replica.pedido (account_id, data_criacao DESC, olist_id DESC) WHERE detail_pending;

CREATE TABLE replica.pedido_item (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 pedido_id bigint NOT NULL REFERENCES replica.pedido(id),
 produto_id bigint REFERENCES replica.produto(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 quantidade numeric,
 valor_unitario numeric,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (pedido_id, ordinal)
);
SELECT replica.protect_table('replica.pedido_item');
SELECT replica.protect_reference('replica.pedido_item', 'pedido_id');
SELECT replica.protect_reference('replica.pedido_item', 'produto_id');

CREATE TABLE replica.pedido_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);
SELECT replica.protect_table('replica.pedido_scan');
