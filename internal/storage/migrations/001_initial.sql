CREATE TABLE accounts (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 slug text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9_]{1,40}$'),
 name text NOT NULL CHECK (name <> ''),
 status text NOT NULL DEFAULT 'pending_authorization' CHECK (status IN ('pending_authorization', 'active', 'reauthorization_required', 'disabled')),
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE client_credentials (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 client_id text NOT NULL,
 secret_key_id text NOT NULL,
 secret_nonce bytea NOT NULL,
 secret_ciphertext bytea NOT NULL
);
CREATE TABLE oauth_tokens (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 access_key_id text NOT NULL,
 access_nonce bytea NOT NULL,
 access_ciphertext bytea NOT NULL,
 refresh_key_id text NOT NULL,
 refresh_nonce bytea NOT NULL,
 refresh_ciphertext bytea NOT NULL,
 access_expires_at timestamptz NOT NULL,
 refresh_expires_at timestamptz,
 obtained_at timestamptz NOT NULL,
 version bigint NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now()
);
-- Delete the row on use to enforce single use.
CREATE TABLE oauth_authorization_states (
 state_hash bytea PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 verifier_key_id text NOT NULL,
 verifier_nonce bytea NOT NULL,
 verifier_ciphertext bytea NOT NULL,
 expires_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
