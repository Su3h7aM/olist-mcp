SET LOCAL lock_timeout = '15s';

DO $$
BEGIN
    IF EXISTS (SELECT FROM replica.stock_item_deposits WHERE deposit_id IS NULL) THEN
        RAISE EXCEPTION 'replica.stock_item_deposits has rows without deposit_id' USING ERRCODE = '23502';
    END IF;
    IF EXISTS (SELECT FROM replica.stock_items WHERE product_id IS NOT NULL
               GROUP BY account_id, product_id HAVING count(*) > 1) THEN
        RAISE EXCEPTION 'replica.stock_items has duplicate account_id and product_id' USING ERRCODE = '23505';
    END IF;
    IF EXISTS (SELECT FROM replica.stock_item_deposits
               GROUP BY account_id, stock_item_id, deposit_id HAVING count(*) > 1) THEN
        RAISE EXCEPTION 'replica.stock_item_deposits has duplicate account_id, stock_item_id and deposit_id' USING ERRCODE = '23505';
    END IF;

    ALTER TABLE replica.stock_item_deposits ALTER COLUMN deposit_id SET NOT NULL;
    ALTER TABLE replica.stock_items ADD CONSTRAINT stock_items_account_product_key UNIQUE (account_id, product_id);
    ALTER TABLE replica.stock_item_deposits ADD CONSTRAINT stock_item_deposits_account_stock_deposit_key
        UNIQUE (account_id, stock_item_id, deposit_id);
EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION 'replica required links migration could not acquire a lock within 15 seconds; retry when the system is quiet'
        USING ERRCODE = '55P03';
END $$;
