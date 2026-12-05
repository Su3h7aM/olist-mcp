SET LOCAL lock_timeout = '15s';

DO $$
DECLARE
    source name;
    old_column name;
    new_column name;
    relation record;
    old_index name;
BEGIN
    ALTER TABLE replica.orders ADD COLUMN freight_payer text,
        ADD COLUMN tracking_code text, ADD COLUMN tracking_url text;
    GRANT SELECT (freight_payer, tracking_code, tracking_url) ON replica.orders TO gateway_replica_reader;

    -- Do not rewrite an order that has none of the three values.
    UPDATE replica.orders o SET
        freight_payer = source.freight_payer, tracking_code = source.tracking_code, tracking_url = source.tracking_url
    FROM (SELECT id,
        COALESCE(detail#>'{transportador,fretePorConta}', raw#>'{transportador,fretePorConta}', list_item#>'{transportador,fretePorConta}') #>> '{}' AS freight_payer,
        COALESCE(detail#>'{transportador,codigoRastreamento}', raw#>'{transportador,codigoRastreamento}', list_item#>'{transportador,codigoRastreamento}') #>> '{}' AS tracking_code,
        COALESCE(detail#>'{transportador,urlRastreamento}', raw#>'{transportador,urlRastreamento}', list_item#>'{transportador,urlRastreamento}') #>> '{}' AS tracking_url
        FROM replica.orders
        WHERE detail ? 'transportador' OR raw ? 'transportador' OR list_item ? 'transportador') AS source
    WHERE o.id = source.id AND num_nonnulls(source.freight_payer, source.tracking_code, source.tracking_url) > 0;

    DROP TRIGGER track_value_change ON replica.carriers;
    ALTER TABLE replica.carriers DROP COLUMN freight_payer;
    UPDATE replica.carriers c SET raw = jsonb_build_object('id', olist_id) ||
        CASE WHEN name IS NOT NULL OR raw ? 'nome' THEN jsonb_build_object('nome', COALESCE(to_jsonb(name), raw->'nome'))
             ELSE '{}'::jsonb END;
    ALTER TABLE replica.contacts RENAME COLUMN nationality TO birthplace;

    -- Keep receiving form keys and the form-code foreign key from 075.
    ALTER TABLE replica.receiving_methods RENAME TO payment_forms;
    ALTER TABLE replica.payment_forms ADD COLUMN detail jsonb,
        ADD COLUMN detail_checked_at timestamptz,
        ADD COLUMN detail_pending boolean NOT NULL DEFAULT false,
        ADD COLUMN detail_pending_at timestamptz;
    GRANT SELECT (detail, detail_checked_at, detail_pending) ON replica.payment_forms TO gateway_replica_reader;
    UPDATE replica.payment_forms SET detail = raw WHERE detail_loaded;

    -- Merge unique keys from both observations. The newer side gives the name,
    -- the status and the deletion state. For raw, a detail or list takes
    -- precedence over an embedded stub, and the revision orders equal sources.
    INSERT INTO replica.payment_forms AS f (account_id, olist_id, name, status, raw, detail,
        detail_loaded, synced_at, olist_updated_at, deleted_at, revision, list_item, list_revision)
    SELECT account_id, olist_id, name, status, COALESCE(list_item, '{}'::jsonb) || raw, CASE WHEN detail_loaded THEN raw END,
        detail_loaded, synced_at, olist_updated_at, deleted_at, revision, list_item, list_revision
    FROM replica.payment_types
    ON CONFLICT (account_id, olist_id) DO UPDATE SET
        name = CASE WHEN (excluded.revision, excluded.detail_loaded, excluded.list_revision IS NOT NULL) >
            (f.revision, f.detail_loaded, f.list_revision IS NOT NULL)
            THEN COALESCE(excluded.name, f.name) ELSE COALESCE(f.name, excluded.name) END,
        status = CASE WHEN (excluded.revision, excluded.detail_loaded, excluded.list_revision IS NOT NULL) >
            (f.revision, f.detail_loaded, f.list_revision IS NOT NULL)
            THEN COALESCE(excluded.status, f.status) ELSE COALESCE(f.status, excluded.status) END,
        raw = CASE WHEN (excluded.detail_loaded, excluded.detail_loaded OR excluded.list_revision IS NOT NULL, excluded.revision) >
            (f.detail_loaded, f.detail_loaded OR f.list_revision IS NOT NULL, f.revision) THEN COALESCE(f.list_item, '{}'::jsonb) || f.raw || excluded.raw
            ELSE excluded.raw || COALESCE(f.list_item, '{}'::jsonb) || f.raw END,
        detail = CASE WHEN excluded.detail_loaded AND (NOT f.detail_loaded OR excluded.revision > f.revision)
            THEN excluded.detail ELSE f.detail END,
        detail_loaded = f.detail_loaded OR excluded.detail_loaded,
        synced_at = GREATEST(f.synced_at, excluded.synced_at),
        olist_updated_at = GREATEST(f.olist_updated_at, excluded.olist_updated_at),
        -- A detail that is older than the kept list item must load again. The
        -- revision of the side that gives the detail is its age.
        detail_pending = COALESCE(CASE WHEN excluded.detail_loaded AND (NOT f.detail_loaded OR excluded.revision > f.revision)
            THEN excluded.revision WHEN f.detail_loaded THEN f.revision END
            < GREATEST(f.list_revision, excluded.list_revision), false),
        deleted_at = CASE WHEN f.deleted_at IS NOT NULL AND excluded.deleted_at IS NOT NULL
            THEN GREATEST(f.deleted_at, excluded.deleted_at)
            WHEN f.revision > excluded.revision THEN f.deleted_at
            WHEN excluded.revision > f.revision THEN excluded.deleted_at END,
        revision = GREATEST(f.revision, excluded.revision),
        list_item = CASE WHEN f.list_item IS NULL OR excluded.list_item IS NULL
            THEN COALESCE(f.list_item, excluded.list_item)
            WHEN excluded.list_revision > f.list_revision THEN f.list_item || excluded.list_item
            ELSE excluded.list_item || f.list_item END,
        list_revision = GREATEST(f.list_revision, excluded.list_revision);

    -- A deleted row waits for no detail.
    UPDATE replica.payment_forms SET detail_pending = deleted_at IS NULL,
        detail_pending_at = CASE WHEN deleted_at IS NULL THEN statement_timestamp() END
    WHERE detail_pending OR (list_item IS NOT NULL AND detail IS NULL AND deleted_at IS NULL);
    UPDATE replica.payment_forms SET list_position = NULL, scan_revision = NULL, missed_scans = 0;
    CREATE TRIGGER track_pending_detail BEFORE INSERT ON replica.payment_forms
        FOR EACH ROW EXECUTE FUNCTION replica.track_pending_detail();
    CREATE TRIGGER track_pending_detail_change BEFORE UPDATE OF list_item,detail,detail_pending,deleted_at
        ON replica.payment_forms FOR EACH ROW WHEN (
            (OLD.deleted_at IS NULL AND OLD.list_item IS NOT NULL AND (OLD.detail IS NULL OR OLD.detail_pending)) IS DISTINCT FROM
            (NEW.deleted_at IS NULL AND NEW.list_item IS NOT NULL AND (NEW.detail IS NULL OR NEW.detail_pending)))
        EXECUTE FUNCTION replica.track_pending_detail();
    CREATE INDEX payment_forms_detail_refresh
        ON replica.payment_forms (account_id, detail_checked_at ASC NULLS FIRST, olist_id DESC)
        WHERE NOT detail_pending AND list_item IS NOT NULL AND missed_scans=0 AND deleted_at IS NULL;

    FOR relation IN SELECT * FROM (VALUES
        ('orders', 'receiving_method_id', 'payment_form_id'),
        ('order_installments', 'receiving_method_id', 'payment_form_id'),
        ('receivables', 'receiving_method_id', 'payment_form_id'),
        ('service_orders', 'receiving_method_id', 'payment_form_id'),
        ('invoices', 'payment_type_id', 'payment_form_id'),
        ('invoice_installments', 'payment_type_id', 'payment_form_id'),
        ('orders', 'payment_method_id', 'payment_channel_id'),
        ('order_installments', 'payment_method_id', 'payment_channel_id'),
        ('invoices', 'payment_method_id', 'payment_channel_id'),
        ('invoice_installments', 'payment_method_id', 'payment_channel_id')
    ) AS links(source, old_column, new_column)
    LOOP
        source := relation.source;
        old_column := relation.old_column;
        new_column := relation.new_column;
        EXECUTE format('ALTER TABLE replica.%I RENAME COLUMN %I TO %I', source, old_column, new_column);
        IF old_column = 'payment_type_id' THEN
            EXECUTE format('ALTER TABLE replica.%I DROP CONSTRAINT %I', source, source || '_' || old_column || '_fkey');
            EXECUTE format('UPDATE replica.%I document SET payment_form_id = new.id
                FROM replica.payment_types old JOIN replica.payment_forms new USING (account_id, olist_id)
                WHERE (document.account_id, document.payment_form_id) = (old.account_id, old.id) AND document.payment_form_id <> new.id', source);
            EXECUTE format('ALTER TABLE replica.%I ADD FOREIGN KEY (account_id, payment_form_id)
                REFERENCES replica.payment_forms (account_id, id)', source);
        ELSE
            EXECUTE format('ALTER TABLE replica.%I RENAME CONSTRAINT %I TO %I', source,
                source || '_' || old_column || '_fkey', source || '_' || new_column || '_fkey');
        END IF;
        FOR old_index IN SELECT indexname FROM pg_indexes WHERE schemaname = 'replica'
            AND tablename = source AND position(old_column IN indexname) > 0
        LOOP
            EXECUTE format('ALTER INDEX replica.%I RENAME TO %I', old_index,
                replace(old_index, old_column, new_column));
        END LOOP;
    END LOOP;

    -- Older details can carry only idForma. Store its identity before dropping
    -- the duplicate column, while preserving the original service-order JSON.
    INSERT INTO replica.payment_forms (account_id, olist_id, raw, revision)
    SELECT account_id, form_id, jsonb_build_object('id', form_id), max(revision)
    FROM replica.service_orders WHERE payment_form_id IS NULL AND form_id > 0
    GROUP BY account_id, form_id
    ON CONFLICT (account_id, olist_id) DO NOTHING;
    UPDATE replica.service_orders s SET payment_form_id = f.id
    FROM replica.payment_forms f WHERE s.payment_form_id IS NULL AND (s.account_id, s.form_id) = (f.account_id, f.olist_id);
    -- A later partial response can omit the ID that the typed column retained.
    UPDATE replica.service_orders SET raw = raw || jsonb_build_object('idForma', form_id)
    WHERE form_id IS NOT NULL AND NOT raw ? 'idForma';
    DROP TRIGGER track_value_change ON replica.service_orders;
    ALTER TABLE replica.service_orders DROP COLUMN form_id;

    DROP TABLE replica.payment_types, replica.payment_types_scan, replica.receiving_methods_scan;
    CREATE TABLE replica.payment_forms_scan (
        account_id uuid PRIMARY KEY REFERENCES accounts(id), revision bigint NOT NULL
    );
    PERFORM replica.protect_table('replica.payment_forms_scan');

    ALTER TABLE replica.payment_methods RENAME TO payment_channels;
    ALTER TABLE replica.payment_methods_scan RENAME TO payment_channels_scan;
    FOR relation IN SELECT conrelid::regclass AS table_id, conname FROM pg_constraint
        WHERE conrelid IN ('replica.payment_forms'::regclass, 'replica.payment_channels'::regclass, 'replica.payment_channels_scan'::regclass)
          AND (starts_with(conname, 'receiving_methods_') OR starts_with(conname, 'payment_methods_'))
    LOOP
        EXECUTE format('ALTER TABLE %s RENAME CONSTRAINT %I TO %I', relation.table_id, relation.conname,
            replace(replace(relation.conname, 'receiving_methods', 'payment_forms'), 'payment_methods', 'payment_channels'));
    END LOOP;
    ALTER SEQUENCE replica.receiving_methods_id_seq RENAME TO payment_forms_id_seq;
    ALTER SEQUENCE replica.payment_methods_id_seq RENAME TO payment_channels_id_seq;
    ALTER INDEX replica.receiving_methods_account_id_list_position_idx RENAME TO payment_forms_account_id_list_position_idx;
    ALTER INDEX replica.payment_methods_account_id_list_position_idx RENAME TO payment_channels_account_id_list_position_idx;

    -- The obsolete form cursors belong to separate lists. A new sweep supplies
    -- the complete receiving list with form codes and positions.
    DELETE FROM public.jobs WHERE kind IN ('sync-payment_types', 'sync-receiving_methods', 'sync-payment_types-details', 'sync-receiving_methods-details');
    DELETE FROM public.replica_coverage WHERE resource IN ('payment_types', 'receiving_methods');
    DELETE FROM public.replica_row_failures WHERE resource IN ('payment_types', 'receiving_methods');
    UPDATE public.jobs SET kind = replace(kind, 'payment_methods', 'payment_channels'),
        idempotency_key = CASE WHEN idempotency_key = kind THEN replace(kind, 'payment_methods', 'payment_channels') ELSE idempotency_key END
    WHERE kind IN ('sync-payment_methods', 'sync-payment_methods-details');
    UPDATE public.replica_coverage SET resource = 'payment_channels' WHERE resource = 'payment_methods';
    UPDATE public.replica_row_failures SET resource = 'payment_channels' WHERE resource = 'payment_methods';

    INSERT INTO replica.change_count AS count (account_id, table_name, change_count, change_transaction)
    SELECT account_id, CASE table_name WHEN 'payment_methods' THEN 'payment_channels' ELSE 'payment_forms' END,
        sum(change_count), pg_current_xact_id()
    FROM replica.change_count WHERE table_name IN ('payment_types', 'receiving_methods', 'payment_methods')
    GROUP BY 1, 2
    ON CONFLICT (account_id, table_name) DO UPDATE SET
        change_count = count.change_count + excluded.change_count, change_transaction = excluded.change_transaction;
    DELETE FROM replica.change_count WHERE table_name IN ('payment_types', 'receiving_methods', 'payment_methods');

    ALTER TABLE replica.purchase_order_installments RENAME COLUMN payment_method TO payment_instrument;
    ALTER TABLE replica.purchase_order_installments RENAME CONSTRAINT purchase_order_installments_payment_method_check
        TO purchase_order_installments_payment_instrument_check;
    ALTER TABLE replica.order_integrated_payments RENAME COLUMN payment_type TO payment_instrument_code;
    ALTER TABLE replica.invoice_integrated_payments RENAME COLUMN payment_type TO payment_instrument_code;

    CREATE OR REPLACE VIEW replica.list_source (table_name) AS
        VALUES ('orders'::text), ('contacts'), ('products'), ('payables'), ('receivables'), ('payment_forms');
    CREATE TRIGGER clear_list_item AFTER DELETE ON replica.payment_forms
        FOR EACH ROW EXECUTE FUNCTION replica.clear_list_item();
    CREATE TRIGGER clear_deleted_list_item AFTER UPDATE ON replica.payment_forms
        FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
        EXECUTE FUNCTION replica.clear_list_item();
EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION 'payment form and document freight migration could not acquire a lock within 15 seconds; retry when the system is quiet'
        USING ERRCODE = '55P03';
END $$;

CREATE TABLE replica.payment_instrument_codes (code bigint PRIMARY KEY, slug text NOT NULL UNIQUE, label_pt_br text NOT NULL);
ALTER TABLE replica.payment_instrument_codes ENABLE ROW LEVEL SECURITY;
CREATE POLICY global_read ON replica.payment_instrument_codes FOR SELECT TO gateway_replica_reader USING (true);
GRANT SELECT ON replica.payment_instrument_codes TO gateway_replica_reader;

INSERT INTO replica.payment_instrument_codes (code, slug, label_pt_br) VALUES
    (1, 'cash', 'Dinheiro'),
    (10, 'meal_allowance', 'Vale Alimentacao'),
    (11, 'meal_voucher', 'Vale Refeicao'),
    (12, 'gift_voucher', 'Vale Presente'),
    (13, 'fuel_voucher', 'Vale Combustivel'),
    (14, 'trade_receivable', 'Duplicata Mercantil'),
    (15, 'bank_slip', 'Boleto'),
    (16, 'bank_deposit', 'Deposito Bancario'),
    (17, 'pix', 'Pix'),
    (18, 'bank_transfer_digital_wallet', 'Transferencia Bancaria Carteira Digital'),
    (19, 'loyalty_cashback_virtual_credit', 'Fidelidade Cashback Credito Virtual'),
    (2, 'check', 'Cheque'),
    (20, 'static_pix', 'Pix Estatico'),
    (3, 'credit_card', 'Cartao Credito'),
    (4, 'debit_card', 'Cartao Debito'),
    (5, 'store_credit', 'Credito Loja'),
    (90, 'no_payment', 'Sem Pagamento'),
    (99, 'others', 'Outros');

SELECT replica.reference_code('replica.purchase_order_installments', 'payment_instrument', 'payment_instrument_codes', 'slug');
SELECT replica.refresh_change_triggers();
