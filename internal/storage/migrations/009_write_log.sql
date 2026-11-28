CREATE TABLE write_log (
 credential_id uuid NOT NULL REFERENCES credentials(id),
 account_id uuid NOT NULL REFERENCES accounts(id),
 request_key bytea NOT NULL CHECK (octet_length(request_key) = 32),
 fingerprint bytea NOT NULL CHECK (octet_length(fingerprint) = 32),
 operation_id text NOT NULL CHECK (operation_id <> ''),
 path text NOT NULL CHECK (path <> ''),
 intended_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 finished_at timestamptz,
 upstream_status integer CHECK (upstream_status BETWEEN 200 AND 599),
 response_headers jsonb,
 response_body bytea,
 lookup_status integer CHECK (lookup_status BETWEEN 200 AND 599),
 PRIMARY KEY (credential_id, account_id, request_key),
 CHECK ((response_headers IS NULL) = (response_body IS NULL)),
 CHECK (finished_at IS NOT NULL OR (upstream_status IS NULL AND response_body IS NULL AND lookup_status IS NULL)),
 CHECK (response_body IS NULL OR upstream_status IS NOT NULL),
 CHECK (lookup_status IS NULL OR response_body IS NULL)
);
