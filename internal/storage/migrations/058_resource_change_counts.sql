CREATE TABLE replica.change_count (
 account_id uuid NOT NULL REFERENCES public.accounts(id) ON DELETE CASCADE,
 table_name text NOT NULL,
 change_count bigint NOT NULL,
 change_transaction xid8 NOT NULL,
 PRIMARY KEY (account_id, table_name)
);

ALTER TABLE replica.change_count ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON replica.change_count FOR SELECT TO gateway_replica_reader
 USING (replica.allowed_account(account_id));
GRANT SELECT (account_id, table_name, change_count) ON replica.change_count TO gateway_replica_reader;

CREATE FUNCTION replica.count_table_change(account uuid, target text) RETURNS void
LANGUAGE sql SET search_path = pg_catalog, pg_temp AS $$
 INSERT INTO replica.change_count AS c (account_id, table_name, change_count, change_transaction)
 SELECT id, target, 1, pg_current_xact_id() FROM public.accounts WHERE id=account
 ON CONFLICT (account_id, table_name) DO UPDATE SET change_count=c.change_count+1, change_transaction=excluded.change_transaction
 WHERE c.change_transaction IS DISTINCT FROM excluded.change_transaction
$$;

CREATE FUNCTION replica.track_table_change() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
 IF TG_OP = 'DELETE' THEN
  PERFORM replica.count_table_change(OLD.account_id,TG_TABLE_NAME);
 ELSE
  PERFORM replica.count_table_change(NEW.account_id,TG_TABLE_NAME);
 END IF;
 RETURN NULL;
END $$;

-- A running sweep and newer positive observations can extend the published list.
CREATE FUNCTION replica.list_membership(scan_revision bigint, list_revision bigint, published_revision bigint)
RETURNS boolean LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN scan_revision >= published_revision OR list_revision > published_revision;

-- A new revision on identical data can admit a row to the last published list.
CREATE FUNCTION replica.track_list_membership() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
 IF EXISTS (SELECT FROM public.replica_coverage c
  WHERE c.account_id=NEW.account_id AND c.resource=TG_TABLE_NAME AND c.list_revision IS NOT NULL
   AND COALESCE(replica.list_membership(OLD.scan_revision,OLD.list_revision,c.list_revision),false)
       IS DISTINCT FROM
       COALESCE(replica.list_membership(NEW.scan_revision,NEW.list_revision,c.list_revision),false)) THEN
  PERFORM replica.count_table_change(NEW.account_id,TG_TABLE_NAME);
 END IF;
 RETURN NULL;
END $$;

CREATE FUNCTION replica.count_window_membership() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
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

CREATE TRIGGER count_window_membership AFTER INSERT OR DELETE ON public.replica_window_members
 FOR EACH ROW EXECUTE FUNCTION replica.count_window_membership();
CREATE TRIGGER count_window_membership_update AFTER UPDATE ON public.replica_window_members
 FOR EACH ROW WHEN ((OLD.misses=0) IS DISTINCT FROM (NEW.misses=0))
 EXECUTE FUNCTION replica.count_window_membership();

-- Compare typed values and FK columns in their native types. Raw payloads and
-- observation revisions or times can change while the read returns the same data.
-- A check becoming present or absent changes whether the data can be read.
DO $$
DECLARE target record;
 update_changes text;
BEGIN
 FOR target IN
  SELECT c.oid, c.oid::regclass AS name FROM pg_class c
  JOIN pg_attribute a ON a.attrelid=c.oid AND a.attname='account_id' AND NOT a.attisdropped
  WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r'
   AND c.oid <> 'replica.change_count'::regclass
   AND has_column_privilege('gateway_replica_reader',c.oid,a.attnum,'SELECT')
 LOOP
  SELECT string_agg(CASE
    WHEN attname='deleted_at' OR right(attname,11)='_checked_at' OR attname='detail'
     THEN format('(OLD.%1$I IS NULL) IS DISTINCT FROM (NEW.%1$I IS NULL)',attname)
    WHEN attname='missed_scans' THEN '(OLD.missed_scans=0) IS DISTINCT FROM (NEW.missed_scans=0)'
    ELSE format('OLD.%1$I IS DISTINCT FROM NEW.%1$I',attname)
   END, ' OR ' ORDER BY attnum)
  INTO update_changes
  FROM pg_attribute
  WHERE attrelid=target.oid AND attnum>0 AND NOT attisdropped
   AND attname NOT IN ('account_id','revision','synced_at','olist_updated_at','list_position')
   AND right(attname,9)<>'_revision'
   AND (atttypid <> 'jsonb'::regtype OR attname='detail');

  EXECUTE format('CREATE TRIGGER track_table_change AFTER INSERT OR DELETE ON %s
   FOR EACH ROW EXECUTE FUNCTION replica.track_table_change()', target.name);
  EXECUTE format('CREATE TRIGGER track_value_change AFTER UPDATE ON %s
   FOR EACH ROW WHEN (%s) EXECUTE FUNCTION replica.track_table_change()', target.name, update_changes);
  IF (SELECT count(*)=2 FROM pg_attribute WHERE attrelid=target.oid AND NOT attisdropped
      AND attname IN ('scan_revision','list_revision')) THEN
   EXECUTE format('CREATE TRIGGER track_list_membership AFTER UPDATE ON %s
    FOR EACH ROW WHEN ((OLD.scan_revision,OLD.list_revision) IS DISTINCT FROM (NEW.scan_revision,NEW.list_revision))
    EXECUTE FUNCTION replica.track_list_membership()', target.name);
  END IF;
 END LOOP;
END $$;
