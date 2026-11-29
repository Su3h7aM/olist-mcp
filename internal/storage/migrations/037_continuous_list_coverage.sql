ALTER TABLE public.replica_coverage ADD COLUMN list_revision bigint;

-- A ready scan identifies the last complete list at upgrade time.
DO $$
DECLARE scan_table record;
BEGIN
 FOR scan_table IN
  SELECT c.oid::regclass AS name, left(c.relname, -5) AS resource
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'replica' AND c.relkind = 'r' AND right(c.relname, 5) = '_scan'
 LOOP
  EXECUTE format('UPDATE public.replica_coverage coverage SET list_revision = scan.revision
   FROM %s scan WHERE scan.account_id = coverage.account_id AND coverage.resource = $1 AND scan.ready', scan_table.name)
  USING scan_table.resource;
  EXECUTE format('GRANT SELECT (list_revision) ON replica.%I TO gateway_replica_reader', scan_table.resource);
 END LOOP;
END $$;

DROP FUNCTION replica.read_coverage(uuid, text);

CREATE FUNCTION replica.read_coverage(selected_account uuid, selected_resource text)
RETURNS TABLE (list_observed_at timestamptz, list_revision bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
 SELECT coverage.list_observed_at, coverage.list_revision
 FROM public.replica_coverage coverage
 WHERE coverage.account_id = selected_account AND coverage.resource = selected_resource
  AND replica.allowed_account(selected_account)
$$;
REVOKE ALL ON FUNCTION replica.read_coverage(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_coverage(uuid, text) TO gateway_replica_reader;
