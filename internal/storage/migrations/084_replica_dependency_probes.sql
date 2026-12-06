CREATE TABLE replica_dependency_probes (
    account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    resource text NOT NULL CHECK (resource <> ''),
    operation text NOT NULL CHECK (operation <> ''),
    retry_at timestamptz NOT NULL,
    PRIMARY KEY (account_id, resource, operation)
);
