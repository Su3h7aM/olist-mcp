CREATE VIEW replica.list_source (table_name) AS
 VALUES ('orders'::text), ('contacts'), ('products'), ('payables'), ('receivables');

ALTER TABLE public.replica_coverage
 ADD COLUMN list_order text NOT NULL DEFAULT 'unknown' CHECK (list_order IN ('unknown','id_asc','id_desc')),
 ADD COLUMN pending_list_writes jsonb NOT NULL DEFAULT '{}';

CREATE TABLE replica.list_items (
 account_id uuid NOT NULL REFERENCES public.accounts(id) ON DELETE CASCADE,
 table_name text NOT NULL,
 olist_id bigint NOT NULL,
 list_item jsonb NOT NULL,
 list_revision bigint NOT NULL,
 list_position bigint,
 PRIMARY KEY (account_id, table_name, olist_id)
);
CREATE INDEX list_items_account_table_position_idx ON replica.list_items
 (account_id, table_name, list_position, olist_id);
SELECT replica.protect_table('replica.list_items');

CREATE FUNCTION replica.track_list_item() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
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

CREATE FUNCTION replica.clear_list_item() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
 DELETE FROM replica.list_items WHERE account_id=OLD.account_id AND table_name=TG_TABLE_NAME AND olist_id=OLD.olist_id;
 RETURN NULL;
END $$;

UPDATE public.replica_coverage SET list_observed_at=GREATEST(last_sync,list_observed_at);
ALTER TABLE public.replica_coverage DROP COLUMN last_sync;

DO $$
DECLARE scan_table record;
BEGIN
 FOR scan_table IN
  SELECT c.oid::regclass AS name, left(c.relname,-5) AS resource
  FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid AND a.attname='ready' AND NOT a.attisdropped
  WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r' AND right(c.relname,5)='_scan'
 LOOP
  EXECUTE format('UPDATE public.replica_coverage c SET list_revision=s.revision FROM %s s
   WHERE c.account_id=s.account_id AND c.resource=$1 AND c.list_revision IS NULL AND s.ready AND c.list_observed_at IS NOT NULL', scan_table.name)
  USING scan_table.resource;
  IF EXISTS (SELECT FROM replica.list_source WHERE table_name=scan_table.resource) THEN
   -- A partial sweep may already have overwritten the old positions.
   EXECUTE format('UPDATE public.replica_coverage c SET list_revision=NULL,list_observed_at=NULL
    WHERE c.resource=$1 AND EXISTS (SELECT FROM replica.%I p WHERE p.account_id=c.account_id AND p.scan_revision>c.list_revision)', scan_table.resource)
   USING scan_table.resource;
   EXECUTE format('INSERT INTO replica.list_items (account_id,table_name,olist_id,list_item,list_revision,list_position)
    SELECT p.account_id,$1,p.olist_id,p.list_item,COALESCE(p.list_revision,c.list_revision),
     CASE WHEN p.scan_revision=c.list_revision THEN p.list_position END
    FROM replica.%I p JOIN public.replica_coverage c ON c.account_id=p.account_id AND c.resource=$1
    WHERE (p.scan_revision=c.list_revision OR p.list_revision>c.list_revision)
     AND p.list_item IS NOT NULL AND p.deleted_at IS NULL', scan_table.resource)
   USING scan_table.resource;
   EXECUTE format('CREATE TRIGGER clear_list_item AFTER DELETE ON replica.%I
    FOR EACH ROW EXECUTE FUNCTION replica.clear_list_item()', scan_table.resource);
   EXECUTE format('CREATE TRIGGER clear_deleted_list_item AFTER UPDATE ON replica.%I
    FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
    EXECUTE FUNCTION replica.clear_list_item()', scan_table.resource);
  END IF;
  EXECUTE format('DROP TRIGGER IF EXISTS track_value_change ON %s', scan_table.name);
  EXECUTE format('DROP TRIGGER IF EXISTS track_table_change ON %s', scan_table.name);
  EXECUTE format('DELETE FROM %s s WHERE NOT EXISTS (SELECT FROM public.jobs j
   WHERE j.account_id=s.account_id AND j.kind=$1 AND j.idempotency_key=j.kind AND j.checkpoint->>''Sweep''=s.revision::text
    AND j.checkpoint->>''Stage'' IN (''list'',''children''))', scan_table.name) USING 'sync-' || scan_table.resource;
  EXECUTE format('ALTER TABLE %s DROP COLUMN ready', scan_table.name);
 END LOOP;
END $$;

CREATE FUNCTION replica.list_observation_order(selected_account uuid, selected_resource text) RETURNS text
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
 SELECT CASE WHEN bool_and(prior < olist_id) THEN 'id_asc'
             WHEN bool_and(prior > olist_id) THEN 'id_desc'
             ELSE 'unknown' END
 FROM (SELECT olist_id, lag(olist_id) OVER (ORDER BY list_position,olist_id) AS prior
       FROM replica.list_items WHERE account_id=selected_account AND table_name=selected_resource
        AND list_position IS NOT NULL) positions
$$;

UPDATE public.replica_coverage c SET list_order=replica.list_observation_order(c.account_id,c.resource)
 FROM replica.list_source m WHERE c.resource=m.table_name AND c.list_revision IS NOT NULL;

-- Keep existing order write fences across the upgrade.
UPDATE public.replica_coverage c SET pending_list_writes=w.pending
 FROM (SELECT o.account_id,jsonb_object_agg(o.olist_id,o.write_revision) AS pending
       FROM replica.orders o LEFT JOIN replica.list_items l
        ON l.account_id=o.account_id AND l.table_name='orders' AND l.olist_id=o.olist_id
       WHERE o.write_revision>COALESCE(l.list_revision,0) AND o.deleted_at IS NULL GROUP BY o.account_id) w
 WHERE c.account_id=w.account_id AND c.resource='orders';

CREATE FUNCTION replica.read_list_coverage(selected_account uuid, selected_resource text)
RETURNS TABLE (list_observed_at timestamptz, list_order text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
 SELECT c.list_observed_at,c.list_order FROM public.replica_coverage c
 JOIN replica.list_source m ON m.table_name=c.resource
 WHERE c.account_id=selected_account AND c.resource=selected_resource AND c.list_revision IS NOT NULL
  AND replica.allowed_account(selected_account) AND c.pending_list_writes='{}'
  AND (c.list_order<>'unknown' OR NOT EXISTS (SELECT FROM replica.list_items l
   WHERE l.account_id=selected_account AND l.table_name=selected_resource AND l.list_position IS NULL))
$$;
REVOKE ALL ON FUNCTION replica.read_list_coverage(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_list_coverage(uuid, text) TO gateway_replica_reader;

-- Scan cursors are private progress. List summaries count under their resource.
CREATE VIEW replica.change_trigger_conditions AS
 SELECT c.oid AS table_id, a.attname AS value_name, a.attnum AS value_number
 FROM pg_class c
 JOIN pg_attribute account ON account.attrelid=c.oid AND account.attname='account_id' AND NOT account.attisdropped
 LEFT JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
  AND a.attname NOT IN ('account_id','revision','synced_at','olist_updated_at') AND right(a.attname,9)<>'_revision'
  AND (CASE WHEN c.oid='replica.list_items'::regclass THEN true
       ELSE a.attname<>'list_position' AND (a.atttypid<>'jsonb'::regtype OR a.attname='detail') END)
 WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r'
  AND c.oid<>'replica.change_count'::regclass AND right(c.relname,5)<>'_scan'
  AND has_column_privilege('gateway_replica_reader',c.oid,account.attnum,'SELECT');

CREATE OR REPLACE FUNCTION replica.refresh_change_triggers() RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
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
END $$;
SELECT replica.refresh_change_triggers();

DROP FUNCTION replica.track_list_membership() CASCADE;
DROP FUNCTION replica.list_membership(bigint,bigint,bigint);
