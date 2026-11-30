-- Parity group N adopts D0079: the items and the installments of a purchase
-- order each carry their own observation on the parent row. Only a response
-- that carries the array (an empty one included) sets the observation and may
-- replace the rows; a null or absent field keeps both.
ALTER TABLE replica.purchase_orders
 ADD COLUMN items_checked_at timestamptz,
 ADD COLUMN items_revision bigint,
 ADD COLUMN installments_checked_at timestamptz,
 ADD COLUMN installments_revision bigint;

-- The read role selects each column it uses. The bookkeeping columns added here
-- came after protect_table in migration 046, so they need the grant here.
GRANT SELECT (items_checked_at, items_revision,
 installments_checked_at, installments_revision)
 ON replica.purchase_orders TO gateway_replica_reader;

-- Rows stored before the observation columns existed take the parent's detail
-- check time and revision, but only where the stored detail carried the array.
-- A parent never detailed, or detailed without the array, stays unobserved.
-- backfill-begin
UPDATE replica.purchase_orders SET
 items_checked_at=detail_checked_at, items_revision=revision
 WHERE detail_checked_at IS NOT NULL AND jsonb_typeof(detail->'itens')='array';
UPDATE replica.purchase_orders SET
 installments_checked_at=detail_checked_at, installments_revision=revision
 WHERE detail_checked_at IS NOT NULL AND jsonb_typeof(detail->'parcelas')='array';
-- backfill-end
