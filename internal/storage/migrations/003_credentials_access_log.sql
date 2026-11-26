CREATE TABLE credentials (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 name text NOT NULL CHECK (name <> ''),
 token_prefix text NOT NULL CHECK (token_prefix <> ''),
 token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
 status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
 rate_per_minute integer CHECK (rate_per_minute IS NULL OR rate_per_minute >= 1),
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 revoked_at timestamptz
);

CREATE TABLE credential_accounts (
 credential_id uuid NOT NULL REFERENCES credentials(id) ON DELETE CASCADE,
 account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
 PRIMARY KEY (credential_id, account_id)
);

CREATE TABLE credential_operations (
 credential_id uuid NOT NULL REFERENCES credentials(id) ON DELETE CASCADE,
 operation_id text NOT NULL CHECK (operation_id <> ''),
 method text NOT NULL CHECK (method <> ''),
 fixed_filters jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(fixed_filters) = 'object'),
 PRIMARY KEY (credential_id, operation_id)
);

CREATE TABLE access_log (
 id bigserial PRIMARY KEY,
 occurred_at timestamptz NOT NULL,
 request_id text NOT NULL,
 credential_id uuid REFERENCES credentials(id) ON DELETE SET NULL,
 credential_name text NOT NULL DEFAULT '',
 token_prefix text NOT NULL DEFAULT '',
 client_ip text NOT NULL DEFAULT '',
 account_slug text NOT NULL DEFAULT '',
 operation_id text NOT NULL DEFAULT '',
 method text NOT NULL,
 path text NOT NULL,
 query_string text NOT NULL DEFAULT '',
 fixed_filters jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(fixed_filters) = 'object'),
 status integer NOT NULL,
 error_code text NOT NULL DEFAULT '',
 attempts integer NOT NULL DEFAULT 0,
 duration_ms double precision NOT NULL DEFAULT 0,
 response_bytes bigint NOT NULL DEFAULT 0
);

CREATE INDEX access_log_occurred_at_idx ON access_log (occurred_at);
CREATE INDEX access_log_credential_occurred_at_idx ON access_log (credential_id, occurred_at DESC);
