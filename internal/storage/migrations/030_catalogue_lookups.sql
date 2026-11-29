-- Parity group A: typed catalogue lookups (D0069). The names are the reviewed
-- rows of the 0075 pass. Each scalar field is a typed column the sync writes
-- from the payload it observes (0071), so a read never opens the payload.

-- The naming pass renames the reference table to its reviewed name.
ALTER TABLE replica.ecommerce RENAME TO ecommerce_channels;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_account_id_fkey TO ecommerce_channels_account_id_fkey;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_account_id_not_null TO ecommerce_channels_account_id_not_null;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_account_id_olist_id_key TO ecommerce_channels_account_id_olist_id_key;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_detail_loaded_not_null TO ecommerce_channels_detail_loaded_not_null;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_id_not_null TO ecommerce_channels_id_not_null;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_olist_id_check TO ecommerce_channels_olist_id_check;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_olist_id_not_null TO ecommerce_channels_olist_id_not_null;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_pkey TO ecommerce_channels_pkey;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_raw_not_null TO ecommerce_channels_raw_not_null;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_revision_not_null TO ecommerce_channels_revision_not_null;
ALTER TABLE replica.ecommerce_channels RENAME CONSTRAINT ecommerce_synced_at_not_null TO ecommerce_channels_synced_at_not_null;
ALTER SEQUENCE replica.ecommerce_id_seq RENAME TO ecommerce_channels_id_seq;

-- A same-account trigger stores the referenced table name as text, so the
-- rename recreates the one that names this table.
DROP TRIGGER same_account_ecommerce_id ON replica.orders;
SELECT replica.protect_reference('replica.orders', 'ecommerce_id');

ALTER TABLE replica.ecommerce_channels
 ADD COLUMN sales_channel text;
ALTER TABLE replica.carriers
 ADD COLUMN freight_payer text;
ALTER TABLE replica.payment_types
 ADD COLUMN status text;
ALTER TABLE replica.receiving_methods
 ADD COLUMN status text;
-- A payment method detail is a discriminated union: a bank code or a gateway
-- code, and a description. Both codes are typed columns.
ALTER TABLE replica.payment_methods
 ADD COLUMN type text,
 ADD COLUMN status text,
 ADD COLUMN bank_code text,
 ADD COLUMN gateway_code bigint,
 ADD COLUMN details_description text;
ALTER TABLE replica.shipping_methods
 ADD COLUMN type text,
 ADD COLUMN status text,
 ADD COLUMN logistics_gateway_id bigint,
 ADD COLUMN logistics_gateway text;
ALTER TABLE replica.freight_methods
 ADD COLUMN code text,
 ADD COLUMN external_code text,
 ADD COLUMN delivery_type text;

GRANT SELECT (sales_channel) ON replica.ecommerce_channels TO gateway_replica_reader;
GRANT SELECT (freight_payer) ON replica.carriers TO gateway_replica_reader;
GRANT SELECT (status) ON replica.payment_types TO gateway_replica_reader;
GRANT SELECT (status) ON replica.receiving_methods TO gateway_replica_reader;
GRANT SELECT (type,status,bank_code,gateway_code,details_description) ON replica.payment_methods TO gateway_replica_reader;
GRANT SELECT (type,status,logistics_gateway_id,logistics_gateway) ON replica.shipping_methods TO gateway_replica_reader;
GRANT SELECT (code,external_code,delivery_type) ON replica.freight_methods TO gateway_replica_reader;

-- A known row gains its fields from the payload it already holds.
UPDATE replica.ecommerce_channels SET sales_channel = raw#>>'{canalVenda}';
UPDATE replica.carriers SET freight_payer = raw#>>'{fretePorConta}';
UPDATE replica.payment_types SET status = raw#>>'{situacao}';
UPDATE replica.receiving_methods SET status = raw#>>'{situacao}';
UPDATE replica.payment_methods SET type = raw#>>'{tipo}', status = raw#>>'{situacao}',
 bank_code = raw#>>'{detalhes,banco}',
 gateway_code = CASE WHEN raw#>>'{detalhes,gateway}' ~ '^[0-9]+$' THEN (raw#>>'{detalhes,gateway}')::bigint END,
 details_description = raw#>>'{detalhes,descricao}';
UPDATE replica.shipping_methods SET type = raw#>>'{tipo}', status = raw#>>'{situacao}',
 logistics_gateway_id = CASE WHEN raw#>>'{gatewayLogistico,id}' ~ '^[0-9]+$'
  THEN (raw#>>'{gatewayLogistico,id}')::bigint END,
 logistics_gateway = raw#>>'{gatewayLogistico,nome}';
UPDATE replica.freight_methods SET code = raw#>>'{codigo}', external_code = raw#>>'{codigoExterno}',
 delivery_type = raw#>>'{tipoEntrega}';

-- A shipping method lists its freight methods, so the key is on the child row.
-- A freight method that disappears from the list keeps its row and loses the
-- link: an order, an invoice and a quote can name it too.
ALTER TABLE replica.freight_methods
 ADD COLUMN shipping_method_id bigint REFERENCES replica.shipping_methods(id);
GRANT SELECT (shipping_method_id) ON replica.freight_methods TO gateway_replica_reader;
CREATE INDEX ON replica.freight_methods (account_id, shipping_method_id);
SELECT replica.protect_reference('replica.freight_methods', 'shipping_method_id');

-- The shipping method detail carries the freight list, so the row keeps the
-- list payload and the detail payload apart, as a contact does.
ALTER TABLE replica.shipping_methods
 ADD COLUMN detail jsonb,
 ADD COLUMN detail_checked_at timestamptz,
 ADD COLUMN detail_pending boolean NOT NULL DEFAULT false;
GRANT SELECT (detail,detail_checked_at,detail_pending) ON replica.shipping_methods TO gateway_replica_reader;
CREATE INDEX ON replica.shipping_methods (account_id) WHERE detail_pending AND deleted_at IS NULL;

CREATE TABLE replica.contact_types (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 name text,
 contact_profile text,
 detail_loaded boolean NOT NULL DEFAULT false,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);
SELECT replica.protect_table('replica.contact_types');

-- A scheduled list keeps its own scan generation, so only two complete sweeps
-- can tombstone a record. A reference row keeps its list item and its position.
DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY['contact_types', 'payment_types', 'receiving_methods', 'payment_methods', 'shipping_methods'] LOOP
  EXECUTE format('ALTER TABLE replica.%I ADD COLUMN list_item jsonb, ADD COLUMN list_revision bigint,
   ADD COLUMN list_position bigint, ADD COLUMN scan_revision bigint, ADD COLUMN missed_scans smallint NOT NULL DEFAULT 0', resource);
  EXECUTE format('GRANT SELECT (list_revision, list_position, scan_revision, missed_scans) ON replica.%I TO gateway_replica_reader', resource);
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, list_position)', resource);
  EXECUTE format('CREATE TABLE replica.%I (
   account_id uuid PRIMARY KEY REFERENCES accounts(id),
   revision bigint NOT NULL,
   ready boolean NOT NULL DEFAULT false
  )', resource || '_scan');
  PERFORM replica.protect_table(format('replica.%I', resource || '_scan')::regclass);
 END LOOP;
END $$;
