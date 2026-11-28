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

CREATE TABLE replica_coverage (
 account_id uuid NOT NULL REFERENCES accounts(id),
 resource text NOT NULL CHECK (resource <> ''),
 initial_load_done boolean NOT NULL DEFAULT false,
 last_sync timestamptz,
 lag interval CHECK (lag >= interval '0'),
 last_error text,
 PRIMARY KEY (account_id, resource)
);

CREATE FUNCTION replica.allowed_account(account uuid) RETURNS boolean
LANGUAGE sql STABLE PARALLEL SAFE
RETURN account = ANY (COALESCE(NULLIF(current_setting('gateway.account_ids', true), '')::uuid[], ARRAY[]::uuid[]));
GRANT EXECUTE ON FUNCTION replica.allowed_account(uuid) TO gateway_replica_reader;

CREATE FUNCTION replica.keep_account() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'replica account cannot change' USING ERRCODE = '23514';
END $$;

-- Apply this to each table after its columns exist. Raw responses are not queryable.
CREATE FUNCTION replica.protect_table(target regclass) RETURNS void
LANGUAGE plpgsql AS $$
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

CREATE FUNCTION replica.check_same_account() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE reference_id bigint; reference_account uuid;
BEGIN
 EXECUTE format('SELECT ($1).%I', TG_ARGV[0]) INTO reference_id USING NEW;
 IF reference_id IS NULL THEN RETURN NEW; END IF;
 EXECUTE format('SELECT account_id FROM replica.%I WHERE id = $1 FOR KEY SHARE', TG_ARGV[1])
 INTO reference_account USING reference_id;
 IF reference_account IS NULL THEN
  RAISE EXCEPTION 'replica reference does not exist' USING ERRCODE = '23503';
 END IF;
 IF reference_account IS DISTINCT FROM NEW.account_id THEN
  RAISE EXCEPTION 'cross-account reference' USING ERRCODE = '23514';
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION replica.protect_reference(target regclass, column_name name) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE referenced_name name;
BEGIN
 SELECT parent.relname INTO STRICT referenced_name
 FROM pg_constraint fk
 JOIN pg_class child ON child.oid = fk.conrelid AND child.relnamespace = 'replica'::regnamespace
 JOIN pg_class parent ON parent.oid = fk.confrelid AND parent.relnamespace = child.relnamespace
 JOIN pg_attribute source ON source.attrelid = child.oid AND source.attname = column_name
 JOIN pg_attribute destination ON destination.attrelid = parent.oid AND destination.attname = 'id'
 WHERE fk.contype = 'f' AND NOT fk.condeferrable AND child.oid = target
  AND fk.conkey = ARRAY[source.attnum] AND fk.confkey = ARRAY[destination.attnum];
 EXECUTE format('CREATE TRIGGER %I BEFORE INSERT OR UPDATE ON %s FOR EACH ROW EXECUTE FUNCTION replica.check_same_account(%L, %L)',
                 'same_account_' || column_name, target, column_name, referenced_name);
END $$;

-- Reserve a revision before fetching a record, or at confirmation of an upstream write.
CREATE SEQUENCE replica.observation_revision;

CREATE FUNCTION replica.observation_is_current(current_revision bigint, observed_revision bigint,
 current_updated_at timestamptz, observed_updated_at timestamptz) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN observed_revision > current_revision
 AND (current_updated_at IS NULL OR observed_updated_at IS NULL OR observed_updated_at >= current_updated_at);

REVOKE EXECUTE ON FUNCTION replica.keep_account(), replica.check_same_account(), replica.protect_table(regclass),
 replica.protect_reference(regclass, name), replica.observation_is_current(bigint, bigint, timestamptz, timestamptz) FROM PUBLIC;
