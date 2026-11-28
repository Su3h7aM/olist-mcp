DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY['contato','produto'] LOOP
  EXECUTE format('ALTER TABLE replica.%I
   ADD COLUMN list_item jsonb,
   ADD COLUMN list_revision bigint,
   ADD COLUMN list_position bigint,
   ADD COLUMN scan_revision bigint,
   ADD COLUMN missed_scans smallint NOT NULL DEFAULT 0,
   ADD COLUMN detail jsonb,
   ADD COLUMN detail_pending boolean NOT NULL DEFAULT false', resource);
  EXECUTE format('UPDATE replica.%I SET detail=raw WHERE detail_loaded AND deleted_at IS NULL', resource);
  EXECUTE format('GRANT SELECT (list_item,list_position,scan_revision,missed_scans,detail,detail_pending) ON replica.%I TO gateway_replica_reader', resource);
  EXECUTE format('CREATE INDEX ON replica.%I (account_id,scan_revision,list_position) WHERE deleted_at IS NULL', resource);
  EXECUTE format('CREATE INDEX ON replica.%I (account_id) WHERE detail_pending AND deleted_at IS NULL', resource);
  EXECUTE format('CREATE TABLE replica.%I (account_id uuid PRIMARY KEY REFERENCES accounts(id), revision bigint NOT NULL, ready boolean NOT NULL DEFAULT false)', resource || '_scan');
  PERFORM replica.protect_table(format('replica.%I', resource || '_scan')::regclass);
 END LOOP;
END $$;
