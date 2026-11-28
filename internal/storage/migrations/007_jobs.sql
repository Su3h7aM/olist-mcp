CREATE TABLE job_pauses (
 account_id uuid PRIMARY KEY REFERENCES accounts(id)
);

CREATE TABLE jobs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 kind text NOT NULL CHECK (kind <> ''),
 account_id uuid NOT NULL REFERENCES accounts(id),
 idempotency_key text NOT NULL CHECK (idempotency_key <> ''),
 payload jsonb NOT NULL,
 checkpoint jsonb,
 state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'running', 'done', 'dead')),
 attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
 next_run_at timestamptz NOT NULL DEFAULT now(),
 lease_owner text,
 lease_expires_at timestamptz,
 last_error text NOT NULL DEFAULT '',
 ready_at timestamptz GENERATED ALWAYS AS (
    CASE state WHEN 'pending' THEN next_run_at WHEN 'running' THEN lease_expires_at END
 ) STORED,
 UNIQUE (kind, account_id, idempotency_key),
 CHECK ((state = 'running' AND lease_owner IS NOT NULL AND lease_expires_at IS NOT NULL)
     OR (state <> 'running' AND lease_owner IS NULL AND lease_expires_at IS NULL))
);

CREATE INDEX jobs_ready ON jobs (ready_at, id) WHERE ready_at IS NOT NULL;
