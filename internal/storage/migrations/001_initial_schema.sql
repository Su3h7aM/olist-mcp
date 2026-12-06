-- Initial schema of the Gateway: accounts, credentials, the audit trail and the
-- replica of the Olist data. It replaces migrations 001..085 of the pilot and
-- gives the same schema, grants, functions, triggers and code lookups.
--
-- Layout: roles and schema, functions, public tables, replica tables, indexes,
-- views, code lookups with their rows, row security and column grants, triggers.

-- Roles are cluster-wide; several databases can apply this migration at once.
DO $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gateway_replica_reader') THEN
  BEGIN
   CREATE ROLE gateway_replica_reader NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
  EXCEPTION WHEN duplicate_object OR unique_violation THEN
   NULL;
  END;
 END IF;
 IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gateway_replica_reader'
            AND (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication OR rolcanlogin))
    OR EXISTS (SELECT 1 FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.member WHERE r.rolname = 'gateway_replica_reader') THEN
  RAISE EXCEPTION 'gateway_replica_reader has unsafe attributes or memberships';
 END IF;
 IF NOT pg_has_role(current_user, 'gateway_replica_reader', 'SET') THEN
  EXECUTE format('GRANT gateway_replica_reader TO %I WITH INHERIT FALSE, SET TRUE', current_user);
 END IF;
END $$;

CREATE SCHEMA replica;
GRANT USAGE ON SCHEMA replica TO gateway_replica_reader;

-- Functions

SET LOCAL check_function_bodies = off;

-- Row security: the connection lists its accounts in gateway.account_ids.
CREATE FUNCTION replica.allowed_account(account uuid) RETURNS boolean
    LANGUAGE sql STABLE PARALLEL SAFE
    RETURN (account = ANY (COALESCE((NULLIF(current_setting('gateway.account_ids'::text, true), ''::text))::uuid[], ARRAY[]::uuid[])));
GRANT EXECUTE ON FUNCTION replica.allowed_account(account uuid) TO gateway_replica_reader;

-- CPF or CNPJ with valid check digits, digits only; NULL when invalid.
CREATE FUNCTION replica.canonical_tax_id(value text, required_length integer DEFAULT NULL::integer) RETURNS text
    LANGUAGE plpgsql IMMUTABLE PARALLEL SAFE
    AS $_$
DECLARE
 digits text;
 digit_count integer;
 check_position integer;
 digit_position integer;
 weight integer;
 remainder integer;
BEGIN
 IF value IS NULL OR value COLLATE "C" ~ '[^0-9./[:space:]-]' THEN RETURN NULL; END IF;
 digits := regexp_replace(value, '[^0-9]', '', 'g');
 digit_count := length(digits);
 IF digit_count NOT IN (11,14) OR (required_length IS NOT NULL AND digit_count <> required_length)
    OR digits ~ '^([0-9])\1+$' THEN RETURN NULL; END IF;

 FOR check_position IN digit_count - 1 .. digit_count LOOP
  remainder := 0;
  FOR digit_position IN 1 .. check_position - 1 LOOP
   weight := CASE WHEN digit_count = 11 THEN check_position + 1 - digit_position
                  ELSE 2 + (check_position - digit_position - 1) % 8 END;
   remainder := remainder + substr(digits, digit_position, 1)::integer * weight;
  END LOOP;
  remainder := remainder % 11;
  IF substr(digits, check_position, 1)::integer <> (CASE WHEN remainder < 2 THEN 0 ELSE 11 - remainder END) THEN
   RETURN NULL;
  END IF;
 END LOOP;
 RETURN digits;
END
$_$;

-- List triggers: drop the list row of a record that is gone.
CREATE FUNCTION replica.clear_list_item() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
BEGIN
 DELETE FROM replica.list_items WHERE account_id=OLD.account_id AND table_name=TG_TABLE_NAME AND olist_id=OLD.olist_id;
 RETURN NULL;
END $$;

-- Change counting: one count for each account, table and transaction.
CREATE FUNCTION replica.count_table_change(account uuid, target text) RETURNS void
    LANGUAGE sql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
 INSERT INTO replica.change_count AS c (account_id, table_name, change_count, change_transaction)
 SELECT id, target, 1, pg_current_xact_id() FROM public.accounts WHERE id=account
 ON CONFLICT (account_id, table_name) DO UPDATE SET change_count=c.change_count+1, change_transaction=excluded.change_transaction
 WHERE c.change_transaction IS DISTINCT FROM excluded.change_transaction
$$;

CREATE FUNCTION replica.count_window_membership() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
BEGIN
 IF TG_OP = 'DELETE' THEN
  IF OLD.misses=0 THEN
   PERFORM replica.count_table_change(OLD.account_id,OLD.resource);
  END IF;
 ELSIF NEW.misses=0 OR TG_OP = 'UPDATE' THEN
  PERFORM replica.count_table_change(NEW.account_id,NEW.resource);
 END IF;
 RETURN NULL;
END $$;

-- Maps the Olist freight payer text to its code.
CREATE FUNCTION replica.freight_payer_code(observed text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$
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

-- Marker rows: a parent that drops its markers deletes the rows.
CREATE FUNCTION replica.invalidate_marker_rows() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $_$
BEGIN
    EXECUTE format('UPDATE replica.%I SET deleted_at = statement_timestamp()
        WHERE account_id = $1 AND %I = $2 AND deleted_at IS NULL AND revision <= $3', TG_ARGV[0], TG_ARGV[1])
    USING OLD.account_id, OLD.id, OLD.markers_revision;
    NEW.markers_present := false;
    RETURN NEW;
END $_$;
REVOKE ALL ON FUNCTION replica.invalidate_marker_rows() FROM PUBLIC;

-- An account cannot change on a replica row.
CREATE FUNCTION replica.keep_account() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 RAISE EXCEPTION 'replica account cannot change' USING ERRCODE = '23514';
END $$;
REVOKE ALL ON FUNCTION replica.keep_account() FROM PUBLIC;

-- Order in which Olist lists a resource: ascending, descending or unknown.
CREATE FUNCTION replica.list_observation_order(selected_account uuid, selected_resource text, selected_route text DEFAULT ''::text) RETURNS text
    LANGUAGE sql STABLE
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
 SELECT CASE WHEN bool_and(prior < olist_id) THEN 'id_asc'
             WHEN bool_and(prior > olist_id) THEN 'id_desc'
             ELSE 'unknown' END
 FROM (SELECT olist_id, lag(olist_id) OVER (ORDER BY list_position,olist_id) AS prior
       FROM replica.list_items WHERE account_id=selected_account AND table_name=selected_resource
        AND route=selected_route AND list_position IS NOT NULL) positions
$$;

-- A deleted parent deletes its child rows.
CREATE FUNCTION replica.mark_children_deleted() RETURNS trigger
    LANGUAGE plpgsql
    AS $_$
BEGIN
 EXECUTE format('UPDATE replica.%I SET deleted_at=$1,revision=$2
  WHERE account_id=$3 AND %I=$4 AND deleted_at IS NULL AND revision<$2', TG_ARGV[0], TG_ARGV[1])
 USING NEW.deleted_at, NEW.revision, NEW.account_id, NEW.id;
 RETURN NULL;
END $_$;

-- A record that Olist moves from products to services.
CREATE FUNCTION replica.move_product_to_service(selected_account uuid, record bigint) RETURNS void
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $_$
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
    DELETE FROM replica.product_manufacturing_items WHERE account_id = selected_account AND parent_product_id = product;
    UPDATE replica.products SET parent_product_id = NULL
     WHERE account_id = selected_account AND parent_product_id = product;

    FOREACH source IN ARRAY ARRAY['invoice_items', 'order_items', 'picking_order_items', 'price_list_exceptions',
        'product_kit_items', 'product_manufacturing_items', 'purchase_order_items', 'quote_items', 'quote_template_items',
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
END $_$;

-- A newer observation replaces the stored one unless its clock is older.
CREATE FUNCTION replica.observation_is_current(current_revision bigint, observed_revision bigint, current_updated_at timestamp with time zone, observed_updated_at timestamp with time zone) RETURNS boolean
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    RETURN ((observed_revision > current_revision) AND ((current_updated_at IS NULL) OR (observed_updated_at IS NULL) OR (observed_updated_at >= current_updated_at)));
REVOKE ALL ON FUNCTION replica.observation_is_current(current_revision bigint, observed_revision bigint, current_updated_at timestamp with time zone, observed_updated_at timestamp with time zone) FROM PUBLIC;

-- Order date text to date; NULL when it is not a valid ISO date.
CREATE FUNCTION replica.order_date(value text) RETURNS date
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    AS $_$
 SELECT CASE WHEN value COLLATE "C" ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'
             AND pg_input_is_valid(value, 'date') THEN value::date END
$_$;

-- Payment form code of a payable, plain or inside a JSON object.
CREATE FUNCTION replica.payable_form_code(value text) RETURNS bigint
    LANGUAGE sql IMMUTABLE STRICT
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
    SELECT CASE WHEN pg_input_is_valid(code, 'bigint') THEN code::bigint END
    FROM (SELECT CASE WHEN left(value, 1) = '{' THEN value::jsonb->>'id' ELSE value END AS code) form
$$;

-- Row security, column grants and the account guard for one replica table.
CREATE FUNCTION replica.protect_table(target regclass) RETURNS void
    LANGUAGE plpgsql
    AS $$
DECLARE cols text;
BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_class WHERE oid = target AND relnamespace = 'replica'::regnamespace AND relkind = 'r') THEN
  RAISE EXCEPTION 'table must be in replica schema';
 END IF;
 SELECT string_agg(quote_ident(attname), ', ' ORDER BY attnum) INTO cols
 FROM pg_attribute WHERE attrelid = target AND attnum > 0 AND NOT attisdropped AND attname <> 'raw';
 EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', target);
 EXECUTE format('CREATE POLICY account_isolation ON %s FOR SELECT TO gateway_replica_reader USING (replica.allowed_account(account_id))', target);
 EXECUTE format('GRANT SELECT (%s) ON %s TO gateway_replica_reader', cols, target);
 EXECUTE format('CREATE TRIGGER keep_account BEFORE UPDATE ON %s FOR EACH ROW WHEN (OLD.account_id IS DISTINCT FROM NEW.account_id) EXECUTE FUNCTION replica.keep_account()', target);
END $$;
REVOKE ALL ON FUNCTION replica.protect_table(target regclass) FROM PUBLIC;

-- The reader sees the coverage of its own accounts only.
CREATE FUNCTION replica.read_coverage(selected_account uuid, selected_resource text) RETURNS TABLE(list_observed_at timestamp with time zone, list_revision bigint)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
 SELECT coverage.list_observed_at, coverage.list_revision
 FROM public.replica_coverage coverage
 WHERE coverage.account_id = selected_account AND coverage.resource = selected_resource
  AND replica.allowed_account(selected_account)
$$;
REVOKE ALL ON FUNCTION replica.read_coverage(selected_account uuid, selected_resource text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_coverage(selected_account uuid, selected_resource text) TO gateway_replica_reader;

CREATE FUNCTION replica.read_list_coverage(selected_account uuid, selected_resource text) RETURNS TABLE(list_observed_at timestamp with time zone, list_order text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
 SELECT c.list_observed_at,c.list_order FROM public.replica_coverage c
 JOIN replica.list_source m ON m.table_name=c.resource
 WHERE c.account_id=selected_account AND c.resource=selected_resource AND c.list_revision IS NOT NULL
  AND replica.allowed_account(selected_account) AND c.pending_list_writes='{}'
  AND (c.list_order<>'unknown' OR NOT EXISTS (SELECT FROM replica.list_items l
   WHERE l.account_id=selected_account AND l.table_name=selected_resource AND l.list_position IS NULL))
$$;
REVOKE ALL ON FUNCTION replica.read_list_coverage(selected_account uuid, selected_resource text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_list_coverage(selected_account uuid, selected_resource text) TO gateway_replica_reader;

CREATE FUNCTION replica.read_list_route_coverage(selected_account uuid, selected_resource text, selected_route text) RETURNS TABLE(list_observed_at timestamp with time zone, list_order text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
 SELECT r.list_observed_at,r.list_order FROM public.replica_list_routes r
 WHERE r.account_id=selected_account AND r.resource=selected_resource AND r.route=selected_route
  AND replica.allowed_account(selected_account)
  AND (r.list_order<>'unknown' OR NOT EXISTS (SELECT FROM replica.list_items l
   WHERE l.account_id=selected_account AND l.table_name=selected_resource AND l.route=selected_route
    AND l.list_position IS NULL))
$$;
REVOKE ALL ON FUNCTION replica.read_list_route_coverage(selected_account uuid, selected_resource text, selected_route text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_list_route_coverage(selected_account uuid, selected_resource text, selected_route text) TO gateway_replica_reader;

CREATE FUNCTION replica.read_markers(selected_parent text, selected_account uuid, selected_id bigint, selected_revision bigint) RETURNS jsonb
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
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
REVOKE ALL ON FUNCTION replica.read_markers(selected_parent text, selected_account uuid, selected_id bigint, selected_revision bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_markers(selected_parent text, selected_account uuid, selected_id bigint, selected_revision bigint) TO gateway_replica_reader;

-- Records an unknown code in its lookup before a row uses it.
CREATE FUNCTION replica.record_code() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $_$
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
END $_$;
REVOKE ALL ON FUNCTION replica.record_code() FROM PUBLIC;

-- Foreign key and recording trigger of a code column.
CREATE FUNCTION replica.reference_code(target regclass, column_name name, lookup name, key_name name) RETURNS void
    LANGUAGE plpgsql
    AS $$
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
REVOKE ALL ON FUNCTION replica.reference_code(target regclass, column_name name, lookup name, key_name name) FROM PUBLIC;

CREATE FUNCTION replica.refresh_change_triggers() RETURNS void
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $_$
DECLARE target record;
BEGIN
 FOR target IN
  SELECT table_id::regclass AS name,
   CASE WHEN table_id='replica.list_items'::regclass THEN 'track_list_item' ELSE 'track_table_change' END AS tracker,
   string_agg(CASE
    WHEN value_name='deleted_at' OR right(value_name,11)='_checked_at' OR value_name='detail'
     THEN format('(OLD.%1$I IS NULL) IS DISTINCT FROM (NEW.%1$I IS NULL)',value_name)
    WHEN value_name='missed_scans' THEN '(OLD.missed_scans=0) IS DISTINCT FROM (NEW.missed_scans=0)'
    WHEN value_name IS NOT NULL THEN format('OLD.%1$I IS DISTINCT FROM NEW.%1$I',value_name)
   END, ' OR ' ORDER BY value_number) AS update_changes
  FROM replica.change_trigger_conditions GROUP BY table_id
 LOOP
  EXECUTE format('DROP TRIGGER IF EXISTS track_table_change ON %s', target.name);
  EXECUTE format('CREATE TRIGGER track_table_change AFTER INSERT OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION replica.%I()', target.name,target.tracker);
  EXECUTE format('DROP TRIGGER IF EXISTS track_value_change ON %s', target.name);
  IF target.update_changes IS NOT NULL THEN
   EXECUTE format('CREATE TRIGGER track_value_change AFTER UPDATE ON %s FOR EACH ROW WHEN (%s) EXECUTE FUNCTION replica.%I()', target.name,target.update_changes,target.tracker);
  END IF;
 END LOOP;
END $_$;

-- Maps the Olist service status text to its code.
CREATE FUNCTION replica.service_status_code(value text) RETURNS text
    LANGUAGE sql IMMUTABLE STRICT
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
    SELECT CASE upper(translate(value, 'Íí', 'Ii'))
        WHEN 'ATIVO' THEN 'A'
        WHEN 'INATIVO' THEN 'I'
        WHEN 'EXCLUIDO' THEN 'E'
        ELSE NULLIF(value, '')
    END
$$;

-- A SKU key is NULL when it holds only blanks.
CREATE FUNCTION replica.sku_key(value text) RETURNS text
    LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
    AS $$
 SELECT CASE WHEN value ~ '[^[:space:]]' THEN value END
$$;

-- A deleted invoice deletes its child rows.
CREATE FUNCTION replica.tombstone_invoice_children() RETURNS trigger
    LANGUAGE plpgsql
    AS $_$
DECLARE child text;
BEGIN
 FOREACH child IN ARRAY ARRAY['invoice_items', 'invoice_installments', 'invoice_integrated_payments'] LOOP
  EXECUTE format('UPDATE replica.%I SET deleted_at=$3, revision=GREATEST(revision,$4), missed_scans=2
   WHERE account_id=$1 AND invoice_id=$2 AND deleted_at IS NULL', child)
   USING NEW.account_id, NEW.id, NEW.deleted_at, NEW.revision;
 END LOOP;
 RETURN NULL;
END;
$_$;
REVOKE ALL ON FUNCTION replica.tombstone_invoice_children() FROM PUBLIC;

-- Change counting for list rows.
CREATE FUNCTION replica.track_list_item() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
BEGIN
 IF TG_OP = 'DELETE' THEN
  PERFORM replica.count_table_change(OLD.account_id, OLD.table_name);
 ELSE
  IF TG_OP = 'UPDATE' AND OLD.table_name IS DISTINCT FROM NEW.table_name THEN
   PERFORM replica.count_table_change(OLD.account_id, OLD.table_name);
  END IF;
  PERFORM replica.count_table_change(NEW.account_id, NEW.table_name);
 END IF;
 RETURN NULL;
END $$;

-- Time since a row needs its detail.
CREATE FUNCTION replica.track_pending_detail() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
BEGIN
 IF NEW.deleted_at IS NOT NULL OR NEW.list_item IS NULL OR NOT (NEW.detail IS NULL OR NEW.detail_pending) THEN
  NEW.detail_pending_at := NULL;
 ELSE
  NEW.detail_pending_at := statement_timestamp();
 END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION replica.track_pending_detail() FROM PUBLIC;

-- Change counting for replica rows.
CREATE FUNCTION replica.track_table_change() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'pg_temp'
    AS $$
BEGIN
 IF TG_OP = 'DELETE' THEN
  PERFORM replica.count_table_change(OLD.account_id,TG_TABLE_NAME);
 ELSE
  PERFORM replica.count_table_change(NEW.account_id,TG_TABLE_NAME);
 END IF;
 RETURN NULL;
END $$;

RESET check_function_bodies;

CREATE SEQUENCE replica.observation_revision;

-- Tables. A replica table has the key (account_id, id); a child row names its parent by that pair,
-- so a row can never point at another account.

-- Gateway tables

CREATE TABLE public.credentials (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    token_prefix text NOT NULL,
    token_hash bytea NOT NULL,
    status text DEFAULT 'active' NOT NULL,
    rate_per_minute integer,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    revoked_at timestamptz,
    grant_migration_loss_archive jsonb,
    PRIMARY KEY (id),
    UNIQUE (token_hash),
    CONSTRAINT credentials_grant_migration_losses_check CHECK (jsonb_typeof(grant_migration_loss_archive) = 'array'),
    CONSTRAINT credentials_name_check CHECK (name <> ''),
    CONSTRAINT credentials_rate_per_minute_check CHECK ((rate_per_minute IS NULL) OR (rate_per_minute >= 1)),
    CONSTRAINT credentials_status_check CHECK (status IN ('active', 'revoked')),
    CONSTRAINT credentials_token_hash_check CHECK (octet_length(token_hash) = 32),
    CONSTRAINT credentials_token_prefix_check CHECK (token_prefix <> '')
);

CREATE TABLE public.access_log (
    id bigserial,
    occurred_at timestamptz NOT NULL,
    request_id text NOT NULL,
    credential_id uuid,
    credential_name text DEFAULT '' NOT NULL,
    token_prefix text DEFAULT '' NOT NULL,
    client_ip text DEFAULT '' NOT NULL,
    account_slug text DEFAULT '' NOT NULL,
    operation_id text DEFAULT '' NOT NULL,
    method text NOT NULL,
    path text NOT NULL,
    query_string text DEFAULT '' NOT NULL,
    fixed_filters jsonb DEFAULT '{}'::jsonb NOT NULL,
    status integer NOT NULL,
    error_code text DEFAULT '' NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    duration_ms double precision DEFAULT 0 NOT NULL,
    response_bytes bigint DEFAULT 0 NOT NULL,
    read_source text DEFAULT '' NOT NULL,
    read_throughs integer DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    CONSTRAINT access_log_fixed_filters_check CHECK (jsonb_typeof(fixed_filters) = 'object'),
    CONSTRAINT access_log_read_source_check CHECK (read_source IN ('', 'replica', 'read_through', 'live', 'mixed')),
    CONSTRAINT access_log_read_throughs_check CHECK (read_throughs >= 0),
    FOREIGN KEY (credential_id) REFERENCES public.credentials (id) ON DELETE SET NULL
);

CREATE TABLE public.accounts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    status text DEFAULT 'pending_authorization' NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    identity_key_id text,
    identity_nonce bytea,
    identity_ciphertext bytea,
    authorization_failure text,
    authorization_failed_at timestamptz,
    credentials_unverified boolean DEFAULT false NOT NULL,
    budget_schedule jsonb,
    PRIMARY KEY (id),
    UNIQUE (slug),
    CONSTRAINT account_identity_complete CHECK (((identity_key_id IS NULL) AND (identity_nonce IS NULL) AND (identity_ciphertext IS NULL)) OR ((identity_key_id IS NOT NULL) AND (identity_nonce IS NOT NULL) AND (identity_ciphertext IS NOT NULL))),
    CONSTRAINT accounts_authorization_failure_check CHECK (authorization_failure IN ('denied', 'client', 'identity', 'error')),
    CONSTRAINT accounts_authorization_failure_time CHECK ((authorization_failure IS NULL) = (authorization_failed_at IS NULL)),
    CONSTRAINT accounts_budget_schedule_check CHECK (CASE jsonb_typeof(budget_schedule) WHEN 'array' THEN (jsonb_array_length(budget_schedule) > 0) WHEN 'object' THEN ((budget_schedule ?& ARRAY['base_share', 'ranges']) AND (jsonb_typeof((budget_schedule -> 'base_share')) = 'number') AND (jsonb_typeof((budget_schedule -> 'ranges')) = 'array')) ELSE (budget_schedule IS NULL) END),
    CONSTRAINT accounts_name_check CHECK (name <> ''),
    CONSTRAINT accounts_slug_check CHECK (slug ~ '^[a-z0-9_]{1,40}$'),
    CONSTRAINT accounts_status_check CHECK (status IN ('pending_authorization', 'active', 'reauthorization_required', 'disabled'))
);

CREATE TABLE public.dashboard_users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    username text NOT NULL,
    password_hash text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (username)
);

CREATE TABLE public.admin_audit (
    id bigint GENERATED ALWAYS AS IDENTITY,
    occurred_at timestamptz DEFAULT now() NOT NULL,
    actor_id uuid,
    action text NOT NULL,
    target text NOT NULL,
    client_ip inet,
    fixed_filters_changed jsonb,
    PRIMARY KEY (id),
    CONSTRAINT admin_audit_fixed_filters_changed_check CHECK (jsonb_typeof(fixed_filters_changed) = 'array'),
    FOREIGN KEY (actor_id) REFERENCES public.dashboard_users (id)
);

CREATE TABLE public.client_credentials (
    account_id uuid NOT NULL,
    client_id text NOT NULL,
    secret_key_id text NOT NULL,
    secret_nonce bytea NOT NULL,
    secret_ciphertext bytea NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE public.credential_accounts (
    credential_id uuid NOT NULL,
    account_id uuid NOT NULL,
    PRIMARY KEY (credential_id, account_id),
    FOREIGN KEY (credential_id) REFERENCES public.credentials (id) ON DELETE CASCADE,
    FOREIGN KEY (account_id) REFERENCES public.accounts (id) ON DELETE CASCADE
);

CREATE TABLE public.credential_module_grants (
    credential_id uuid NOT NULL,
    account_id uuid NOT NULL,
    module text NOT NULL,
    fixed_filters jsonb DEFAULT '{}'::jsonb NOT NULL,
    level text NOT NULL,
    PRIMARY KEY (credential_id, account_id, module),
    CONSTRAINT credential_module_grants_fixed_filters_check CHECK (jsonb_typeof(fixed_filters) = 'object'),
    CONSTRAINT credential_module_grants_level_check CHECK (level IN ('read', 'insert_edit', 'delete')),
    CONSTRAINT credential_module_grants_module_check CHECK (module <> ''),
    FOREIGN KEY (credential_id, account_id) REFERENCES public.credential_accounts (credential_id, account_id) ON DELETE CASCADE
);

CREATE TABLE public.dashboard_sessions (
    session_hash bytea NOT NULL,
    user_id uuid NOT NULL,
    expires_at timestamptz NOT NULL,
    idle_expires_at timestamptz NOT NULL,
    PRIMARY KEY (session_hash),
    CONSTRAINT dashboard_sessions_session_hash_check CHECK (octet_length(session_hash) = 32),
    FOREIGN KEY (user_id) REFERENCES public.dashboard_users (id) ON DELETE CASCADE
);

CREATE TABLE public.job_pauses (
    account_id uuid NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE public.jobs (
    id bigint GENERATED ALWAYS AS IDENTITY,
    kind text NOT NULL,
    account_id uuid NOT NULL,
    idempotency_key text NOT NULL,
    payload jsonb NOT NULL,
    checkpoint jsonb,
    state text DEFAULT 'pending' NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    next_run_at timestamptz DEFAULT now() NOT NULL,
    lease_owner text,
    lease_expires_at timestamptz,
    last_error text DEFAULT '' NOT NULL,
    ready_at timestamptz GENERATED ALWAYS AS (CASE state WHEN 'pending' THEN next_run_at WHEN 'running' THEN lease_expires_at ELSE NULL::timestamptz END) STORED,
    PRIMARY KEY (id),
    UNIQUE (kind, account_id, idempotency_key),
    CONSTRAINT jobs_attempts_check CHECK (attempts >= 0),
    CONSTRAINT jobs_check CHECK (((state = 'running') AND (lease_owner IS NOT NULL) AND (lease_expires_at IS NOT NULL)) OR ((state <> 'running') AND (lease_owner IS NULL) AND (lease_expires_at IS NULL))),
    CONSTRAINT jobs_idempotency_key_check CHECK (idempotency_key <> ''),
    CONSTRAINT jobs_kind_check CHECK (kind <> ''),
    CONSTRAINT jobs_state_check CHECK (state IN ('pending', 'running', 'done', 'dead')),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE public.oauth_authorization_states (
    state_hash bytea NOT NULL,
    account_id uuid NOT NULL,
    verifier_key_id text NOT NULL,
    verifier_nonce bytea NOT NULL,
    verifier_ciphertext bytea NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    dashboard_session_hash bytea,
    browser_nonce_hash bytea,
    PRIMARY KEY (state_hash),
    CONSTRAINT oauth_authorization_states_browser_nonce_hash_check CHECK ((browser_nonce_hash IS NULL) OR (octet_length(browser_nonce_hash) = 32)),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (dashboard_session_hash) REFERENCES public.dashboard_sessions (session_hash) ON DELETE CASCADE
);

CREATE TABLE public.oauth_tokens (
    account_id uuid NOT NULL,
    access_key_id text NOT NULL,
    access_nonce bytea NOT NULL,
    access_ciphertext bytea NOT NULL,
    refresh_key_id text NOT NULL,
    refresh_nonce bytea NOT NULL,
    refresh_ciphertext bytea NOT NULL,
    access_expires_at timestamptz NOT NULL,
    refresh_expires_at timestamptz,
    obtained_at timestamptz NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE public.order_date_migration_counts (
    account_id uuid NOT NULL,
    invalid_count bigint NOT NULL,
    PRIMARY KEY (account_id),
    CONSTRAINT order_date_migration_counts_invalid_count_check CHECK (invalid_count > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id) ON DELETE CASCADE
);

CREATE TABLE public.replica_coverage (
    account_id uuid NOT NULL,
    resource text NOT NULL,
    initial_load_done boolean DEFAULT false NOT NULL,
    lag interval,
    last_error text,
    list_observed_at timestamptz,
    list_revision bigint,
    list_order text DEFAULT 'unknown' NOT NULL,
    pending_list_writes jsonb DEFAULT '{}'::jsonb NOT NULL,
    PRIMARY KEY (account_id, resource),
    CONSTRAINT replica_coverage_lag_check CHECK (lag >= '00:00:00'::interval),
    CONSTRAINT replica_coverage_list_order_check CHECK (list_order IN ('unknown', 'id_asc', 'id_desc')),
    CONSTRAINT replica_coverage_resource_check CHECK (resource <> ''),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE public.replica_dependency_probes (
    account_id uuid NOT NULL,
    resource text NOT NULL,
    operation text NOT NULL,
    retry_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, resource, operation),
    CONSTRAINT replica_dependency_probes_operation_check CHECK (operation <> ''),
    CONSTRAINT replica_dependency_probes_resource_check CHECK (resource <> ''),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id) ON DELETE CASCADE
);

CREATE TABLE public.replica_list_routes (
    account_id uuid NOT NULL,
    resource text NOT NULL,
    route text NOT NULL,
    list_revision bigint NOT NULL,
    list_observed_at timestamptz NOT NULL,
    list_order text NOT NULL,
    PRIMARY KEY (account_id, resource, route),
    CONSTRAINT replica_list_routes_list_order_check CHECK (list_order IN ('unknown', 'id_asc', 'id_desc')),
    CONSTRAINT replica_list_routes_resource_check CHECK (resource <> ''),
    CONSTRAINT replica_list_routes_route_check CHECK (route IN ('', 'alternate')),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id) ON DELETE CASCADE
);

CREATE TABLE public.replica_row_failures (
    account_id uuid NOT NULL,
    resource text NOT NULL,
    olist_id bigint NOT NULL,
    failure_count integer NOT NULL,
    retry_at timestamptz NOT NULL,
    reason text NOT NULL,
    PRIMARY KEY (account_id, resource, olist_id),
    CONSTRAINT replica_row_failures_failure_count_check CHECK (failure_count > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id) ON DELETE CASCADE
);

CREATE TABLE public.write_log (
    credential_id uuid NOT NULL,
    account_id uuid NOT NULL,
    request_key bytea NOT NULL,
    fingerprint bytea NOT NULL,
    operation_id text NOT NULL,
    path text NOT NULL,
    intended_at timestamptz DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamptz,
    upstream_status integer,
    response_headers jsonb,
    response_body bytea,
    lookup_status integer,
    PRIMARY KEY (credential_id, account_id, request_key),
    CONSTRAINT write_log_check CHECK ((response_headers IS NULL) = (response_body IS NULL)),
    CONSTRAINT write_log_check1 CHECK ((finished_at IS NOT NULL) OR ((upstream_status IS NULL) AND (response_body IS NULL) AND (lookup_status IS NULL))),
    CONSTRAINT write_log_check2 CHECK ((response_body IS NULL) OR (upstream_status IS NOT NULL)),
    CONSTRAINT write_log_check3 CHECK ((lookup_status IS NULL) OR (response_body IS NULL)),
    CONSTRAINT write_log_fingerprint_check CHECK (octet_length(fingerprint) = 32),
    CONSTRAINT write_log_lookup_status_check CHECK ((lookup_status >= 200) AND (lookup_status <= 599)),
    CONSTRAINT write_log_operation_id_check CHECK (operation_id <> ''),
    CONSTRAINT write_log_path_check CHECK (path <> ''),
    CONSTRAINT write_log_request_key_check CHECK (octet_length(request_key) = 32),
    CONSTRAINT write_log_upstream_status_check CHECK ((upstream_status >= 200) AND (upstream_status <= 599)),
    FOREIGN KEY (credential_id) REFERENCES public.credentials (id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

-- Replica tables and code lookups

CREATE TABLE replica.bank_accounts (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    description text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    bank_code text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{banco,codigo}'::text[]),
    bank_description text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{banco,descricao}'::text[]),
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT bank_accounts_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.bank_accounts_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.bank_movement_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.financial_account_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.financial_accounts (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    description text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    status text,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT financial_accounts_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.financial_account_status_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.bank_statements (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    file text,
    date date,
    entry_count numeric,
    reconciled_entry_count numeric,
    financial_account_id bigint,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT bank_statements_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT bank_statements_financial_account_id_fkey FOREIGN KEY (account_id, financial_account_id) REFERENCES replica.financial_accounts (account_id, id)
);

CREATE TABLE replica.cash_entry_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.contact_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.crm_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.marital_status_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.person_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.price_lists (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    description text,
    markup_discount_percentage numeric,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT price_lists_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.sellers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    tax_id text GENERATED ALWAYS AS (replica.canonical_tax_id((list_item #>> '{contato,cpfCnpj}'::text[]), 11)) STORED,
    contact_id bigint,
    status text,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT sellers_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.contact_status_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.sex_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.tax_regime_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.contacts (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    code text,
    tax_id_display text,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    status text,
    person_type text,
    email text,
    phone text,
    trade_name text,
    state_registration text,
    city_registration text,
    rg text,
    mobile_phone text,
    additional_phone text,
    invoice_email text,
    site text,
    crm_status text,
    tax_regime bigint,
    marital_status bigint,
    sex text,
    birth_date date,
    profession text,
    birthplace text,
    father_name text,
    mother_name text,
    father_tax_id text,
    mother_tax_id text,
    credit_limit_amount numeric,
    notes text,
    contact_notes text,
    created_at timestamptz,
    address jsonb,
    billing_address jsonb,
    seller_id bigint,
    price_list_id bigint,
    tax_id text GENERATED ALWAYS AS (replica.canonical_tax_id(tax_id_display)) STORED,
    contact_types_revision bigint,
    contact_types_checked_at timestamptz,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT contacts_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.contact_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT person_type_fkey FOREIGN KEY (person_type) REFERENCES replica.person_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT crm_status_fkey FOREIGN KEY (crm_status) REFERENCES replica.crm_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT tax_regime_fkey FOREIGN KEY (tax_regime) REFERENCES replica.tax_regime_codes (code) ON UPDATE CASCADE,
    CONSTRAINT marital_status_fkey FOREIGN KEY (marital_status) REFERENCES replica.marital_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT sex_fkey FOREIGN KEY (sex) REFERENCES replica.sex_codes (code) ON UPDATE CASCADE,
    CONSTRAINT contacts_seller_id_fkey FOREIGN KEY (account_id, seller_id) REFERENCES replica.sellers (account_id, id),
    CONSTRAINT contacts_price_list_id_fkey FOREIGN KEY (account_id, price_list_id) REFERENCES replica.price_lists (account_id, id)
);

CREATE TABLE replica.revenue_expense_categories (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    description text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    group_name text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'grupo'),
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT revenue_expense_categories_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.cash_entries (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    history text,
    date date,
    accrual_date date,
    amount numeric,
    type text,
    financial_account_id bigint,
    contact_id bigint,
    revenue_expense_category_id bigint,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    detail_pending_at timestamptz,
    markers_revision bigint,
    markers_checked_at timestamptz,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT cash_entries_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.cash_entry_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT cash_entries_financial_account_id_fkey FOREIGN KEY (account_id, financial_account_id) REFERENCES replica.financial_accounts (account_id, id),
    CONSTRAINT cash_entries_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT cash_entries_revenue_expense_category_id_fkey FOREIGN KEY (account_id, revenue_expense_category_id) REFERENCES replica.revenue_expense_categories (account_id, id)
);

CREATE TABLE replica.bank_statement_movements (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    bank_statement_id bigint NOT NULL,
    date date,
    history text,
    amount numeric,
    type text,
    status text,
    contact_id bigint,
    revenue_expense_category_id bigint,
    cash_entry_id bigint,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT bank_statement_movements_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT bank_statement_movements_bank_statement_id_fkey FOREIGN KEY (account_id, bank_statement_id) REFERENCES replica.bank_statements (account_id, id),
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.cash_entry_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.bank_movement_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT bank_statement_movements_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT bank_statement_movements_revenue_expense_category_id_fkey FOREIGN KEY (account_id, revenue_expense_category_id) REFERENCES replica.revenue_expense_categories (account_id, id),
    CONSTRAINT bank_statement_movements_cash_entry_id_fkey FOREIGN KEY (account_id, cash_entry_id) REFERENCES replica.cash_entries (account_id, id)
);

CREATE TABLE replica.bank_statements_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.brands (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    description text,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT brands_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.brands_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.cash_entries_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.cash_entry_attachments (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    cash_entry_id bigint NOT NULL,
    ordinal bigint NOT NULL,
    olist_id bigint,
    url text,
    external boolean,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (cash_entry_id, ordinal),
    CONSTRAINT cash_entry_attachments_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT cash_entry_attachments_cash_entry_id_fkey FOREIGN KEY (account_id, cash_entry_id) REFERENCES replica.cash_entries (account_id, id)
);

CREATE TABLE replica.cash_entry_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    cash_entry_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, cash_entry_id, ordinal),
    CONSTRAINT cash_entry_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, cash_entry_id) REFERENCES replica.cash_entries (account_id, id)
);

CREATE TABLE replica.change_count (
    account_id uuid NOT NULL,
    table_name text NOT NULL,
    change_count bigint NOT NULL,
    change_transaction xid8 NOT NULL,
    PRIMARY KEY (account_id, table_name),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id) ON DELETE CASCADE
);

CREATE TABLE replica.company_details (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    legal_name text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'razaoSocial'),
    tax_id text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'cpfCnpj'),
    trade_name text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'fantasia'),
    phone text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'fone'),
    email text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'email'),
    state_registration text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'inscricaoEstadual'),
    tax_regime bigint,
    address text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,endereco}'::text[]),
    address_number text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,numero}'::text[]),
    address_complement text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,complemento}'::text[]),
    address_neighborhood text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,bairro}'::text[]),
    address_municipality text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,municipio}'::text[]),
    address_postal_code text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,cep}'::text[]),
    address_state_code text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,uf}'::text[]),
    address_country text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,pais}'::text[]),
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT company_details_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT company_details_singleton_check CHECK (olist_id = 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT tax_regime_fkey FOREIGN KEY (tax_regime) REFERENCES replica.tax_regime_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.company_details_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.contact_people (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    contact_id bigint NOT NULL,
    olist_id bigint,
    ordinal integer NOT NULL,
    name text,
    phone text,
    extension text,
    email text,
    sector text,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (contact_id, ordinal),
    CONSTRAINT contact_people_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT contact_people_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT contact_people_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id)
);

CREATE TABLE replica.contact_profile_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.contact_types (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    contact_profile text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT contact_types_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT contact_profile_fkey FOREIGN KEY (contact_profile) REFERENCES replica.contact_profile_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.contact_type_memberships (
    account_id uuid NOT NULL,
    contact_id bigint NOT NULL,
    contact_type_id bigint NOT NULL,
    PRIMARY KEY (account_id, contact_id, contact_type_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    FOREIGN KEY (account_id, contact_type_id) REFERENCES replica.contact_types (account_id, id)
);

CREATE TABLE replica.contact_types_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.contacts_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.crm_action_date_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.crm_stages (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    description text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    sort_order bigint GENERATED ALWAYS AS (((COALESCE(detail, list_item, reference_item) ->> 'ordem'))::bigint) STORED,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT crm_stages_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.crm_subjects (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    subject text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    contact_id bigint,
    crm_stage_id bigint,
    star boolean GENERATED ALWAYS AS (((COALESCE(detail, list_item, reference_item) ->> 'estrela'))::boolean) STORED,
    archived boolean GENERATED ALWAYS AS (((COALESCE(detail, list_item, reference_item) ->> 'arquivado'))::boolean) STORED,
    date date,
    action_count bigint GENERATED ALWAYS AS (((list_item ->> 'totalAcoes'))::bigint) STORED,
    annotation_count bigint GENERATED ALWAYS AS (((list_item ->> 'totalAnotacoes'))::bigint) STORED,
    next_action_description text GENERATED ALWAYS AS (list_item #>> '{proximaAcao,descricao}'::text[]),
    next_action_type text,
    next_action_date date,
    recent_actions_limit bigint GENERATED ALWAYS AS (((detail #>> '{acoesRecentes,limit}'::text[]))::bigint) STORED,
    recent_actions_total bigint GENERATED ALWAYS AS (((detail #>> '{acoesRecentes,total}'::text[]))::bigint) STORED,
    recent_annotations_limit bigint GENERATED ALWAYS AS (((detail #>> '{anotacoesRecentes,limit}'::text[]))::bigint) STORED,
    recent_annotations_total bigint GENERATED ALWAYS AS (((detail #>> '{anotacoesRecentes,total}'::text[]))::bigint) STORED,
    markers_revision bigint,
    detail_pending_at timestamptz,
    markers_checked_at timestamptz,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT crm_subjects_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT crm_subjects_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT crm_subjects_crm_stage_id_fkey FOREIGN KEY (account_id, crm_stage_id) REFERENCES replica.crm_stages (account_id, id),
    CONSTRAINT next_action_type_fkey FOREIGN KEY (next_action_type) REFERENCES replica.crm_action_date_type_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.user_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.users (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    email text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'email'),
    communication_email text GENERATED ALWAYS AS (COALESCE(list_item, reference_item) ->> 'emailComunicacao'),
    type text,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT users_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.user_type_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.crm_actions (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    crm_subject_id bigint NOT NULL,
    contact_id bigint,
    user_id bigint,
    responsible_user_id bigint,
    description text,
    action_completed boolean,
    date_type text,
    occurred_at timestamptz,
    created_at timestamptz,
    completed_at timestamptz,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    list_item jsonb,
    list_revision bigint,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT crm_actions_date_type_check CHECK (date_type <> ''),
    CONSTRAINT crm_actions_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT crm_actions_crm_subject_id_fkey FOREIGN KEY (account_id, crm_subject_id) REFERENCES replica.crm_subjects (account_id, id),
    CONSTRAINT crm_actions_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT crm_actions_user_id_fkey FOREIGN KEY (account_id, user_id) REFERENCES replica.users (account_id, id),
    CONSTRAINT crm_actions_responsible_user_id_fkey FOREIGN KEY (account_id, responsible_user_id) REFERENCES replica.users (account_id, id),
    CONSTRAINT date_type_fkey FOREIGN KEY (date_type) REFERENCES replica.crm_action_date_type_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.crm_actions_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.crm_annotations (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    crm_subject_id bigint NOT NULL,
    annotation text,
    occurred_at timestamptz,
    list_item jsonb,
    list_revision bigint,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    user_id bigint,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT crm_annotations_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT crm_annotations_crm_subject_id_fkey FOREIGN KEY (account_id, crm_subject_id) REFERENCES replica.crm_subjects (account_id, id),
    FOREIGN KEY (account_id, user_id) REFERENCES replica.users (account_id, id)
);

CREATE TABLE replica.crm_annotations_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.crm_stages_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.crm_subject_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    crm_subject_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    color text,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, crm_subject_id, ordinal),
    CONSTRAINT crm_subject_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, crm_subject_id) REFERENCES replica.crm_subjects (account_id, id)
);

CREATE TABLE replica.crm_subjects_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.deposits (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    description text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    company text,
    disregard boolean,
    stock_attributes_revision bigint,
    detail jsonb,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT deposits_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.deposits_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.ecommerce_channels (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    sales_channel text,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT ecommerce_channels_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.financial_accounts_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.financial_document_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.form_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.freight_delivery_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.shipping_method_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.shipping_methods (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    type text,
    status text,
    logistics_gateway_id bigint,
    logistics_gateway text,
    detail jsonb,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT shipping_methods_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.shipping_method_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.form_status_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.freight_methods (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    code text,
    external_code text,
    delivery_type text,
    shipping_method_id bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT freight_methods_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT delivery_type_fkey FOREIGN KEY (delivery_type) REFERENCES replica.freight_delivery_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT freight_methods_shipping_method_id_fkey FOREIGN KEY (account_id, shipping_method_id) REFERENCES replica.shipping_methods (account_id, id)
);

CREATE TABLE replica.freight_payer_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.intermediaries (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    tax_id text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'cnpj'),
    sales_channel text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'canalVenda'),
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT intermediaries_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.intermediaries_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.invoice_origin_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.invoice_purpose_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.invoice_status_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.invoice_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.order_origin_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.order_status_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.payment_channel_bank_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.payment_channel_gateway_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.payment_channel_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.payment_channel_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.payment_channels (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    type text,
    status text,
    bank_code text,
    gateway_code bigint,
    details_description text,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    form_codes_revision bigint,
    form_codes_checked_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT payment_channels_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.payment_channel_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.payment_channel_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT bank_code_fkey FOREIGN KEY (bank_code) REFERENCES replica.payment_channel_bank_codes (code) ON UPDATE CASCADE,
    CONSTRAINT gateway_code_fkey FOREIGN KEY (gateway_code) REFERENCES replica.payment_channel_gateway_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.payment_form_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.payment_forms (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    status text,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    payment_form_code bigint,
    detail jsonb,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_pending_at timestamptz,
    alternate_list_item jsonb,
    alternate_list_revision bigint,
    alternate_scan_revision bigint,
    alternate_list_position bigint,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT payment_forms_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.form_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT payment_form_code_fkey FOREIGN KEY (payment_form_code) REFERENCES replica.payment_form_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.transaction_types (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT transaction_types_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.orders (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    contact_id bigint,
    carrier_contact_id bigint,
    seller_id bigint,
    deposit_id bigint,
    shipping_method_id bigint,
    freight_method_id bigint,
    price_list_id bigint,
    transaction_type_id bigint,
    intermediary_id bigint,
    payment_form_id bigint,
    payment_channel_id bigint,
    revenue_expense_category_id bigint,
    invoice_id bigint,
    ecommerce_channel_id bigint,
    order_number bigint,
    status bigint,
    origin bigint,
    total_amount numeric,
    order_date date,
    ecommerce_order_number text,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    markers_revision bigint,
    detail_pending boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    write_revision bigint DEFAULT 0 NOT NULL,
    detail_checked_at timestamptz,
    items_checked_at timestamptz,
    items_revision bigint,
    items_pending boolean DEFAULT false NOT NULL,
    markers_checked_at timestamptz,
    integrated_payments_checked_at timestamptz,
    integrated_payments_revision bigint,
    detail_pending_at timestamptz,
    freight_payer text,
    tracking_code text,
    tracking_url text,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT orders_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT orders_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    FOREIGN KEY (account_id, carrier_contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT orders_seller_id_fkey FOREIGN KEY (account_id, seller_id) REFERENCES replica.sellers (account_id, id),
    CONSTRAINT orders_deposit_id_fkey FOREIGN KEY (account_id, deposit_id) REFERENCES replica.deposits (account_id, id),
    CONSTRAINT orders_shipping_method_id_fkey FOREIGN KEY (account_id, shipping_method_id) REFERENCES replica.shipping_methods (account_id, id),
    CONSTRAINT orders_freight_method_id_fkey FOREIGN KEY (account_id, freight_method_id) REFERENCES replica.freight_methods (account_id, id),
    CONSTRAINT orders_price_list_id_fkey FOREIGN KEY (account_id, price_list_id) REFERENCES replica.price_lists (account_id, id),
    CONSTRAINT orders_transaction_type_id_fkey FOREIGN KEY (account_id, transaction_type_id) REFERENCES replica.transaction_types (account_id, id),
    CONSTRAINT orders_intermediary_id_fkey FOREIGN KEY (account_id, intermediary_id) REFERENCES replica.intermediaries (account_id, id),
    CONSTRAINT orders_payment_form_id_fkey FOREIGN KEY (account_id, payment_form_id) REFERENCES replica.payment_forms (account_id, id),
    CONSTRAINT orders_payment_channel_id_fkey FOREIGN KEY (account_id, payment_channel_id) REFERENCES replica.payment_channels (account_id, id),
    CONSTRAINT orders_revenue_expense_category_id_fkey FOREIGN KEY (account_id, revenue_expense_category_id) REFERENCES replica.revenue_expense_categories (account_id, id),
    CONSTRAINT orders_ecommerce_channel_id_fkey FOREIGN KEY (account_id, ecommerce_channel_id) REFERENCES replica.ecommerce_channels (account_id, id),
    FOREIGN KEY (status) REFERENCES replica.order_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT origin_fkey FOREIGN KEY (origin) REFERENCES replica.order_origin_codes (code) ON UPDATE CASCADE,
    CONSTRAINT freight_payer_fkey FOREIGN KEY (freight_payer) REFERENCES replica.freight_payer_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.purchase_order_status_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.purchase_orders (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    status bigint,
    number text,
    date date,
    discount_amount numeric,
    freight_amount numeric,
    product_amount numeric,
    total_amount numeric,
    expected_date date,
    freight_payer text,
    notes text,
    internal_notes text,
    sale_freight_amount numeric,
    contact_id bigint,
    revenue_expense_category_id bigint,
    invoice_id bigint,
    markers_revision bigint,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    items_checked_at timestamptz,
    items_revision bigint,
    installments_checked_at timestamptz,
    installments_revision bigint,
    detail_pending_at timestamptz,
    markers_checked_at timestamptz,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT purchase_orders_freight_payer_check CHECK (freight_payer <> ''),
    CONSTRAINT purchase_orders_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.purchase_order_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT freight_payer_fkey FOREIGN KEY (freight_payer) REFERENCES replica.freight_payer_codes (code) ON UPDATE CASCADE,
    CONSTRAINT purchase_orders_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    FOREIGN KEY (account_id, revenue_expense_category_id) REFERENCES replica.revenue_expense_categories (account_id, id)
);

CREATE TABLE replica.service_order_status_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.service_orders (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    status bigint,
    date date,
    expected_at timestamptz,
    listed_amount numeric,
    service_order_number text,
    service_amount numeric,
    total_amount numeric,
    parts_amount numeric,
    equipment text,
    equipment_serial_number text,
    problem_description text,
    notes text,
    quote boolean,
    quoted boolean,
    service_notes text,
    internal_notes text,
    commission_rate numeric,
    commission_amount numeric,
    discount_amount numeric,
    service_location_id text,
    completion_date date,
    technician text,
    contact_id bigint,
    seller_contact_id bigint,
    revenue_expense_category_id bigint,
    payment_form_id bigint,
    price_list_id bigint,
    deposit_id bigint,
    markers_revision bigint,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    detail_pending_at timestamptz,
    markers_checked_at timestamptz,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT service_orders_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.service_order_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT service_orders_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    FOREIGN KEY (account_id, seller_contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT service_orders_revenue_expense_category_id_fkey FOREIGN KEY (account_id, revenue_expense_category_id) REFERENCES replica.revenue_expense_categories (account_id, id),
    CONSTRAINT service_orders_payment_form_id_fkey FOREIGN KEY (account_id, payment_form_id) REFERENCES replica.payment_forms (account_id, id),
    CONSTRAINT service_orders_price_list_id_fkey FOREIGN KEY (account_id, price_list_id) REFERENCES replica.price_lists (account_id, id),
    CONSTRAINT service_orders_deposit_id_fkey FOREIGN KEY (account_id, deposit_id) REFERENCES replica.deposits (account_id, id)
);

CREATE TABLE replica.invoices (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    status bigint,
    type text,
    number text,
    series text,
    access_key text,
    issue_date date,
    expected_date date,
    customer_name text,
    customer_code text,
    customer_trade_name text,
    customer_person_type text,
    customer_tax_id text,
    customer_state_registration text,
    customer_rg text,
    customer_phone text,
    customer_mobile_phone text,
    customer_email text,
    customer_address text,
    customer_address_number text,
    customer_address_complement text,
    customer_address_neighborhood text,
    customer_address_municipality text,
    customer_address_postal_code text,
    customer_address_state_code text,
    customer_address_country text,
    shipping_address text,
    shipping_address_number text,
    shipping_address_complement text,
    shipping_address_neighborhood text,
    shipping_address_municipality text,
    shipping_address_postal_code text,
    shipping_address_state_code text,
    shipping_address_country text,
    shipping_address_recipient_name text,
    shipping_address_tax_id text,
    shipping_address_person_type text,
    shipping_address_phone text,
    shipping_address_state_registration text,
    total_amount numeric,
    product_amount numeric,
    freight_amount numeric,
    tracking_code text,
    tracking_url text,
    freight_payer text,
    volume_count bigint,
    gross_weight numeric,
    net_weight numeric,
    ecommerce_order_number text,
    sales_channel_order_number text,
    origin_id text,
    origin_type text,
    purpose bigint,
    tax_regime bigint,
    included_at timestamptz,
    icms_base_amount numeric,
    icms_amount numeric,
    icms_st_base_amount numeric,
    icms_st_amount numeric,
    service_amount numeric,
    insurance_amount numeric,
    other_amount numeric,
    ipi_amount numeric,
    issqn_amount numeric,
    discount_amount numeric,
    billed_amount numeric,
    notes text,
    payment_terms text,
    total_amount_with_taxes numeric,
    deferred_base_amount numeric,
    destination_icms_share_percentage numeric,
    destination_icms_fcp_total_amount numeric,
    returned_ipi_amount numeric,
    credit_invoice_type text,
    debit_invoice_type text,
    ibs_cbs_base_total_amount numeric,
    state_ibs_total_amount numeric,
    cbs_total_amount numeric,
    carrier_name text,
    carrier_tax_id text,
    carrier_state_registration text,
    carrier_address text,
    carrier_municipality text,
    carrier_state_code text,
    contact_id bigint,
    seller_id bigint,
    shipping_method_id bigint,
    freight_method_id bigint,
    intermediary_id bigint,
    transaction_type_id bigint,
    payment_form_id bigint,
    payment_channel_id bigint,
    ecommerce_channel_id bigint,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    markers_revision bigint,
    origin_order_id bigint,
    origin_purchase_order_id bigint,
    origin_invoice_id bigint,
    origin_service_order_id bigint,
    markers_checked_at timestamptz,
    integrated_payments_checked_at timestamptz,
    integrated_payments_revision bigint,
    detail_pending_at timestamptz,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT invoices_customer_person_type_check CHECK (customer_person_type <> ''),
    CONSTRAINT invoices_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT invoices_origin_count_check CHECK (num_nonnulls(origin_order_id, origin_purchase_order_id, origin_invoice_id, origin_service_order_id) <= 1),
    CONSTRAINT invoices_origin_invoice_same_check CHECK ((origin_invoice_id IS NULL) OR (origin_invoice_id <> id)),
    CONSTRAINT invoices_origin_type_check CHECK (origin_type <> ''),
    CONSTRAINT invoices_type_check CHECK (type <> ''),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.invoice_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.invoice_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT customer_person_type_fkey FOREIGN KEY (customer_person_type) REFERENCES replica.person_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT freight_payer_fkey FOREIGN KEY (freight_payer) REFERENCES replica.freight_payer_codes (code) ON UPDATE CASCADE,
    CONSTRAINT origin_type_fkey FOREIGN KEY (origin_type) REFERENCES replica.invoice_origin_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT purpose_fkey FOREIGN KEY (purpose) REFERENCES replica.invoice_purpose_codes (code) ON UPDATE CASCADE,
    CONSTRAINT tax_regime_fkey FOREIGN KEY (tax_regime) REFERENCES replica.tax_regime_codes (code) ON UPDATE CASCADE,
    CONSTRAINT invoices_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT invoices_seller_id_fkey FOREIGN KEY (account_id, seller_id) REFERENCES replica.sellers (account_id, id),
    CONSTRAINT invoices_shipping_method_id_fkey FOREIGN KEY (account_id, shipping_method_id) REFERENCES replica.shipping_methods (account_id, id),
    CONSTRAINT invoices_freight_method_id_fkey FOREIGN KEY (account_id, freight_method_id) REFERENCES replica.freight_methods (account_id, id),
    CONSTRAINT invoices_intermediary_id_fkey FOREIGN KEY (account_id, intermediary_id) REFERENCES replica.intermediaries (account_id, id),
    CONSTRAINT invoices_transaction_type_id_fkey FOREIGN KEY (account_id, transaction_type_id) REFERENCES replica.transaction_types (account_id, id),
    FOREIGN KEY (account_id, payment_form_id) REFERENCES replica.payment_forms (account_id, id),
    CONSTRAINT invoices_payment_channel_id_fkey FOREIGN KEY (account_id, payment_channel_id) REFERENCES replica.payment_channels (account_id, id),
    CONSTRAINT invoices_ecommerce_channel_id_fkey FOREIGN KEY (account_id, ecommerce_channel_id) REFERENCES replica.ecommerce_channels (account_id, id),
    CONSTRAINT invoices_origin_order_fkey FOREIGN KEY (account_id, origin_order_id) REFERENCES replica.orders (account_id, id),
    CONSTRAINT invoices_origin_purchase_order_fkey FOREIGN KEY (account_id, origin_purchase_order_id) REFERENCES replica.purchase_orders (account_id, id),
    CONSTRAINT invoices_origin_invoice_fkey FOREIGN KEY (account_id, origin_invoice_id) REFERENCES replica.invoices (account_id, id),
    CONSTRAINT invoices_origin_service_order_fkey FOREIGN KEY (account_id, origin_service_order_id) REFERENCES replica.service_orders (account_id, id)
);

CREATE TABLE replica.invoice_installments (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    invoice_id bigint NOT NULL,
    ordinal integer NOT NULL,
    amount numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    revision bigint NOT NULL,
    days bigint,
    date date,
    notes text,
    payment_form_id bigint,
    payment_channel_id bigint,
    PRIMARY KEY (id),
    UNIQUE (invoice_id, ordinal),
    CONSTRAINT invoice_installments_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT invoice_installments_invoice_id_fkey FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id),
    FOREIGN KEY (account_id, payment_form_id) REFERENCES replica.payment_forms (account_id, id),
    CONSTRAINT invoice_installments_payment_channel_id_fkey FOREIGN KEY (account_id, payment_channel_id) REFERENCES replica.payment_channels (account_id, id)
);

CREATE TABLE replica.invoice_integrated_payments (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    invoice_id bigint NOT NULL,
    ordinal integer NOT NULL,
    amount numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    revision bigint NOT NULL,
    payment_instrument_code bigint,
    intermediary_tax_id text,
    authorization_code text,
    card_brand_code bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, invoice_id, ordinal),
    CONSTRAINT invoice_integrated_payments_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT invoice_integrated_payments_invoice_id_fkey FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id)
);

CREATE TABLE replica.item_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.product_categories (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    description text,
    full_path text,
    parent_category_id bigint,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    detail jsonb,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT product_categories_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT product_categories_parent_category_id_fkey FOREIGN KEY (account_id, parent_category_id) REFERENCES replica.product_categories (account_id, id)
);

CREATE TABLE replica.product_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.product_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.products (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    description text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    sku text,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    status text,
    type text,
    price_amount numeric,
    brand_id bigint,
    product_category_id bigint,
    attachments_checked_at timestamptz,
    attachments_revision bigint,
    tags_checked_at timestamptz,
    tags_revision bigint,
    kit_items_checked_at timestamptz,
    kit_items_revision bigint,
    manufacturing_items_checked_at timestamptz,
    manufacturing_items_revision bigint,
    parent_product_id bigint,
    detail_pending_at timestamptz,
    variant_grid jsonb,
    variant_revision bigint,
    suppliers_revision bigint,
    suppliers_checked_at timestamptz,
    manufacturing_stages_revision bigint,
    manufacturing_stages_checked_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT products_check CHECK (parent_product_id <> id),
    CONSTRAINT products_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.product_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.product_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT products_brand_id_fkey FOREIGN KEY (account_id, brand_id) REFERENCES replica.brands (account_id, id),
    CONSTRAINT products_product_category_id_fkey FOREIGN KEY (account_id, product_category_id) REFERENCES replica.product_categories (account_id, id),
    FOREIGN KEY (account_id, parent_product_id) REFERENCES replica.products (account_id, id)
);

CREATE TABLE replica.service_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.services (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    code text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'codigo'),
    price_amount numeric GENERATED ALWAYS AS (((COALESCE(detail, list_item, reference_item) ->> 'preco'))::numeric) STORED,
    status text,
    additional_description text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'descricaoComplementar'),
    notes text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'observacoes'),
    unit text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'unidade'),
    sped_item_type text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'tipoItemSped'),
    nbs text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'nbs'),
    service_list_code text GENERATED ALWAYS AS (COALESCE(detail, list_item, reference_item) ->> 'codigoListaServicos'),
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT services_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.service_status_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.invoice_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint,
    invoice_id bigint NOT NULL,
    product_id bigint,
    ordinal integer NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    code text,
    ncm text,
    description text,
    unit text,
    quantity numeric,
    unit_price_amount numeric,
    total_amount numeric,
    freight_amount numeric,
    total_amount_with_taxes numeric,
    cfop text,
    transaction_type text,
    origin text,
    gtin text,
    packaging_gtin text,
    type text,
    purchase_order_number text,
    purchase_order_item_number bigint,
    net_weight numeric,
    gross_weight numeric,
    additional_description text,
    notes text,
    pis_tax_amount numeric,
    icms_tax_amount numeric,
    cofins_tax_amount numeric,
    simple_tax_amount numeric,
    ipi_tax_amount numeric,
    ibs_cbs_tax_status_code text,
    ibs_cbs_tax_class_code text,
    cbs_tax_amount numeric,
    state_ibs_tax_amount numeric,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT invoice_items_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT invoice_items_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT invoice_items_product_service_check CHECK (num_nonnulls(product_id, service_id) <= 1),
    CONSTRAINT invoice_items_type_check CHECK (type <> ''),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT invoice_items_invoice_id_fkey FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id),
    CONSTRAINT invoice_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.item_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT invoice_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.invoice_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    invoice_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    color text,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, invoice_id, ordinal),
    CONSTRAINT invoice_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id)
);

CREATE TABLE replica.invoices_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.list_items (
    account_id uuid NOT NULL,
    table_name text NOT NULL,
    olist_id bigint NOT NULL,
    list_item jsonb NOT NULL,
    list_revision bigint NOT NULL,
    list_position bigint,
    route text DEFAULT '' NOT NULL,
    PRIMARY KEY (account_id, table_name, route, olist_id),
    CONSTRAINT list_items_route_check CHECK (route IN ('', 'alternate')),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id) ON DELETE CASCADE
);

CREATE TABLE replica.order_installments (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    order_id bigint NOT NULL,
    ordinal integer NOT NULL,
    days bigint,
    date date,
    amount numeric,
    notes text,
    external_id text,
    external_payment_id text,
    payment_form_id bigint,
    payment_channel_id bigint,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (order_id, ordinal),
    CONSTRAINT order_installments_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT order_installments_order_id_fkey FOREIGN KEY (account_id, order_id) REFERENCES replica.orders (account_id, id),
    CONSTRAINT order_installments_payment_form_id_fkey FOREIGN KEY (account_id, payment_form_id) REFERENCES replica.payment_forms (account_id, id),
    CONSTRAINT order_installments_payment_channel_id_fkey FOREIGN KEY (account_id, payment_channel_id) REFERENCES replica.payment_channels (account_id, id)
);

CREATE TABLE replica.order_integrated_payments (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    order_id bigint NOT NULL,
    ordinal integer NOT NULL,
    amount numeric,
    payment_instrument_code bigint,
    intermediary_tax_id text,
    authorization_code text,
    card_brand_code bigint,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, order_id, ordinal),
    CONSTRAINT order_integrated_payments_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, order_id) REFERENCES replica.orders (account_id, id)
);

CREATE TABLE replica.order_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    order_id bigint NOT NULL,
    product_id bigint,
    ordinal integer NOT NULL,
    quantity numeric,
    unit_price_amount numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    total_amount numeric GENERATED ALWAYS AS (quantity * unit_price_amount) STORED,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (order_id, ordinal),
    CONSTRAINT order_items_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT order_items_product_service_check CHECK (num_nonnulls(product_id, service_id) <= 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT order_items_order_id_fkey FOREIGN KEY (account_id, order_id) REFERENCES replica.orders (account_id, id),
    CONSTRAINT order_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT order_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.order_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    order_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, order_id, ordinal),
    CONSTRAINT order_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, order_id) REFERENCES replica.orders (account_id, id)
);

CREATE TABLE replica.orders_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.packaging_type_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.payables (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    contact_id bigint,
    revenue_expense_category_id bigint,
    payment_form_code bigint,
    status text,
    issue_date date,
    due_date date,
    document_number text,
    document_series text,
    amount numeric,
    balance_amount numeric,
    paid_amount numeric,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    markers_revision bigint,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    receipts_checked_at timestamptz,
    receipts_revision bigint,
    detail_pending_at timestamptz,
    markers_checked_at timestamptz,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT payables_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT payables_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT payables_revenue_expense_category_id_fkey FOREIGN KEY (account_id, revenue_expense_category_id) REFERENCES replica.revenue_expense_categories (account_id, id),
    CONSTRAINT payment_form_code_fkey FOREIGN KEY (payment_form_code) REFERENCES replica.payment_form_codes (code) ON UPDATE CASCADE,
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.financial_document_status_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.payable_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    payable_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, payable_id, ordinal),
    CONSTRAINT payable_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, payable_id) REFERENCES replica.payables (account_id, id)
);

CREATE TABLE replica.payable_receipts (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    payable_id bigint NOT NULL,
    date date,
    type text,
    paid_amount numeric,
    fee_amount numeric,
    interest_amount numeric,
    discount_amount numeric,
    addition_amount numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT payable_receipts_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT payable_receipts_payable_id_fkey FOREIGN KEY (account_id, payable_id) REFERENCES replica.payables (account_id, id)
);

CREATE TABLE replica.payables_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.payment_channel_form_codes (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    payment_channel_id bigint NOT NULL,
    ordinal integer NOT NULL,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    form_code bigint NOT NULL,
    PRIMARY KEY (id),
    CONSTRAINT payment_channel_form_codes_ordinal_key UNIQUE (account_id, payment_channel_id, ordinal),
    CONSTRAINT payment_channel_form_codes_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, payment_channel_id) REFERENCES replica.payment_channels (account_id, id),
    CONSTRAINT form_code_fkey FOREIGN KEY (form_code) REFERENCES replica.payment_form_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.payment_channels_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.payment_forms_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.payment_instrument_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.picking_checkout_status_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.picking_status_codes (
    code bigint NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.picking_orders (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    status bigint,
    checkout_status bigint,
    user_id bigint,
    freight_method text,
    source_object text,
    source_status bigint,
    created_at timestamptz,
    separated_at timestamptz,
    checkout_at timestamptz,
    issue_date date,
    linked_source_id bigint,
    linked_source_object text,
    volumes text,
    contact_id bigint,
    order_id bigint,
    invoice_id bigint,
    shipping_method_id bigint,
    ecommerce_channel_id bigint,
    sales_channel_order_number text,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT picking_orders_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.picking_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT checkout_status_fkey FOREIGN KEY (checkout_status) REFERENCES replica.picking_checkout_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT picking_orders_user_id_fkey FOREIGN KEY (account_id, user_id) REFERENCES replica.users (account_id, id),
    CONSTRAINT picking_orders_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT picking_orders_order_id_fkey FOREIGN KEY (account_id, order_id) REFERENCES replica.orders (account_id, id),
    CONSTRAINT picking_orders_invoice_id_fkey FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id),
    CONSTRAINT picking_orders_shipping_method_id_fkey FOREIGN KEY (account_id, shipping_method_id) REFERENCES replica.shipping_methods (account_id, id),
    CONSTRAINT picking_orders_ecommerce_channel_id_fkey FOREIGN KEY (account_id, ecommerce_channel_id) REFERENCES replica.ecommerce_channels (account_id, id)
);

CREATE TABLE replica.picking_order_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    picking_order_id bigint NOT NULL,
    ordinal integer NOT NULL,
    product_id bigint,
    quantity numeric,
    unit text,
    location text,
    additional_description text,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, picking_order_id, ordinal),
    CONSTRAINT picking_order_items_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT picking_order_items_product_service_check CHECK (num_nonnulls(product_id, service_id) <= 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT picking_order_items_picking_order_id_fkey FOREIGN KEY (account_id, picking_order_id) REFERENCES replica.picking_orders (account_id, id),
    CONSTRAINT picking_order_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT picking_order_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.picking_orders_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.price_list_exceptions (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    price_list_id bigint NOT NULL,
    ordinal integer NOT NULL,
    product_id bigint,
    price_amount numeric,
    promotional_price_amount numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, price_list_id, ordinal),
    CONSTRAINT price_list_exceptions_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT price_list_exceptions_product_service_check CHECK (num_nonnulls(product_id, service_id) <= 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT price_list_exceptions_price_list_id_fkey FOREIGN KEY (account_id, price_list_id) REFERENCES replica.price_lists (account_id, id),
    CONSTRAINT price_list_exceptions_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT price_list_exceptions_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.price_lists_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.product_attachments (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    product_id bigint NOT NULL,
    url text,
    external boolean,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT product_attachments_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT product_attachments_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id)
);

CREATE TABLE replica.product_categories_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.product_change_logs (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    product_id bigint NOT NULL,
    user_name text,
    action text,
    origin text,
    origin_description text,
    occurred_at timestamptz,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT product_change_logs_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT product_change_logs_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id)
);

CREATE TABLE replica.product_costs (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    product_id bigint NOT NULL,
    date date,
    current_balance numeric,
    previous_balance numeric,
    cost_price_amount numeric,
    average_cost_amount numeric,
    sales_price_amount numeric,
    recoverable_tax_amount numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, product_id, olist_id),
    CONSTRAINT product_costs_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT product_costs_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id)
);

CREATE TABLE replica.product_kit_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    parent_product_id bigint NOT NULL,
    ordinal integer NOT NULL,
    product_id bigint,
    quantity numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, parent_product_id, ordinal),
    CONSTRAINT product_kit_items_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT product_kit_items_product_service_check CHECK (num_nonnulls(product_id, service_id) = 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT product_kit_items_parent_product_id_fkey FOREIGN KEY (account_id, parent_product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT product_kit_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT product_kit_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.product_manufacturing_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    parent_product_id bigint NOT NULL,
    ordinal integer NOT NULL,
    product_id bigint,
    quantity numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    service_id bigint,
    PRIMARY KEY (id),
    CONSTRAINT product_manufacturing_items_ordinal_key UNIQUE (account_id, parent_product_id, ordinal),
    CONSTRAINT product_manufacturing_items_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT product_manufacturing_items_product_service_check CHECK (num_nonnulls(product_id, service_id) <= 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT product_manufacturing_items_parent_product_id_fkey FOREIGN KEY (account_id, parent_product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT product_manufacturing_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT product_manufacturing_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.product_manufacturing_stages (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    product_id bigint NOT NULL,
    ordinal integer NOT NULL,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    description text,
    PRIMARY KEY (id),
    CONSTRAINT product_manufacturing_stages_ordinal_key UNIQUE (account_id, product_id, ordinal),
    CONSTRAINT product_manufacturing_stages_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id) ON DELETE CASCADE
);

CREATE TABLE replica.product_suppliers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    product_id bigint NOT NULL,
    ordinal integer NOT NULL,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    supplier_contact_id bigint,
    supplier_product_code text,
    PRIMARY KEY (id),
    CONSTRAINT product_suppliers_ordinal_key UNIQUE (account_id, product_id, ordinal),
    CONSTRAINT product_suppliers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id) ON DELETE CASCADE,
    FOREIGN KEY (account_id, supplier_contact_id) REFERENCES replica.contacts (account_id, id)
);

CREATE TABLE replica.tag_groups (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT tag_groups_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.tags (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    name text,
    tag_group_id bigint,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT tags_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT tags_tag_group_id_fkey FOREIGN KEY (account_id, tag_group_id) REFERENCES replica.tag_groups (account_id, id)
);

CREATE TABLE replica.product_tags (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    product_id bigint NOT NULL,
    ordinal integer NOT NULL,
    tag_id bigint NOT NULL,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, product_id, ordinal),
    CONSTRAINT product_tags_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT product_tags_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT product_tags_tag_id_fkey FOREIGN KEY (account_id, tag_id) REFERENCES replica.tags (account_id, id)
);

CREATE TABLE replica.products_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.purchase_order_installments (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint,
    purchase_order_id bigint NOT NULL,
    number bigint,
    days bigint,
    due_date date,
    amount numeric,
    accounting_account_id bigint,
    payment_instrument text,
    notes text,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    ordinal integer NOT NULL,
    PRIMARY KEY (id),
    CONSTRAINT purchase_order_installments_ordinal_key UNIQUE (account_id, purchase_order_id, ordinal),
    CONSTRAINT purchase_order_installments_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT purchase_order_installments_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT purchase_order_installments_payment_instrument_check CHECK (payment_instrument <> ''),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT purchase_order_installments_purchase_order_id_fkey FOREIGN KEY (account_id, purchase_order_id) REFERENCES replica.purchase_orders (account_id, id),
    CONSTRAINT payment_instrument_fkey FOREIGN KEY (payment_instrument) REFERENCES replica.payment_instrument_codes (slug) ON UPDATE CASCADE
);

CREATE TABLE replica.purchase_order_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    purchase_order_id bigint NOT NULL,
    ordinal integer NOT NULL,
    gtin text,
    quantity numeric,
    unit_price_amount numeric,
    ipi numeric,
    product_id bigint,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (purchase_order_id, ordinal),
    CONSTRAINT purchase_order_items_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT purchase_order_items_product_service_check CHECK (num_nonnulls(product_id, service_id) <= 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT purchase_order_items_purchase_order_id_fkey FOREIGN KEY (account_id, purchase_order_id) REFERENCES replica.purchase_orders (account_id, id),
    CONSTRAINT purchase_order_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT purchase_order_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.purchase_order_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    purchase_order_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, purchase_order_id, ordinal),
    CONSTRAINT purchase_order_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, purchase_order_id) REFERENCES replica.purchase_orders (account_id, id)
);

CREATE TABLE replica.purchase_orders_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.quote_status_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.quotes (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    quote_number text,
    status text,
    date date,
    next_contact_date date,
    model_name text,
    total_amount numeric,
    subtotal_amount numeric,
    notes text,
    introduction text,
    signature jsonb,
    alternative_address jsonb,
    commercial_conditions jsonb,
    general_conditions jsonb,
    extras_description text,
    extras_total_amount numeric,
    discount_amount numeric,
    freight_amount numeric,
    net_weight numeric,
    gross_weight numeric,
    contact_id bigint,
    price_list_id bigint,
    transaction_type_id bigint,
    seller_id bigint,
    carrier_contact_id bigint,
    shipping_method_id bigint,
    freight_method_id bigint,
    markers_revision bigint,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_loaded boolean DEFAULT false NOT NULL,
    detail_pending boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    items_checked_at timestamptz,
    items_revision bigint,
    detail_pending_at timestamptz,
    markers_checked_at timestamptz,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT quotes_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT quotes_status_check CHECK (status <> ''),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.quote_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT quotes_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT quotes_price_list_id_fkey FOREIGN KEY (account_id, price_list_id) REFERENCES replica.price_lists (account_id, id),
    CONSTRAINT quotes_transaction_type_id_fkey FOREIGN KEY (account_id, transaction_type_id) REFERENCES replica.transaction_types (account_id, id),
    CONSTRAINT quotes_seller_id_fkey FOREIGN KEY (account_id, seller_id) REFERENCES replica.sellers (account_id, id),
    FOREIGN KEY (account_id, carrier_contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT quotes_shipping_method_id_fkey FOREIGN KEY (account_id, shipping_method_id) REFERENCES replica.shipping_methods (account_id, id),
    CONSTRAINT quotes_freight_method_id_fkey FOREIGN KEY (account_id, freight_method_id) REFERENCES replica.freight_methods (account_id, id)
);

CREATE TABLE replica.quote_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    quote_id bigint NOT NULL,
    ordinal integer NOT NULL,
    product_id bigint,
    quantity numeric,
    unit_price_amount numeric,
    additional_description text,
    availability_term bigint,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, quote_id, ordinal),
    CONSTRAINT quote_items_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT quote_items_product_service_check CHECK (num_nonnulls(product_id, service_id) <= 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT quote_items_quote_id_fkey FOREIGN KEY (account_id, quote_id) REFERENCES replica.quotes (account_id, id),
    CONSTRAINT quote_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT quote_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.quote_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    quote_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    color text,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, quote_id, ordinal),
    CONSTRAINT quote_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, quote_id) REFERENCES replica.quotes (account_id, id)
);

CREATE TABLE replica.quote_templates (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    quote_number text,
    status text,
    date date,
    next_contact_date date,
    model_name text,
    total_amount numeric,
    subtotal_amount numeric,
    notes text,
    introduction text,
    signature jsonb,
    alternative_address jsonb,
    commercial_conditions jsonb,
    general_conditions jsonb,
    extras_description text,
    extras_total_amount numeric,
    discount_amount numeric,
    freight_amount numeric,
    net_weight numeric,
    gross_weight numeric,
    contact_id bigint,
    price_list_id bigint,
    transaction_type_id bigint,
    seller_id bigint,
    carrier_contact_id bigint,
    shipping_method_id bigint,
    freight_method_id bigint,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail_loaded boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    items_checked_at timestamptz,
    items_revision bigint,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT quote_templates_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT quote_templates_status_check CHECK (status <> ''),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.quote_status_codes (code) ON UPDATE CASCADE,
    CONSTRAINT quote_templates_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT quote_templates_price_list_id_fkey FOREIGN KEY (account_id, price_list_id) REFERENCES replica.price_lists (account_id, id),
    CONSTRAINT quote_templates_transaction_type_id_fkey FOREIGN KEY (account_id, transaction_type_id) REFERENCES replica.transaction_types (account_id, id),
    CONSTRAINT quote_templates_seller_id_fkey FOREIGN KEY (account_id, seller_id) REFERENCES replica.sellers (account_id, id),
    FOREIGN KEY (account_id, carrier_contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT quote_templates_shipping_method_id_fkey FOREIGN KEY (account_id, shipping_method_id) REFERENCES replica.shipping_methods (account_id, id),
    CONSTRAINT quote_templates_freight_method_id_fkey FOREIGN KEY (account_id, freight_method_id) REFERENCES replica.freight_methods (account_id, id)
);

CREATE TABLE replica.quote_template_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    quote_template_id bigint NOT NULL,
    ordinal integer NOT NULL,
    product_id bigint,
    quantity numeric,
    unit_price_amount numeric,
    additional_description text,
    availability_term bigint,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, quote_template_id, ordinal),
    CONSTRAINT quote_template_items_ordinal_check CHECK (ordinal >= 0),
    CONSTRAINT quote_template_items_product_service_check CHECK (num_nonnulls(product_id, service_id) <= 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT quote_template_items_quote_template_id_fkey FOREIGN KEY (account_id, quote_template_id) REFERENCES replica.quote_templates (account_id, id),
    CONSTRAINT quote_template_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT quote_template_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.quote_templates_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.quotes_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.receivables (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    contact_id bigint,
    revenue_expense_category_id bigint,
    payment_form_id bigint,
    status text,
    issue_date date,
    due_date date,
    document_number text,
    document_series text,
    bank_number text,
    amount numeric,
    balance_amount numeric,
    paid_amount numeric,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_pending boolean DEFAULT false NOT NULL,
    markers_revision bigint,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    detail_checked_at timestamptz,
    receipts_checked_at timestamptz,
    receipts_revision bigint,
    detail_pending_at timestamptz,
    markers_checked_at timestamptz,
    markers_present boolean DEFAULT false NOT NULL,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT receivables_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT receivables_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT receivables_revenue_expense_category_id_fkey FOREIGN KEY (account_id, revenue_expense_category_id) REFERENCES replica.revenue_expense_categories (account_id, id),
    CONSTRAINT receivables_payment_form_id_fkey FOREIGN KEY (account_id, payment_form_id) REFERENCES replica.payment_forms (account_id, id),
    CONSTRAINT status_fkey FOREIGN KEY (status) REFERENCES replica.financial_document_status_codes (code) ON UPDATE CASCADE
);

CREATE TABLE replica.receivable_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    receivable_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, receivable_id, ordinal),
    CONSTRAINT receivable_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, receivable_id) REFERENCES replica.receivables (account_id, id)
);

CREATE TABLE replica.receivable_receipts (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    receivable_id bigint NOT NULL,
    date date,
    type text,
    paid_amount numeric,
    fee_amount numeric,
    interest_amount numeric,
    discount_amount numeric,
    addition_amount numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT now() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT receivable_receipts_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT receivable_receipts_receivable_id_fkey FOREIGN KEY (account_id, receivable_id) REFERENCES replica.receivables (account_id, id)
);

CREATE TABLE replica.receivables_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.revenue_expense_categories_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.sellers_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.service_order_markers (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    service_order_id bigint NOT NULL,
    ordinal integer NOT NULL,
    description text,
    raw jsonb NOT NULL,
    revision bigint NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    deleted_at timestamptz,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, service_order_id, ordinal),
    CONSTRAINT service_order_markers_ordinal_check CHECK (ordinal >= 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    FOREIGN KEY (account_id, service_order_id) REFERENCES replica.service_orders (account_id, id)
);

CREATE TABLE replica.service_orders_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.services_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.shipments (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    identification text,
    date date,
    object_count numeric,
    shipping_method_id bigint,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    detail_pending_at timestamptz,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT shipments_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT shipments_shipping_method_id_fkey FOREIGN KEY (account_id, shipping_method_id) REFERENCES replica.shipping_methods (account_id, id)
);

CREATE TABLE replica.shipment_packages (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    shipment_id bigint NOT NULL,
    date date,
    status text,
    object_type text,
    issued_at timestamptz,
    packaging_id bigint,
    packaging_type bigint,
    packaging_description text,
    width numeric,
    height numeric,
    length numeric,
    diameter numeric,
    gross_weight numeric,
    volume_count numeric,
    tracking_code text,
    tracking_url text,
    has_declared_value boolean,
    declared_amount numeric,
    has_delivery_receipt boolean,
    order_id bigint,
    invoice_id bigint,
    contact_id bigint,
    freight_method_id bigint,
    carrier_contact_id bigint,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT shipment_packages_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT shipment_packages_shipment_id_fkey FOREIGN KEY (account_id, shipment_id) REFERENCES replica.shipments (account_id, id),
    CONSTRAINT packaging_type_fkey FOREIGN KEY (packaging_type) REFERENCES replica.packaging_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT shipment_packages_order_id_fkey FOREIGN KEY (account_id, order_id) REFERENCES replica.orders (account_id, id),
    CONSTRAINT shipment_packages_invoice_id_fkey FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id),
    CONSTRAINT shipment_packages_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
    CONSTRAINT shipment_packages_freight_method_id_fkey FOREIGN KEY (account_id, freight_method_id) REFERENCES replica.freight_methods (account_id, id),
    FOREIGN KEY (account_id, carrier_contact_id) REFERENCES replica.contacts (account_id, id)
);

CREATE TABLE replica.shipments_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.shipping_methods_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.stock_items (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    product_id bigint,
    balance numeric,
    reserved numeric,
    available numeric,
    location text,
    list_item jsonb,
    list_revision bigint,
    list_position bigint,
    scan_revision bigint,
    missed_scans smallint DEFAULT 0 NOT NULL,
    detail jsonb,
    detail_loaded boolean DEFAULT false NOT NULL,
    detail_checked_at timestamptz,
    detail_pending boolean DEFAULT false NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    deposits_checked_at timestamptz,
    deposits_revision bigint,
    movements_checked_at timestamptz,
    movements_revision bigint,
    detail_pending_at timestamptz,
    service_id bigint,
    reference_item jsonb,
    PRIMARY KEY (id),
    UNIQUE (account_id, id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT stock_items_account_product_key UNIQUE (account_id, product_id),
    CONSTRAINT stock_items_account_service_key UNIQUE (account_id, service_id),
    CONSTRAINT stock_items_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT stock_items_product_service_check CHECK (num_nonnulls(product_id, service_id) = 1),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT stock_items_product_id_fkey FOREIGN KEY (account_id, product_id) REFERENCES replica.products (account_id, id),
    CONSTRAINT stock_items_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.stock_item_deposits (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    stock_item_id bigint NOT NULL,
    deposit_id bigint NOT NULL,
    balance numeric,
    reserved numeric,
    available numeric,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    PRIMARY KEY (id),
    UNIQUE (account_id, stock_item_id, olist_id),
    CONSTRAINT stock_item_deposits_account_stock_deposit_key UNIQUE (account_id, stock_item_id, deposit_id),
    CONSTRAINT stock_item_deposits_olist_id_check CHECK (olist_id > 0),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT stock_item_deposits_stock_item_id_fkey FOREIGN KEY (account_id, stock_item_id) REFERENCES replica.stock_items (account_id, id),
    CONSTRAINT stock_item_deposits_deposit_id_fkey FOREIGN KEY (account_id, deposit_id) REFERENCES replica.deposits (account_id, id)
);

CREATE TABLE replica.stock_items_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.stock_movement_type_codes (
    code text NOT NULL,
    slug text NOT NULL,
    label_pt_br text NOT NULL,
    PRIMARY KEY (code),
    UNIQUE (slug)
);

CREATE TABLE replica.stock_movement_logs (
    id bigint GENERATED ALWAYS AS IDENTITY,
    account_id uuid NOT NULL,
    olist_id bigint NOT NULL,
    stock_item_id bigint NOT NULL,
    deposit_id bigint,
    type text,
    quantity numeric,
    price_amount numeric,
    occurred_at timestamptz,
    notes text,
    user_name text,
    origin text,
    origin_description text,
    origin_id bigint,
    origin_type text,
    raw jsonb NOT NULL,
    synced_at timestamptz DEFAULT statement_timestamp() NOT NULL,
    olist_updated_at timestamptz,
    deleted_at timestamptz,
    revision bigint NOT NULL,
    missed_scans smallint DEFAULT 0 NOT NULL,
    service_id bigint,
    PRIMARY KEY (id),
    UNIQUE (account_id, olist_id),
    CONSTRAINT stock_movement_logs_olist_id_check CHECK (olist_id > 0),
    CONSTRAINT stock_movement_logs_type_check CHECK (type <> ''),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id),
    CONSTRAINT stock_movement_logs_stock_item_id_fkey FOREIGN KEY (account_id, stock_item_id) REFERENCES replica.stock_items (account_id, id),
    CONSTRAINT stock_movement_logs_deposit_id_fkey FOREIGN KEY (account_id, deposit_id) REFERENCES replica.deposits (account_id, id),
    CONSTRAINT type_fkey FOREIGN KEY (type) REFERENCES replica.stock_movement_type_codes (code) ON UPDATE CASCADE,
    CONSTRAINT stock_movement_logs_service_id_fkey FOREIGN KEY (account_id, service_id) REFERENCES replica.services (account_id, id)
);

CREATE TABLE replica.tag_groups_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.tags_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

CREATE TABLE replica.users_scan (
    account_id uuid NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY (account_id),
    FOREIGN KEY (account_id) REFERENCES public.accounts (id)
);

ALTER TABLE replica.sellers ADD FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id);
ALTER TABLE replica.orders ADD CONSTRAINT orders_invoice_id_fkey FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id);
ALTER TABLE replica.purchase_orders ADD CONSTRAINT purchase_orders_invoice_id_fkey FOREIGN KEY (account_id, invoice_id) REFERENCES replica.invoices (account_id, id);

-- Indexes

CREATE INDEX access_log_credential_occurred_at_idx ON public.access_log (credential_id, occurred_at DESC);
CREATE INDEX ON public.access_log (occurred_at);
CREATE INDEX access_log_olist_denials_idx ON public.access_log (account_slug, operation_id, occurred_at DESC) WHERE (status = 403) AND (attempts > 0) AND (operation_id <> '');
CREATE INDEX dashboard_sessions_expiry ON public.dashboard_sessions (expires_at);
CREATE INDEX dashboard_sessions_user ON public.dashboard_sessions (user_id);
CREATE INDEX jobs_ready ON public.jobs (ready_at, id) WHERE ready_at IS NOT NULL;
CREATE INDEX oauth_states_dashboard_session ON public.oauth_authorization_states (dashboard_session_hash) WHERE dashboard_session_hash IS NOT NULL;
CREATE INDEX ON replica.bank_accounts (account_id, list_position);
CREATE INDEX ON replica.bank_statement_movements (account_id, bank_statement_id);
CREATE INDEX ON replica.bank_statement_movements (account_id, cash_entry_id);
CREATE INDEX ON replica.bank_statement_movements (account_id, contact_id);
CREATE INDEX bank_statements_account_id_date_olist_id_idx ON replica.bank_statements (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.bank_statements (account_id, financial_account_id);
CREATE INDEX ON replica.bank_statements (account_id, list_position);
CREATE INDEX bank_statements_account_id_list_revision_olist_id_idx ON replica.bank_statements (account_id, list_revision DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX bank_statements_detail_refresh ON replica.bank_statements (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX ON replica.brands (account_id, scan_revision, list_position) WHERE deleted_at IS NULL;
CREATE INDEX cash_entries_account_id_accrual_date_olist_id_idx ON replica.cash_entries (account_id, accrual_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.cash_entries (account_id, contact_id);
CREATE INDEX cash_entries_account_id_date_olist_id_idx ON replica.cash_entries (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.cash_entries (account_id, financial_account_id);
CREATE INDEX ON replica.cash_entries (account_id, list_position);
CREATE INDEX cash_entries_account_id_list_revision_olist_id_idx ON replica.cash_entries (account_id, list_revision DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX ON replica.cash_entries (account_id, revenue_expense_category_id);
CREATE INDEX ON replica.cash_entries (account_id, type);
CREATE INDEX cash_entries_detail_refresh ON replica.cash_entries (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX cash_entries_pending_detail_date ON replica.cash_entries (account_id, date DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL) AND (missed_scans = 0);
CREATE INDEX ON replica.cash_entry_attachments (account_id, cash_entry_id);
CREATE INDEX ON replica.company_details (account_id, list_position);
CREATE INDEX ON replica.contact_people (account_id, contact_id);
CREATE INDEX ON replica.contact_type_memberships (account_id, contact_type_id);
CREATE INDEX ON replica.contact_types (account_id, list_position);
CREATE INDEX ON replica.contacts (account_id, code);
CREATE INDEX contacts_account_id_created_at_olist_id_idx ON replica.contacts (account_id, created_at DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.contacts (account_id, price_list_id);
CREATE INDEX ON replica.contacts (account_id, scan_revision, list_position) WHERE deleted_at IS NULL;
CREATE INDEX ON replica.contacts (account_id, seller_id);
CREATE INDEX ON replica.contacts (account_id, status);
CREATE INDEX ON replica.contacts (account_id, tax_id);
CREATE INDEX contacts_detail_refresh ON replica.contacts (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX contacts_pending_detail_olist_updated_at ON replica.contacts (account_id, olist_updated_at DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL) AND (missed_scans = 0);
CREATE INDEX ON replica.crm_actions (account_id, contact_id);
CREATE INDEX ON replica.crm_actions (account_id, crm_subject_id);
CREATE INDEX ON replica.crm_actions (account_id, olist_id) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX ON replica.crm_actions (account_id, responsible_user_id);
CREATE INDEX ON replica.crm_actions (account_id, user_id);
CREATE INDEX ON replica.crm_annotations (account_id, crm_subject_id);
CREATE INDEX ON replica.crm_annotations (account_id, user_id);
CREATE INDEX ON replica.crm_stages (account_id, list_position);
CREATE INDEX crm_stages_account_id_list_revision_olist_id_idx ON replica.crm_stages (account_id, list_revision DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX crm_stages_detail_refresh ON replica.crm_stages (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX ON replica.crm_subjects (account_id, contact_id);
CREATE INDEX ON replica.crm_subjects (account_id, crm_stage_id);
CREATE INDEX ON replica.crm_subjects (account_id, list_position);
CREATE INDEX crm_subjects_account_id_list_revision_olist_id_idx ON replica.crm_subjects (account_id, list_revision DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX crm_subjects_detail_refresh ON replica.crm_subjects (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX ON replica.deposits (account_id, list_position);
CREATE INDEX ON replica.financial_accounts (account_id, list_position);
CREATE INDEX ON replica.freight_methods (account_id, shipping_method_id);
CREATE INDEX ON replica.intermediaries (account_id, list_position);
CREATE INDEX intermediaries_account_id_list_revision_olist_id_idx ON replica.intermediaries (account_id, list_revision DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX intermediaries_detail_refresh ON replica.intermediaries (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX ON replica.invoice_installments (account_id, invoice_id);
CREATE INDEX ON replica.invoice_installments (account_id, payment_channel_id);
CREATE INDEX ON replica.invoice_installments (account_id, payment_form_id);
CREATE INDEX ON replica.invoice_integrated_payments (account_id, invoice_id);
CREATE INDEX ON replica.invoice_items (account_id, invoice_id);
CREATE INDEX ON replica.invoice_items (account_id, product_id);
CREATE INDEX ON replica.invoice_items (account_id, service_id);
CREATE UNIQUE INDEX ON replica.invoice_items (invoice_id, ordinal) WHERE olist_id IS NULL;
CREATE INDEX ON replica.invoices (account_id, contact_id);
CREATE INDEX ON replica.invoices (account_id, ecommerce_channel_id);
CREATE INDEX invoices_account_id_expected_date_olist_id_idx ON replica.invoices (account_id, expected_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.invoices (account_id, freight_method_id);
CREATE INDEX ON replica.invoices (account_id) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX ON replica.invoices (account_id, intermediary_id);
CREATE INDEX invoices_account_id_issue_date_olist_id_idx ON replica.invoices (account_id, issue_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.invoices (account_id, list_position);
CREATE INDEX ON replica.invoices (account_id, payment_channel_id);
CREATE INDEX ON replica.invoices (account_id, payment_form_id);
CREATE INDEX ON replica.invoices (account_id, seller_id);
CREATE INDEX ON replica.invoices (account_id, shipping_method_id);
CREATE INDEX ON replica.invoices (account_id, status);
CREATE INDEX ON replica.invoices (account_id, transaction_type_id);
CREATE INDEX ON replica.invoices (account_id, type);
CREATE INDEX invoices_detail_refresh ON replica.invoices (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX invoices_origin_invoice_idx ON replica.invoices (account_id, origin_invoice_id);
CREATE INDEX invoices_origin_order_idx ON replica.invoices (account_id, origin_order_id);
CREATE INDEX invoices_origin_purchase_order_idx ON replica.invoices (account_id, origin_purchase_order_id);
CREATE INDEX invoices_origin_service_order_idx ON replica.invoices (account_id, origin_service_order_id);
CREATE INDEX invoices_pending_detail_issue_date ON replica.invoices (account_id, issue_date DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL) AND (missed_scans = 0);
CREATE INDEX list_items_account_table_position_idx ON replica.list_items (account_id, table_name, route, list_position, olist_id);
CREATE INDEX ON replica.order_installments (account_id, order_id);
CREATE INDEX ON replica.order_installments (account_id, payment_channel_id);
CREATE INDEX ON replica.order_installments (account_id, payment_form_id);
CREATE INDEX ON replica.order_items (account_id, order_id);
CREATE INDEX ON replica.order_items (account_id, product_id);
CREATE INDEX ON replica.order_items (account_id, service_id);
CREATE INDEX ON replica.orders (account_id, carrier_contact_id);
CREATE INDEX ON replica.orders (account_id, contact_id);
CREATE INDEX ON replica.orders (account_id, deposit_id);
CREATE INDEX ON replica.orders (account_id, ecommerce_channel_id);
CREATE INDEX ON replica.orders (account_id, freight_method_id);
CREATE INDEX ON replica.orders (account_id, intermediary_id);
CREATE INDEX ON replica.orders (account_id, invoice_id);
CREATE INDEX orders_account_id_order_date_olist_id_idx ON replica.orders (account_id, order_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.orders (account_id, order_number);
CREATE INDEX ON replica.orders (account_id, payment_channel_id);
CREATE INDEX ON replica.orders (account_id, payment_form_id);
CREATE INDEX ON replica.orders (account_id, price_list_id);
CREATE INDEX ON replica.orders (account_id, revenue_expense_category_id);
CREATE INDEX ON replica.orders (account_id, seller_id);
CREATE INDEX ON replica.orders (account_id, shipping_method_id);
CREATE INDEX ON replica.orders (account_id, status);
CREATE INDEX ON replica.orders (account_id, transaction_type_id);
CREATE INDEX orders_detail_refresh ON replica.orders (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX orders_list_position ON replica.orders (account_id, list_position);
CREATE INDEX orders_pending_detail_order_date ON replica.orders (account_id, order_date DESC NULLS LAST, olist_id DESC) WHERE (detail_pending OR items_pending) AND (deleted_at IS NULL) AND (missed_scans = 0);
CREATE INDEX ON replica.payable_receipts (account_id, payable_id);
CREATE INDEX ON replica.payables (account_id, contact_id);
CREATE INDEX ON replica.payables (account_id, document_number);
CREATE INDEX payables_account_id_due_date_olist_id_idx ON replica.payables (account_id, due_date DESC NULLS LAST, olist_id);
CREATE INDEX payables_account_id_issue_date_olist_id_idx ON replica.payables (account_id, issue_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.payables (account_id, revenue_expense_category_id);
CREATE INDEX ON replica.payables (account_id, status);
CREATE INDEX payables_detail_refresh ON replica.payables (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX payables_list_position ON replica.payables (account_id, list_position);
CREATE INDEX payables_pending_detail_issue_date ON replica.payables (account_id, issue_date DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL) AND (missed_scans = 0);
CREATE INDEX ON replica.payment_channels (account_id, list_position);
CREATE INDEX ON replica.payment_forms (account_id, list_position);
CREATE INDEX payment_forms_detail_refresh ON replica.payment_forms (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX ON replica.picking_order_items (account_id, service_id);
CREATE INDEX picking_order_items_product_id_idx ON replica.picking_order_items (account_id, product_id);
CREATE INDEX picking_orders_account_id_issue_date_olist_id_idx ON replica.picking_orders (account_id, issue_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.picking_orders (account_id, status);
CREATE INDEX picking_orders_contact_id_idx ON replica.picking_orders (account_id, contact_id);
CREATE INDEX picking_orders_detail_refresh ON replica.picking_orders (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX picking_orders_ecommerce_channel_id_idx ON replica.picking_orders (account_id, ecommerce_channel_id);
CREATE INDEX picking_orders_invoice_id_idx ON replica.picking_orders (account_id, invoice_id);
CREATE INDEX picking_orders_list_position ON replica.picking_orders (account_id, list_position);
CREATE INDEX picking_orders_order_id_idx ON replica.picking_orders (account_id, order_id);
CREATE INDEX picking_orders_pending_detail ON replica.picking_orders (account_id, created_at DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX picking_orders_shipping_method_id_idx ON replica.picking_orders (account_id, shipping_method_id);
CREATE INDEX picking_orders_user_id_idx ON replica.picking_orders (account_id, user_id);
CREATE INDEX ON replica.price_list_exceptions (account_id, price_list_id);
CREATE INDEX ON replica.price_list_exceptions (account_id, product_id);
CREATE INDEX ON replica.price_list_exceptions (account_id, service_id);
CREATE INDEX ON replica.price_lists (account_id) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX ON replica.price_lists (account_id, list_position);
CREATE INDEX price_lists_detail_refresh ON replica.price_lists (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX ON replica.product_attachments (account_id, product_id);
CREATE INDEX ON replica.product_categories (account_id, parent_category_id);
CREATE INDEX ON replica.product_categories (account_id, scan_revision, list_position) WHERE deleted_at IS NULL;
CREATE INDEX product_categories_detail_refresh ON replica.product_categories (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX product_categories_pending_detail ON replica.product_categories (account_id, olist_id) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX ON replica.product_change_logs (account_id, product_id);
CREATE INDEX ON replica.product_kit_items (account_id, product_id);
CREATE INDEX ON replica.product_kit_items (account_id, service_id);
CREATE INDEX ON replica.product_manufacturing_items (account_id, product_id);
CREATE INDEX ON replica.product_manufacturing_items (account_id, service_id);
CREATE INDEX ON replica.product_suppliers (account_id, supplier_contact_id);
CREATE INDEX ON replica.product_tags (account_id, tag_id);
CREATE UNIQUE INDEX product_tags_account_product_tag_key ON replica.product_tags (account_id, product_id, tag_id) WHERE deleted_at IS NULL;
CREATE INDEX ON replica.products (account_id, brand_id);
CREATE INDEX ON replica.products (account_id, description);
CREATE INDEX ON replica.products (account_id, parent_product_id);
CREATE INDEX ON replica.products (account_id, product_category_id);
CREATE INDEX ON replica.products (account_id, scan_revision, list_position) WHERE deleted_at IS NULL;
CREATE INDEX ON replica.products (account_id, sku);
CREATE INDEX ON replica.products (account_id, status);
CREATE INDEX products_detail_refresh ON replica.products (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX products_pending_detail_olist_updated_at ON replica.products (account_id, olist_updated_at DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL) AND (missed_scans = 0);
CREATE INDEX ON replica.purchase_order_items (account_id, service_id);
CREATE INDEX purchase_order_items_order_id_idx ON replica.purchase_order_items (account_id, purchase_order_id);
CREATE INDEX purchase_order_items_product_id_idx ON replica.purchase_order_items (account_id, product_id);
CREATE INDEX purchase_orders_account_id_date_olist_id_idx ON replica.purchase_orders (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX purchase_orders_account_id_expected_date_olist_id_idx ON replica.purchase_orders (account_id, expected_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.purchase_orders (account_id, number);
CREATE INDEX ON replica.purchase_orders (account_id, status);
CREATE INDEX purchase_orders_contact_id_idx ON replica.purchase_orders (account_id, contact_id);
CREATE INDEX purchase_orders_detail_refresh ON replica.purchase_orders (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX purchase_orders_invoice_id_idx ON replica.purchase_orders (account_id, invoice_id);
CREATE INDEX purchase_orders_list_position ON replica.purchase_orders (account_id, list_position);
CREATE INDEX purchase_orders_pending_detail ON replica.purchase_orders (account_id, date DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX purchase_orders_revenue_expense_category_id_idx ON replica.purchase_orders (account_id, revenue_expense_category_id);
CREATE INDEX ON replica.quote_items (account_id, service_id);
CREATE INDEX quote_items_product_id_idx ON replica.quote_items (account_id, product_id);
CREATE INDEX ON replica.quote_template_items (account_id, service_id);
CREATE INDEX quote_template_items_product_id_idx ON replica.quote_template_items (account_id, product_id);
CREATE INDEX quote_templates_carrier_contact_id_idx ON replica.quote_templates (account_id, carrier_contact_id);
CREATE INDEX quote_templates_contact_id_idx ON replica.quote_templates (account_id, contact_id);
CREATE INDEX quote_templates_freight_method_id_idx ON replica.quote_templates (account_id, freight_method_id);
CREATE INDEX quote_templates_list_position ON replica.quote_templates (account_id, list_position);
CREATE INDEX quote_templates_price_list_id_idx ON replica.quote_templates (account_id, price_list_id);
CREATE INDEX quote_templates_seller_id_idx ON replica.quote_templates (account_id, seller_id);
CREATE INDEX quote_templates_shipping_method_id_idx ON replica.quote_templates (account_id, shipping_method_id);
CREATE INDEX quote_templates_transaction_type_id_idx ON replica.quote_templates (account_id, transaction_type_id);
CREATE INDEX quotes_account_id_date_olist_id_idx ON replica.quotes (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX quotes_account_id_next_contact_date_olist_id_idx ON replica.quotes (account_id, next_contact_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.quotes (account_id, quote_number);
CREATE INDEX ON replica.quotes (account_id, status);
CREATE INDEX quotes_carrier_contact_id_idx ON replica.quotes (account_id, carrier_contact_id);
CREATE INDEX quotes_contact_id_idx ON replica.quotes (account_id, contact_id);
CREATE INDEX quotes_detail_refresh ON replica.quotes (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX quotes_freight_method_id_idx ON replica.quotes (account_id, freight_method_id);
CREATE INDEX quotes_list_position ON replica.quotes (account_id, list_position);
CREATE INDEX quotes_pending_detail ON replica.quotes (account_id) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX quotes_price_list_id_idx ON replica.quotes (account_id, price_list_id);
CREATE INDEX quotes_seller_id_idx ON replica.quotes (account_id, seller_id);
CREATE INDEX quotes_shipping_method_id_idx ON replica.quotes (account_id, shipping_method_id);
CREATE INDEX quotes_transaction_type_id_idx ON replica.quotes (account_id, transaction_type_id);
CREATE INDEX ON replica.receivable_receipts (account_id, receivable_id);
CREATE INDEX ON replica.receivables (account_id, contact_id);
CREATE INDEX ON replica.receivables (account_id, document_number);
CREATE INDEX receivables_account_id_due_date_olist_id_idx ON replica.receivables (account_id, due_date DESC NULLS LAST, olist_id);
CREATE INDEX receivables_account_id_issue_date_olist_id_idx ON replica.receivables (account_id, issue_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.receivables (account_id, payment_form_id);
CREATE INDEX ON replica.receivables (account_id, revenue_expense_category_id);
CREATE INDEX ON replica.receivables (account_id, status);
CREATE INDEX receivables_detail_refresh ON replica.receivables (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX receivables_list_position ON replica.receivables (account_id, list_position);
CREATE INDEX receivables_pending_detail_issue_date ON replica.receivables (account_id, issue_date DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL) AND (missed_scans = 0);
CREATE INDEX ON replica.revenue_expense_categories (account_id, list_position);
CREATE INDEX ON replica.sellers (account_id, contact_id);
CREATE INDEX ON replica.sellers (account_id, list_position);
CREATE INDEX ON replica.sellers (account_id, tax_id);
CREATE INDEX service_orders_account_id_completion_date_olist_id_idx ON replica.service_orders (account_id, completion_date DESC NULLS LAST, olist_id);
CREATE INDEX service_orders_account_id_date_olist_id_idx ON replica.service_orders (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX service_orders_account_id_expected_at_olist_id_idx ON replica.service_orders (account_id, expected_at DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.service_orders (account_id, service_order_number);
CREATE INDEX ON replica.service_orders (account_id, status);
CREATE INDEX service_orders_contact_id_idx ON replica.service_orders (account_id, contact_id);
CREATE INDEX service_orders_deposit_id_idx ON replica.service_orders (account_id, deposit_id);
CREATE INDEX service_orders_detail_refresh ON replica.service_orders (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX service_orders_list_position ON replica.service_orders (account_id, list_position);
CREATE INDEX service_orders_payment_form_id_idx ON replica.service_orders (account_id, payment_form_id);
CREATE INDEX service_orders_pending_detail ON replica.service_orders (account_id, date DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX service_orders_price_list_id_idx ON replica.service_orders (account_id, price_list_id);
CREATE INDEX service_orders_revenue_expense_category_id_idx ON replica.service_orders (account_id, revenue_expense_category_id);
CREATE INDEX service_orders_seller_contact_id_idx ON replica.service_orders (account_id, seller_contact_id);
CREATE INDEX ON replica.services (account_id, list_position);
CREATE INDEX services_account_id_list_revision_olist_id_idx ON replica.services (account_id, list_revision DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX services_detail_refresh ON replica.services (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX shipment_packages_carrier_contact_id_idx ON replica.shipment_packages (account_id, carrier_contact_id);
CREATE INDEX shipment_packages_contact_id_idx ON replica.shipment_packages (account_id, contact_id);
CREATE INDEX shipment_packages_freight_method_id_idx ON replica.shipment_packages (account_id, freight_method_id);
CREATE INDEX shipment_packages_invoice_id_idx ON replica.shipment_packages (account_id, invoice_id);
CREATE INDEX shipment_packages_order_id_idx ON replica.shipment_packages (account_id, order_id);
CREATE INDEX shipment_packages_shipment_id_idx ON replica.shipment_packages (account_id, shipment_id);
CREATE INDEX shipments_account_id_date_olist_id_idx ON replica.shipments (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX shipments_detail_refresh ON replica.shipments (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX shipments_list_position ON replica.shipments (account_id, list_position);
CREATE INDEX shipments_pending_detail ON replica.shipments (account_id, date DESC NULLS LAST, olist_id DESC) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX shipments_shipping_method_id_idx ON replica.shipments (account_id, shipping_method_id);
CREATE INDEX ON replica.shipping_methods (account_id) WHERE detail_pending AND (deleted_at IS NULL);
CREATE INDEX ON replica.shipping_methods (account_id, list_position);
CREATE INDEX shipping_methods_detail_refresh ON replica.shipping_methods (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX statement_movements_category_idx ON replica.bank_statement_movements (account_id, revenue_expense_category_id);
CREATE INDEX ON replica.stock_item_deposits (account_id, deposit_id);
CREATE INDEX ON replica.stock_item_deposits (account_id, stock_item_id);
CREATE INDEX ON replica.stock_items (account_id, product_id);
CREATE INDEX ON replica.stock_items (account_id, service_id);
CREATE INDEX stock_items_detail_refresh ON replica.stock_items (account_id, detail_checked_at NULLS FIRST, olist_id DESC) WHERE (NOT detail_pending) AND (list_item IS NOT NULL) AND (missed_scans = 0) AND (deleted_at IS NULL);
CREATE INDEX ON replica.stock_movement_logs (account_id, deposit_id);
CREATE INDEX ON replica.stock_movement_logs (account_id, service_id);
CREATE INDEX ON replica.stock_movement_logs (account_id, stock_item_id);
CREATE INDEX ON replica.tag_groups (account_id, scan_revision, list_position) WHERE deleted_at IS NULL;
CREATE INDEX ON replica.tags (account_id, scan_revision, list_position) WHERE deleted_at IS NULL;
CREATE INDEX ON replica.tags (account_id, tag_group_id);
CREATE INDEX ON replica.users (account_id, list_position);

-- Views

CREATE VIEW replica.change_trigger_conditions AS
 SELECT c.oid AS table_id,
    a.attname AS value_name,
    a.attnum AS value_number
   FROM ((pg_class c
     JOIN pg_attribute account ON (((account.attrelid = c.oid) AND (account.attname = 'account_id'::name) AND (NOT account.attisdropped))))
     LEFT JOIN pg_attribute a ON (((a.attrelid = c.oid) AND (a.attnum > 0) AND (NOT a.attisdropped) AND (a.attname <> ALL (ARRAY['account_id'::name, 'revision'::name, 'synced_at'::name, 'olist_updated_at'::name, 'detail_pending_at'::name, 'alternate_list_position'::name])) AND ("right"((a.attname)::text, 9) <> '_revision'::text) AND
        CASE
            WHEN (c.oid = ('replica.list_items'::regclass)::oid) THEN true
            ELSE ((a.attname <> 'list_position'::name) AND ((a.atttypid <> ('jsonb'::regtype)::oid) OR (a.attname = ANY (ARRAY['detail'::name, 'variant_grid'::name]))))
        END)))
  WHERE ((c.relnamespace = ('replica'::regnamespace)::oid) AND (c.relkind = 'r'::"char") AND (c.oid <> ('replica.change_count'::regclass)::oid) AND ("right"((c.relname)::text, 5) <> '_scan'::text) AND has_column_privilege('gateway_replica_reader'::name, c.oid, account.attnum, 'SELECT'::text));

-- Resources whose lists Olist publishes in one pass.
CREATE VIEW replica.list_source (table_name) AS
 VALUES ('orders'), ('contacts'), ('products'), ('payables'), ('receivables'), ('payment_forms');

-- Code lookups. A code that Olist sends and the table lacks is added later by replica.record_code.

INSERT INTO replica.bank_movement_status_codes (code, slug, label_pt_br) VALUES
    ('0', 'pending', 'Pendente'),
    ('1', 'ignored', 'Ignorado'),
    ('2', 'added_to_cash', 'Adicionado Ao Caixa'),
    ('3', 'linked_to_duplicate', 'Vinculado A Duplicata');
INSERT INTO replica.cash_entry_type_codes (code, slug, label_pt_br) VALUES
    ('C', 'incoming', 'Entrada'),
    ('D', 'outgoing', 'Saida'),
    ('S', 'balance', 'Saldo');
INSERT INTO replica.contact_profile_codes (code, slug, label_pt_br) VALUES
    ('0', 'other', 'Outro'),
    ('1', 'customer', 'Cliente'),
    ('2', 'supplier', 'Fornecedor'),
    ('3', 'seller', 'Vendedor'),
    ('4', 'carrier', 'Transportador'),
    ('5', 'employee', 'Funcionario');
INSERT INTO replica.contact_status_codes (code, slug, label_pt_br) VALUES
    ('A', 'active_with_access', 'Ativo Com Acesso Sistema'),
    ('B', 'active', 'Ativo'),
    ('E', 'deleted', 'Excluido'),
    ('I', 'inactive', 'Inativo');
INSERT INTO replica.crm_action_date_type_codes (code, slug, label_pt_br) VALUES
    ('D', 'date', 'Data'),
    ('E', 'wait', 'Esperar'),
    ('N', 'undated', 'Sem Data'),
    ('Q', 'as_soon_as_possible', 'Quanto Antes');
INSERT INTO replica.crm_status_codes (code, slug, label_pt_br) VALUES
    ('C', 'customer', 'Cliente'),
    ('I', 'inactive', 'Inativo'),
    ('L', 'lead', 'Lead'),
    ('P', 'prospect', 'Prospect');
INSERT INTO replica.financial_account_status_codes (code, slug, label_pt_br) VALUES
    ('A', 'active', 'Ativa'),
    ('I', 'inactive', 'Inativa');
INSERT INTO replica.financial_document_status_codes (code, slug, label_pt_br) VALUES
    ('aberto', 'open', 'Aberto'),
    ('atrasadas', 'overdue', 'Atrasadas'),
    ('cancelada', 'cancelled', 'Cancelada'),
    ('emissao', 'issuance', 'Emissao'),
    ('pago', 'paid', 'Pago'),
    ('parcial', 'partially_paid', 'Parcial'),
    ('prevista', 'expected', 'Prevista');
INSERT INTO replica.form_status_codes (code, slug, label_pt_br) VALUES
    ('1', 'enabled', 'Habilitada'),
    ('2', 'disabled', 'Desabilitada');
INSERT INTO replica.freight_delivery_type_codes (code, slug, label_pt_br) VALUES
    ('0', 'not_defined', 'Nao Definida'),
    ('1', 'normal', 'Normal'),
    ('2', 'express', 'Expressa'),
    ('3', 'scheduled', 'Agendada'),
    ('4', 'economy', 'Economica'),
    ('5', 'super_express', 'Super Expressa'),
    ('6', 'pickup', 'Retirada');
INSERT INTO replica.freight_payer_codes (code, slug, label_pt_br) VALUES
    ('3', 'own_sender', 'Proprio Remetente'),
    ('4', 'own_recipient', 'Proprio Destinatario'),
    ('D', 'recipient', 'Destinatario'),
    ('R', 'sender', 'Remetente'),
    ('S', 'no_transport', 'Sem Transporte'),
    ('T', 'third_party', 'Terceiros');
INSERT INTO replica.invoice_origin_type_codes (code, slug, label_pt_br) VALUES
    ('cobranca', 'collection', 'Cobranca'),
    ('devolucao', 'return', 'Devolucao'),
    ('notafiscal', 'invoice', 'Nota Fiscal'),
    ('ordemservico', 'service_order', 'Ordem Servico'),
    ('pedido_compra', 'purchase_order', 'Pedido Compra'),
    ('venda', 'sale', 'Venda');
INSERT INTO replica.invoice_purpose_codes (code, slug, label_pt_br) VALUES
    ('1', 'nfe_normal', 'Nfe Normal'),
    ('10', 'nfe_normal_advance_payment', 'Nfe Normal Pag Antecipado'),
    ('2', 'nfe_complementary', 'Nfe Complementar'),
    ('3', 'nfe_adjustment', 'Nfe Ajuste'),
    ('4', 'return_shipment', 'Devolucao Retorno'),
    ('5', 'credit', 'Credito'),
    ('6', 'debit', 'Debito'),
    ('7', 'nfe_referenced_receipt', 'Nfe Cupom Referenciado'),
    ('8', 'return_shipment_without_invoice', 'Devolucao Retorno Sem Nfe'),
    ('9', 'nfe_referenced_access_key', 'Nfe Chave Acesso Referenciada');
INSERT INTO replica.invoice_status_codes (code, slug, label_pt_br) VALUES
    ('1', 'pending', 'Pendente'),
    ('10', 'denied', 'Denegada'),
    ('2', 'issued', 'Emitida'),
    ('3', 'cancelled', 'Cancelada'),
    ('4', 'sent_awaiting_receipt', 'Enviada Aguardando Recibo'),
    ('5', 'rejected', 'Rejeitada'),
    ('6', 'authorized', 'Autorizada'),
    ('7', 'issued_with_danfe', 'Emitida Danfe'),
    ('8', 'registered', 'Registrada'),
    ('9', 'sent_awaiting_protocol', 'Enviada Aguardando Protocolo');
INSERT INTO replica.invoice_type_codes (code, slug, label_pt_br) VALUES
    ('E', 'incoming', 'Entrada'),
    ('S', 'outgoing', 'Saida');
INSERT INTO replica.item_type_codes (code, slug, label_pt_br) VALUES
    ('P', 'product', 'Produto'),
    ('S', 'service', 'Servico');
INSERT INTO replica.marital_status_codes (code, slug, label_pt_br) VALUES
    ('1', 'married', 'Casado'),
    ('2', 'single', 'Solteiro'),
    ('3', 'widowed', 'Viuvo'),
    ('4', 'separated', 'Separado'),
    ('5', 'divorced', 'Desquitado');
INSERT INTO replica.order_origin_codes (code, slug, label_pt_br) VALUES
    ('0', 'sales_order', 'Pedido Venda'),
    ('1', 'point_of_sale', 'Pdv');
INSERT INTO replica.order_status_codes (code, slug, label_pt_br) VALUES
    ('0', 'open', 'Aberta'),
    ('1', 'invoiced', 'Faturada'),
    ('10', 'in_return', 'Em Devolucao'),
    ('2', 'cancelled', 'Cancelada'),
    ('3', 'approved', 'Aprovada'),
    ('4', 'preparing_shipment', 'Preparando Envio'),
    ('5', 'sent', 'Enviada'),
    ('6', 'delivered', 'Entregue'),
    ('7', 'ready_to_ship', 'Pronto Envio'),
    ('8', 'incomplete_data', 'Dados Incompletos'),
    ('9', 'not_delivered', 'Nao Entregue');
INSERT INTO replica.packaging_type_codes (code, slug, label_pt_br) VALUES
    ('0', 'not_defined', 'Nao Definido'),
    ('1', 'envelope', 'Envelope'),
    ('2', 'box', 'Caixa'),
    ('3', 'cylinder', 'Cilindro');
INSERT INTO replica.payment_channel_bank_codes (code, slug, label_pt_br) VALUES
    ('001', 'bank_of_brazil', 'Banco Brasil'),
    ('004', 'bank_of_nordeste', 'Banco Nordeste'),
    ('033', 'santander', 'Santander'),
    ('041', 'banrisul', 'Banrisul'),
    ('077', 'bank_of_inter', 'Banco Inter'),
    ('091', 'unicred', 'Unicred'),
    ('104', 'caixa_sicob', 'Caixa Sicob'),
    ('104_SIGCB', 'caixa_sigcb', 'Caixa Sigcb'),
    ('136', 'unicred_brazil', 'Unicred Brasil'),
    ('197', 'stone', 'Stone'),
    ('237', 'bradesco', 'Bradesco'),
    ('341', 'itau', 'Itau'),
    ('399', 'hsbc', 'Hsbc'),
    ('422', 'safra_bank', 'Banco Safra'),
    ('509', 'olist_bank', 'Olist Bank'),
    ('509_GUEST', 'olist_bank_guest', 'Olist Bank Convidado'),
    ('748', 'sicredi', 'Sicredi'),
    ('756', 'sicoob', 'Sicoob'),
    ('OUTRO', 'other', 'Outro');
INSERT INTO replica.payment_channel_gateway_codes (code, slug, label_pt_br) VALUES
    ('1', 'pagarme', 'Pagarme'),
    ('10', 'smarttef_safrapay', 'Smarttef Safrapay'),
    ('11', 'smarttef_pagbank', 'Smarttef Pagbank'),
    ('12', 'smarttef_vero', 'Smarttef Vero'),
    ('13', 'smarttef_bin', 'Smarttef Bin'),
    ('14', 'smarttef_sicredi', 'Smarttef Sicredi'),
    ('15', 'smarttef_caixa', 'Smarttef Caixa'),
    ('16', 'smarttef_sipag', 'Smarttef Sipag'),
    ('17', 'smarttef_picpay', 'Smarttef Picpay'),
    ('18', 'smarttef_redeflex', 'Smarttef Redeflex'),
    ('2', 'moip', 'Moip'),
    ('3', 'paypal', 'Paypal'),
    ('4', 'olistpay', 'Olistpay'),
    ('5', 'pagarme_v2', 'Pagarme V2'),
    ('6', 'stonepos', 'Stonepos'),
    ('7', 'smarttef_cielo', 'Smarttef Cielo'),
    ('8', 'smarttef_rede', 'Smarttef Rede'),
    ('9', 'smarttef_getnet', 'Smarttef Getnet'),
    ('99', 'other', 'Outro');
INSERT INTO replica.payment_channel_status_codes (code, slug, label_pt_br) VALUES
    ('1', 'enabled', 'Habilitado'),
    ('2', 'disabled', 'Desabilitado');
INSERT INTO replica.payment_channel_type_codes (code, slug, label_pt_br) VALUES
    ('banco', 'bank', 'Banco'),
    ('gateway', 'gateway', 'Gateway');
INSERT INTO replica.payment_form_codes (code, slug, label_pt_br) VALUES
    ('0', 'not_defined', 'Nao Definida'),
    ('1', 'multiple', 'Multiplas'),
    ('10', 'other', 'Outra'),
    ('11', 'custom', 'Personalizada'),
    ('12', 'trade_receivable', 'Duplicata Mercantil'),
    ('13', 'paypal', 'Paypal'),
    ('14', 'voucher', 'Vale'),
    ('15', 'pix', 'Pix'),
    ('16', 'meal_allowance', 'Vale Alimentacao'),
    ('17', 'meal_voucher', 'Vale Refeicao'),
    ('18', 'gift_voucher', 'Vale Presente'),
    ('19', 'fuel_voucher', 'Vale Combustivel'),
    ('2', 'cash', 'Dinheiro'),
    ('20', 'bank_deposit', 'Deposito Bancario'),
    ('21', 'bank_transfer_digital_wallet', 'Transferencia Bancaria Carteira Digital'),
    ('22', 'loyalty_cashback_virtual_credit', 'Fidelidade Cashback Credito Virtual'),
    ('23', 'payment_link', 'Link Pagamento'),
    ('24', 'managed_cashback', 'Cashback Gerenciado'),
    ('3', 'credit', 'Credito'),
    ('4', 'debit', 'Debito'),
    ('5', 'bank_slip', 'Boleto'),
    ('6', 'deposit', 'Deposito'),
    ('7', 'check', 'Cheque'),
    ('8', 'store_credit', 'Crediario'),
    ('9', 'receivable', 'Conta Receber');
INSERT INTO replica.payment_instrument_codes (code, slug, label_pt_br) VALUES
    ('1', 'cash', 'Dinheiro'),
    ('10', 'meal_allowance', 'Vale Alimentacao'),
    ('11', 'meal_voucher', 'Vale Refeicao'),
    ('12', 'gift_voucher', 'Vale Presente'),
    ('13', 'fuel_voucher', 'Vale Combustivel'),
    ('14', 'trade_receivable', 'Duplicata Mercantil'),
    ('15', 'bank_slip', 'Boleto'),
    ('16', 'bank_deposit', 'Deposito Bancario'),
    ('17', 'pix', 'Pix'),
    ('18', 'bank_transfer_digital_wallet', 'Transferencia Bancaria Carteira Digital'),
    ('19', 'loyalty_cashback_virtual_credit', 'Fidelidade Cashback Credito Virtual'),
    ('2', 'check', 'Cheque'),
    ('20', 'static_pix', 'Pix Estatico'),
    ('3', 'credit_card', 'Cartao Credito'),
    ('4', 'debit_card', 'Cartao Debito'),
    ('5', 'store_credit', 'Credito Loja'),
    ('90', 'no_payment', 'Sem Pagamento'),
    ('99', 'others', 'Outros');
INSERT INTO replica.person_type_codes (code, slug, label_pt_br) VALUES
    ('E', 'foreign', 'Estrangeiro'),
    ('F', 'individual', 'Fisica'),
    ('J', 'legal_entity', 'Juridica'),
    ('X', 'foreign_in_brazil', 'Estrangeiro No Brasil');
INSERT INTO replica.picking_checkout_status_codes (code, slug, label_pt_br) VALUES
    ('1', 'checkout_available', 'Sit Checkout Disponivel'),
    ('2', 'checkout_blocked', 'Sit Checkout Bloqueado');
INSERT INTO replica.picking_status_codes (code, slug, label_pt_br) VALUES
    ('1', 'awaiting_picking', 'Sit Aguardando Separacao'),
    ('2', 'picked', 'Sit Separada'),
    ('3', 'packed', 'Sit Embalada'),
    ('4', 'in_picking', 'Sit Em Separacao');
INSERT INTO replica.product_status_codes (code, slug, label_pt_br) VALUES
    ('A', 'active', 'Ativo'),
    ('E', 'deleted', 'Excluido'),
    ('I', 'inactive', 'Inativo');
INSERT INTO replica.product_type_codes (code, slug, label_pt_br) VALUES
    ('F', 'manufactured', 'Fabricado'),
    ('K', 'kit', 'Kit'),
    ('M', 'raw_material', 'Materia Prima'),
    ('P', 'product', 'Produto'),
    ('S', 'simple', 'Simples'),
    ('V', 'with_variations', 'Com Variacoes');
INSERT INTO replica.purchase_order_status_codes (code, slug, label_pt_br) VALUES
    ('0', 'open', 'Em Aberto'),
    ('1', 'fulfilled', 'Atendido'),
    ('2', 'cancelled', 'Cancelado'),
    ('3', 'in_progress', 'Em Andamento');
INSERT INTO replica.quote_status_codes (code, slug, label_pt_br) VALUES
    ('Aguardando', 'waiting', 'Aguardando'),
    ('Aprovado', 'approved', 'Aprovado'),
    ('Concluído', 'completed', 'Concluido'),
    ('Em aberto', 'open', 'Aberto'),
    ('Modelo', 'model', 'Modelo'),
    ('Não aprovado', 'not_approved', 'Nao Aprovado'),
    ('Pendente', 'pending', 'Pendente'),
    ('Rascunho', 'draft', 'Rascunho');
INSERT INTO replica.service_order_status_codes (code, slug, label_pt_br) VALUES
    ('0', 'open', 'Em Aberto'),
    ('1', 'quoted', 'Orcada'),
    ('2', 'service_completed', 'Serv Concluido'),
    ('3', 'completed', 'Finalizada'),
    ('4', 'not_approved', 'Nao Aprovada'),
    ('5', 'approved', 'Aprovada'),
    ('6', 'in_progress', 'Em Andamento'),
    ('7', 'cancelled', 'Cancelada');
INSERT INTO replica.service_status_codes (code, slug, label_pt_br) VALUES
    ('A', 'active', 'Ativo'),
    ('E', 'deleted', 'Excluido'),
    ('I', 'inactive', 'Inativo');
INSERT INTO replica.sex_codes (code, slug, label_pt_br) VALUES
    ('feminino', 'female', 'Feminino'),
    ('masculino', 'male', 'Masculino');
INSERT INTO replica.shipping_method_type_codes (code, slug, label_pt_br) VALUES
    ('0', 'no_shipping', 'Sem Frete'),
    ('1', 'correios', 'Correios'),
    ('10', 'gateway', 'Gateway'),
    ('11', 'magalu_delivery', 'Magalu Entregas'),
    ('12', 'shopee_shipping', 'Shopee Envios'),
    ('13', 'ns_delivery', 'Ns Entregas'),
    ('14', 'viavarejo_envvias', 'Viavarejo Envvias'),
    ('15', 'madeira_shipping', 'Madeira Envios'),
    ('16', 'ali_shipping', 'Ali Envios'),
    ('17', 'loggi', 'Loggi'),
    ('18', 'conecta_la_labels', 'Conecta La Etiquetas'),
    ('19', 'amazon_dba', 'Amazon Dba'),
    ('2', 'carrier', 'Transportadora'),
    ('20', 'magalu_fulfillment', 'Magalu Fulfillment'),
    ('21', 'ns_magalu_delivery', 'Ns Magalu Entregas'),
    ('22', 'shein_shipping', 'Shein Envios'),
    ('23', 'mandae', 'Mandae'),
    ('24', 'olist_shipping', 'Olist Envios'),
    ('25', 'kwai_shipping', 'Kwai Envios'),
    ('26', 'beleza_shipping', 'Beleza Envios'),
    ('27', 'tiktok_shipping', 'Tiktok Envios'),
    ('28', 'hub_shipping', 'Hub Envios'),
    ('29', 'test_method', 'Forma Teste'),
    ('3', 'mercado_shipping', 'Mercado Envios'),
    ('30', 'posta_ja', 'Posta Ja'),
    ('31', 'temu_shipping', 'Temu Envios'),
    ('32', 'nuvem_shipping', 'Nuvem Envio'),
    ('33', 'kabum_magalu_delivery', 'Kabum Magalu Entregas'),
    ('34', 'enviali', 'Enviali'),
    ('35', 'smart_connect', 'Smart Connect'),
    ('36', 'zumpost', 'Zumpost'),
    ('4', 'b2w_delivery', 'B2w Entrega'),
    ('5', 'correios_ff', 'Correios Ff'),
    ('6', 'custom', 'Customizado'),
    ('7', 'jadlog', 'Jadlog'),
    ('8', 'totalexpress', 'Totalexpress'),
    ('9', 'olist', 'Olist');
INSERT INTO replica.stock_movement_type_codes (code, slug, label_pt_br) VALUES
    ('B', 'balance', 'balanço'),
    ('E', 'incoming', 'entrada'),
    ('S', 'outgoing', 'saída');
INSERT INTO replica.tax_regime_codes (code, slug, label_pt_br) VALUES
    ('1', 'simples_nacional', 'Simples Nacional'),
    ('2', 'simples_nacional_excess_revenue', 'Simples Nacional Excesso Receita'),
    ('3', 'normal_tax_regime', 'Regime Normal'),
    ('4', 'mei', 'Mei');
INSERT INTO replica.user_type_codes (code, slug, label_pt_br) VALUES
    ('', 'standard_user', 'Usuário padrão'),
    ('contador', 'accountant', 'Contador'),
    ('vendedor', 'seller', 'Vendedor');

-- Row security: a lookup is public to the reader; every other replica table shows
-- only the accounts of gateway.account_ids, and only the columns that protect_table
-- grants (never the raw payload). change_count keeps its account guard off because
-- the change triggers upsert its rows.
DO $$
DECLARE target regclass;
BEGIN
 FOR target IN
  SELECT c.oid FROM pg_class c
  WHERE c.relnamespace = 'replica'::regnamespace AND c.relkind = 'r'
    AND NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = c.oid AND attname = 'account_id' AND NOT attisdropped)
 LOOP
  EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', target);
  EXECUTE format('CREATE POLICY global_read ON %s FOR SELECT TO gateway_replica_reader USING (true)', target);
  EXECUTE format('GRANT SELECT ON %s TO gateway_replica_reader', target);
 END LOOP;
 FOR target IN
  SELECT c.oid FROM pg_class c
  WHERE c.relnamespace = 'replica'::regnamespace AND c.relkind = 'r'
    AND EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = c.oid AND attname = 'account_id' AND NOT attisdropped)
 LOOP
  PERFORM replica.protect_table(target);
 END LOOP;
END $$;

DROP TRIGGER keep_account ON replica.change_count;

-- Columns that the reader never gets, although protect_table grants every column but raw.
REVOKE SELECT (reference_item) ON replica.bank_accounts FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.bank_statements FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.brands FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.cash_entries FROM gateway_replica_reader;
REVOKE SELECT (change_transaction) ON replica.change_count FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.company_details FROM gateway_replica_reader;
REVOKE SELECT (list_item, reference_item) ON replica.contact_types FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.contacts FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.crm_actions FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.crm_annotations FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.crm_stages FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.crm_subjects FROM gateway_replica_reader;
REVOKE SELECT (list_item, stock_attributes_revision, detail, reference_item) ON replica.deposits FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.financial_accounts FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.intermediaries FROM gateway_replica_reader;
REVOKE SELECT (list_item, detail, detail_pending_at, reference_item) ON replica.invoices FROM gateway_replica_reader;
REVOKE SELECT (write_revision, items_pending, detail_pending_at, reference_item) ON replica.orders FROM gateway_replica_reader;
REVOKE SELECT (receipts_revision, detail_pending_at, reference_item) ON replica.payables FROM gateway_replica_reader;
REVOKE SELECT (list_item, reference_item) ON replica.payment_channels FROM gateway_replica_reader;
REVOKE SELECT (list_item, detail_pending_at, alternate_list_item, alternate_list_revision, alternate_scan_revision, alternate_list_position, reference_item) ON replica.payment_forms FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.picking_orders FROM gateway_replica_reader;
REVOKE SELECT (list_item, detail, detail_pending_at, reference_item) ON replica.price_lists FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.product_categories FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, variant_revision, reference_item) ON replica.products FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.purchase_orders FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.quote_templates FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.quotes FROM gateway_replica_reader;
REVOKE SELECT (receipts_revision, detail_pending_at, reference_item) ON replica.receivables FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.revenue_expense_categories FROM gateway_replica_reader;
REVOKE SELECT (list_item, reference_item) ON replica.sellers FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.service_orders FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.services FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.shipments FROM gateway_replica_reader;
REVOKE SELECT (list_item, detail_pending_at, reference_item) ON replica.shipping_methods FROM gateway_replica_reader;
REVOKE SELECT (detail_pending_at, reference_item) ON replica.stock_items FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.tag_groups FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.tags FROM gateway_replica_reader;
REVOKE SELECT (reference_item) ON replica.users FROM gateway_replica_reader;

-- Triggers: the pending-detail clock of a row that a list names.
DO $$
DECLARE target text;
BEGIN
 FOREACH target IN ARRAY ARRAY[
   'bank_statements', 'cash_entries', 'contacts', 'crm_actions', 'crm_stages', 'crm_subjects',
   'intermediaries', 'invoices', 'orders', 'payables', 'payment_forms', 'picking_orders', 'price_lists',
   'product_categories', 'products', 'purchase_orders', 'quotes', 'receivables', 'service_orders',
   'services', 'shipments', 'shipping_methods', 'stock_items'
 ] LOOP
  EXECUTE format('CREATE TRIGGER track_pending_detail BEFORE INSERT ON replica.%I FOR EACH ROW EXECUTE FUNCTION replica.track_pending_detail()', target);
  EXECUTE format('CREATE TRIGGER track_pending_detail_change BEFORE UPDATE OF list_item, detail, detail_pending, deleted_at ON replica.%I FOR EACH ROW
   WHEN ((OLD.deleted_at IS NULL AND OLD.list_item IS NOT NULL AND (OLD.detail IS NULL OR OLD.detail_pending))
         IS DISTINCT FROM (NEW.deleted_at IS NULL AND NEW.list_item IS NOT NULL AND (NEW.detail IS NULL OR NEW.detail_pending)))
   EXECUTE FUNCTION replica.track_pending_detail()', target);
 END LOOP;
END $$;

-- Triggers: a list row goes when its record is deleted.
DO $$
DECLARE target text;
BEGIN
 FOREACH target IN ARRAY ARRAY['contacts', 'orders', 'payables', 'payment_forms', 'products', 'receivables'] LOOP
  EXECUTE format('CREATE TRIGGER clear_list_item AFTER DELETE ON replica.%I FOR EACH ROW EXECUTE FUNCTION replica.clear_list_item()', target);
  EXECUTE format('CREATE TRIGGER clear_deleted_list_item AFTER UPDATE ON replica.%I FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL) EXECUTE FUNCTION replica.clear_list_item()', target);
 END LOOP;
END $$;

-- Triggers: a parent that is deleted deletes its child rows (parent, trigger, child, link column).
DO $$
DECLARE v record;
BEGIN
 FOR v IN SELECT * FROM (VALUES
  ('bank_statements', 'mark_movements_deleted', 'bank_statement_movements', 'bank_statement_id'),
  ('cash_entries', 'mark_attachments_deleted', 'cash_entry_attachments', 'cash_entry_id'),
  ('crm_subjects', 'mark_actions_deleted', 'crm_actions', 'crm_subject_id'),
  ('crm_subjects', 'mark_annotations_deleted', 'crm_annotations', 'crm_subject_id'),
  ('orders', 'mark_order_installments_deleted', 'order_installments', 'order_id'),
  ('orders', 'mark_order_integrated_payments_deleted', 'order_integrated_payments', 'order_id'),
  ('payment_channels', 'mark_payment_channel_form_codes_deleted', 'payment_channel_form_codes', 'payment_channel_id'),
  ('picking_orders', 'mark_picking_order_items_deleted', 'picking_order_items', 'picking_order_id'),
  ('price_lists', 'mark_price_list_exceptions_deleted', 'price_list_exceptions', 'price_list_id'),
  ('products', 'mark_attachments_deleted', 'product_attachments', 'product_id'),
  ('products', 'mark_change_logs_deleted', 'product_change_logs', 'product_id'),
  ('products', 'mark_costs_deleted', 'product_costs', 'product_id'),
  ('products', 'mark_kit_items_deleted', 'product_kit_items', 'parent_product_id'),
  ('products', 'mark_manufacturing_items_deleted', 'product_manufacturing_items', 'parent_product_id'),
  ('products', 'mark_product_manufacturing_stages_deleted', 'product_manufacturing_stages', 'product_id'),
  ('products', 'mark_product_suppliers_deleted', 'product_suppliers', 'product_id'),
  ('products', 'mark_product_tags_deleted', 'product_tags', 'product_id'),
  ('purchase_orders', 'mark_purchase_order_installments_deleted', 'purchase_order_installments', 'purchase_order_id'),
  ('purchase_orders', 'mark_purchase_order_items_deleted', 'purchase_order_items', 'purchase_order_id'),
  ('quote_templates', 'mark_quote_template_items_deleted', 'quote_template_items', 'quote_template_id'),
  ('quotes', 'mark_quote_items_deleted', 'quote_items', 'quote_id'),
  ('shipments', 'mark_packages_deleted', 'shipment_packages', 'shipment_id'),
  ('stock_items', 'mark_deposits_deleted', 'stock_item_deposits', 'stock_item_id'),
  ('stock_items', 'mark_movement_logs_deleted', 'stock_movement_logs', 'stock_item_id')
 ) AS t(parent, name, child, link) LOOP
  EXECUTE format('CREATE TRIGGER %I AFTER UPDATE OF deleted_at ON replica.%I FOR EACH ROW
   WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
   EXECUTE FUNCTION replica.mark_children_deleted(%L, %L)', v.name, v.parent, v.child, v.link);
 END LOOP;
END $$;

CREATE TRIGGER tombstone_invoice_children AFTER UPDATE OF deleted_at ON replica.invoices
    FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL) EXECUTE FUNCTION replica.tombstone_invoice_children();

-- Triggers: a parent that drops its markers deletes the marker rows (parent, marker table, link column).
DO $$
DECLARE v record;
BEGIN
 FOR v IN SELECT * FROM (VALUES
  ('cash_entries', 'cash_entry_markers', 'cash_entry_id'),
  ('crm_subjects', 'crm_subject_markers', 'crm_subject_id'),
  ('invoices', 'invoice_markers', 'invoice_id'),
  ('orders', 'order_markers', 'order_id'),
  ('payables', 'payable_markers', 'payable_id'),
  ('purchase_orders', 'purchase_order_markers', 'purchase_order_id'),
  ('quotes', 'quote_markers', 'quote_id'),
  ('receivables', 'receivable_markers', 'receivable_id'),
  ('service_orders', 'service_order_markers', 'service_order_id')
 ) AS t(parent, child, link) LOOP
  EXECUTE format('CREATE TRIGGER invalidate_markers BEFORE UPDATE OF markers_present, deleted_at ON replica.%I FOR EACH ROW
   WHEN (OLD.markers_present AND (NOT NEW.markers_present OR NEW.deleted_at IS NOT NULL))
   EXECUTE FUNCTION replica.invalidate_marker_rows(%L, %L)', v.parent, v.child, v.link);
 END LOOP;
END $$;

-- Triggers: a code that a column receives joins its lookup (table, column, lookup, lookup key).
DO $$
DECLARE v record;
BEGIN
 FOR v IN SELECT * FROM (VALUES
  ('bank_statement_movements', 'status', 'bank_movement_status_codes', 'code'),
  ('bank_statement_movements', 'type', 'cash_entry_type_codes', 'code'),
  ('cash_entries', 'type', 'cash_entry_type_codes', 'code'),
  ('company_details', 'tax_regime', 'tax_regime_codes', 'code'),
  ('contact_types', 'contact_profile', 'contact_profile_codes', 'code'),
  ('contacts', 'crm_status', 'crm_status_codes', 'code'),
  ('contacts', 'marital_status', 'marital_status_codes', 'code'),
  ('contacts', 'person_type', 'person_type_codes', 'code'),
  ('contacts', 'sex', 'sex_codes', 'code'),
  ('contacts', 'status', 'contact_status_codes', 'code'),
  ('contacts', 'tax_regime', 'tax_regime_codes', 'code'),
  ('crm_actions', 'date_type', 'crm_action_date_type_codes', 'code'),
  ('crm_subjects', 'next_action_type', 'crm_action_date_type_codes', 'code'),
  ('financial_accounts', 'status', 'financial_account_status_codes', 'code'),
  ('freight_methods', 'delivery_type', 'freight_delivery_type_codes', 'code'),
  ('invoice_items', 'type', 'item_type_codes', 'code'),
  ('invoices', 'customer_person_type', 'person_type_codes', 'code'),
  ('invoices', 'freight_payer', 'freight_payer_codes', 'code'),
  ('invoices', 'origin_type', 'invoice_origin_type_codes', 'code'),
  ('invoices', 'purpose', 'invoice_purpose_codes', 'code'),
  ('invoices', 'status', 'invoice_status_codes', 'code'),
  ('invoices', 'tax_regime', 'tax_regime_codes', 'code'),
  ('invoices', 'type', 'invoice_type_codes', 'code'),
  ('orders', 'freight_payer', 'freight_payer_codes', 'code'),
  ('orders', 'origin', 'order_origin_codes', 'code'),
  ('orders', 'status', 'order_status_codes', 'code'),
  ('payables', 'payment_form_code', 'payment_form_codes', 'code'),
  ('payables', 'status', 'financial_document_status_codes', 'code'),
  ('payment_channel_form_codes', 'form_code', 'payment_form_codes', 'code'),
  ('payment_channels', 'bank_code', 'payment_channel_bank_codes', 'code'),
  ('payment_channels', 'gateway_code', 'payment_channel_gateway_codes', 'code'),
  ('payment_channels', 'status', 'payment_channel_status_codes', 'code'),
  ('payment_channels', 'type', 'payment_channel_type_codes', 'code'),
  ('payment_forms', 'payment_form_code', 'payment_form_codes', 'code'),
  ('payment_forms', 'status', 'form_status_codes', 'code'),
  ('picking_orders', 'checkout_status', 'picking_checkout_status_codes', 'code'),
  ('picking_orders', 'status', 'picking_status_codes', 'code'),
  ('products', 'status', 'product_status_codes', 'code'),
  ('products', 'type', 'product_type_codes', 'code'),
  ('purchase_order_installments', 'payment_instrument', 'payment_instrument_codes', 'slug'),
  ('purchase_orders', 'freight_payer', 'freight_payer_codes', 'code'),
  ('purchase_orders', 'status', 'purchase_order_status_codes', 'code'),
  ('quote_templates', 'status', 'quote_status_codes', 'code'),
  ('quotes', 'status', 'quote_status_codes', 'code'),
  ('receivables', 'status', 'financial_document_status_codes', 'code'),
  ('sellers', 'status', 'contact_status_codes', 'code'),
  ('service_orders', 'status', 'service_order_status_codes', 'code'),
  ('services', 'status', 'service_status_codes', 'code'),
  ('shipment_packages', 'packaging_type', 'packaging_type_codes', 'code'),
  ('shipping_methods', 'status', 'form_status_codes', 'code'),
  ('shipping_methods', 'type', 'shipping_method_type_codes', 'code'),
  ('stock_movement_logs', 'type', 'stock_movement_type_codes', 'code'),
  ('users', 'type', 'user_type_codes', 'code')
 ) AS t(target, col, lookup, key) LOOP
  EXECUTE format('CREATE TRIGGER %I BEFORE INSERT OR UPDATE OF %I ON replica.%I FOR EACH ROW WHEN (%s) EXECUTE FUNCTION replica.record_code(%L, %L, %L)',
   'record_code_' || v.col, v.col, v.target,
   CASE v.key WHEN 'slug' THEN format('starts_with(NEW.%I, ''unknown_'')', v.col) ELSE format('NEW.%I IS NOT NULL', v.col) END,
   v.col, v.lookup, v.key);
 END LOOP;
END $$;

-- The change triggers follow the column grants, so they come last.
SELECT replica.refresh_change_triggers();
