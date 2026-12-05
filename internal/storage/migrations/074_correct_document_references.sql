SET LOCAL lock_timeout = '15s';

DO $$
BEGIN
    ALTER TABLE replica.purchase_orders DROP CONSTRAINT purchase_orders_product_category_id_fkey;
    ALTER TABLE replica.payables DROP CONSTRAINT payables_payment_type_id_fkey;
    ALTER TABLE replica.service_orders DROP CONSTRAINT service_orders_seller_id_fkey;

    -- A matching payload ties each cleanup candidate to an old link. Rows
    -- left over from earlier observations have no such evidence.
    CREATE TEMP TABLE obsolete_document_references ON COMMIT DROP AS
    SELECT DISTINCT 'product_categories' AS table_name, c.id
      FROM replica.product_categories c JOIN replica.purchase_orders p
        ON (p.account_id, p.product_category_id) = (c.account_id, c.id)
     WHERE c.raw IN (p.detail->'categoria', p.list_item->'categoria')
    UNION ALL
    SELECT DISTINCT 'payment_types', f.id
      FROM replica.payment_types f JOIN replica.payables p
        ON (p.account_id, p.payment_type_id) = (f.account_id, f.id)
     WHERE f.raw = p.detail->'formaPagamento'
    UNION ALL
    SELECT DISTINCT 'sellers', s.id
      FROM replica.sellers s JOIN replica.service_orders o
        ON (o.account_id, o.seller_id) = (s.account_id, s.id)
     WHERE s.raw = o.detail->'vendedor';

    -- The old local keys belong to a different table. Use the old Olist IDs
    -- to find the new keys and leave any existing target observations intact.
    INSERT INTO replica.revenue_expense_categories (account_id, olist_id, raw, revision)
    SELECT c.account_id, c.olist_id, jsonb_build_object('id', c.olist_id), c.revision
      FROM replica.product_categories c
     WHERE EXISTS (SELECT FROM replica.purchase_orders p
                    WHERE (p.account_id, p.product_category_id) = (c.account_id, c.id))
    ON CONFLICT (account_id, olist_id) DO NOTHING;

    INSERT INTO replica.contacts (account_id, olist_id, raw, revision)
    SELECT s.account_id, s.olist_id, jsonb_build_object('id', s.olist_id), s.revision
      FROM replica.sellers s
     WHERE EXISTS (SELECT FROM replica.service_orders o
                    WHERE (o.account_id, o.seller_id) = (s.account_id, s.id))
    ON CONFLICT (account_id, olist_id) DO NOTHING;

    ALTER TABLE replica.purchase_orders RENAME COLUMN product_category_id TO revenue_expense_category_id;
    ALTER TABLE replica.payables RENAME COLUMN payment_type_id TO payment_form_code;
    ALTER TABLE replica.service_orders RENAME COLUMN seller_id TO seller_contact_id;

    UPDATE replica.purchase_orders p SET revenue_expense_category_id = category.id
      FROM replica.product_categories old
      JOIN replica.revenue_expense_categories category USING (account_id, olist_id)
     WHERE (p.account_id, p.revenue_expense_category_id) = (old.account_id, old.id);

    UPDATE replica.payables p SET payment_form_code = f.olist_id
      FROM replica.payment_types f
     WHERE (p.account_id, p.payment_form_code) = (f.account_id, f.id);

    UPDATE replica.service_orders o SET seller_contact_id = c.id
      FROM replica.sellers s JOIN replica.contacts c USING (account_id, olist_id)
     WHERE (o.account_id, o.seller_contact_id) = (s.account_id, s.id);

    ALTER TABLE replica.purchase_orders ADD FOREIGN KEY (account_id, revenue_expense_category_id)
        REFERENCES replica.revenue_expense_categories (account_id, id);
    ALTER TABLE replica.service_orders ADD FOREIGN KEY (account_id, seller_contact_id)
        REFERENCES replica.contacts (account_id, id);
    ALTER INDEX replica.purchase_orders_product_category_id_idx RENAME TO purchase_orders_revenue_expense_category_id_idx;
    ALTER INDEX replica.service_orders_seller_id_idx RENAME TO service_orders_seller_contact_id_idx;
    DROP INDEX replica.payables_account_id_payment_type_id_idx;

    DELETE FROM replica.product_categories c USING obsolete_document_references obsolete
     WHERE obsolete.table_name = 'product_categories' AND obsolete.id = c.id
       AND c.list_revision IS NULL AND c.list_item IS NULL AND NOT c.detail_loaded AND c.detail IS NULL
       AND c.product_category_id IS NULL AND c.category_path IS NULL
       AND NOT EXISTS (SELECT FROM replica.products p WHERE (p.account_id, p.product_category_id) = (c.account_id, c.id))
       AND NOT EXISTS (SELECT FROM replica.product_categories child
                        WHERE (child.account_id, child.product_category_id) = (c.account_id, c.id));

    DELETE FROM replica.payment_types f USING obsolete_document_references obsolete
     WHERE obsolete.table_name = 'payment_types' AND obsolete.id = f.id
       AND f.list_revision IS NULL AND f.list_item IS NULL AND NOT f.detail_loaded
       AND NOT EXISTS (SELECT FROM replica.invoices i WHERE (i.account_id, i.payment_type_id) = (f.account_id, f.id))
       AND NOT EXISTS (SELECT FROM replica.invoice_installments i WHERE (i.account_id, i.payment_type_id) = (f.account_id, f.id));

    DELETE FROM replica.sellers s USING obsolete_document_references obsolete
     WHERE obsolete.table_name = 'sellers' AND obsolete.id = s.id
       AND s.list_revision IS NULL AND s.list_item IS NULL AND NOT s.detail_loaded AND s.contact_id IS NULL
       AND NOT EXISTS (SELECT FROM replica.contacts c WHERE (c.account_id, c.seller_id) = (s.account_id, s.id))
       AND NOT EXISTS (SELECT FROM replica.orders o WHERE (o.account_id, o.seller_id) = (s.account_id, s.id))
       AND NOT EXISTS (SELECT FROM replica.invoices i WHERE (i.account_id, i.seller_id) = (s.account_id, s.id))
       AND NOT EXISTS (SELECT FROM replica.quotes q WHERE (q.account_id, q.seller_id) = (s.account_id, s.id))
       AND NOT EXISTS (SELECT FROM replica.quote_templates t WHERE (t.account_id, t.seller_id) = (s.account_id, s.id));

    PERFORM replica.refresh_change_triggers();
EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION 'replica document references migration could not acquire a lock within 15 seconds; retry when the system is quiet'
        USING ERRCODE = '55P03';
END $$;
