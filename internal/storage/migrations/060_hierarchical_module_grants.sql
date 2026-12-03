-- One level for each credential, account and module replaces one row for each
-- capability (D0086). This script is half of the migration: the Go step in
-- grant_cutover.go reads the old rows, checks the approval of the operator,
-- runs this script and writes the converted rows in the same transaction.

-- The cutover rewrites every grant, so the notices of the earlier permission
-- migration no longer describe the current access. Keep them as history.
ALTER TABLE credentials RENAME COLUMN grant_migration_losses TO grant_migration_loss_archive;

DELETE FROM credential_module_grants;
ALTER TABLE credential_module_grants
    DROP CONSTRAINT credential_module_grants_pkey,
    DROP COLUMN capability,
    ADD COLUMN level text NOT NULL CHECK (level IN ('read', 'insert_edit', 'delete')),
    ADD PRIMARY KEY (credential_id, account_id, module);
