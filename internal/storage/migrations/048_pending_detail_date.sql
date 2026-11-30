CREATE INDEX invoices_pending_detail_issue_date ON replica.invoices (account_id, issue_date DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL AND missed_scans = 0;

CREATE INDEX cash_entries_pending_detail_date ON replica.cash_entries (account_id, date DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL AND missed_scans = 0;
