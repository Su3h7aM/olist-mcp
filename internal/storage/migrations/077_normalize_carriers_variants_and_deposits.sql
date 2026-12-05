SET LOCAL lock_timeout = '15s';

DO $$
DECLARE
    source name;
    old_index name;
BEGIN
    INSERT INTO replica.contacts AS contact (account_id, olist_id, name, raw, revision, synced_at)
    SELECT account_id, olist_id, COALESCE(name, raw->>'nome'), raw, revision, synced_at
    FROM replica.carriers
    ON CONFLICT (account_id, olist_id) DO UPDATE SET name = excluded.name
    WHERE contact.name IS NULL AND excluded.name IS NOT NULL;

    FOREACH source IN ARRAY ARRAY['orders', 'quotes', 'quote_templates', 'shipment_packages']
    LOOP
        EXECUTE format('ALTER TABLE replica.%I DROP CONSTRAINT %I', source, source || '_carrier_id_fkey');
        EXECUTE format('ALTER TABLE replica.%I RENAME COLUMN carrier_id TO carrier_contact_id', source);
        EXECUTE format('UPDATE replica.%I document SET carrier_contact_id = contact.id
            FROM replica.carriers old JOIN replica.contacts contact USING (account_id, olist_id)
            WHERE (document.account_id, document.carrier_contact_id) = (old.account_id, old.id)
              AND document.carrier_contact_id <> contact.id', source);
        EXECUTE format('ALTER TABLE replica.%I ADD FOREIGN KEY (account_id, carrier_contact_id)
            REFERENCES replica.contacts (account_id, id)', source);
        FOR old_index IN SELECT indexname FROM pg_indexes WHERE schemaname = 'replica'
            AND tablename = source AND position('carrier_id' IN indexname) > 0
        LOOP
            EXECUTE format('ALTER INDEX replica.%I RENAME TO %I', old_index, replace(old_index, 'carrier_id', 'carrier_contact_id'));
        END LOOP;
    END LOOP;
    DROP TABLE replica.carriers;

    DROP TRIGGER mark_variants_deleted ON replica.products;
    DROP TRIGGER track_value_change ON replica.products;
    ALTER TABLE replica.products RENAME COLUMN name TO description;
    ALTER TABLE replica.products DROP COLUMN variants_checked_at, DROP COLUMN variants_revision,
        ADD COLUMN variant_grid jsonb, ADD COLUMN variant_revision bigint;
    ALTER INDEX replica.products_account_id_name_idx RENAME TO products_account_id_description_idx;
    GRANT SELECT (variant_grid) ON replica.products TO gateway_replica_reader;

    -- Preserve the direct product observation and use the old variant only to fill gaps.
    -- A variant with no direct product becomes a stub. Its own list controls its lifetime.
    UPDATE replica.products SET variant_grid = NULLIF(COALESCE(detail->'grade', raw->'grade'), 'null');
    INSERT INTO replica.products AS product (account_id, olist_id, parent_product_id, description, sku, price,
        variant_grid, variant_revision, raw, revision, synced_at, deleted_at)
    SELECT v.account_id, v.olist_id, CASE WHEN parent.olist_id <> v.olist_id THEN parent.id END,
        v.name, replica.sku_key(v.sku), v.price, COALESCE(v.grid, NULLIF(v.raw->'grade','null')),
        v.revision, v.raw, v.revision, v.synced_at, v.deleted_at
    FROM replica.product_variants v JOIN replica.products parent
      ON (v.account_id, v.product_id) = (parent.account_id, parent.id)
    WHERE NOT EXISTS (SELECT FROM replica.services s WHERE (s.account_id, s.olist_id) = (v.account_id, v.olist_id))
    ON CONFLICT (account_id, olist_id) DO UPDATE SET
        parent_product_id = CASE WHEN COALESCE(product.detail ? 'produtoPai', product.raw ? 'produtoPai')
            THEN product.parent_product_id ELSE COALESCE(product.parent_product_id, excluded.parent_product_id) END,
        variant_grid = COALESCE(product.variant_grid, excluded.variant_grid), variant_revision = excluded.variant_revision,
        description = COALESCE(product.description, excluded.description), sku = COALESCE(product.sku, excluded.sku),
        price = COALESCE(product.price, excluded.price),
        raw = excluded.raw || product.raw || COALESCE((
            SELECT jsonb_object_agg(key, value || (product.raw->key)) FROM jsonb_each(excluded.raw)
            WHERE jsonb_typeof(value) = 'object' AND jsonb_typeof(product.raw->key) = 'object'
        ), '{}'::jsonb);

    -- Prefer the direct cost row when both routes stored the same product and cost ID.
    ALTER TABLE replica.product_costs DROP CONSTRAINT product_costs_account_id_olist_id_key,
        ADD UNIQUE (account_id, product_id, olist_id);
    DROP INDEX replica.product_costs_account_id_product_id_idx;
    INSERT INTO replica.product_costs AS cost (account_id, olist_id, product_id, date, current_balance,
        previous_balance, cost_price, average_cost, sales_price, recoverable_taxes, raw,
        synced_at, olist_updated_at, deleted_at, revision, missed_scans)
    SELECT c.account_id, c.olist_id, product.id, c.date, c.current_balance, c.previous_balance,
        c.cost_price, c.average_cost, c.sales_price, c.recoverable_taxes, c.raw,
        c.synced_at, c.olist_updated_at, c.deleted_at, c.revision, c.missed_scans
    FROM replica.product_variant_costs c JOIN replica.product_variants v
      ON (c.account_id, c.product_variant_id) = (v.account_id, v.id)
    JOIN replica.products product ON (v.account_id, v.olist_id) = (product.account_id, product.olist_id)
    ON CONFLICT (account_id, product_id, olist_id) DO UPDATE SET raw = excluded.raw || cost.raw
    WHERE (excluded.raw || cost.raw) IS DISTINCT FROM cost.raw;
    DROP TABLE replica.product_variant_costs, replica.product_variants;

    ALTER TABLE replica.deposits RENAME COLUMN name TO description;
    ALTER TABLE replica.deposits ADD COLUMN company text, ADD COLUMN disregard boolean,
        ADD COLUMN stock_attributes_revision bigint;
    GRANT SELECT (company, disregard) ON replica.deposits TO gateway_replica_reader;
    WITH list_balances AS (
        SELECT stock.account_id,
            CASE WHEN pg_input_is_valid(item->>'id', 'bigint') THEN (item->>'id')::bigint END AS olist_id,
            item->>'nome' AS description, item->>'empresa' AS company,
            CASE WHEN pg_input_is_valid(item->>'desconsiderar', 'boolean') THEN (item->>'desconsiderar')::boolean END AS disregard,
            COALESCE(stock.list_revision, stock.revision) AS revision, stock.deleted_at, stock.id
        FROM replica.stock_items stock
        CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(stock.list_item->'depositos') = 'array'
            THEN stock.list_item->'depositos' ELSE '[]'::jsonb END) item
    ), observations AS (
        SELECT account_id, olist_id, description, company, disregard, revision, deleted_at, id, false AS detailed
        FROM list_balances WHERE olist_id > 0
        UNION ALL
        SELECT d.account_id, d.olist_id, d.description, stock.company, stock.disregard, stock.revision, stock.deleted_at, stock.id, true
        FROM replica.stock_item_deposits stock JOIN replica.deposits d ON (stock.account_id, stock.deposit_id) = (d.account_id, d.id)
        WHERE stock.company IS NOT NULL OR stock.disregard IS NOT NULL
    ), latest AS (
        SELECT account_id, olist_id, max(revision) AS revision,
            (array_agg(description ORDER BY deleted_at IS NOT NULL, revision DESC, detailed DESC, id DESC) FILTER (WHERE description IS NOT NULL))[1] AS description,
            (array_agg(company ORDER BY deleted_at IS NOT NULL, revision DESC, detailed DESC, id DESC) FILTER (WHERE company IS NOT NULL))[1] AS company,
            (array_agg(disregard ORDER BY deleted_at IS NOT NULL, revision DESC, detailed DESC, id DESC) FILTER (WHERE disregard IS NOT NULL))[1] AS disregard
        FROM observations GROUP BY account_id, olist_id
    )
    INSERT INTO replica.deposits AS d (account_id, olist_id, description, company, disregard, raw, revision, stock_attributes_revision)
    SELECT account_id, olist_id, description, company, disregard, jsonb_build_object('id', olist_id), revision, revision
    FROM latest ON CONFLICT (account_id, olist_id) DO UPDATE SET description = COALESCE(d.description, excluded.description),
        company = excluded.company, disregard = excluded.disregard, stock_attributes_revision = excluded.stock_attributes_revision;
    DROP TRIGGER track_value_change ON replica.stock_item_deposits;
    ALTER TABLE replica.stock_item_deposits DROP COLUMN company, DROP COLUMN disregard;

    -- The old list writer populated name from descricao even if the table
    -- also projected descricao from its raw record. Keep the stored label.
    FOREACH source IN ARRAY ARRAY['bank_accounts','crm_stages','financial_accounts','revenue_expense_categories']
    LOOP
        EXECUTE format('DROP TRIGGER track_value_change ON replica.%I', source);
        EXECUTE format('UPDATE replica.%I SET name = COALESCE(description, name) WHERE description IS DISTINCT FROM name', source);
        EXECUTE format('ALTER TABLE replica.%I DROP COLUMN description', source);
        EXECUTE format('ALTER TABLE replica.%I RENAME COLUMN name TO description', source);
    END LOOP;

    DROP TRIGGER track_value_change ON replica.crm_subjects;
    UPDATE replica.crm_subjects SET name = COALESCE(subject, list_item->>'assunto', name)
    WHERE name IS DISTINCT FROM COALESCE(subject, list_item->>'assunto', name);
    ALTER TABLE replica.crm_subjects DROP COLUMN subject;
    ALTER TABLE replica.crm_subjects RENAME COLUMN name TO subject;

    DROP TRIGGER track_value_change ON replica.brands;
    UPDATE replica.brands SET description = COALESCE(description, list_item->>'descricao', raw->>'descricao', name),
        name = COALESCE(list_item->>'nome', raw->>'nome')
    WHERE description IS NULL OR name IS DISTINCT FROM COALESCE(list_item->>'nome', raw->>'nome');

    DROP TRIGGER track_value_change ON replica.price_lists;
    UPDATE replica.price_lists SET description = COALESCE(description, name) WHERE description IS NULL;
    ALTER TABLE replica.price_lists DROP COLUMN name;

    DROP TRIGGER track_value_change ON replica.product_categories;
    UPDATE replica.product_categories SET description = COALESCE(description, name),
        full_path = COALESCE(NULLIF(full_path, ''), replace(NULLIF(category_path, ''), ' / ', '->'));
    ALTER TABLE replica.product_categories DROP COLUMN name, DROP COLUMN category_path;

    FOREACH source IN ARRAY ARRAY['bank_statements','cash_entries','company_details','invoices','purchase_orders','quotes','quote_templates']
    LOOP
        EXECUTE format('DROP TRIGGER track_value_change ON replica.%I', source);
        EXECUTE format('ALTER TABLE replica.%I DROP COLUMN name', source);
    END LOOP;

    -- Resume product syncs at their normal detail stage after a nested cost read.
    UPDATE public.jobs SET checkpoint = checkpoint - 'Related'
    WHERE kind IN ('sync-products','sync-products-details') AND checkpoint ? 'Related';

    DELETE FROM replica.change_count WHERE table_name IN ('carriers','product_variants','product_variant_costs');
EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION 'replica normalization could not acquire a lock within 15 seconds; retry when the system is quiet'
        USING ERRCODE = '55P03';
END $$;

CREATE OR REPLACE FUNCTION replica.move_product_to_service(selected_account uuid, record bigint) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    product bigint;
    service bigint;
    source name;
BEGIN
    SELECT id INTO product FROM replica.products WHERE account_id = selected_account AND olist_id = record;
    SELECT id INTO service FROM replica.services WHERE account_id = selected_account AND olist_id = record;
    IF product IS NULL OR service IS NULL THEN
        RETURN;
    END IF;

    DELETE FROM replica.product_costs WHERE account_id = selected_account AND product_id = product;
    DELETE FROM replica.product_tags WHERE account_id = selected_account AND product_id = product;
    DELETE FROM replica.product_attachments WHERE account_id = selected_account AND product_id = product;
    DELETE FROM replica.product_change_logs WHERE account_id = selected_account AND product_id = product;
    DELETE FROM replica.product_kit_items WHERE account_id = selected_account AND parent_product_id = product;
    DELETE FROM replica.product_manufacturing WHERE account_id = selected_account AND parent_product_id = product;
    UPDATE replica.products SET parent_product_id = NULL
     WHERE account_id = selected_account AND parent_product_id = product;

    FOREACH source IN ARRAY ARRAY['invoice_items', 'order_items', 'picking_order_items', 'price_list_exceptions',
        'product_kit_items', 'product_manufacturing', 'purchase_order_items', 'quote_items', 'quote_template_items',
        'stock_items', 'stock_movement_logs']
    LOOP
        EXECUTE format('UPDATE replica.%I SET product_id = NULL, service_id = $1 WHERE account_id = $2 AND product_id = $3', source)
        USING service, selected_account, product;
    END LOOP;

    DELETE FROM public.replica_row_failures
     WHERE account_id = selected_account AND resource = 'products' AND olist_id = record;
    DELETE FROM replica.products WHERE id = product;
END $$;

CREATE OR REPLACE VIEW replica.change_trigger_conditions AS
 SELECT c.oid AS table_id, a.attname AS value_name, a.attnum AS value_number
 FROM pg_class c
 JOIN pg_attribute account ON account.attrelid=c.oid AND account.attname='account_id' AND NOT account.attisdropped
 LEFT JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
  AND a.attname NOT IN ('account_id','revision','synced_at','olist_updated_at','detail_pending_at') AND right(a.attname,9)<>'_revision'
  AND (CASE WHEN c.oid='replica.list_items'::regclass THEN true
       ELSE a.attname<>'list_position' AND (a.atttypid<>'jsonb'::regtype OR a.attname IN ('detail','variant_grid')) END)
 WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r'
  AND c.oid<>'replica.change_count'::regclass AND right(c.relname,5)<>'_scan'
  AND has_column_privilege('gateway_replica_reader',c.oid,account.attnum,'SELECT');

SELECT replica.refresh_change_triggers();
