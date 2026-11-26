CREATE TABLE dashboard_users (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 username text NOT NULL UNIQUE,
 password_hash text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE dashboard_sessions (
 session_hash bytea PRIMARY KEY CHECK (octet_length(session_hash) = 32),
 user_id uuid NOT NULL REFERENCES dashboard_users(id) ON DELETE CASCADE,
 expires_at timestamptz NOT NULL,
 idle_expires_at timestamptz NOT NULL
);
CREATE INDEX dashboard_sessions_user ON dashboard_sessions(user_id);
CREATE INDEX dashboard_sessions_expiry ON dashboard_sessions(expires_at);
CREATE TABLE admin_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 occurred_at timestamptz NOT NULL DEFAULT now(),
 actor_id uuid REFERENCES dashboard_users(id),
 action text NOT NULL,
 target text NOT NULL,
 client_ip inet
);
ALTER TABLE oauth_authorization_states
 ADD COLUMN dashboard_session_hash bytea REFERENCES dashboard_sessions(session_hash) ON DELETE CASCADE,
 ADD COLUMN browser_nonce_hash bytea CHECK (browser_nonce_hash IS NULL OR octet_length(browser_nonce_hash) = 32);
CREATE INDEX oauth_states_dashboard_session ON oauth_authorization_states(dashboard_session_hash)
 WHERE dashboard_session_hash IS NOT NULL;
ALTER TABLE accounts
 ADD COLUMN authorization_failure text CHECK (authorization_failure IN ('denied','client','identity','error')),
 ADD COLUMN authorization_failed_at timestamptz,
 ADD COLUMN credentials_unverified boolean NOT NULL DEFAULT false,
 ADD CONSTRAINT accounts_authorization_failure_time CHECK ((authorization_failure IS NULL) = (authorization_failed_at IS NULL));
