CREATE TABLE replica_row_failures (
 account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
 resource text NOT NULL,
 olist_id bigint NOT NULL,
 failure_count integer NOT NULL CHECK (failure_count > 0),
 retry_at timestamptz NOT NULL,
 reason text NOT NULL,
 PRIMARY KEY (account_id, resource, olist_id)
);
