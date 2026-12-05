SET LOCAL lock_timeout = '15s';

DO $$
DECLARE
    lookup name;
    code_type text;
BEGIN
    FOREACH lookup IN ARRAY ARRAY['contact_status_codes', 'product_status_codes', 'service_status_codes', 'payment_form_codes']
    LOOP
        code_type := CASE lookup WHEN 'payment_form_codes' THEN 'bigint' ELSE 'text' END;
        EXECUTE format('CREATE TABLE replica.%I (code %s PRIMARY KEY, slug text NOT NULL UNIQUE, label_pt_br text NOT NULL)', lookup, code_type);
        EXECUTE format('ALTER TABLE replica.%I ENABLE ROW LEVEL SECURITY', lookup);
        EXECUTE format('CREATE POLICY global_read ON replica.%I FOR SELECT TO gateway_replica_reader USING (true)', lookup);
        EXECUTE format('GRANT SELECT ON replica.%I TO gateway_replica_reader', lookup);
    END LOOP;
END $$;

INSERT INTO replica.contact_status_codes (code, slug, label_pt_br) VALUES
    ('A', 'active_with_access', 'Ativo Com Acesso Sistema'),
    ('B', 'active', 'Ativo'),
    ('E', 'deleted', 'Excluido'),
    ('I', 'inactive', 'Inativo');

INSERT INTO replica.product_status_codes (code, slug, label_pt_br) VALUES
    ('A', 'active', 'Ativo'),
    ('E', 'deleted', 'Excluido'),
    ('I', 'inactive', 'Inativo');

INSERT INTO replica.service_status_codes (code, slug, label_pt_br)
SELECT code, slug, label_pt_br FROM replica.product_status_codes;

-- The payable and receiving form definitions agree on every shared code.
INSERT INTO replica.payment_form_codes (code, slug, label_pt_br) VALUES
    (0, 'not_defined', 'Nao Definida'),
    (1, 'multiple', 'Multiplas'),
    (2, 'cash', 'Dinheiro'),
    (3, 'credit', 'Credito'),
    (4, 'debit', 'Debito'),
    (5, 'bank_slip', 'Boleto'),
    (6, 'deposit', 'Deposito'),
    (7, 'check', 'Cheque'),
    (8, 'store_credit', 'Crediario'),
    (9, 'receivable', 'Conta Receber'),
    (10, 'other', 'Outra'),
    (11, 'custom', 'Personalizada'),
    (12, 'trade_receivable', 'Duplicata Mercantil'),
    (13, 'paypal', 'Paypal'),
    (14, 'voucher', 'Vale'),
    (15, 'pix', 'Pix'),
    (16, 'meal_allowance', 'Vale Alimentacao'),
    (17, 'meal_voucher', 'Vale Refeicao'),
    (18, 'gift_voucher', 'Vale Presente'),
    (19, 'fuel_voucher', 'Vale Combustivel'),
    (20, 'bank_deposit', 'Deposito Bancario'),
    (21, 'bank_transfer_digital_wallet', 'Transferencia Bancaria Carteira Digital'),
    (22, 'loyalty_cashback_virtual_credit', 'Fidelidade Cashback Credito Virtual'),
    (23, 'payment_link', 'Link Pagamento'),
    (24, 'managed_cashback', 'Cashback Gerenciado');

-- Let PostgreSQL coerce the quoted literal to the lookup's code type.
CREATE OR REPLACE FUNCTION replica.record_code() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE observed text;
BEGIN
    EXECUTE format('SELECT ($1).%I::text', TG_ARGV[0]) INTO observed USING NEW;
    IF TG_ARGV[2] = 'slug' THEN
        observed := substring(observed FROM '^unknown_(0|-?[1-9][0-9]{0,17})$');
    END IF;
    IF observed IS NOT NULL THEN
        EXECUTE format('INSERT INTO replica.%I (code, slug, label_pt_br) VALUES (%L, ''unknown_'' || $1, $1) ON CONFLICT (code) DO NOTHING',
                       TG_ARGV[1], observed)
        USING observed;
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION replica.reference_code(target regclass, column_name name, lookup name, key_name name) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    condition text;
    constraint_name name := format('%s_fkey', column_name);
BEGIN
    EXECUTE format('ALTER TABLE %s ADD CONSTRAINT %I FOREIGN KEY (%I) REFERENCES replica.%I (%I) ON UPDATE CASCADE NOT VALID',
                   target, constraint_name, column_name, lookup, key_name);
    condition := format(CASE key_name WHEN 'slug' THEN 'starts_with(NEW.%I, ''unknown_'')' ELSE 'NEW.%I IS NOT NULL' END, column_name);
    EXECUTE format('CREATE TRIGGER %I BEFORE INSERT OR UPDATE OF %I ON %s FOR EACH ROW WHEN (%s) EXECUTE FUNCTION replica.record_code(%L, %L, %L)',
                   'record_code_' || column_name, column_name, target, condition, column_name, lookup, key_name);
    -- Use the same recording trigger for stored values and later observations.
    EXECUTE format('UPDATE %s AS source SET %I = source.%I WHERE source.%I IS NOT NULL '
                   'AND NOT EXISTS (SELECT FROM replica.%I codes WHERE codes.%I = source.%I)',
                   target, column_name, column_name, column_name, lookup, key_name, column_name);
    EXECUTE format('ALTER TABLE %s VALIDATE CONSTRAINT %I', target, constraint_name);
END $$;

CREATE FUNCTION replica.service_status_code(value text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT SET search_path = pg_catalog, pg_temp AS $$
    SELECT CASE upper(translate(value, 'Íí', 'Ii'))
        WHEN 'ATIVO' THEN 'A'
        WHEN 'INATIVO' THEN 'I'
        WHEN 'EXCLUIDO' THEN 'E'
        ELSE NULLIF(value, '')
    END
$$;

CREATE FUNCTION replica.payable_form_code(value text) RETURNS bigint
LANGUAGE sql IMMUTABLE STRICT SET search_path = pg_catalog, pg_temp AS $$
    SELECT CASE WHEN pg_input_is_valid(code, 'bigint') THEN code::bigint END
    FROM (SELECT CASE WHEN left(value, 1) = '{' THEN value::jsonb->>'id' ELSE value END AS code) form
$$;

ALTER TABLE replica.receiving_methods ADD COLUMN payment_form_code bigint;
GRANT SELECT (payment_form_code) ON replica.receiving_methods TO gateway_replica_reader;

UPDATE replica.receiving_methods SET payment_form_code = form.code::bigint
  FROM (SELECT id, COALESCE(raw->>'forma', list_item->>'forma') AS code FROM replica.receiving_methods) form
 WHERE receiving_methods.id = form.id AND pg_input_is_valid(form.code, 'bigint');

-- The old writer treated the explicit code 0 as an unset record ID.
UPDATE replica.payables SET payment_form_code = 0
 WHERE payment_form_code IS NULL AND replica.payable_form_code(detail->>'formaPagamento') = 0;

-- Older service observations stored slugs. Recover the code from the payload,
-- or use the stored slug when that payload omits the status.
UPDATE replica.services s SET status = COALESCE(replica.service_status_code(s.raw->>'situacao'),
    (SELECT code FROM replica.service_status_codes WHERE slug = s.status), s.status);

-- An empty status is no status. It cannot own a lookup row.
UPDATE replica.contacts SET status = NULL WHERE status = '';
UPDATE replica.products SET status = NULL WHERE status = '';

SELECT replica.reference_code('replica.contacts', 'status', 'contact_status_codes', 'code');
SELECT replica.reference_code('replica.products', 'status', 'product_status_codes', 'code');
SELECT replica.reference_code('replica.services', 'status', 'service_status_codes', 'code');
SELECT replica.reference_code('replica.payables', 'payment_form_code', 'payment_form_codes', 'code');
SELECT replica.reference_code('replica.receiving_methods', 'payment_form_code', 'payment_form_codes', 'code');

-- Products and services share one Olist ID space, and a record lives in one of
-- the two tables. A row that names a catalogue record links to one of them.
ALTER TABLE replica.services ADD CONSTRAINT services_account_id_id_key UNIQUE (account_id, id);

DO $$
DECLARE source name;
BEGIN
    FOREACH source IN ARRAY ARRAY['invoice_items', 'order_items', 'picking_order_items', 'price_list_exceptions',
        'product_kit_items', 'product_manufacturing', 'purchase_order_items', 'quote_items', 'quote_template_items',
        'stock_items', 'stock_movement_logs']
    LOOP
        EXECUTE format('ALTER TABLE replica.%1$I ADD COLUMN service_id bigint, '
                       'ADD CONSTRAINT %2$I FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)',
                       source, source || '_service_id_fkey');
        EXECUTE format('CREATE INDEX ON replica.%I (account_id, service_id)', source);
        EXECUTE format('GRANT SELECT (service_id) ON replica.%I TO gateway_replica_reader', source);
        -- A stock position and a kit line always name a record.
        IF source IN ('product_kit_items', 'stock_items') THEN
            EXECUTE format('ALTER TABLE replica.%1$I ALTER COLUMN product_id DROP NOT NULL, '
                           'ADD CONSTRAINT %2$I CHECK (num_nonnulls(product_id, service_id) = 1)',
                           source, source || '_product_service_check');
        ELSE
            EXECUTE format('ALTER TABLE replica.%1$I ADD CONSTRAINT %2$I CHECK (num_nonnulls(product_id, service_id) <= 1)',
                           source, source || '_product_service_check');
        END IF;
    END LOOP;
END $$;

ALTER TABLE replica.stock_items ADD CONSTRAINT stock_items_account_service_key UNIQUE (account_id, service_id);

-- Moves the product row of a service to the service. Links to the record follow
-- it. The product collections of the record go with the product row, and a
-- service is not the parent of a product.
CREATE FUNCTION replica.move_product_to_service(selected_account uuid, record bigint) RETURNS void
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

    DELETE FROM replica.product_variant_costs c USING replica.product_variants v
     WHERE v.account_id = selected_account AND v.product_id = product
       AND c.account_id = v.account_id AND c.product_variant_id = v.id;
    DELETE FROM replica.product_variants WHERE account_id = selected_account AND product_id = product;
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

-- Earlier syncs stored each service also as a product.
SELECT replica.move_product_to_service(account_id, olist_id) FROM replica.services ORDER BY account_id, olist_id;

SELECT replica.refresh_change_triggers();
