ALTER TABLE replica.contato
 ADD COLUMN situacao text GENERATED ALWAYS AS (CASE WHEN detail_loaded THEN raw->>'situacao' END) STORED,
 ADD COLUMN tipo_pessoa text GENERATED ALWAYS AS (CASE WHEN detail_loaded THEN raw->>'tipoPessoa' END) STORED;
GRANT SELECT (situacao, tipo_pessoa) ON replica.contato TO gateway_replica_reader;

ALTER TABLE replica.produto
 ADD COLUMN situacao text GENERATED ALWAYS AS (CASE WHEN detail_loaded THEN raw->>'situacao' END) STORED,
 ADD COLUMN tipo text GENERATED ALWAYS AS (CASE WHEN detail_loaded THEN raw->>'tipo' END) STORED,
 ADD COLUMN preco text GENERATED ALWAYS AS (CASE WHEN detail_loaded THEN raw#>>'{precos,preco}' END) STORED;
GRANT SELECT (situacao, tipo, preco) ON replica.produto TO gateway_replica_reader;

CREATE FUNCTION replica.read_coverage(selected_account uuid, selected_resource text)
RETURNS TABLE (initial_load_done boolean, last_sync timestamptz, lag_seconds bigint, sync_failed boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
 SELECT coverage.initial_load_done, coverage.last_sync,
  EXTRACT(EPOCH FROM coverage.lag + GREATEST(statement_timestamp()-coverage.last_sync, interval '0'))::bigint,
  COALESCE(coverage.last_error <> '', false)
 FROM public.replica_coverage coverage
 WHERE coverage.account_id = selected_account AND coverage.resource = selected_resource
  AND replica.allowed_account(selected_account)
$$;
REVOKE ALL ON FUNCTION replica.read_coverage(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_coverage(uuid, text) TO gateway_replica_reader;
