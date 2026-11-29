DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY['financial_accounts', 'bank_accounts', 'users', 'services', 'company_details', 'crm_stages', 'crm_subjects'] LOOP
  EXECUTE format('CREATE TABLE replica.%I (
   id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
   account_id uuid NOT NULL REFERENCES accounts(id),
   olist_id bigint NOT NULL CHECK (olist_id > 0),
   name text,
   detail_loaded boolean NOT NULL DEFAULT false,
   raw jsonb NOT NULL,
   synced_at timestamptz NOT NULL DEFAULT now(),
   olist_updated_at timestamptz,
   deleted_at timestamptz,
   revision bigint NOT NULL,
   UNIQUE (account_id, olist_id)
  )', resource);
 END LOOP;
 FOREACH resource IN ARRAY ARRAY['financial_accounts', 'bank_accounts', 'revenue_expense_categories', 'intermediaries',
  'users', 'services', 'company_details', 'crm_stages', 'crm_subjects'] LOOP
  EXECUTE format('ALTER TABLE replica.%I ADD COLUMN list_item jsonb, ADD COLUMN list_revision bigint,
   ADD COLUMN list_position bigint, ADD COLUMN scan_revision bigint, ADD COLUMN missed_scans smallint NOT NULL DEFAULT 0', resource);
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, list_position)', resource);
  EXECUTE format('CREATE TABLE replica.%I (
   account_id uuid PRIMARY KEY REFERENCES accounts(id),
   revision bigint NOT NULL,
   ready boolean NOT NULL DEFAULT false
  )', resource || '_scan');
  PERFORM replica.protect_table(format('replica.%I', resource || '_scan')::regclass);
 END LOOP;
 FOREACH resource IN ARRAY ARRAY['intermediaries', 'services', 'crm_stages', 'crm_subjects'] LOOP
  EXECUTE format('ALTER TABLE replica.%I ADD COLUMN detail jsonb,
   ADD COLUMN detail_pending boolean NOT NULL DEFAULT false, ADD COLUMN detail_checked_at timestamptz', resource);
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, list_revision DESC NULLS LAST, olist_id DESC)
   WHERE detail_pending AND deleted_at IS NULL', resource);
 END LOOP;
END $$;

ALTER TABLE replica.financial_accounts
 ADD COLUMN description text GENERATED ALWAYS AS (raw->>'descricao') VIRTUAL,
 ADD COLUMN status text;

ALTER TABLE replica.bank_accounts
 ADD COLUMN description text GENERATED ALWAYS AS (raw->>'descricao') VIRTUAL,
 ADD COLUMN bank_code text GENERATED ALWAYS AS (raw#>>'{banco,codigo}') VIRTUAL,
 ADD COLUMN bank_description text GENERATED ALWAYS AS (raw#>>'{banco,descricao}') VIRTUAL;

ALTER TABLE replica.revenue_expense_categories
 ADD COLUMN description text GENERATED ALWAYS AS (raw->>'descricao') VIRTUAL,
 ADD COLUMN "group" text GENERATED ALWAYS AS (raw->>'grupo') VIRTUAL;
GRANT SELECT (description, "group", list_item, list_revision, list_position, scan_revision, missed_scans)
 ON replica.revenue_expense_categories TO gateway_replica_reader;

ALTER TABLE replica.intermediaries
 ADD COLUMN cnpj text GENERATED ALWAYS AS (raw->>'cnpj') VIRTUAL,
 ADD COLUMN sales_channel text GENERATED ALWAYS AS (raw->>'canalVenda') VIRTUAL;
GRANT SELECT (cnpj, sales_channel, list_item, list_revision, list_position, scan_revision, missed_scans,
 detail, detail_pending, detail_checked_at) ON replica.intermediaries TO gateway_replica_reader;

-- Earlier order dependency loads already captured complete intermediary details.
UPDATE replica.intermediaries SET detail=raw, detail_checked_at=synced_at WHERE detail_loaded;

ALTER TABLE replica.users
 ADD COLUMN email text GENERATED ALWAYS AS (raw->>'email') VIRTUAL,
 ADD COLUMN communication_email text GENERATED ALWAYS AS (raw->>'emailComunicacao') VIRTUAL,
 ADD COLUMN type text;

ALTER TABLE replica.services
 ADD COLUMN code text GENERATED ALWAYS AS (raw->>'codigo') VIRTUAL,
 ADD COLUMN price numeric GENERATED ALWAYS AS ((raw->>'preco')::numeric) STORED,
 ADD COLUMN status text,
 ADD COLUMN additional_description text GENERATED ALWAYS AS (raw->>'descricaoComplementar') VIRTUAL,
 ADD COLUMN notes text GENERATED ALWAYS AS (raw->>'observacoes') VIRTUAL,
 ADD COLUMN unit text GENERATED ALWAYS AS (raw->>'unidade') VIRTUAL,
 ADD COLUMN sped_item_type text GENERATED ALWAYS AS (raw->>'tipoItemSped') VIRTUAL,
 ADD COLUMN nbs text GENERATED ALWAYS AS (raw->>'nbs') VIRTUAL,
 ADD COLUMN service_list_code text GENERATED ALWAYS AS (raw->>'codigoListaServicos') VIRTUAL;

ALTER TABLE replica.company_details
 ADD CONSTRAINT company_details_singleton_check CHECK (olist_id = 1),
 ADD COLUMN legal_name text GENERATED ALWAYS AS (raw->>'razaoSocial') VIRTUAL,
 ADD COLUMN tax_id text GENERATED ALWAYS AS (raw->>'cpfCnpj') VIRTUAL,
 ADD COLUMN trade_name text GENERATED ALWAYS AS (raw->>'fantasia') VIRTUAL,
 ADD COLUMN phone text GENERATED ALWAYS AS (raw->>'fone') VIRTUAL,
 ADD COLUMN email text GENERATED ALWAYS AS (raw->>'email') VIRTUAL,
 ADD COLUMN state_registration text GENERATED ALWAYS AS (raw->>'inscricaoEstadual') VIRTUAL,
 ADD COLUMN tax_regime text,
 ADD COLUMN address text GENERATED ALWAYS AS (raw#>>'{enderecoEmpresa,endereco}') VIRTUAL,
 ADD COLUMN address_number text GENERATED ALWAYS AS (raw#>>'{enderecoEmpresa,numero}') VIRTUAL,
 ADD COLUMN address_complement text GENERATED ALWAYS AS (raw#>>'{enderecoEmpresa,complemento}') VIRTUAL,
 ADD COLUMN address_neighborhood text GENERATED ALWAYS AS (raw#>>'{enderecoEmpresa,bairro}') VIRTUAL,
 ADD COLUMN address_municipality text GENERATED ALWAYS AS (raw#>>'{enderecoEmpresa,municipio}') VIRTUAL,
 ADD COLUMN address_postal_code text GENERATED ALWAYS AS (raw#>>'{enderecoEmpresa,cep}') VIRTUAL,
 ADD COLUMN address_state_code text GENERATED ALWAYS AS (raw#>>'{enderecoEmpresa,uf}') VIRTUAL,
 ADD COLUMN address_country text GENERATED ALWAYS AS (raw#>>'{enderecoEmpresa,pais}') VIRTUAL;

ALTER TABLE replica.crm_stages
 ADD COLUMN description text GENERATED ALWAYS AS (raw->>'descricao') VIRTUAL,
 ADD COLUMN "order" bigint GENERATED ALWAYS AS ((raw->>'ordem')::bigint) STORED;

ALTER TABLE replica.crm_subjects
 ADD COLUMN contact_id bigint REFERENCES replica.contacts(id),
 ADD COLUMN crm_stage_id bigint REFERENCES replica.crm_stages(id),
 ADD COLUMN subject text GENERATED ALWAYS AS (raw->>'assunto') VIRTUAL,
 ADD COLUMN star boolean GENERATED ALWAYS AS ((raw->>'estrela')::boolean) STORED,
 ADD COLUMN archived boolean GENERATED ALWAYS AS ((raw->>'arquivado')::boolean) STORED,
 ADD COLUMN date date,
 ADD COLUMN action_count bigint GENERATED ALWAYS AS ((list_item->>'totalAcoes')::bigint) STORED,
 ADD COLUMN annotation_count bigint GENERATED ALWAYS AS ((list_item->>'totalAnotacoes')::bigint) STORED,
 ADD COLUMN next_action_description text GENERATED ALWAYS AS (list_item#>>'{proximaAcao,descricao}') VIRTUAL,
 ADD COLUMN next_action_type text,
 ADD COLUMN next_action_date date,
 ADD COLUMN recent_actions_limit bigint GENERATED ALWAYS AS ((detail#>>'{acoesRecentes,limit}')::bigint) STORED,
 ADD COLUMN recent_actions_total bigint GENERATED ALWAYS AS ((detail#>>'{acoesRecentes,total}')::bigint) STORED,
 ADD COLUMN recent_annotations_limit bigint GENERATED ALWAYS AS ((detail#>>'{anotacoesRecentes,limit}')::bigint) STORED,
 ADD COLUMN recent_annotations_total bigint GENERATED ALWAYS AS ((detail#>>'{anotacoesRecentes,total}')::bigint) STORED,
 ADD COLUMN crm_stage_description text GENERATED ALWAYS AS (raw#>>'{estagio,descricao}') VIRTUAL,
 ADD COLUMN customer_name text GENERATED ALWAYS AS (raw#>>'{cliente,nome}') VIRTUAL,
 ADD COLUMN customer_code text GENERATED ALWAYS AS (raw#>>'{cliente,codigo}') VIRTUAL,
 ADD COLUMN customer_trade_name text GENERATED ALWAYS AS (raw#>>'{cliente,fantasia}') VIRTUAL,
 ADD COLUMN customer_person_type text,
 ADD COLUMN customer_tax_id text GENERATED ALWAYS AS (raw#>>'{cliente,cpfCnpj}') VIRTUAL,
 ADD COLUMN customer_state_registration text GENERATED ALWAYS AS (raw#>>'{cliente,inscricaoEstadual}') VIRTUAL,
 ADD COLUMN customer_rg text GENERATED ALWAYS AS (raw#>>'{cliente,rg}') VIRTUAL,
 ADD COLUMN customer_phone text GENERATED ALWAYS AS (raw#>>'{cliente,telefone}') VIRTUAL,
 ADD COLUMN customer_mobile_phone text GENERATED ALWAYS AS (raw#>>'{cliente,celular}') VIRTUAL,
 ADD COLUMN customer_email text GENERATED ALWAYS AS (raw#>>'{cliente,email}') VIRTUAL,
 ADD COLUMN customer_crm_status text,
 ADD COLUMN customer_contact_person_name text GENERATED ALWAYS AS (raw#>>'{cliente,pessoaContato,nome}') VIRTUAL,
 ADD COLUMN customer_contact_person_phone text GENERATED ALWAYS AS (raw#>>'{cliente,pessoaContato,telefone}') VIRTUAL,
 ADD COLUMN customer_contact_person_email text GENERATED ALWAYS AS (raw#>>'{cliente,pessoaContato,email}') VIRTUAL,
 ADD COLUMN customer_contact_person_extension text GENERATED ALWAYS AS (raw#>>'{cliente,pessoaContato,ramal}') VIRTUAL,
 ADD COLUMN customer_contact_person_department text GENERATED ALWAYS AS (raw#>>'{cliente,pessoaContato,departamento}') VIRTUAL,
 ADD COLUMN customer_address text GENERATED ALWAYS AS (raw#>>'{cliente,endereco,endereco}') VIRTUAL,
 ADD COLUMN customer_address_number text GENERATED ALWAYS AS (raw#>>'{cliente,endereco,numero}') VIRTUAL,
 ADD COLUMN customer_address_complement text GENERATED ALWAYS AS (raw#>>'{cliente,endereco,complemento}') VIRTUAL,
 ADD COLUMN customer_address_neighborhood text GENERATED ALWAYS AS (raw#>>'{cliente,endereco,bairro}') VIRTUAL,
 ADD COLUMN customer_address_municipality text GENERATED ALWAYS AS (raw#>>'{cliente,endereco,municipio}') VIRTUAL,
 ADD COLUMN customer_address_postal_code text GENERATED ALWAYS AS (raw#>>'{cliente,endereco,cep}') VIRTUAL,
 ADD COLUMN customer_address_state_code text GENERATED ALWAYS AS (raw#>>'{cliente,endereco,uf}') VIRTUAL,
 ADD COLUMN customer_address_country text GENERATED ALWAYS AS (raw#>>'{cliente,endereco,pais}') VIRTUAL;

CREATE INDEX ON replica.crm_subjects (account_id, contact_id);
CREATE INDEX ON replica.crm_subjects (account_id, crm_stage_id);
SELECT replica.protect_reference('replica.crm_subjects', 'contact_id');
SELECT replica.protect_reference('replica.crm_subjects', 'crm_stage_id');

SELECT replica.protect_table('replica.financial_accounts');
SELECT replica.protect_table('replica.bank_accounts');
SELECT replica.protect_table('replica.users');
SELECT replica.protect_table('replica.services');
SELECT replica.protect_table('replica.company_details');
SELECT replica.protect_table('replica.crm_stages');
SELECT replica.protect_table('replica.crm_subjects');
