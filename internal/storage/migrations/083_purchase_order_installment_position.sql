SET LOCAL lock_timeout = '15s';

ALTER TABLE replica.purchase_order_installments
    ADD COLUMN ordinal integer CHECK (ordinal >= 0),
    ALTER COLUMN olist_id DROP NOT NULL,
    DROP CONSTRAINT purchase_order_installments_account_id_olist_id_key;

WITH positions AS (
    SELECT id, row_number() OVER (
        PARTITION BY account_id, purchase_order_id
        ORDER BY number NULLS LAST, olist_id NULLS LAST, id
    ) - 1 AS ordinal
    FROM replica.purchase_order_installments
)
UPDATE replica.purchase_order_installments AS installment
SET ordinal = positions.ordinal
FROM positions
WHERE installment.id = positions.id;

ALTER TABLE replica.purchase_order_installments
    ALTER COLUMN ordinal SET NOT NULL,
    ADD CONSTRAINT purchase_order_installments_ordinal_key UNIQUE (account_id, purchase_order_id, ordinal);

DROP INDEX replica.purchase_order_installments_order_id_idx;
GRANT SELECT (ordinal) ON replica.purchase_order_installments TO gateway_replica_reader;
SELECT replica.refresh_change_triggers();
