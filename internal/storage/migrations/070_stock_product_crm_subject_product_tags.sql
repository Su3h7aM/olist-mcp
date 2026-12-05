SET LOCAL lock_timeout = '15s';

DO $$
BEGIN
    IF EXISTS (SELECT FROM replica.stock_items WHERE product_id IS NULL) THEN
        RAISE EXCEPTION 'replica.stock_items has rows without product_id' USING ERRCODE = '23502';
    END IF;
    IF EXISTS (SELECT FROM replica.crm_actions WHERE crm_subject_id IS NULL) THEN
        RAISE EXCEPTION 'replica.crm_actions has rows without crm_subject_id' USING ERRCODE = '23502';
    END IF;
    IF EXISTS (SELECT FROM replica.crm_annotations WHERE crm_subject_id IS NULL) THEN
        RAISE EXCEPTION 'replica.crm_annotations has rows without crm_subject_id' USING ERRCODE = '23502';
    END IF;
    IF EXISTS (SELECT FROM replica.product_tags WHERE deleted_at IS NULL
               GROUP BY account_id, product_id, tag_id HAVING count(*) > 1) THEN
        RAISE EXCEPTION 'replica.product_tags has duplicate live account_id, product_id and tag_id' USING ERRCODE = '23505';
    END IF;

    ALTER TABLE replica.stock_items ALTER COLUMN product_id SET NOT NULL;
    ALTER TABLE replica.crm_actions ALTER COLUMN crm_subject_id SET NOT NULL;
    ALTER TABLE replica.crm_annotations ALTER COLUMN crm_subject_id SET NOT NULL;
    CREATE UNIQUE INDEX product_tags_account_product_tag_key
        ON replica.product_tags (account_id, product_id, tag_id) WHERE deleted_at IS NULL;
EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION 'replica required parents migration could not acquire a lock within 15 seconds; retry when the system is quiet'
        USING ERRCODE = '55P03';
END $$;
