DROP FUNCTION replica.read_coverage(uuid, text);

CREATE FUNCTION replica.read_coverage(selected_account uuid, selected_resource text)
RETURNS TABLE (initial_load_done boolean, last_sync timestamptz, lag interval, sync_failed boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
 SELECT coverage.initial_load_done, coverage.last_sync, coverage.lag,
  COALESCE(coverage.last_error <> '', false)
 FROM public.replica_coverage coverage
 WHERE coverage.account_id = selected_account AND coverage.resource = selected_resource
  AND replica.allowed_account(selected_account)
$$;
REVOKE ALL ON FUNCTION replica.read_coverage(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_coverage(uuid, text) TO gateway_replica_reader;
