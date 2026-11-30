-- Parity group N, picking part: /separacao and /separacao/{idSeparacao}
-- (D0069). The order summary is one row per account and Olist ID, and its
-- items are one owned collection that the detail replaces as a whole (D0073).
CREATE TABLE replica.picking_orders (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 status text CHECK (status <> ''),
 checkout_status text CHECK (checkout_status <> ''),
 user_id bigint REFERENCES replica.users(id),
 freight_method text,
 source_object text,
 source_status bigint,
 created_at timestamptz,
 separated_at timestamptz,
 checkout_at timestamptz,
 issue_date date,
 linked_source_id bigint,
 linked_source_object text,
 volumes text,
 contact_id bigint REFERENCES replica.contacts(id),
 order_id bigint REFERENCES replica.orders(id),
 invoice_id bigint REFERENCES replica.invoices(id),
 shipping_method_id bigint REFERENCES replica.shipping_methods(id),
 ecommerce_channel_id bigint REFERENCES replica.ecommerce_channels(id),
 order_number bigint,
 order_date date,
 order_status text CHECK (order_status <> ''),
 invoice_number bigint,
 invoice_issue_date date,
 invoice_status text CHECK (invoice_status <> ''),
 ecommerce_name text,
 ecommerce_order_number text,
 sales_channel_order_number text,
 sales_channel text,
 shipping_method_name text,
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

CREATE TABLE replica.picking_orders_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);

-- A picking item has no Olist ID of its own: the position in the picking order
-- is its key.
CREATE TABLE replica.picking_order_items (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 picking_order_id bigint NOT NULL REFERENCES replica.picking_orders(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 product_id bigint REFERENCES replica.products(id),
 quantity numeric,
 unit text,
 location text,
 additional_info text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, picking_order_id, ordinal)
);

CREATE INDEX picking_orders_list_position ON replica.picking_orders (account_id, list_position);
CREATE INDEX picking_orders_pending_detail ON replica.picking_orders (account_id, created_at DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL;
CREATE INDEX picking_orders_contact_id_idx ON replica.picking_orders (account_id, contact_id);
CREATE INDEX picking_orders_order_id_idx ON replica.picking_orders (account_id, order_id);
CREATE INDEX picking_orders_invoice_id_idx ON replica.picking_orders (account_id, invoice_id);
CREATE INDEX picking_orders_shipping_method_id_idx ON replica.picking_orders (account_id, shipping_method_id);
CREATE INDEX picking_orders_ecommerce_channel_id_idx ON replica.picking_orders (account_id, ecommerce_channel_id);
CREATE INDEX picking_orders_user_id_idx ON replica.picking_orders (account_id, user_id);
CREATE INDEX picking_order_items_product_id_idx ON replica.picking_order_items (account_id, product_id);

SELECT replica.protect_table('replica.picking_orders');
SELECT replica.protect_table('replica.picking_orders_scan');
SELECT replica.protect_table('replica.picking_order_items');

SELECT replica.protect_reference('replica.picking_orders', 'contact_id');
SELECT replica.protect_reference('replica.picking_orders', 'order_id');
SELECT replica.protect_reference('replica.picking_orders', 'invoice_id');
SELECT replica.protect_reference('replica.picking_orders', 'shipping_method_id');
SELECT replica.protect_reference('replica.picking_orders', 'ecommerce_channel_id');
SELECT replica.protect_reference('replica.picking_orders', 'user_id');
SELECT replica.protect_reference('replica.picking_order_items', 'picking_order_id');
SELECT replica.protect_reference('replica.picking_order_items', 'product_id');

-- A picking order that misses two complete sweeps also loses its items.
CREATE TRIGGER mark_picking_order_items_deleted AFTER UPDATE OF deleted_at ON replica.picking_orders
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('picking_order_items', 'picking_order_id');
