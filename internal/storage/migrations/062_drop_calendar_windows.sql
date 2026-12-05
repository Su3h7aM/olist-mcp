DO $$
DECLARE target text;
BEGIN
 FOREACH target IN ARRAY ARRAY['orders','receivables','payables','invoices','cash_entries','quotes','purchase_orders','service_orders'] LOOP
  EXECUTE format('DROP TRIGGER track_window_membership ON replica.%I', target);
 END LOOP;
END $$;

DROP FUNCTION replica.read_window_coverage(uuid,text,text,date[],date[]);
DROP FUNCTION replica.track_window_membership();
DROP FUNCTION replica.fence_window_write(uuid,text,bigint,bigint);
DROP TABLE replica_window_members;
DROP TABLE replica_window_coverage;
DROP TABLE replica_window_seen;
DROP TABLE replica_window_write_fences;
DELETE FROM jobs WHERE kind IN (
 'sync-orders-windows', 'sync-receivables-windows', 'sync-payables-windows',
 'sync-invoices-windows', 'sync-cash_entries-windows', 'sync-quotes-windows',
 'sync-purchase_orders-windows', 'sync-service_orders-windows'
);
