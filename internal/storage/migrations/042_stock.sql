-- Parity group H: stock (D0069). A stock row is the stock position of one
-- product, keyed by the product's Olist ID, so the per-deposit balances of the
-- detail and the movement log of that position are its children. The reviewed
-- names are the rows of the 0075 pass.

CREATE TABLE replica.stock_items (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 product_id bigint REFERENCES replica.products(id),
 name text,
 sku text,
 code text,
 unit text,
 balance numeric,
 reserved numeric,
 available numeric,
 location text,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 detail jsonb,
 detail_loaded boolean NOT NULL DEFAULT false,
 detail_checked_at timestamptz,
 detail_pending boolean NOT NULL DEFAULT false,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.stock_items_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);

-- A deposit row is the balance of one deposit for the stock position of the
-- product that carries it, so its identity is the stock position and the
-- deposit: the same deposit carries one balance for every product. The deposit
-- itself is a reference row: its name and status are read through deposit_id,
-- not copied here.
CREATE TABLE replica.stock_item_deposits (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 stock_item_id bigint NOT NULL REFERENCES replica.stock_items(id),
 deposit_id bigint REFERENCES replica.deposits(id),
 balance numeric,
 reserved numeric,
 available numeric,
 disregard boolean,
 company text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, stock_item_id, olist_id)
);

-- A movement line names the product and the deposit it moved, and the document
-- that caused it. The document is polymorphic (origin_type + origin_id), so it
-- is stored as data with no foreign key (D0069).
CREATE TABLE replica.stock_movement_logs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 stock_item_id bigint NOT NULL REFERENCES replica.stock_items(id),
 product_id bigint REFERENCES replica.products(id),
 deposit_id bigint REFERENCES replica.deposits(id),
 type text CHECK (type <> ''),
 quantity numeric,
 price numeric,
 date_time timestamptz,
 note text,
 user_name text,
 origin text,
 origin_description text,
 origin_id bigint,
 origin_type text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE INDEX ON replica.stock_items (account_id, product_id);
CREATE INDEX ON replica.stock_item_deposits (account_id, stock_item_id);
CREATE INDEX ON replica.stock_item_deposits (account_id, deposit_id);
CREATE INDEX ON replica.stock_movement_logs (account_id, stock_item_id);
CREATE INDEX ON replica.stock_movement_logs (account_id, product_id);
CREATE INDEX ON replica.stock_movement_logs (account_id, deposit_id);

SELECT replica.protect_table('replica.stock_items');
SELECT replica.protect_table('replica.stock_items_scan');
SELECT replica.protect_table('replica.stock_item_deposits');
SELECT replica.protect_table('replica.stock_movement_logs');

SELECT replica.protect_reference('replica.stock_items', 'product_id');
SELECT replica.protect_reference('replica.stock_item_deposits', 'stock_item_id');
SELECT replica.protect_reference('replica.stock_item_deposits', 'deposit_id');
SELECT replica.protect_reference('replica.stock_movement_logs', 'stock_item_id');
SELECT replica.protect_reference('replica.stock_movement_logs', 'product_id');
SELECT replica.protect_reference('replica.stock_movement_logs', 'deposit_id');

-- A stock position that two complete sweeps do not carry also loses its
-- balances and its movement log.
CREATE TRIGGER mark_deposits_deleted AFTER UPDATE OF deleted_at ON replica.stock_items
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('stock_item_deposits', 'stock_item_id');
CREATE TRIGGER mark_movement_logs_deleted AFTER UPDATE OF deleted_at ON replica.stock_items
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('stock_movement_logs', 'stock_item_id');
