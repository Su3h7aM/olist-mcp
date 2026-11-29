CREATE TABLE replica.brands (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 name text,
 description text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 detail_loaded boolean NOT NULL DEFAULT false,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.product_categories (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 name text,
 description text,
 full_path text,
 product_category_id bigint REFERENCES replica.product_categories(id),
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 detail_loaded boolean NOT NULL DEFAULT false,
 detail jsonb,
 detail_checked_at timestamptz,
 detail_pending boolean NOT NULL DEFAULT false,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.tag_groups (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 name text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 detail_loaded boolean NOT NULL DEFAULT false,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.tags (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 name text,
 "group" text,
 tag_group_name text,
 tag_group_id bigint REFERENCES replica.tag_groups(id),
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 detail_loaded boolean NOT NULL DEFAULT false,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY['brands', 'product_categories', 'tag_groups', 'tags'] LOOP
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, scan_revision, list_position) WHERE deleted_at IS NULL', resource);
  EXECUTE format('CREATE TABLE replica.%I (
   account_id uuid PRIMARY KEY REFERENCES accounts(id),
   revision bigint NOT NULL,
   ready boolean NOT NULL DEFAULT false
  )', resource || '_scan');
  PERFORM replica.protect_table(format('replica.%I', resource)::regclass);
  PERFORM replica.protect_table(format('replica.%I', resource || '_scan')::regclass);
 END LOOP;
END $$;

CREATE INDEX product_categories_account_id_product_category_id_idx
 ON replica.product_categories (account_id, product_category_id);
CREATE INDEX product_categories_pending_detail
 ON replica.product_categories (account_id, olist_id) WHERE detail_pending AND deleted_at IS NULL;
SELECT replica.protect_reference('replica.product_categories', 'product_category_id');

CREATE INDEX tags_account_id_tag_group_id_idx ON replica.tags (account_id, tag_group_id);
SELECT replica.protect_reference('replica.tags', 'tag_group_id');

ALTER TABLE replica.products
 ADD COLUMN brand_id bigint REFERENCES replica.brands(id),
 ADD COLUMN product_category_id bigint REFERENCES replica.product_categories(id);
GRANT SELECT (brand_id, product_category_id) ON replica.products TO gateway_replica_reader;
CREATE INDEX products_account_id_brand_id_idx ON replica.products (account_id, brand_id);
CREATE INDEX products_account_id_product_category_id_idx ON replica.products (account_id, product_category_id);
SELECT replica.protect_reference('replica.products', 'brand_id');
SELECT replica.protect_reference('replica.products', 'product_category_id');
