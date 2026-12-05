SET LOCAL lock_timeout = '15s';

-- The change triggers name the typed columns in their WHEN clauses.
DO $$
DECLARE target name;
BEGIN
    FOREACH target IN ARRAY ARRAY['shipment_packages', 'picking_orders', 'tags', 'product_tags',
        'stock_items', 'stock_movement_logs', 'price_list_exceptions', 'products', 'service_orders',
        'invoices', 'crm_subjects']
    LOOP
        EXECUTE format('DROP TRIGGER track_value_change ON replica.%I', target);
    END LOOP;
END $$;

DROP TRIGGER record_code_sale_status ON replica.shipment_packages;
DROP TRIGGER record_code_invoice_status ON replica.shipment_packages;
DROP TRIGGER record_code_order_status ON replica.picking_orders;
DROP TRIGGER record_code_invoice_status ON replica.picking_orders;
DROP TRIGGER record_code_customer_person_type ON replica.crm_subjects;
DROP TRIGGER record_code_customer_crm_status ON replica.crm_subjects;

ALTER TABLE replica.shipment_packages
    DROP COLUMN object_id,
    DROP COLUMN sale_number, DROP COLUMN sale_date, DROP COLUMN sale_status,
    DROP COLUMN invoice_number, DROP COLUMN invoice_date, DROP COLUMN invoice_status;
ALTER TABLE replica.picking_orders
    DROP COLUMN order_number, DROP COLUMN order_date, DROP COLUMN order_status,
    DROP COLUMN invoice_number, DROP COLUMN invoice_issue_date, DROP COLUMN invoice_status,
    DROP COLUMN ecommerce_name, DROP COLUMN ecommerce_order_number,
    DROP COLUMN sales_channel, DROP COLUMN shipping_method_name;

-- Some tags have only been observed in a product. Move their group link to the tag.
WITH embedded AS (
    SELECT DISTINCT ON (account_id, tag_id) account_id, tag_id, tag_group_id
    FROM replica.product_tags
    WHERE tag_id IS NOT NULL AND tag_group_id IS NOT NULL AND deleted_at IS NULL
    ORDER BY account_id, tag_id, revision DESC, id DESC
)
UPDATE replica.tags t SET tag_group_id = e.tag_group_id
FROM embedded e
WHERE (t.account_id, t.id) = (e.account_id, e.tag_id) AND t.tag_group_id IS NULL
  AND NOT COALESCE(t.list_item ? 'idGrupoTag', false);

WITH embedded AS (
    SELECT account_id, tag_group_id, COALESCE(tag_group_name, "group") AS name, revision FROM replica.tags
    UNION ALL
    SELECT account_id, tag_group_id, tag_group_name, revision FROM replica.product_tags WHERE deleted_at IS NULL
), latest AS (
    SELECT DISTINCT ON (account_id, tag_group_id) account_id, tag_group_id, name
    FROM embedded WHERE tag_group_id IS NOT NULL AND NULLIF(name, '') IS NOT NULL
    ORDER BY account_id, tag_group_id, revision DESC, name
)
UPDATE replica.tag_groups g SET name = e.name
FROM latest e WHERE (g.account_id, g.id) = (e.account_id, e.tag_group_id) AND g.name IS NULL;

ALTER TABLE replica.tags DROP COLUMN "group", DROP COLUMN tag_group_name;
ALTER TABLE replica.product_tags DROP COLUMN name, DROP COLUMN tag_group_name, DROP COLUMN tag_group_id;
ALTER TABLE replica.stock_items DROP COLUMN name, DROP COLUMN sku, DROP COLUMN code, DROP COLUMN unit;
ALTER TABLE replica.stock_movement_logs DROP COLUMN product_id;
ALTER TABLE replica.price_list_exceptions DROP COLUMN code;
ALTER TABLE replica.products DROP COLUMN brand;
ALTER TABLE replica.service_orders DROP COLUMN accounting_account_id;
ALTER TABLE replica.invoices DROP COLUMN seller_name, DROP COLUMN ecommerce_name, DROP COLUMN sales_channel;
ALTER TABLE replica.crm_subjects
    DROP COLUMN crm_stage_description,
    DROP COLUMN customer_name, DROP COLUMN customer_code, DROP COLUMN customer_trade_name,
    DROP COLUMN customer_person_type, DROP COLUMN customer_tax_id, DROP COLUMN customer_state_registration,
    DROP COLUMN customer_rg, DROP COLUMN customer_phone, DROP COLUMN customer_mobile_phone,
    DROP COLUMN customer_email, DROP COLUMN customer_crm_status,
    DROP COLUMN customer_contact_person_name, DROP COLUMN customer_contact_person_phone,
    DROP COLUMN customer_contact_person_email, DROP COLUMN customer_contact_person_extension,
    DROP COLUMN customer_contact_person_department, DROP COLUMN customer_address,
    DROP COLUMN customer_address_number, DROP COLUMN customer_address_complement,
    DROP COLUMN customer_address_neighborhood, DROP COLUMN customer_address_municipality,
    DROP COLUMN customer_address_postal_code, DROP COLUMN customer_address_state_code, DROP COLUMN customer_address_country;

DO $$
DECLARE collection record;
BEGIN
    FOR collection IN SELECT * FROM (VALUES
        ('products', 'product_id', 'product_suppliers', 'suppliers',
         'supplier_contact_id bigint, supplier_product_code text, FOREIGN KEY (account_id, supplier_contact_id) REFERENCES replica.contacts (account_id, id)', true),
        ('products', 'product_id', 'product_manufacturing_stages', 'manufacturing_stages', 'description text', true),
        ('payment_channels', 'payment_channel_id', 'payment_channel_form_codes', 'form_codes', 'form_code bigint NOT NULL', false)
    ) AS c(parent, parent_key, child, relation, fields, cascade_parent)
    LOOP
        EXECUTE format('CREATE TABLE replica.%1$I (
            id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
            account_id uuid NOT NULL REFERENCES public.accounts(id),
            %2$I bigint NOT NULL, ordinal integer NOT NULL CHECK (ordinal >= 0),
            raw jsonb NOT NULL, revision bigint NOT NULL,
            synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
            deleted_at timestamptz, missed_scans smallint NOT NULL DEFAULT 0,
            CONSTRAINT %6$I UNIQUE (account_id, %2$I, ordinal),
            FOREIGN KEY (account_id, %2$I) REFERENCES replica.%3$I (account_id, id)%4$s,
            %5$s)', collection.child, collection.parent_key, collection.parent,
            CASE WHEN collection.cascade_parent THEN ' ON DELETE CASCADE' ELSE '' END, collection.fields, collection.child || '_ordinal_key');
        EXECUTE format('ALTER TABLE replica.%I ADD COLUMN %I bigint, ADD COLUMN %I timestamptz',
            collection.parent, collection.relation || '_revision', collection.relation || '_checked_at');
        EXECUTE format('GRANT SELECT (%I, %I) ON replica.%I TO gateway_replica_reader',
            collection.relation || '_revision', collection.relation || '_checked_at', collection.parent);
        PERFORM replica.protect_table(format('replica.%I', collection.child)::regclass);
        EXECUTE format('CREATE TRIGGER %I AFTER UPDATE OF deleted_at ON replica.%I
            FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
            EXECUTE FUNCTION replica.mark_children_deleted(%L, %L)',
            'mark_' || collection.child || '_deleted', collection.parent, collection.child, collection.parent_key);
    END LOOP;
END $$;

CREATE INDEX ON replica.product_suppliers (account_id, supplier_contact_id);
SELECT replica.reference_code('replica.payment_channel_form_codes', 'form_code', 'payment_form_codes', 'code');

CREATE TEMP TABLE batch4_suppliers ON COMMIT DROP AS
SELECT p.account_id, p.id AS product_id, p.revision, p.synced_at, p.deleted_at, item.ordinality - 1 AS ordinal,
       CASE WHEN pg_input_is_valid(item.raw->>'id', 'bigint') THEN NULLIF((item.raw->>'id')::bigint, 0) END AS upstream_id,
       item.raw
FROM replica.products p
CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p.detail->'fornecedores') = 'array'
    THEN p.detail->'fornecedores' END) WITH ORDINALITY AS item(raw, ordinality);

INSERT INTO replica.contacts (account_id, olist_id, name, raw, revision)
SELECT DISTINCT ON (account_id, upstream_id) account_id, upstream_id, raw->>'nome',
    jsonb_strip_nulls(jsonb_build_object('id', upstream_id, 'nome', raw->>'nome')), revision
FROM batch4_suppliers WHERE upstream_id > 0
ORDER BY account_id, upstream_id, raw->>'nome' IS NULL, revision DESC, product_id, ordinal
ON CONFLICT (account_id, olist_id) DO NOTHING;

INSERT INTO replica.product_suppliers (account_id, product_id, ordinal, supplier_contact_id, supplier_product_code, raw, revision, synced_at, deleted_at)
SELECT s.account_id, s.product_id, s.ordinal, c.id, s.raw->>'codigoProdutoNoFornecedor', s.raw, s.revision, s.synced_at, s.deleted_at
FROM batch4_suppliers s LEFT JOIN replica.contacts c ON (c.account_id, c.olist_id) = (s.account_id, s.upstream_id);
UPDATE replica.products SET suppliers_revision = revision, suppliers_checked_at = COALESCE(detail_checked_at, synced_at)
WHERE jsonb_typeof(detail->'fornecedores') = 'array';

-- Use the latest component copy if the current detail omits the steps.
CREATE TEMP TABLE batch4_stages ON COMMIT DROP AS
SELECT p.account_id, p.id, p.synced_at, p.deleted_at,
    CASE WHEN jsonb_typeof(p.detail#>'{producao,etapas}') = 'array'
         THEN p.detail#>'{producao,etapas}' ELSE legacy.stages END AS stages,
    p.revision
FROM replica.products p LEFT JOIN LATERAL (
    SELECT m.stages FROM replica.product_manufacturing m
    WHERE (m.account_id, m.parent_product_id) = (p.account_id, p.id) AND jsonb_typeof(m.stages) = 'array'
    ORDER BY m.deleted_at IS NOT NULL, m.revision DESC, m.ordinal LIMIT 1
) legacy ON true;
INSERT INTO replica.product_manufacturing_stages (account_id, product_id, ordinal, description, raw, revision, synced_at, deleted_at)
SELECT p.account_id, p.id, item.ordinality - 1, item.raw #>> '{}', item.raw, p.revision, p.synced_at, p.deleted_at
FROM batch4_stages p CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p.stages) = 'array'
    THEN p.stages END) WITH ORDINALITY AS item(raw, ordinality);
UPDATE replica.products p SET manufacturing_stages_revision = s.revision, manufacturing_stages_checked_at = COALESCE(p.detail_checked_at, p.synced_at)
FROM batch4_stages s WHERE (p.account_id, p.id) = (s.account_id, s.id) AND jsonb_typeof(s.stages) = 'array';
DELETE FROM replica.product_manufacturing m USING replica.products p
WHERE (m.account_id, m.parent_product_id) = (p.account_id, p.id)
  AND m.raw = '{}' AND m.product_id IS NULL AND m.service_id IS NULL AND m.quantity IS NULL AND m.stages IS NOT NULL
  AND p.detail#>ARRAY['producao', 'produtos', m.ordinal::text] IS DISTINCT FROM m.raw;
ALTER TABLE replica.product_manufacturing DROP COLUMN stages;

INSERT INTO replica.payment_channel_form_codes (account_id, payment_channel_id, ordinal, form_code, raw, revision, synced_at, deleted_at)
SELECT p.account_id, p.id, item.ordinality - 1, (item.raw #>> '{}')::bigint, item.raw, p.revision, p.synced_at, p.deleted_at
FROM replica.payment_channels p CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p.raw->'formas') = 'array'
    THEN p.raw->'formas' END) WITH ORDINALITY AS item(raw, ordinality)
WHERE pg_input_is_valid(item.raw #>> '{}', 'bigint');
UPDATE replica.payment_channels SET form_codes_revision = revision, form_codes_checked_at = synced_at
WHERE jsonb_typeof(raw->'formas') = 'array';

CREATE FUNCTION replica.invalidate_marker_rows() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
    EXECUTE format('UPDATE replica.%I SET deleted_at = statement_timestamp()
        WHERE account_id = $1 AND %I = $2 AND deleted_at IS NULL AND revision <= $3', TG_ARGV[0], TG_ARGV[1])
    USING OLD.account_id, OLD.id, OLD.markers_revision;
    NEW.markers_present := false;
    RETURN NEW;
END $$;
REVOKE EXECUTE ON FUNCTION replica.invalidate_marker_rows() FROM PUBLIC;

ALTER TABLE replica.cash_entries ADD COLUMN markers_revision bigint;
DO $$
DECLARE collection record;
BEGIN
    FOR collection IN SELECT * FROM (VALUES
        ('orders', 'order', true, false), ('invoices', 'invoice', true, true),
        ('quotes', 'quote', false, true), ('purchase_orders', 'purchase_order', false, false),
        ('service_orders', 'service_order', false, false), ('receivables', 'receivable', false, false),
        ('payables', 'payable', false, false), ('crm_subjects', 'crm_subject', false, true),
        ('cash_entries', 'cash_entry', false, false)
    ) AS c(parent, stem, existing, has_color)
    LOOP
        IF NOT collection.existing THEN
            EXECUTE format('CREATE TABLE replica.%1$I (
                id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
                account_id uuid NOT NULL REFERENCES public.accounts(id),
                %2$I bigint NOT NULL, ordinal integer NOT NULL CHECK (ordinal >= 0),
                description text%4$s, raw jsonb NOT NULL, revision bigint NOT NULL,
                synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
                deleted_at timestamptz, missed_scans smallint NOT NULL DEFAULT 0,
                UNIQUE (account_id, %2$I, ordinal),
                FOREIGN KEY (account_id, %2$I) REFERENCES replica.%3$I (account_id, id))',
                collection.stem || '_markers', collection.stem || '_id', collection.parent,
                CASE WHEN collection.has_color THEN ', color text' ELSE '' END);
            PERFORM replica.protect_table(format('replica.%I', collection.stem || '_markers')::regclass);
            EXECUTE format('ALTER TABLE replica.%I ADD COLUMN markers_checked_at timestamptz', collection.parent);
        ELSE
            EXECUTE format('DROP TRIGGER %I ON replica.%I', 'mark_' || collection.stem || '_markers_deleted', collection.parent);
        END IF;
        EXECUTE format('ALTER TABLE replica.%I ADD COLUMN markers_present boolean NOT NULL DEFAULT false', collection.parent);
        EXECUTE format('GRANT SELECT (markers_present, markers_revision, markers_checked_at) ON replica.%I TO gateway_replica_reader', collection.parent);
        EXECUTE format('UPDATE replica.%I SET markers_present = deleted_at IS NULL, markers_revision = COALESCE(markers_revision, revision),
            markers_checked_at = COALESCE(markers_checked_at, synced_at) WHERE jsonb_typeof(markers) = ''array''', collection.parent);
        EXECUTE format('INSERT INTO replica.%1$I AS m (account_id, %2$I, ordinal, description, raw, revision, synced_at, deleted_at%4$s)
            SELECT p.account_id, p.id, item.ordinality - 1, item.raw->>''descricao'', item.raw, p.markers_revision, p.synced_at, p.deleted_at%5$s
            FROM replica.%3$I p CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p.markers) = ''array'' THEN p.markers END)
            WITH ORDINALITY AS item(raw, ordinality)
            ON CONFLICT (account_id, %2$I, ordinal) DO UPDATE SET description = excluded.description,
                raw = excluded.raw, revision = excluded.revision, deleted_at = excluded.deleted_at%6$s',
            collection.stem || '_markers', collection.stem || '_id', collection.parent,
            CASE WHEN collection.has_color THEN ', color' ELSE '' END,
            CASE WHEN collection.has_color THEN ', item.raw->>''cor''' ELSE '' END,
            CASE WHEN collection.has_color THEN ', color = CASE WHEN excluded.raw ? ''cor'' THEN excluded.color
                WHEN m.deleted_at IS NULL AND excluded.description IS NOT DISTINCT FROM m.description THEN m.color END' ELSE '' END);
        EXECUTE format('UPDATE replica.%1$I m SET deleted_at = COALESCE(p.deleted_at, statement_timestamp())
            FROM replica.%3$I p WHERE (m.account_id, m.%2$I) = (p.account_id, p.id) AND m.deleted_at IS NULL
            AND (NOT p.markers_present OR m.revision IS DISTINCT FROM p.markers_revision)',
            collection.stem || '_markers', collection.stem || '_id', collection.parent);
        EXECUTE format('CREATE TRIGGER invalidate_markers BEFORE UPDATE OF markers_present, deleted_at ON replica.%I
            FOR EACH ROW WHEN (OLD.markers_present AND (NOT NEW.markers_present OR NEW.deleted_at IS NOT NULL))
            EXECUTE FUNCTION replica.invalidate_marker_rows(%L, %L)', collection.parent,
            collection.stem || '_markers', collection.stem || '_id');
        EXECUTE format('ALTER TABLE replica.%I DROP COLUMN markers', collection.parent);
    END LOOP;
END $$;

-- Only the mirror reads raw marker fields. Keep the reader's raw column grants closed.
CREATE FUNCTION replica.read_markers(selected_parent text, selected_account uuid, selected_id bigint, selected_revision bigint) RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    SELECT COALESCE(jsonb_agg(marker.raw ORDER BY marker.ordinal), '[]'::jsonb)
    FROM (
        SELECT raw, ordinal FROM replica.order_markers
        WHERE selected_parent = 'orders' AND account_id = selected_account AND order_id = selected_id
          AND revision = selected_revision AND deleted_at IS NULL
        UNION ALL
        SELECT raw, ordinal FROM replica.receivable_markers
        WHERE selected_parent = 'receivables' AND account_id = selected_account AND receivable_id = selected_id
          AND revision = selected_revision AND deleted_at IS NULL
        UNION ALL
        SELECT raw, ordinal FROM replica.payable_markers
        WHERE selected_parent = 'payables' AND account_id = selected_account AND payable_id = selected_id
          AND revision = selected_revision AND deleted_at IS NULL
    ) marker
    WHERE replica.allowed_account(selected_account)
    HAVING replica.allowed_account(selected_account)
$$;
REVOKE EXECUTE ON FUNCTION replica.read_markers(text, uuid, bigint, bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_markers(text, uuid, bigint, bigint) TO gateway_replica_reader;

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
        'stock_items']
    LOOP
        EXECUTE format('UPDATE replica.%I SET product_id = NULL, service_id = $1 WHERE account_id = $2 AND product_id = $3', source)
        USING service, selected_account, product;
    END LOOP;

    UPDATE replica.stock_movement_logs m SET service_id = service
    FROM replica.stock_items s
    WHERE (m.account_id, m.stock_item_id) = (s.account_id, s.id)
      AND s.account_id = selected_account AND s.service_id = service;

    DELETE FROM public.replica_row_failures
     WHERE account_id = selected_account AND resource = 'products' AND olist_id = record;
    DELETE FROM replica.products WHERE id = product;
END $$;

SELECT replica.refresh_change_triggers();
