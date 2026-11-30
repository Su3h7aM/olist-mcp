CREATE TABLE replica_window_coverage (
 account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
 resource text NOT NULL,
 date_field text NOT NULL,
 window_start date NOT NULL,
 window_end date NOT NULL,
 list_key text NOT NULL,
 generation bigint,
 observed_at timestamptz,
 completed_at timestamptz,
 duration interval CHECK (duration >= interval '0'),
 invalidated_revision bigint NOT NULL DEFAULT 0,
 requested_at timestamptz,
 next_run_at timestamptz NOT NULL DEFAULT '-infinity',
 unstable_runs integer NOT NULL DEFAULT 0,
 split boolean NOT NULL DEFAULT false,
 PRIMARY KEY (account_id,resource,date_field,window_start,window_end),
 CHECK (window_end = window_start + 1 OR
        (extract(day FROM window_start) = 1 AND window_end = (window_start + interval '1 month')::date))
);

CREATE TABLE replica_window_members (
 account_id uuid NOT NULL,
 resource text NOT NULL,
 date_field text NOT NULL,
 window_start date NOT NULL,
 window_end date NOT NULL,
 olist_id bigint NOT NULL,
 list_date date NOT NULL CHECK (list_date >= window_start AND list_date < window_end),
 position bigint,
 misses smallint NOT NULL DEFAULT 0 CHECK (misses BETWEEN 0 AND 2),
 PRIMARY KEY (account_id,resource,date_field,window_start,window_end,olist_id),
 FOREIGN KEY (account_id,resource,date_field,window_start,window_end)
  REFERENCES replica_window_coverage ON DELETE CASCADE
);

ALTER TABLE replica_window_members ENABLE ROW LEVEL SECURITY;
CREATE POLICY account_isolation ON replica_window_members FOR SELECT TO gateway_replica_reader
 USING (replica.allowed_account(account_id));
GRANT SELECT ON replica_window_members TO gateway_replica_reader;

CREATE TABLE replica_window_seen (
 account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
 run_revision bigint NOT NULL,
 partition_index integer NOT NULL,
 olist_id bigint NOT NULL,
 list_date date NOT NULL,
 position bigint NOT NULL,
 PRIMARY KEY (run_revision,partition_index,olist_id)
);

CREATE INDEX ON replica_window_seen (run_revision,olist_id);

CREATE TABLE replica_window_write_fences (
 account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
 resource text NOT NULL,
 olist_id bigint NOT NULL,
 revision bigint NOT NULL,
 PRIMARY KEY (account_id,resource,olist_id)
);

CREATE FUNCTION replica.fence_window_write(account uuid, target text, upstream_id bigint, observed_revision bigint)
RETURNS void LANGUAGE plpgsql SET search_path = pg_catalog, public, pg_temp AS $$
BEGIN
 INSERT INTO replica_window_write_fences AS f VALUES (account,target,upstream_id,observed_revision)
 ON CONFLICT (account_id,resource,olist_id) DO UPDATE SET revision=greatest(f.revision,excluded.revision);
 UPDATE replica_window_coverage SET generation=NULL, invalidated_revision=nextval('replica.observation_revision')
 WHERE account_id=account AND resource=target;
END $$;

-- All ingestion paths already hold the account replica lock. Keep the date
-- scope and the old proof in agreement when any of these paths changes a row.
CREATE FUNCTION replica.track_window_membership() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
 old_row jsonb;
 new_row jsonb;
 axis record;
 old_list date;
 new_list date;
 old_date date;
 new_date date;
 write_changed boolean;
 list_changed boolean;
 detail_changed boolean;
BEGIN
 IF TG_OP = 'UPDATE' THEN
  IF (OLD.list_revision, OLD.revision, OLD.deleted_at) IS NOT DISTINCT FROM
     (NEW.list_revision, NEW.revision, NEW.deleted_at) AND TG_NARGS = 0 THEN RETURN NEW; END IF;
  old_row := to_jsonb(OLD);
 END IF;
 new_row := to_jsonb(NEW);
 write_changed := COALESCE((new_row->>'write_revision')::bigint,0) > COALESCE((old_row->>'write_revision')::bigint,0);
 list_changed := (old_row->>'list_revision') IS DISTINCT FROM (new_row->>'list_revision');
 detail_changed := (old_row->>'revision') IS DISTINCT FROM (new_row->>'revision');
 IF write_changed THEN
  PERFORM replica.fence_window_write(NEW.account_id,TG_TABLE_NAME,NEW.olist_id,(new_row->>'write_revision')::bigint);
  RETURN NEW;
 END IF;
 IF list_changed OR detail_changed OR NEW.deleted_at IS NOT NULL THEN
  DELETE FROM replica_window_write_fences WHERE account_id=NEW.account_id AND resource=TG_TABLE_NAME
   AND olist_id=NEW.olist_id AND (COALESCE(NEW.list_revision,0) >= revision OR
    ((NEW.deleted_at IS NOT NULL OR new_row->>'detail_checked_at' IS NOT NULL) AND NEW.revision >= revision));
 END IF;
 FOR axis IN SELECT DISTINCT date_field,list_key FROM replica_window_coverage
             WHERE account_id=NEW.account_id AND resource=TG_TABLE_NAME LOOP
  old_list := replica.order_date(old_row->'list_item'->>axis.list_key);
  new_list := replica.order_date(new_row->'list_item'->>axis.list_key);
  old_date := (old_row->>axis.date_field)::date;
  new_date := (new_row->>axis.date_field)::date;
  IF (old_list IS NOT NULL AND old_list IS DISTINCT FROM new_list)
     OR (new_list IS DISTINCT FROM new_date AND (list_changed OR old_date IS DISTINCT FROM new_date)) THEN
   UPDATE replica_window_coverage SET generation=NULL, invalidated_revision=nextval('replica.observation_revision')
   WHERE account_id=NEW.account_id AND resource=TG_TABLE_NAME AND date_field=axis.date_field
     AND daterange(window_start,window_end,'[)') @> ANY (ARRAY[old_list,new_list,old_date,new_date]);
  END IF;
  IF NEW.deleted_at IS NOT NULL OR new_list IS DISTINCT FROM new_date OR old_list IS DISTINCT FROM new_list THEN
   DELETE FROM replica_window_members
   WHERE account_id=NEW.account_id AND resource=TG_TABLE_NAME AND date_field=axis.date_field AND olist_id=NEW.olist_id
     AND (NEW.deleted_at IS NOT NULL OR list_date IS DISTINCT FROM new_list OR new_list IS DISTINCT FROM new_date)
     AND window_start <= old_list AND window_end > old_list;
  END IF;
  IF NEW.deleted_at IS NULL AND new_list=new_date
     AND (list_changed OR detail_changed OR old_date IS DISTINCT FROM new_date OR OLD.deleted_at IS NOT NULL) THEN
   INSERT INTO replica_window_members (account_id,resource,date_field,window_start,window_end,olist_id,list_date)
   SELECT account_id,resource,date_field,window_start,window_end,NEW.olist_id,new_list
   FROM replica_window_coverage WHERE account_id=NEW.account_id AND resource=TG_TABLE_NAME
    AND date_field=axis.date_field AND window_start<=new_list AND window_end>new_list AND NOT split
   ON CONFLICT (account_id,resource,date_field,window_start,window_end,olist_id) DO UPDATE
    SET list_date=excluded.list_date, misses=0;
  END IF;
 END LOOP;
 RETURN NEW;
END $$;

DO $$
DECLARE target text;
BEGIN
 FOREACH target IN ARRAY ARRAY['orders','receivables','payables','invoices','cash_entries','quotes','purchase_orders','service_orders'] LOOP
  -- Orders also fence successful writes before their read-back.
  EXECUTE format('CREATE TRIGGER track_window_membership AFTER INSERT OR UPDATE ON replica.%I
   FOR EACH ROW EXECUTE FUNCTION replica.track_window_membership(%s)', target,
   CASE WHEN target = 'orders' THEN '''write_revision''' ELSE '' END);
 END LOOP;
END $$;
