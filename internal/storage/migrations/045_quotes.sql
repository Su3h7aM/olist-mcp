-- Parity group J: quotes (D0069). A quote is a commercial proposal: a summary
-- list (ListarOrcamentosAction), a detail that also carries its items
-- (ObterOrcamentoAction), and a marker route (ListarMarcadoresOrcamentoAction)
-- that fills the markers column. A quote template is a list-only record of the
-- same shape (ListarModelosOrcamentoAction), and its list also carries the items
-- that a template proposes, so they are an owned collection of the template.
--
-- The quote detail is the only response that names the price list, the
-- transaction type, the seller and the carrier with its two methods, so those
-- keys stay null until the detail loads.

CREATE TABLE replica.quotes (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 quote_number text,
 status text CHECK (status <> ''),
 date date,
 next_contact_at date,
 model_name text,
 total_amount numeric,
 subtotal_amount numeric,
 note text,
 introduction text,
 signature jsonb,
 alternative_address jsonb,
 commercial_conditions jsonb,
 general_conditions jsonb,
 extras_description text,
 extras_total_amount numeric,
 discount_amount numeric,
 freight_amount numeric,
 net_weight numeric,
 gross_weight numeric,
 contact_id bigint REFERENCES replica.contacts(id),
 price_list_id bigint REFERENCES replica.price_lists(id),
 transaction_type_id bigint REFERENCES replica.transaction_types(id),
 seller_id bigint REFERENCES replica.sellers(id),
 carrier_id bigint REFERENCES replica.carriers(id),
 shipping_method_id bigint REFERENCES replica.shipping_methods(id),
 freight_method_id bigint REFERENCES replica.freight_methods(id),
 name text,
 markers jsonb,
 markers_revision bigint,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 detail jsonb,
 detail_loaded boolean NOT NULL DEFAULT false,
 detail_pending boolean NOT NULL DEFAULT false,
 detail_checked_at timestamptz,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.quotes_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);

CREATE INDEX quotes_list_position ON replica.quotes (account_id, list_position);
CREATE INDEX quotes_pending_detail ON replica.quotes (account_id) WHERE detail_pending AND deleted_at IS NULL;
CREATE INDEX quotes_contact_id_idx ON replica.quotes (account_id, contact_id);
CREATE INDEX quotes_price_list_id_idx ON replica.quotes (account_id, price_list_id);
CREATE INDEX quotes_transaction_type_id_idx ON replica.quotes (account_id, transaction_type_id);
CREATE INDEX quotes_seller_id_idx ON replica.quotes (account_id, seller_id);
CREATE INDEX quotes_carrier_id_idx ON replica.quotes (account_id, carrier_id);
CREATE INDEX quotes_shipping_method_id_idx ON replica.quotes (account_id, shipping_method_id);
CREATE INDEX quotes_freight_method_id_idx ON replica.quotes (account_id, freight_method_id);

SELECT replica.protect_table('replica.quotes');
SELECT replica.protect_table('replica.quotes_scan');
SELECT replica.protect_reference('replica.quotes', 'contact_id');
SELECT replica.protect_reference('replica.quotes', 'price_list_id');
SELECT replica.protect_reference('replica.quotes', 'transaction_type_id');
SELECT replica.protect_reference('replica.quotes', 'seller_id');
SELECT replica.protect_reference('replica.quotes', 'carrier_id');
SELECT replica.protect_reference('replica.quotes', 'shipping_method_id');
SELECT replica.protect_reference('replica.quotes', 'freight_method_id');

CREATE TABLE replica.quote_items (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 quote_id bigint NOT NULL REFERENCES replica.quotes(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 product_id bigint REFERENCES replica.products(id),
 quantity numeric,
 unit_price numeric,
 quote_additional_description text,
 availability_term bigint,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, quote_id, ordinal)
);

CREATE INDEX quote_items_product_id_idx ON replica.quote_items (account_id, product_id);

SELECT replica.protect_table('replica.quote_items');
SELECT replica.protect_reference('replica.quote_items', 'quote_id');
SELECT replica.protect_reference('replica.quote_items', 'product_id');

CREATE TRIGGER mark_quote_items_deleted AFTER UPDATE OF deleted_at ON replica.quotes
 FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
 EXECUTE FUNCTION replica.mark_children_deleted('quote_items', 'quote_id');

CREATE TABLE replica.quote_templates (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 quote_number text,
 status text CHECK (status <> ''),
 date date,
 next_contact_at date,
 model_name text,
 total_amount numeric,
 subtotal_amount numeric,
 note text,
 introduction text,
 signature jsonb,
 alternative_address jsonb,
 commercial_conditions jsonb,
 general_conditions jsonb,
 extras_description text,
 extras_total_amount numeric,
 discount_amount numeric,
 freight_amount numeric,
 net_weight numeric,
 gross_weight numeric,
 contact_id bigint REFERENCES replica.contacts(id),
 price_list_id bigint REFERENCES replica.price_lists(id),
 transaction_type_id bigint REFERENCES replica.transaction_types(id),
 seller_id bigint REFERENCES replica.sellers(id),
 carrier_id bigint REFERENCES replica.carriers(id),
 shipping_method_id bigint REFERENCES replica.shipping_methods(id),
 freight_method_id bigint REFERENCES replica.freight_methods(id),
 name text,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 detail_loaded boolean NOT NULL DEFAULT false,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);

CREATE INDEX quote_templates_list_position ON replica.quote_templates (account_id, list_position);
CREATE INDEX quote_templates_contact_id_idx ON replica.quote_templates (account_id, contact_id);
CREATE INDEX quote_templates_price_list_id_idx ON replica.quote_templates (account_id, price_list_id);
CREATE INDEX quote_templates_transaction_type_id_idx ON replica.quote_templates (account_id, transaction_type_id);
CREATE INDEX quote_templates_seller_id_idx ON replica.quote_templates (account_id, seller_id);
CREATE INDEX quote_templates_carrier_id_idx ON replica.quote_templates (account_id, carrier_id);
CREATE INDEX quote_templates_shipping_method_id_idx ON replica.quote_templates (account_id, shipping_method_id);
CREATE INDEX quote_templates_freight_method_id_idx ON replica.quote_templates (account_id, freight_method_id);

CREATE TABLE replica.quote_template_items (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 quote_template_id bigint NOT NULL REFERENCES replica.quote_templates(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 product_id bigint REFERENCES replica.products(id),
 quantity numeric,
 unit_price numeric,
 quote_additional_description text,
 availability_term bigint,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, quote_template_id, ordinal)
);

CREATE INDEX quote_template_items_product_id_idx ON replica.quote_template_items (account_id, product_id);

SELECT replica.protect_table('replica.quote_template_items');
SELECT replica.protect_reference('replica.quote_template_items', 'quote_template_id');
SELECT replica.protect_reference('replica.quote_template_items', 'product_id');

CREATE TRIGGER mark_quote_template_items_deleted AFTER UPDATE OF deleted_at ON replica.quote_templates
 FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
 EXECUTE FUNCTION replica.mark_children_deleted('quote_template_items', 'quote_template_id');

CREATE TABLE replica.quote_templates_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);

SELECT replica.protect_table('replica.quote_templates');
SELECT replica.protect_table('replica.quote_templates_scan');
SELECT replica.protect_reference('replica.quote_templates', 'contact_id');
SELECT replica.protect_reference('replica.quote_templates', 'price_list_id');
SELECT replica.protect_reference('replica.quote_templates', 'transaction_type_id');
SELECT replica.protect_reference('replica.quote_templates', 'seller_id');
SELECT replica.protect_reference('replica.quote_templates', 'carrier_id');
SELECT replica.protect_reference('replica.quote_templates', 'shipping_method_id');
SELECT replica.protect_reference('replica.quote_templates', 'freight_method_id');

-- D0079: every owned collection carries its own observation on the parent row.
-- Only a response that carries the array (an empty one included) sets it.
ALTER TABLE replica.quotes
 ADD COLUMN items_checked_at timestamptz,
 ADD COLUMN items_revision bigint;
ALTER TABLE replica.quote_templates
 ADD COLUMN items_checked_at timestamptz,
 ADD COLUMN items_revision bigint;
ALTER TABLE replica.products
 ADD COLUMN variants_checked_at timestamptz,
 ADD COLUMN variants_revision bigint,
 ADD COLUMN attachments_checked_at timestamptz,
 ADD COLUMN attachments_revision bigint,
 ADD COLUMN tags_checked_at timestamptz,
 ADD COLUMN tags_revision bigint,
 ADD COLUMN kit_items_checked_at timestamptz,
 ADD COLUMN kit_items_revision bigint,
 ADD COLUMN manufacturing_checked_at timestamptz,
 ADD COLUMN manufacturing_revision bigint;

-- The read role selects each column it uses. The bookkeeping columns added above
-- came after protect_table, so they need the grant here (D0074, D0079).
GRANT SELECT (items_checked_at,items_revision) ON replica.quotes TO gateway_replica_reader;
GRANT SELECT (items_checked_at,items_revision) ON replica.quote_templates TO gateway_replica_reader;
GRANT SELECT (variants_checked_at,variants_revision,
 attachments_checked_at,attachments_revision,
 tags_checked_at,tags_revision,
 kit_items_checked_at,kit_items_revision,
 manufacturing_checked_at,manufacturing_revision)
 ON replica.products TO gateway_replica_reader;

-- A product that already carries a detail stored its children with that
-- response, so the detail time is the observation of each owned collection. A
-- product without a detail keeps no observation (D0079).
-- backfill-begin
UPDATE replica.products SET
 variants_checked_at=detail_checked_at, variants_revision=revision,
 attachments_checked_at=detail_checked_at, attachments_revision=revision,
 tags_checked_at=detail_checked_at, tags_revision=revision,
 kit_items_checked_at=detail_checked_at, kit_items_revision=revision,
 manufacturing_checked_at=detail_checked_at, manufacturing_revision=revision
 WHERE detail_checked_at IS NOT NULL;
-- backfill-end
