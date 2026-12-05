ALTER TABLE replica.contact_types ADD CONSTRAINT contact_types_account_id_id_key UNIQUE (account_id, id);

ALTER TABLE replica.sellers ADD COLUMN contact_id bigint,
 ADD FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id);
ALTER TABLE replica.crm_annotations ADD COLUMN user_id bigint,
 ADD FOREIGN KEY (account_id, user_id) REFERENCES replica.users (account_id, id);
ALTER TABLE replica.products ADD COLUMN parent_product_id bigint CHECK (parent_product_id <> id),
 ADD FOREIGN KEY (account_id, parent_product_id) REFERENCES replica.products (account_id, id);
CREATE INDEX ON replica.sellers (account_id, contact_id);
CREATE INDEX ON replica.crm_annotations (account_id, user_id);
CREATE INDEX ON replica.products (account_id, parent_product_id);
GRANT SELECT (contact_id) ON replica.sellers TO gateway_replica_reader;
GRANT SELECT (user_id) ON replica.crm_annotations TO gateway_replica_reader;
GRANT SELECT (parent_product_id) ON replica.products TO gateway_replica_reader;

CREATE TABLE replica.contact_type_memberships (
 account_id uuid NOT NULL REFERENCES accounts(id),
 contact_id bigint NOT NULL,
 contact_type_id bigint NOT NULL,
 PRIMARY KEY (account_id, contact_id, contact_type_id),
 FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id),
 FOREIGN KEY (account_id, contact_type_id) REFERENCES replica.contact_types (account_id, id)
);
CREATE INDEX ON replica.contact_type_memberships (account_id, contact_type_id);
SELECT replica.protect_table('replica.contact_type_memberships');
ALTER TABLE replica.contacts ADD COLUMN contact_types_revision bigint, ADD COLUMN contact_types_checked_at timestamptz;
GRANT SELECT (contact_types_revision, contact_types_checked_at) ON replica.contacts TO gateway_replica_reader;

-- Rebuild the value triggers from the current schema after adding reader columns.
CREATE FUNCTION replica.refresh_change_triggers() RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE target record; update_changes text;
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
   END, ' OR ' ORDER BY attnum) INTO update_changes
  FROM pg_attribute WHERE attrelid=target.oid AND attnum>0 AND NOT attisdropped
   AND attname NOT IN ('account_id','revision','synced_at','olist_updated_at','list_position')
   AND right(attname,9)<>'_revision'
   AND (atttypid <> 'jsonb'::regtype OR attname='detail');
  EXECUTE format('DROP TRIGGER IF EXISTS track_table_change ON %s', target.name);
  EXECUTE format('CREATE TRIGGER track_table_change AFTER INSERT OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION replica.track_table_change()', target.name);
  EXECUTE format('DROP TRIGGER IF EXISTS track_value_change ON %s', target.name);
  IF update_changes IS NOT NULL THEN
   EXECUTE format('CREATE TRIGGER track_value_change AFTER UPDATE ON %s FOR EACH ROW WHEN (%s) EXECUTE FUNCTION replica.track_table_change()', target.name, update_changes);
  END IF;
 END LOOP;
END $$;
SELECT replica.refresh_change_triggers();
