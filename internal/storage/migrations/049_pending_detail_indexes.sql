DROP INDEX replica.orders_detail_pending;
DROP INDEX replica.receivables_pending_detail;
DROP INDEX replica.payables_pending_detail;
DROP INDEX replica.contacts_account_id_idx;
DROP INDEX replica.products_account_id_idx;

CREATE INDEX orders_pending_detail_created_at ON replica.orders (account_id, created_at DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL AND missed_scans = 0;

CREATE INDEX receivables_pending_detail_issue_date ON replica.receivables (account_id, issue_date DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL AND missed_scans = 0;

CREATE INDEX payables_pending_detail_issue_date ON replica.payables (account_id, issue_date DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL AND missed_scans = 0;

CREATE INDEX contacts_pending_detail_olist_updated_at ON replica.contacts (account_id, olist_updated_at DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL AND missed_scans = 0;

CREATE INDEX products_pending_detail_olist_updated_at ON replica.products (account_id, olist_updated_at DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL AND missed_scans = 0;
