SET LOCAL lock_timeout = '15s';

-- /formas-pagamento and /formas-recebimento do not have to list the same forms.
-- One sweep reads both lists. Each list keeps its own observation, position,
-- publication and freshness.
DO $$
BEGIN
    ALTER TABLE replica.payment_forms ADD COLUMN alternate_list_item jsonb,
        ADD COLUMN alternate_list_revision bigint,
        ADD COLUMN alternate_scan_revision bigint,
        ADD COLUMN alternate_list_position bigint;

    ALTER TABLE replica.list_items ADD COLUMN route text NOT NULL DEFAULT '' CHECK (route IN ('', 'alternate'));
    ALTER TABLE replica.list_items DROP CONSTRAINT list_items_pkey,
        ADD PRIMARY KEY (account_id, table_name, route, olist_id);
    DROP INDEX replica.list_items_account_table_position_idx;
    CREATE INDEX list_items_account_table_position_idx ON replica.list_items
        (account_id, table_name, route, list_position, olist_id);
    GRANT SELECT (route) ON replica.list_items TO gateway_replica_reader;

    -- A sweep in progress read one list only. It starts again.
    DELETE FROM replica.payment_forms_scan;
EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION 'payment form dual route migration could not acquire a lock within 15 seconds; retry when the system is quiet'
        USING ERRCODE = '55P03';
END $$;

CREATE TABLE public.replica_list_routes (
    account_id uuid NOT NULL REFERENCES public.accounts(id) ON DELETE CASCADE,
    resource text NOT NULL CHECK (resource <> ''),
    route text NOT NULL CHECK (route IN ('', 'alternate')),
    list_revision bigint NOT NULL,
    list_observed_at timestamptz NOT NULL,
    list_order text NOT NULL CHECK (list_order IN ('unknown', 'id_asc', 'id_desc')),
    PRIMARY KEY (account_id, resource, route)
);

-- The publication so far came from /formas-recebimento. /formas-pagamento reads
-- through until a list observation publishes it.
INSERT INTO public.replica_list_routes (account_id, resource, route, list_revision, list_observed_at, list_order)
SELECT account_id, resource, '', list_revision, list_observed_at, list_order FROM public.replica_coverage
WHERE resource = 'payment_forms' AND list_revision IS NOT NULL AND list_observed_at IS NOT NULL;

DROP FUNCTION replica.list_observation_order(uuid, text);
CREATE FUNCTION replica.list_observation_order(selected_account uuid, selected_resource text, selected_route text DEFAULT '')
RETURNS text
LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
 SELECT CASE WHEN bool_and(prior < olist_id) THEN 'id_asc'
             WHEN bool_and(prior > olist_id) THEN 'id_desc'
             ELSE 'unknown' END
 FROM (SELECT olist_id, lag(olist_id) OVER (ORDER BY list_position,olist_id) AS prior
       FROM replica.list_items WHERE account_id=selected_account AND table_name=selected_resource
        AND route=selected_route AND list_position IS NOT NULL) positions
$$;

CREATE FUNCTION replica.read_list_route_coverage(selected_account uuid, selected_resource text, selected_route text)
RETURNS TABLE (list_observed_at timestamptz, list_order text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
 SELECT r.list_observed_at,r.list_order FROM public.replica_list_routes r
 WHERE r.account_id=selected_account AND r.resource=selected_resource AND r.route=selected_route
  AND replica.allowed_account(selected_account)
  AND (r.list_order<>'unknown' OR NOT EXISTS (SELECT FROM replica.list_items l
   WHERE l.account_id=selected_account AND l.table_name=selected_resource AND l.route=selected_route
    AND l.list_position IS NULL))
$$;
REVOKE ALL ON FUNCTION replica.read_list_route_coverage(uuid, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION replica.read_list_route_coverage(uuid, text, text) TO gateway_replica_reader;

-- A position of the alternate list is sweep state, as list_position is.
CREATE OR REPLACE VIEW replica.change_trigger_conditions AS
 SELECT c.oid AS table_id, a.attname AS value_name, a.attnum AS value_number
 FROM pg_class c
 JOIN pg_attribute account ON account.attrelid=c.oid AND account.attname='account_id' AND NOT account.attisdropped
 LEFT JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
  AND a.attname NOT IN ('account_id','revision','synced_at','olist_updated_at','detail_pending_at','alternate_list_position')
  AND right(a.attname,9)<>'_revision'
  AND (CASE WHEN c.oid='replica.list_items'::regclass THEN true
       ELSE a.attname<>'list_position' AND (a.atttypid<>'jsonb'::regtype OR a.attname IN ('detail','variant_grid')) END)
 WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r'
  AND c.oid<>'replica.change_count'::regclass AND right(c.relname,5)<>'_scan'
  AND has_column_privilege('gateway_replica_reader',c.oid,account.attnum,'SELECT');

SELECT replica.refresh_change_triggers();
