CREATE INDEX access_log_olist_denials_idx ON access_log (account_slug, operation_id, occurred_at DESC)
    WHERE status = 403 AND attempts > 0 AND operation_id <> '';
