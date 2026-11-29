DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY['sellers', 'deposits'] LOOP
  EXECUTE format('ALTER TABLE replica.%I ADD COLUMN list_item jsonb, ADD COLUMN list_revision bigint,
   ADD COLUMN list_position bigint, ADD COLUMN scan_revision bigint, ADD COLUMN missed_scans smallint NOT NULL DEFAULT 0', resource);
  EXECUTE format('GRANT SELECT (list_revision, list_position, scan_revision, missed_scans) ON replica.%I TO gateway_replica_reader', resource);
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, list_position)', resource);
  EXECUTE format('CREATE TABLE replica.%I (
   account_id uuid PRIMARY KEY REFERENCES accounts(id),
   revision bigint NOT NULL,
   ready boolean NOT NULL DEFAULT false
  )', resource || '_scan');
  PERFORM replica.protect_table(format('replica.%I', resource || '_scan')::regclass);
 END LOOP;
END $$;
