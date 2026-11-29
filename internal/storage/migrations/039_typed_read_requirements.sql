-- Keep the supported fixed filters and existing indexed query examples usable.
CREATE INDEX ON replica.orders (account_id, status);
CREATE INDEX ON replica.orders (account_id, order_number);
CREATE INDEX ON replica.contacts (account_id, code);
CREATE INDEX ON replica.products (account_id, name);

-- Contact relations also need the replica read role to see the link columns.
GRANT SELECT (seller_id, price_list_id) ON replica.contacts TO gateway_replica_reader;

-- A parent detail can arrive via read-through before its receipt list.
ALTER TABLE replica.receivables ADD COLUMN receipts_checked_at timestamptz, ADD COLUMN receipts_revision bigint;
ALTER TABLE replica.payables ADD COLUMN receipts_checked_at timestamptz, ADD COLUMN receipts_revision bigint;
GRANT SELECT (receipts_checked_at) ON replica.receivables, replica.payables TO gateway_replica_reader;
