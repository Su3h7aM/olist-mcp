CREATE FUNCTION replica.read_window_coverage(selected_account uuid, selected_resource text, selected_field text,
 starts date[], ends date[])
RETURNS TABLE (window_start date, window_end date, generation bigint, observed_at timestamptz, split boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
 SELECT c.window_start,c.window_end,c.generation,c.observed_at,c.split
 FROM public.replica_window_coverage c
 WHERE c.account_id=selected_account AND c.resource=selected_resource AND c.date_field=selected_field
  AND replica.allowed_account(selected_account)
  AND EXISTS (SELECT FROM unnest(starts,ends) AS span(first_day,after_last_day)
              WHERE c.window_start < span.after_last_day AND c.window_end > span.first_day)
$$;
REVOKE ALL ON FUNCTION replica.read_window_coverage(uuid,text,text,date[],date[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_window_coverage(uuid,text,text,date[],date[]) TO gateway_replica_reader;
