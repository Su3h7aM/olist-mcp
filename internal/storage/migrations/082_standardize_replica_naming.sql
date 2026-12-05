SET LOCAL lock_timeout = '15s';

ALTER TABLE replica.bank_statement_movements RENAME COLUMN value TO amount;

ALTER TABLE replica.cash_entries RENAME COLUMN value TO amount;

ALTER TABLE replica.contacts RENAME COLUMN credit_limit TO credit_limit_amount;
ALTER TABLE replica.contacts RENAME COLUMN father_cpf TO father_tax_id;
ALTER TABLE replica.contacts RENAME COLUMN mother_cpf TO mother_tax_id;

ALTER TABLE replica.crm_actions RENAME COLUMN date TO occurred_at;

ALTER TABLE replica.crm_annotations RENAME COLUMN date TO occurred_at;

ALTER TABLE replica.crm_stages RENAME COLUMN "order" TO sort_order;

ALTER TABLE replica.intermediaries RENAME COLUMN cnpj TO tax_id;

ALTER TABLE replica.invoice_integrated_payments RENAME COLUMN intermediary_cnpj TO intermediary_tax_id;

ALTER TABLE replica.invoice_items RENAME COLUMN additional_info TO additional_description;
ALTER TABLE replica.invoice_items RENAME COLUMN note TO notes;
ALTER TABLE replica.invoice_items RENAME COLUMN unit_price TO unit_price_amount;

ALTER TABLE replica.invoices RENAME COLUMN amount TO total_amount;
ALTER TABLE replica.invoices RENAME COLUMN icms_base TO icms_base_amount;
ALTER TABLE replica.invoices RENAME COLUMN icms_st_base TO icms_st_base_amount;
ALTER TABLE replica.invoices RENAME COLUMN invoice_amount_with_taxes TO total_amount_with_taxes;

ALTER TABLE replica.order_integrated_payments RENAME COLUMN intermediary_cnpj TO intermediary_tax_id;

ALTER TABLE replica.order_items RENAME COLUMN line_total TO total_amount;
ALTER TABLE replica.order_items RENAME COLUMN unit_price TO unit_price_amount;

ALTER TABLE replica.orders RENAME COLUMN created_at TO order_date;
ALTER TABLE replica.orders RENAME COLUMN customer_id TO contact_id;
ALTER TABLE replica.orders RENAME COLUMN ecommerce_id TO ecommerce_channel_id;
ALTER TABLE replica.orders RENAME COLUMN total_value TO total_amount;

ALTER TABLE replica.payables RENAME COLUMN balance TO balance_amount;
ALTER TABLE replica.payables RENAME COLUMN value TO amount;

ALTER TABLE replica.picking_order_items RENAME COLUMN additional_info TO additional_description;

ALTER TABLE replica.price_list_exceptions RENAME COLUMN price TO price_amount;
ALTER TABLE replica.price_list_exceptions RENAME COLUMN promotional_price TO promotional_price_amount;

ALTER TABLE replica.product_categories RENAME COLUMN product_category_id TO parent_category_id;

ALTER TABLE replica.product_change_logs RENAME COLUMN date_time TO occurred_at;

ALTER TABLE replica.product_costs RENAME COLUMN average_cost TO average_cost_amount;
ALTER TABLE replica.product_costs RENAME COLUMN cost_price TO cost_price_amount;
ALTER TABLE replica.product_costs RENAME COLUMN recoverable_taxes TO recoverable_tax_amount;
ALTER TABLE replica.product_costs RENAME COLUMN sales_price TO sales_price_amount;

ALTER TABLE replica.products RENAME COLUMN manufacturing_checked_at TO manufacturing_items_checked_at;
ALTER TABLE replica.products RENAME COLUMN manufacturing_revision TO manufacturing_items_revision;
ALTER TABLE replica.products RENAME COLUMN price TO price_amount;

ALTER TABLE replica.purchase_order_items RENAME COLUMN unit_price TO unit_price_amount;

ALTER TABLE replica.purchase_orders RENAME COLUMN discount TO discount_amount;
ALTER TABLE replica.purchase_orders RENAME COLUMN freight_amount TO sale_freight_amount;
ALTER TABLE replica.purchase_orders RENAME COLUMN freight TO freight_amount;
ALTER TABLE replica.purchase_orders RENAME COLUMN product_total TO product_amount;
ALTER TABLE replica.purchase_orders RENAME COLUMN total TO total_amount;

ALTER TABLE replica.quote_items RENAME COLUMN quote_additional_description TO additional_description;
ALTER TABLE replica.quote_items RENAME COLUMN unit_price TO unit_price_amount;

ALTER TABLE replica.quote_template_items RENAME COLUMN quote_additional_description TO additional_description;
ALTER TABLE replica.quote_template_items RENAME COLUMN unit_price TO unit_price_amount;

ALTER TABLE replica.quote_templates RENAME COLUMN next_contact_at TO next_contact_date;
ALTER TABLE replica.quote_templates RENAME COLUMN note TO notes;

ALTER TABLE replica.quotes RENAME COLUMN next_contact_at TO next_contact_date;
ALTER TABLE replica.quotes RENAME COLUMN note TO notes;

ALTER TABLE replica.receivables RENAME COLUMN balance TO balance_amount;
ALTER TABLE replica.receivables RENAME COLUMN value TO amount;

ALTER TABLE replica.revenue_expense_categories RENAME COLUMN "group" TO group_name;

ALTER TABLE replica.sellers RENAME COLUMN cpf TO tax_id;

ALTER TABLE replica.service_orders RENAME COLUMN amount TO listed_amount;
ALTER TABLE replica.service_orders RENAME COLUMN completed_at TO completion_date;
ALTER TABLE replica.service_orders RENAME COLUMN discount TO discount_amount;
ALTER TABLE replica.service_orders RENAME COLUMN expected_date TO expected_at;
ALTER TABLE replica.service_orders RENAME COLUMN parts_total TO parts_amount;
ALTER TABLE replica.service_orders RENAME COLUMN service_order_total TO total_amount;
ALTER TABLE replica.service_orders RENAME COLUMN service_total TO service_amount;

ALTER TABLE replica.services RENAME COLUMN price TO price_amount;

ALTER TABLE replica.shipment_packages RENAME COLUMN declared_value TO declared_amount;
ALTER TABLE replica.shipment_packages RENAME COLUMN issue_date TO issued_at;

ALTER TABLE replica.stock_movement_logs RENAME COLUMN date_time TO occurred_at;
ALTER TABLE replica.stock_movement_logs RENAME COLUMN note TO notes;
ALTER TABLE replica.stock_movement_logs RENAME COLUMN price TO price_amount;

ALTER TABLE replica.orders RENAME CONSTRAINT orders_customer_id_fkey TO orders_contact_id_fkey;
ALTER TABLE replica.orders RENAME CONSTRAINT orders_ecommerce_id_fkey TO orders_ecommerce_channel_id_fkey;
ALTER TABLE replica.product_categories RENAME CONSTRAINT product_categories_product_category_id_fkey TO product_categories_parent_category_id_fkey;

ALTER INDEX replica.orders_account_id_customer_id_idx RENAME TO orders_account_id_contact_id_idx;
ALTER INDEX replica.orders_account_id_ecommerce_id_idx RENAME TO orders_account_id_ecommerce_channel_id_idx;
ALTER INDEX replica.orders_account_id_created_at_olist_id_idx RENAME TO orders_account_id_order_date_olist_id_idx;
ALTER INDEX replica.orders_pending_detail_created_at RENAME TO orders_pending_detail_order_date;
ALTER INDEX replica.product_categories_account_id_product_category_id_idx RENAME TO product_categories_account_id_parent_category_id_idx;
ALTER INDEX replica.quotes_account_id_next_contact_at_olist_id_idx RENAME TO quotes_account_id_next_contact_date_olist_id_idx;
ALTER INDEX replica.sellers_account_id_cpf_idx RENAME TO sellers_account_id_tax_id_idx;
ALTER INDEX replica.service_orders_account_id_expected_date_olist_id_idx RENAME TO service_orders_account_id_expected_at_olist_id_idx;
ALTER INDEX replica.service_orders_account_id_completed_at_olist_id_idx RENAME TO service_orders_account_id_completion_date_olist_id_idx;

ALTER TABLE replica.product_manufacturing RENAME TO product_manufacturing_items;
ALTER SEQUENCE replica.product_manufacturing_id_seq RENAME TO product_manufacturing_items_id_seq;
ALTER TABLE replica.product_manufacturing_items RENAME CONSTRAINT product_manufacturing_account_id_parent_product_id_ordinal_key
    TO product_manufacturing_items_ordinal_key;

-- A table rename preserves column grants, RLS and ownership dependencies.
-- Rename the remaining constraints and indexes whose names still use the old table name.
DO $$
DECLARE
    target_name name;
BEGIN
    FOR target_name IN SELECT conname FROM pg_constraint
        WHERE conrelid = 'replica.product_manufacturing_items'::regclass
          AND conname <> 'product_manufacturing_items_ordinal_key'
    LOOP
        EXECUTE format('ALTER TABLE replica.product_manufacturing_items RENAME CONSTRAINT %I TO %I',
            target_name, replace(target_name, 'product_manufacturing_', 'product_manufacturing_items_'));
    END LOOP;
    FOR target_name IN SELECT c.relname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
        WHERE i.indrelid = 'replica.product_manufacturing_items'::regclass
          AND NOT EXISTS (SELECT FROM pg_constraint WHERE conindid = i.indexrelid AND conrelid = i.indrelid)
    LOOP
        EXECUTE format('ALTER INDEX replica.%I RENAME TO %I',
            target_name, replace(target_name, 'product_manufacturing_', 'product_manufacturing_items_'));
    END LOOP;
END $$;

DROP TRIGGER mark_manufacturing_deleted ON replica.products;
CREATE TRIGGER mark_manufacturing_items_deleted AFTER UPDATE OF deleted_at ON replica.products
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('product_manufacturing_items', 'parent_product_id');

UPDATE replica.change_count SET table_name = 'product_manufacturing_items' WHERE table_name = 'product_manufacturing';

CREATE OR REPLACE FUNCTION replica.move_product_to_service(selected_account uuid, record bigint) RETURNS void
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    product bigint;
    service bigint;
    source name;
BEGIN
    SELECT id INTO product FROM replica.products WHERE account_id = selected_account AND olist_id = record;
    SELECT id INTO service FROM replica.services WHERE account_id = selected_account AND olist_id = record;
    IF product IS NULL OR service IS NULL THEN
        RETURN;
    END IF;

    DELETE FROM replica.product_costs WHERE account_id = selected_account AND product_id = product;
    DELETE FROM replica.product_tags WHERE account_id = selected_account AND product_id = product;
    DELETE FROM replica.product_attachments WHERE account_id = selected_account AND product_id = product;
    DELETE FROM replica.product_change_logs WHERE account_id = selected_account AND product_id = product;
    DELETE FROM replica.product_kit_items WHERE account_id = selected_account AND parent_product_id = product;
    DELETE FROM replica.product_manufacturing_items WHERE account_id = selected_account AND parent_product_id = product;
    UPDATE replica.products SET parent_product_id = NULL
     WHERE account_id = selected_account AND parent_product_id = product;

    FOREACH source IN ARRAY ARRAY['invoice_items', 'order_items', 'picking_order_items', 'price_list_exceptions',
        'product_kit_items', 'product_manufacturing_items', 'purchase_order_items', 'quote_items', 'quote_template_items',
        'stock_items']
    LOOP
        EXECUTE format('UPDATE replica.%I SET product_id = NULL, service_id = $1 WHERE account_id = $2 AND product_id = $3', source)
        USING service, selected_account, product;
    END LOOP;

    UPDATE replica.stock_movement_logs m SET service_id = service
    FROM replica.stock_items s
    WHERE (m.account_id, m.stock_item_id) = (s.account_id, s.id)
      AND s.account_id = selected_account AND s.service_id = service;

    DELETE FROM public.replica_row_failures
     WHERE account_id = selected_account AND resource = 'products' AND olist_id = record;
    DELETE FROM replica.products WHERE id = product;
END $$;

SELECT replica.refresh_change_triggers();
