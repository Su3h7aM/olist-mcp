-- Parity group J: price lists with their exceptions, and order installments (D0069).
-- Price lists grow from a reference row to a full resource with a list sweep and
-- a detail. Exceptions have no Olist identity: the position in the parent is the
-- key, like a kit line. Order installments have no Olist identity either: the
-- position in the order is the key, in the shared child collection store.
-- The contract pins excecoes as a single ExcecaoListaPrecoModel object, but the
-- live detail returns an array of them; the decoder accepts both shapes.

ALTER TABLE replica.price_lists
 ADD COLUMN description text,
 ADD COLUMN markup_discount_percentage numeric,
 ADD COLUMN list_item jsonb,
 ADD COLUMN list_revision bigint,
 ADD COLUMN list_position bigint,
 ADD COLUMN scan_revision bigint,
 ADD COLUMN missed_scans smallint NOT NULL DEFAULT 0,
 ADD COLUMN detail jsonb,
 ADD COLUMN detail_pending boolean NOT NULL DEFAULT false,
 ADD COLUMN detail_checked_at timestamptz;
GRANT SELECT (description, markup_discount_percentage, list_revision, list_position, scan_revision,
 missed_scans, detail_pending, detail_checked_at) ON replica.price_lists TO gateway_replica_reader;
CREATE INDEX ON replica.price_lists (account_id, list_position);
CREATE INDEX ON replica.price_lists (account_id) WHERE detail_pending AND deleted_at IS NULL;

CREATE TABLE replica.price_lists_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);
SELECT replica.protect_table('replica.price_lists_scan');

CREATE TABLE replica.price_list_exceptions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 price_list_id bigint NOT NULL REFERENCES replica.price_lists(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 product_id bigint REFERENCES replica.products(id),
 code text,
 price numeric,
 promotional_price numeric,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, price_list_id, ordinal)
);
CREATE INDEX ON replica.price_list_exceptions (account_id, price_list_id);
CREATE INDEX ON replica.price_list_exceptions (account_id, product_id);
SELECT replica.protect_table('replica.price_list_exceptions');
SELECT replica.protect_reference('replica.price_list_exceptions', 'price_list_id');
SELECT replica.protect_reference('replica.price_list_exceptions', 'product_id');

CREATE TABLE replica.order_installments (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 order_id bigint NOT NULL REFERENCES replica.orders(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 days bigint,
 date date,
 amount numeric,
 notes text,
 external_id text,
 external_payment_id text,
 receiving_method_id bigint REFERENCES replica.receiving_methods(id),
 payment_method_id bigint REFERENCES replica.payment_methods(id),
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (order_id, ordinal)
);
CREATE INDEX ON replica.order_installments (account_id, order_id);
CREATE INDEX ON replica.order_installments (account_id, receiving_method_id);
CREATE INDEX ON replica.order_installments (account_id, payment_method_id);
SELECT replica.protect_table('replica.order_installments');
SELECT replica.protect_reference('replica.order_installments', 'order_id');
SELECT replica.protect_reference('replica.order_installments', 'receiving_method_id');
SELECT replica.protect_reference('replica.order_installments', 'payment_method_id');

-- A price list that misses two complete sweeps also loses the exceptions it carried.
CREATE TRIGGER mark_price_list_exceptions_deleted AFTER UPDATE OF deleted_at ON replica.price_lists
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('price_list_exceptions', 'price_list_id');

-- An order that misses two complete sweeps also loses its installments.
CREATE TRIGGER mark_order_installments_deleted AFTER UPDATE OF deleted_at ON replica.orders
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('order_installments', 'order_id');
