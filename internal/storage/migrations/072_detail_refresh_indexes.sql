SET LOCAL lock_timeout = '15s';

-- Match the rolling selector for resources that store and refresh details.
DO $$
DECLARE target text;
BEGIN
 FOREACH target IN ARRAY ARRAY[
  'bank_statements', 'cash_entries', 'contacts', 'crm_stages', 'crm_subjects',
  'intermediaries', 'invoices', 'orders', 'payables', 'picking_orders', 'price_lists',
  'product_categories', 'products', 'purchase_orders', 'quotes', 'receivables',
  'service_orders', 'services', 'shipments', 'shipping_methods', 'stock_items'
 ] LOOP
  EXECUTE format('CREATE INDEX %I ON replica.%I (account_id, detail_checked_at ASC NULLS FIRST, olist_id DESC)
   WHERE NOT detail_pending AND list_item IS NOT NULL AND missed_scans=0 AND deleted_at IS NULL',
   target || '_detail_refresh', target);
 END LOOP;
END $$;
