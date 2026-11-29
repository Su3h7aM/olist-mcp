-- Parity group E: products completion (D0069). Every child table of a product
-- that the contract documents, with its typed fields and its keys. A child row
-- is a member of the collection that the product detail or a child route
-- returns, so the shared child store replaces it and retires it after two
-- complete collections without it (child_collection.go).

-- A variant, a cost row, an attachment and a change log have their own Olist
-- identity, so their key is (account_id, olist_id).
CREATE TABLE replica.product_variants (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 product_id bigint NOT NULL REFERENCES replica.products(id),
 name text,
 sku text,
 gtin text,
 price numeric,
 promotional_price numeric,
 cost_price numeric,
 average_cost_price numeric,
 control boolean,
 made_to_order boolean,
 preparation_days bigint,
 location text,
 minimum numeric,
 maximum numeric,
 quantity numeric,
 grid jsonb,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.product_variant_costs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 product_variant_id bigint NOT NULL REFERENCES replica.product_variants(id),
 date date,
 current_balance numeric,
 previous_balance numeric,
 cost_price numeric,
 average_cost numeric,
 sales_price numeric,
 recoverable_taxes numeric,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.product_costs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 product_id bigint NOT NULL REFERENCES replica.products(id),
 date date,
 current_balance numeric,
 previous_balance numeric,
 cost_price numeric,
 average_cost numeric,
 sales_price numeric,
 recoverable_taxes numeric,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.product_attachments (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 product_id bigint NOT NULL REFERENCES replica.products(id),
 url text,
 external boolean,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.product_change_logs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 product_id bigint NOT NULL REFERENCES replica.products(id),
 user_name text,
 action text,
 origin text,
 origin_description text,
 date_time timestamptz,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

-- A tag of a product, a kit line and a production line name no record of their
-- own: the position in the parent is the key, and a repeated tag or component
-- cannot collide across products. A tag keeps its tag and tag-group relations.
--
-- A kit line and a production line name two products: the one that carries the
-- list (parent_product_id) and the component (product_id). Both are relations;
-- the parent relation comes first, so ResourceSpec.ParentColumn names it
-- (P0087-1, D0073).
CREATE TABLE replica.product_tags (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 product_id bigint NOT NULL REFERENCES replica.products(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 tag_id bigint NOT NULL REFERENCES replica.tags(id),
 tag_group_id bigint REFERENCES replica.tag_groups(id),
 name text,
 tag_group_name text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, product_id, ordinal)
);

CREATE TABLE replica.product_kit_items (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 parent_product_id bigint NOT NULL REFERENCES replica.products(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 product_id bigint NOT NULL REFERENCES replica.products(id),
 quantity numeric,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, parent_product_id, ordinal)
);

-- producao.etapas belongs to the process and the process can have no component,
-- so a row with a null product_id keeps the steps of such a product.
CREATE TABLE replica.product_manufacturing (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 parent_product_id bigint NOT NULL REFERENCES replica.products(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 product_id bigint REFERENCES replica.products(id),
 quantity numeric,
 stages jsonb,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, parent_product_id, ordinal)
);

CREATE INDEX ON replica.product_variants (account_id, product_id);
CREATE INDEX ON replica.product_variant_costs (account_id, product_variant_id);
CREATE INDEX ON replica.product_costs (account_id, product_id);
CREATE INDEX ON replica.product_attachments (account_id, product_id);
CREATE INDEX ON replica.product_change_logs (account_id, product_id);
CREATE INDEX ON replica.product_tags (account_id, tag_id);
CREATE INDEX ON replica.product_kit_items (account_id, product_id);
CREATE INDEX ON replica.product_manufacturing (account_id, product_id);
CREATE INDEX ON replica.product_tags (account_id, tag_group_id);

SELECT replica.protect_table('replica.product_variants');
SELECT replica.protect_table('replica.product_variant_costs');
SELECT replica.protect_table('replica.product_costs');
SELECT replica.protect_table('replica.product_attachments');
SELECT replica.protect_table('replica.product_change_logs');
SELECT replica.protect_table('replica.product_tags');
SELECT replica.protect_table('replica.product_kit_items');
SELECT replica.protect_table('replica.product_manufacturing');

SELECT replica.protect_reference('replica.product_variants', 'product_id');
SELECT replica.protect_reference('replica.product_variant_costs', 'product_variant_id');
SELECT replica.protect_reference('replica.product_costs', 'product_id');
SELECT replica.protect_reference('replica.product_attachments', 'product_id');
SELECT replica.protect_reference('replica.product_change_logs', 'product_id');
SELECT replica.protect_reference('replica.product_tags', 'product_id');
SELECT replica.protect_reference('replica.product_tags', 'tag_id');
SELECT replica.protect_reference('replica.product_tags', 'tag_group_id');
SELECT replica.protect_reference('replica.product_kit_items', 'parent_product_id');
SELECT replica.protect_reference('replica.product_kit_items', 'product_id');
SELECT replica.protect_reference('replica.product_manufacturing', 'parent_product_id');
SELECT replica.protect_reference('replica.product_manufacturing', 'product_id');

-- A product that misses two complete sweeps also loses the rows it carried.
CREATE TRIGGER mark_variants_deleted AFTER UPDATE OF deleted_at ON replica.products
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_variants', 'product_id');
CREATE TRIGGER mark_costs_deleted AFTER UPDATE OF deleted_at ON replica.products
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_costs', 'product_id');
CREATE TRIGGER mark_product_tags_deleted AFTER UPDATE OF deleted_at ON replica.products
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_tags', 'product_id');
CREATE TRIGGER mark_kit_items_deleted AFTER UPDATE OF deleted_at ON replica.products
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_kit_items', 'parent_product_id');
CREATE TRIGGER mark_manufacturing_deleted AFTER UPDATE OF deleted_at ON replica.products
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_manufacturing', 'parent_product_id');
CREATE TRIGGER mark_attachments_deleted AFTER UPDATE OF deleted_at ON replica.products
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_attachments', 'product_id');
CREATE TRIGGER mark_change_logs_deleted AFTER UPDATE OF deleted_at ON replica.products
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_change_logs', 'product_id');
CREATE TRIGGER mark_variant_costs_deleted AFTER UPDATE OF deleted_at ON replica.product_variants
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_variant_costs', 'product_variant_id');
