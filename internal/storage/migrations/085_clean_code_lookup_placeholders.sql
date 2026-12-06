SET LOCAL lock_timeout = '15s';

CREATE FUNCTION replica.freight_payer_code(observed text) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE btrim(observed)
        WHEN '' THEN NULL
        WHEN 'Contratação do Frete por conta do Remetente (CIF)' THEN 'R'
        WHEN 'Contratação do Frete por conta do Destinatário (FOB)' THEN 'D'
        WHEN 'Contratação do Frete por conta de Terceiros' THEN 'T'
        WHEN 'Transporte Próprio por conta do Remetente' THEN '3'
        WHEN 'Transporte Próprio por conta do Destinatário' THEN '4'
        WHEN 'Sem Ocorrência de Transporte' THEN 'S'
        ELSE observed
    END
$$;

CREATE OR REPLACE FUNCTION replica.record_code() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE observed text;
BEGIN
    EXECUTE format('SELECT ($1).%I::text', TG_ARGV[0]) INTO observed USING NEW;
    IF TG_ARGV[2] = 'slug' THEN
        observed := substring(observed FROM '^unknown_(0|-?[1-9][0-9]{0,17})$');
    END IF;
    IF observed IS NOT NULL AND btrim(observed) <> '' THEN
        EXECUTE format('INSERT INTO replica.%I (code, slug, label_pt_br) VALUES (%L, ''unknown_'' || $1, $1) ON CONFLICT (code) DO NOTHING',
                       TG_ARGV[1], observed)
        USING observed;
    END IF;
    RETURN NEW;
END $$;

-- Find every text code foreign key, including domains added before migration 079.
DO $$
DECLARE ref record;
BEGIN
    FOR ref IN
        SELECT c.conrelid::regclass AS source, a.attname AS column_name
        FROM pg_constraint c
        JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = c.conkey[1]
        JOIN pg_attribute target ON target.attrelid = c.confrelid AND target.attnum = c.confkey[1]
        JOIN pg_class lookup ON lookup.oid = c.confrelid
        WHERE c.contype = 'f' AND array_length(c.conkey, 1) = 1
          AND lookup.relnamespace = 'replica'::regnamespace AND lookup.relname LIKE '%\_codes'
          AND target.attname = 'code' AND a.atttypid = 'text'::regtype
    LOOP
        IF ref.source = 'replica.users'::regclass AND ref.column_name = 'type' THEN
            EXECUTE format('UPDATE %s SET %I = NULL WHERE btrim(%I) = %L AND %I <> %L', ref.source, ref.column_name, ref.column_name, '', ref.column_name, '');
        ELSE
            EXECUTE format('UPDATE %s SET %I = NULL WHERE btrim(%I) = %L', ref.source, ref.column_name, ref.column_name, '');
        END IF;
    END LOOP;
END $$;

UPDATE replica.contacts SET tax_regime = NULL WHERE tax_regime = 0;
UPDATE replica.contacts SET marital_status = NULL WHERE marital_status = 0;
UPDATE replica.invoices SET tax_regime = NULL WHERE tax_regime = 0;
UPDATE replica.company_details SET tax_regime = NULL WHERE tax_regime = 0;

UPDATE replica.orders SET freight_payer = replica.freight_payer_code(freight_payer)
 WHERE freight_payer IS DISTINCT FROM replica.freight_payer_code(freight_payer);
UPDATE replica.invoices SET freight_payer = replica.freight_payer_code(freight_payer)
 WHERE freight_payer IS DISTINCT FROM replica.freight_payer_code(freight_payer);
UPDATE replica.purchase_orders SET freight_payer = replica.freight_payer_code(freight_payer)
 WHERE freight_payer IS DISTINCT FROM replica.freight_payer_code(freight_payer);

DO $$
DECLARE lookup record;
BEGIN
    FOR lookup IN
        SELECT c.oid::regclass AS name FROM pg_class c
        JOIN pg_attribute a ON a.attrelid = c.oid AND a.attname = 'code' AND a.atttypid = 'text'::regtype
        JOIN pg_attribute s ON s.attrelid = c.oid AND s.attname = 'slug'
        WHERE c.relnamespace = 'replica'::regnamespace AND c.relname LIKE '%\_codes' AND c.relkind = 'r'
    LOOP
        EXECUTE format('DELETE FROM %s WHERE btrim(code) = %L AND slug LIKE %L', lookup.name, '', 'unknown\_%');
    END LOOP;
END $$;
DELETE FROM replica.tax_regime_codes WHERE code = 0 AND slug = 'unknown_0';
DELETE FROM replica.marital_status_codes WHERE code = 0 AND slug = 'unknown_0';
DELETE FROM replica.freight_payer_codes
 WHERE code IS DISTINCT FROM replica.freight_payer_code(code) AND slug = 'unknown_' || code;
