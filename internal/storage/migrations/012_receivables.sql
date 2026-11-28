CREATE TABLE replica.conta_receber (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 contato_id bigint REFERENCES replica.contato(id),
 categoria_receita_despesa_id bigint REFERENCES replica.categoria_receita_despesa(id),
 forma_recebimento_id bigint REFERENCES replica.forma_recebimento(id),
 situacao text,
 data_emissao date,
 data_vencimento date,
 numero_documento text,
 serie_documento text,
 numero_banco text,
 valor numeric,
 saldo numeric,
 valor_pago numeric,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 detail jsonb,
 detail_pending boolean NOT NULL DEFAULT false,
 markers jsonb,
 markers_revision bigint,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);
SELECT replica.protect_table('replica.conta_receber');
SELECT replica.protect_reference('replica.conta_receber', 'contato_id');
SELECT replica.protect_reference('replica.conta_receber', 'categoria_receita_despesa_id');
SELECT replica.protect_reference('replica.conta_receber', 'forma_recebimento_id');
CREATE INDEX conta_receber_list_position ON replica.conta_receber (account_id, list_position);
CREATE INDEX conta_receber_pending_detail ON replica.conta_receber (account_id, data_emissao DESC, olist_id DESC) WHERE detail_pending AND deleted_at IS NULL;

CREATE TABLE replica.conta_receber_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);
SELECT replica.protect_table('replica.conta_receber_scan');
