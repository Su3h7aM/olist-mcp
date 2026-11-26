ALTER TABLE accounts
 ADD COLUMN identity_key_id text,
 ADD COLUMN identity_nonce bytea,
 ADD COLUMN identity_ciphertext bytea,
 ADD CONSTRAINT account_identity_complete CHECK (
  (identity_key_id IS NULL AND identity_nonce IS NULL AND identity_ciphertext IS NULL) OR
  (identity_key_id IS NOT NULL AND identity_nonce IS NOT NULL AND identity_ciphertext IS NOT NULL)
 );
