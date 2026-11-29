ALTER TABLE public.replica_coverage ADD COLUMN list_observed_at timestamptz;

UPDATE public.replica_coverage coverage
 SET list_observed_at = coverage.last_sync - COALESCE(coverage.lag, interval '0');

UPDATE public.replica_coverage coverage
 SET list_observed_at = GREATEST(coverage.list_observed_at, (job.checkpoint->>'Started')::timestamptz)
 FROM public.jobs job
 WHERE job.account_id = coverage.account_id AND job.idempotency_key = job.kind
 AND job.checkpoint->>'Stage' = 'detail'
 AND job.kind = CASE coverage.resource
  WHEN 'pedido' THEN 'sync-orders'
  WHEN 'contato' THEN 'sync-contacts'
  WHEN 'produto' THEN 'sync-products'
  WHEN 'conta_receber' THEN 'sync-receivables'
  WHEN 'conta_pagar' THEN 'sync-payables'
 END;

DROP FUNCTION replica.read_coverage(uuid, text);

CREATE FUNCTION replica.read_coverage(selected_account uuid, selected_resource text)
RETURNS TABLE (list_observed_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
 SELECT coverage.list_observed_at
 FROM public.replica_coverage coverage
 WHERE coverage.account_id = selected_account AND coverage.resource = selected_resource
  AND replica.allowed_account(selected_account)
$$;
REVOKE ALL ON FUNCTION replica.read_coverage(uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_coverage(uuid, text) TO gateway_replica_reader;
