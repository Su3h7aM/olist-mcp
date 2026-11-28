# Replica table conventions

Create resource tables in `replica`. Use `id bigint GENERATED ALWAYS AS IDENTITY` as the primary key, a required `account_id` that references the control account, and `UNIQUE (account_id, olist_id)` for Olist identity. A child without an Olist ID uses a parent key and a stable position in that parent, such as `UNIQUE (parent_id, ordinal)`.

Call `replica.protect_table` after defining each table. It enables RLS, grants read access to the defined columns except `raw`, and makes `account_id` immutable. After each single-column, immediate foreign key to a replica `id`, call `replica.protect_reference` with the child table and column. If a migration renames a referenced table, recreate its reference triggers in that migration.

Use `raw jsonb` for the upstream response, `synced_at timestamptz` for the time of the successful sync, `olist_updated_at timestamptz` for the upstream timestamp when available, `deleted_at timestamptz` for a tombstone, and `revision bigint` for observation order. Reserve `nextval('replica.observation_revision')` before starting a fetch. For a confirmed write, reserve the revision at confirmation, before the read-back. Pass the reserved revision to the upsert, including when recording a tombstone.

In `ON CONFLICT (account_id, olist_id) DO UPDATE`, use `replica.observation_is_current` in the `WHERE` clause. Set the stored revision to the incoming revision and preserve the last known upstream timestamp if the observation has none. Replace child rows only when the parent upsert returns a row. Do the parent upsert, child replacement, and any associated checkpoint in the same transaction. The integration fixture shows the SQL for these rules.

Use `BeginRead` with account UUIDs from policy and SQL built by the Gateway. The migration user must be able to create the reader role on first install, or the database administrator must provision `gateway_replica_reader` with `NOLOGIN NOSUPERUSER NOBYPASSRLS` and grant the Gateway database login membership with `INHERIT FALSE, SET TRUE` before migrations run. Keep control tables and functions that read them private to the roles that need them.
