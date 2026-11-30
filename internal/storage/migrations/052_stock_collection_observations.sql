-- D0079: every owned collection carries its own observation on the parent row.
-- Only a response that carries the array (an empty one included) sets it. The
-- stock position declares the deposit balances and the movement log as its two
-- owned collections (registry_h.go), so the parent row holds their observation.
ALTER TABLE replica.stock_items
 ADD COLUMN deposits_checked_at timestamptz,
 ADD COLUMN deposits_revision bigint,
 ADD COLUMN movements_checked_at timestamptz,
 ADD COLUMN movements_revision bigint;

-- The read role selects each column it uses. The bookkeeping columns came after
-- protect_table in 042, so they need the grant here (D0074, D0079).
GRANT SELECT (deposits_checked_at,deposits_revision,movements_checked_at,movements_revision)
 ON replica.stock_items TO gateway_replica_reader;

-- A stock position that already carries a detail stored its balances and its
-- movement log with that response, so the detail time is the observation of both
-- collections. A position without a detail keeps no observation (D0079).
-- backfill-begin
UPDATE replica.stock_items SET
 deposits_checked_at=detail_checked_at, deposits_revision=revision,
 movements_checked_at=detail_checked_at, movements_revision=revision
 WHERE detail_checked_at IS NOT NULL;
-- backfill-end
