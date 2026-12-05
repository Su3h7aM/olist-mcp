-- Markers and integrated payments become owned child rows. Olist gives
-- them no identity, so the position in the parent is the key. The parent payload
-- stays in raw. The parent observation columns stay NULL until the next
-- observation fills the rows.
CREATE TABLE replica.order_markers (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 order_id bigint NOT NULL,
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 description text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 deleted_at timestamptz,
 missed_scans smallint NOT NULL DEFAULT 0,
 revision bigint NOT NULL,
 UNIQUE (account_id, order_id, ordinal),
 FOREIGN KEY (account_id, order_id) REFERENCES replica.orders (account_id, id)
);

CREATE TABLE replica.invoice_markers (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 invoice_id bigint NOT NULL,
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 description text,
 color text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 deleted_at timestamptz,
 missed_scans smallint NOT NULL DEFAULT 0,
 revision bigint NOT NULL,
 UNIQUE (account_id, invoice_id, ordinal),
 FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id)
);

-- payment_type is the payment instrument. Olist documents no value set for it or
-- for the card brand.
CREATE TABLE replica.order_integrated_payments (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 order_id bigint NOT NULL,
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 amount numeric,
 payment_type bigint,
 intermediary_cnpj text,
 authorization_code text,
 card_brand_code bigint,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 deleted_at timestamptz,
 missed_scans smallint NOT NULL DEFAULT 0,
 revision bigint NOT NULL,
 UNIQUE (account_id, order_id, ordinal),
 FOREIGN KEY (account_id, order_id) REFERENCES replica.orders (account_id, id)
);

SELECT replica.protect_table('replica.order_markers');
SELECT replica.protect_table('replica.invoice_markers');
SELECT replica.protect_table('replica.order_integrated_payments');

-- markers_revision exists: it fences the markers payload of the same observation.
ALTER TABLE replica.orders ADD COLUMN markers_checked_at timestamptz,
 ADD COLUMN integrated_payments_checked_at timestamptz,
 ADD COLUMN integrated_payments_revision bigint;
ALTER TABLE replica.invoices ADD COLUMN markers_checked_at timestamptz,
 ADD COLUMN integrated_payments_checked_at timestamptz,
 ADD COLUMN integrated_payments_revision bigint;
GRANT SELECT (markers_checked_at, integrated_payments_checked_at, integrated_payments_revision)
 ON replica.orders TO gateway_replica_reader;
GRANT SELECT (markers_checked_at, integrated_payments_checked_at, integrated_payments_revision)
 ON replica.invoices TO gateway_replica_reader;

-- The invoice payments use the same row key as the other positional children.
ALTER TABLE replica.invoice_integrated_payments
 DROP CONSTRAINT invoice_integrated_payments_invoice_id_ordinal_key,
 ADD UNIQUE (account_id, invoice_id, ordinal);

-- A parent that misses two complete sweeps also loses its rows.
CREATE TRIGGER mark_order_markers_deleted AFTER UPDATE OF deleted_at ON replica.orders
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('order_markers', 'order_id');
CREATE TRIGGER mark_invoice_markers_deleted AFTER UPDATE OF deleted_at ON replica.invoices
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('invoice_markers', 'invoice_id');
CREATE TRIGGER mark_order_integrated_payments_deleted AFTER UPDATE OF deleted_at ON replica.orders
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('order_integrated_payments', 'order_id');

-- Include the new tables and columns in reader change counts.
SELECT replica.refresh_change_triggers();
