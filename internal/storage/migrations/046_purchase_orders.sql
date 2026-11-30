CREATE TABLE replica.purchase_orders (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 status text CHECK (status <> ''),
 name text,
 number text,
 date date,
 discount numeric,
 freight numeric,
 product_total numeric,
 total numeric,
 expected_date date,
 freight_payer text CHECK (freight_payer <> ''),
 notes text,
 internal_notes text,
 freight_amount numeric,
 contact_id bigint REFERENCES replica.contacts(id),
 product_category_id bigint REFERENCES replica.product_categories(id),
 invoice_id bigint REFERENCES replica.invoices(id),
 markers jsonb,
 markers_revision bigint,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 detail jsonb,
 detail_checked_at timestamptz,
 detail_pending boolean NOT NULL DEFAULT false,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.purchase_orders_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);

CREATE TABLE replica.purchase_order_items (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 purchase_order_id bigint NOT NULL REFERENCES replica.purchase_orders(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 gtin text,
 quantity numeric,
 unit_price numeric,
 ipi numeric,
 product_id bigint REFERENCES replica.products(id),
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (purchase_order_id, ordinal)
);

CREATE TABLE replica.purchase_order_installments (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 purchase_order_id bigint NOT NULL REFERENCES replica.purchase_orders(id),
 number bigint,
 days bigint,
 due_date date,
 amount numeric,
 accounting_account_id bigint,
 payment_method text CHECK (payment_method <> ''),
 notes text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE INDEX purchase_orders_list_position ON replica.purchase_orders (account_id, list_position);
CREATE INDEX purchase_orders_pending_detail ON replica.purchase_orders (account_id, date DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL;
CREATE INDEX purchase_orders_contact_id_idx ON replica.purchase_orders (account_id, contact_id);
CREATE INDEX purchase_orders_product_category_id_idx ON replica.purchase_orders (account_id, product_category_id);
CREATE INDEX purchase_orders_invoice_id_idx ON replica.purchase_orders (account_id, invoice_id);
CREATE INDEX purchase_order_items_order_id_idx ON replica.purchase_order_items (account_id, purchase_order_id);
CREATE INDEX purchase_order_items_product_id_idx ON replica.purchase_order_items (account_id, product_id);
CREATE INDEX purchase_order_installments_order_id_idx ON replica.purchase_order_installments (account_id, purchase_order_id);

SELECT replica.protect_table('replica.purchase_orders');
SELECT replica.protect_table('replica.purchase_orders_scan');
SELECT replica.protect_table('replica.purchase_order_items');
SELECT replica.protect_table('replica.purchase_order_installments');
SELECT replica.protect_reference('replica.purchase_orders', 'contact_id');
SELECT replica.protect_reference('replica.purchase_orders', 'product_category_id');
SELECT replica.protect_reference('replica.purchase_orders', 'invoice_id');
SELECT replica.protect_reference('replica.purchase_order_items', 'purchase_order_id');
SELECT replica.protect_reference('replica.purchase_order_items', 'product_id');
SELECT replica.protect_reference('replica.purchase_order_installments', 'purchase_order_id');

CREATE TRIGGER mark_purchase_order_items_deleted AFTER UPDATE OF deleted_at ON replica.purchase_orders
 FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
 EXECUTE FUNCTION replica.mark_children_deleted('purchase_order_items', 'purchase_order_id');
CREATE TRIGGER mark_purchase_order_installments_deleted AFTER UPDATE OF deleted_at ON replica.purchase_orders
 FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
 EXECUTE FUNCTION replica.mark_children_deleted('purchase_order_installments', 'purchase_order_id');
