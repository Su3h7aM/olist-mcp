ALTER TABLE credential_operations
 DROP CONSTRAINT credential_operations_pkey,
 ADD COLUMN account_id uuid,
 ADD UNIQUE NULLS NOT DISTINCT (credential_id, account_id, operation_id),
 ADD FOREIGN KEY (credential_id, account_id)
  REFERENCES credential_accounts(credential_id, account_id) ON DELETE CASCADE;

INSERT INTO credential_operations (credential_id, account_id, operation_id, method, fixed_filters)
SELECT op.credential_id, ca.account_id, op.operation_id, op.method, op.fixed_filters
FROM credential_operations op
JOIN credential_accounts ca USING (credential_id);

DELETE FROM credential_operations op
WHERE op.account_id IS NULL
 AND EXISTS (SELECT 1 FROM credential_accounts ca WHERE ca.credential_id = op.credential_id);
