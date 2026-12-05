-- Records when each listed row started to wait for its detail, so that the sync
-- status can give the age of the oldest wait. No other column keeps that time:
-- every list pass writes synced_at again. The replica reader gets no grant.
SET LOCAL lock_timeout = '15s';

-- The condition is replica.PendingListDetail, for rows that are not deleted.
CREATE FUNCTION replica.track_pending_detail() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
 IF NEW.deleted_at IS NOT NULL OR NEW.list_item IS NULL OR NOT (NEW.detail IS NULL OR NEW.detail_pending) THEN
  NEW.detail_pending_at := NULL;
 ELSE
  NEW.detail_pending_at := statement_timestamp();
 END IF;
 RETURN NEW;
END $$;
REVOKE EXECUTE ON FUNCTION replica.track_pending_detail() FROM PUBLIC;

DO $$
DECLARE target regclass;
BEGIN
 FOR target IN
  SELECT c.oid::regclass FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid AND NOT a.attisdropped
   AND a.attname IN ('list_item','detail','detail_pending','deleted_at')
  WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r'
  GROUP BY c.oid HAVING count(*)=4
 LOOP
  -- PostgreSQL stores this stable default in metadata without rewriting rows.
  EXECUTE format('ALTER TABLE %s ADD COLUMN detail_pending_at timestamptz DEFAULT now()', target);
  EXECUTE format('ALTER TABLE %s ALTER COLUMN detail_pending_at DROP DEFAULT', target);
  EXECUTE format('CREATE TRIGGER track_pending_detail BEFORE INSERT
   ON %s FOR EACH ROW EXECUTE FUNCTION replica.track_pending_detail()', target);
  EXECUTE format('CREATE TRIGGER track_pending_detail_change BEFORE UPDATE OF list_item,detail,detail_pending,deleted_at
   ON %s FOR EACH ROW WHEN (
    (OLD.deleted_at IS NULL AND OLD.list_item IS NOT NULL AND (OLD.detail IS NULL OR OLD.detail_pending)) IS DISTINCT FROM
    (NEW.deleted_at IS NULL AND NEW.list_item IS NOT NULL AND (NEW.detail IS NULL OR NEW.detail_pending)))
   EXECUTE FUNCTION replica.track_pending_detail()', target);
 END LOOP;
EXCEPTION WHEN lock_not_available THEN
 RAISE EXCEPTION 'pending detail time migration could not acquire a lock within 15 seconds; retry when the system is quiet'
  USING ERRCODE = '55P03';
END $$;

-- The pending time is internal state and does not change the replica value.
CREATE OR REPLACE VIEW replica.change_trigger_conditions AS
 SELECT c.oid AS table_id, a.attname AS value_name, a.attnum AS value_number
 FROM pg_class c
 JOIN pg_attribute account ON account.attrelid=c.oid AND account.attname='account_id' AND NOT account.attisdropped
 LEFT JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
  AND a.attname NOT IN ('account_id','revision','synced_at','olist_updated_at','detail_pending_at') AND right(a.attname,9)<>'_revision'
  AND (CASE WHEN c.oid='replica.list_items'::regclass THEN true
       ELSE a.attname<>'list_position' AND (a.atttypid<>'jsonb'::regtype OR a.attname='detail') END)
 WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r'
  AND c.oid<>'replica.change_count'::regclass AND right(c.relname,5)<>'_scan'
  AND has_column_privilege('gateway_replica_reader',c.oid,account.attnum,'SELECT');

