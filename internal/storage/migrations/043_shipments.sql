-- Parity group I: shipments (D0069). The grouping list carries a summary;
-- its detail carries the complete package collection. Package rows use the
-- shared child store and the two-collection tombstone rule.
CREATE TABLE replica.shipments (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 identification text,
 date date,
 object_count numeric,
 shipping_method_id bigint REFERENCES replica.shipping_methods(id),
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

CREATE TABLE replica.shipments_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);

CREATE TABLE replica.shipment_packages (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 shipment_id bigint NOT NULL REFERENCES replica.shipments(id),
 date date,
 status text,
 object_type text,
 object_id bigint,
 issue_date timestamptz,
 sale_number bigint,
 sale_date date,
 sale_status text CHECK (sale_status <> ''),
 invoice_number bigint,
 invoice_date date,
 invoice_status text CHECK (invoice_status <> ''),
 packaging_id bigint,
 packaging_type text CHECK (packaging_type <> ''),
 packaging_description text,
 width numeric,
 height numeric,
 length numeric,
 diameter numeric,
 gross_weight numeric,
 volume_count numeric,
 tracking_code text,
 tracking_url text,
 has_declared_value boolean,
 declared_value numeric,
 has_delivery_receipt boolean,
 order_id bigint REFERENCES replica.orders(id),
 invoice_id bigint REFERENCES replica.invoices(id),
 contact_id bigint REFERENCES replica.contacts(id),
 freight_method_id bigint REFERENCES replica.freight_methods(id),
 carrier_id bigint REFERENCES replica.carriers(id),
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE INDEX shipments_list_position ON replica.shipments (account_id, list_position);
CREATE INDEX shipments_pending_detail ON replica.shipments (account_id, date DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL;
CREATE INDEX shipments_shipping_method_id_idx ON replica.shipments (account_id, shipping_method_id);
CREATE INDEX shipment_packages_shipment_id_idx ON replica.shipment_packages (account_id, shipment_id);
CREATE INDEX shipment_packages_order_id_idx ON replica.shipment_packages (account_id, order_id);
CREATE INDEX shipment_packages_invoice_id_idx ON replica.shipment_packages (account_id, invoice_id);
CREATE INDEX shipment_packages_contact_id_idx ON replica.shipment_packages (account_id, contact_id);
CREATE INDEX shipment_packages_freight_method_id_idx ON replica.shipment_packages (account_id, freight_method_id);
CREATE INDEX shipment_packages_carrier_id_idx ON replica.shipment_packages (account_id, carrier_id);

SELECT replica.protect_table('replica.shipments');
SELECT replica.protect_table('replica.shipments_scan');
SELECT replica.protect_table('replica.shipment_packages');
SELECT replica.protect_reference('replica.shipments', 'shipping_method_id');
SELECT replica.protect_reference('replica.shipment_packages', 'shipment_id');
SELECT replica.protect_reference('replica.shipment_packages', 'order_id');
SELECT replica.protect_reference('replica.shipment_packages', 'invoice_id');
SELECT replica.protect_reference('replica.shipment_packages', 'contact_id');
SELECT replica.protect_reference('replica.shipment_packages', 'freight_method_id');
SELECT replica.protect_reference('replica.shipment_packages', 'carrier_id');

CREATE TRIGGER mark_packages_deleted AFTER UPDATE OF deleted_at ON replica.shipments
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('shipment_packages', 'shipment_id');
