ALTER TABLE replica.orders
 ADD COLUMN items_checked_at timestamptz,
 ADD COLUMN items_revision bigint,
 ADD COLUMN items_pending boolean NOT NULL DEFAULT false;
GRANT SELECT (items_checked_at, items_revision) ON replica.orders TO gateway_replica_reader;

ALTER TABLE replica.order_items
 ADD COLUMN line_total numeric GENERATED ALWAYS AS (quantity * unit_price) STORED;
GRANT SELECT (line_total) ON replica.order_items TO gateway_replica_reader;

-- A pending detail can be older than a changed summary or a confirmed write.
-- It cannot prove the current collection even if the stored detail has an array.
-- backfill-begin
UPDATE replica.orders SET items_checked_at=detail_checked_at, items_revision=revision
 WHERE deleted_at IS NULL AND NOT detail_pending AND detail_checked_at IS NOT NULL
 AND missed_scans=0 AND revision>=write_revision
 AND jsonb_typeof(detail->'itens')='array';
-- Queue one check without making the existing parent detail unreadable.
UPDATE replica.orders SET items_pending=true
 WHERE deleted_at IS NULL AND items_revision IS NULL;
-- backfill-end

DROP INDEX replica.orders_pending_detail_created_at;
CREATE INDEX orders_pending_detail_created_at ON replica.orders (account_id, created_at DESC NULLS LAST, olist_id DESC)
 WHERE (detail_pending OR items_pending) AND deleted_at IS NULL AND missed_scans = 0;
