# Go-live on the real account

Use this runbook to move from the pilot to production on the real Olist account. Do only steps that the 0101 sandbox has validated. Repeat the validated read and write checks on the real account with fictional test records. Never use real business records for a test. Never call the real Olist API from a test. Keep secrets in files outside the repository, as described in [the Gateway runbook](gateway-compose.md).

## 1. Build and deploy the release

1. Select the release commit on `dev` that passed `mise run gate`. The gate includes the integration suite. After the first push of this release, watch the first CI run (`.github/workflows/checks.yaml`): it runs the full suite, which adds about 3 minutes (UNCONFIRMED on the CI runner). For an existing database, also follow [Upgrade the replica to this release](#upgrade-the-replica-to-this-release).
2. Prepare the host as in [the Gateway runbook](gateway-compose.md): set `GATEWAY_SECRET_DIR` with the three secret files, set `GATEWAY_PUBLIC_URL`, and route the two Cloudflare Tunnel hostnames to `http://127.0.0.1:8080` (API) and `http://127.0.0.1:8787` (web) (D0042). PostgreSQL has no public port. The Gateway image runs as UID `10001`, non-root, pinned by digest (`compose.yaml`, `Containerfile`).
3. Use one Compose file list for every lifecycle command. Once the backup fragment is active, that list is `-f compose.yaml -f compose.backup.yaml`. Start the stack from the repository root:

```sh
timeout 12m podman compose -f compose.yaml -f compose.backup.yaml up -d --build
curl --fail --max-time 5 http://127.0.0.1:8080/healthz
curl --fail --max-time 5 http://127.0.0.1:8080/readyz
timeout 30s podman compose -f compose.yaml -f compose.backup.yaml ps
```

4. Run the preflight check:

```sh
scripts/preflight
```

It checks `/healthz` and `/readyz`, the highest-numbered migration file, the Olist contract pin and the budget values. It is read-only. It never prints a secret, never reads `~/.config/olist-mcp/` and never calls Olist. A deployment checkout has no `.refs/` directory, so set `OLIST_SPEC` to a local copy of the pinned `swagger.json` before you run it.

## 2. Migrations

`gateway serve` applies pending migrations at startup under an advisory lock (`internal/storage/storage.go:110`). `/readyz` returns success only when PostgreSQL is reachable, so a passed `/readyz` after a fresh start proves that the startup migration ran. The highest-numbered file in `internal/storage/migrations/` is the current version. `scripts/preflight` prints it and, when database access is configured, compares it with `schema_migrations`. Never edit a migration after `main`; add a new one.

### Upgrade the replica to this release

This release adds the migrations `062` to `083`. The previous release stops at `061`. Start from `061` or a later migration in this sequence. The Gateway applies the migrations in file name order, each in its own transaction.

1. Plan a period of low traffic. Test the migration time on a production-size copy before the upgrade.
2. Build the new image. Then stop every old Gateway process that uses the database, on all hosts: `timeout 3m podman compose -f compose.yaml -f compose.backup.yaml stop gateway`. Never run old and new processes against one database at the same time. The job lock changed from a key for each job (the negative job ID) to the key pair `(827, hashtext(account_id))` (`internal/jobs/queue.go`), so the two versions do not exclude each other.
3. Take a restore point as in step 6 of [the upgrade to module levels](#one-time-upgrade-to-module-levels), with a new file name. Each migration commits on its own, so a later failure keeps the earlier ones. To return to the old release, restore this restore point and reconcile as in that section.
4. Change the external SQL queries for the [breaking changes](#breaking-changes-for-sql-readers) before you start the new release.
5. Start the new release: `timeout 12m podman compose -f compose.yaml -f compose.backup.yaml up -d gateway`. If the module levels upgrade is also pending, use its step 7.
6. Follow the startup with `timeout 30s podman compose -f compose.yaml -f compose.backup.yaml logs --tail 50 gateway`. A failure prints `gateway: migration <file>: ...`. The restart policy then starts the Gateway again, and it retries the failed migration. These queries show the applied migrations and the active statements:

```sh
dbq() { timeout 30s podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres psql -d gateway -c "$1"; }
dbq 'SELECT name, applied_at FROM schema_migrations ORDER BY name DESC LIMIT 5'
dbq "SELECT pid, state, wait_event_type, now() - xact_start AS age, left(query, 80) AS query FROM pg_stat_activity WHERE datname = current_database() AND state <> 'idle'"
```

7. Wait for `/readyz`. The last row of `schema_migrations` must be `083_purchase_order_installment_position.sql`.

#### Locks and duration

Each migration holds its table locks until its commit. Migrations 064, 069, 070 and 072 to 083 limit each wait for a lock to 15 seconds (`lock_timeout`). This does not limit the total time. On a lock timeout (`SQLSTATE 55P03`), the migration rolls back. Stop long queries and other database clients, and let the Gateway retry. Migrations 062, 063, 065 to 068 and 071 have no lock limit.

- 064 replaces the 131 foreign keys between replica tables with composite keys that include the account.
- 071 moves list publication to `replica.list_items` and copies the published positions.
- 072 builds partial indexes for detail refresh on 21 tables. PostgreSQL reads each table, uses disk space for the new indexes and blocks writes to those tables until the commit. Reads can continue. The disk space on production data is UNCONFIRMED.
- 073 adds `detail_pending_at` to the replica tables with details and writes it on each pending row.
- 074 to 082 rewrite replica tables and refresh the change triggers. The trigger refresh also locks the other replica tables.
- 083 fills the installment positions, builds the new unique index and refreshes the change triggers.

Migrations 062 to 074 took 4.1 seconds in total on a copy of the pilot data (about 100,000 contacts), with no other workload. The slowest were 071 (1.17 s), 064 (0.84 s) and 074 (0.47 s). This measurement used the earlier file numbers of the same migrations. The time of 075 to 083 is UNCONFIRMED. A larger replica takes longer.

#### Breaking changes for SQL readers

- 062 removes the calendar window tables (`replica_window_*`), their functions and triggers, and the `sync-*-windows` jobs.
- 064 changes each foreign key between replica tables to `(account_id, <column>)`. The constraint names do not change.
- 069 and 070 make `stock_item_deposits.deposit_id`, `stock_items.product_id` (075 changes this again), `crm_actions.crm_subject_id` and `crm_annotations.crm_subject_id` required, and add unique keys on stock and product tag rows.
- 071 removes `replica_coverage.last_sync`. Use `list_observed_at`.
- 074 renames `purchase_orders.product_category_id` to `revenue_expense_category_id`, `payables.payment_type_id` to `payment_form_code` (now the Olist code, not a row ID) and `service_orders.seller_id` to `seller_contact_id`.
- 075 moves services out of `replica.products` into `replica.services`. A row that names a service has `service_id` in place of `product_id`, and `product_id` of `stock_items` and `product_kit_items` can be NULL.
- 076 merges `payment_types` and `receiving_methods` into `payment_forms` (`payment_form_id` in the documents that refer to a form) and renames `payment_methods` to `payment_channels` (`payment_channel_id`). It also renames `contacts.nationality` to `birthplace`, `purchase_order_installments.payment_method` to `payment_instrument`, and `payment_type` of the integrated payment tables to `payment_instrument_code`. `orders.freight_payer` replaces `carriers.freight_payer`, and `service_orders.form_id` is removed.
- 077 removes `carriers`, `product_variants` and `product_variant_costs`. Carriers are contacts (`carrier_contact_id`), variants are products, and variant costs are in `product_costs`. It moves `company` and `disregard` from `stock_item_deposits` to `deposits`, renames `name` to `description` (and `crm_subjects.name` to `subject`) and removes the duplicate name columns of documents.
- 078 adds the alternate list columns to `payment_forms`, adds `route` to the primary key of `replica.list_items` and adds `public.replica_list_routes`.
- 079 stores upstream codes in place of slugs in the status and type columns, and removes `invoices.origin_type_raw` (the code is in `origin_type`). Join the code lookup tables for slugs or Portuguese labels.
- 080 removes typed copies of fields that belong to linked records (for example the customer columns of `crm_subjects` and the order, sale and invoice columns of `picking_orders` and `shipment_packages`). It adds rows for product suppliers, manufacturing stages, payment channel form codes and document markers, and removes the `markers` columns.
- 081 removes `raw` from the 37 replica tables that also store `list_item` or `detail`. Read `list_item`, `detail` or `reference_item`.
- 082 renames 69 replica columns to standard English names and `product_manufacturing` to `product_manufacturing_items`, with their constraints and indexes. Examples: `orders.customer_id` to `contact_id`, `orders.created_at` to `order_date`, money columns to `amount` or `*_amount`. See `internal/storage/migrations/082_standardize_replica_naming.sql` and [Replica names](../olist-api.md#replica-names).
- 083 makes `purchase_order_installments.olist_id` optional. Use `(account_id, purchase_order_id, ordinal)` to identify a position in the purchase order. The migration orders existing rows by installment number, then by Olist ID. The Gateway assigns positions from the order of `parcelas` in each response.

The commit messages of the release give the full lists.

#### A migration that stops on data

Migrations 064, 069 and 070 stop when the data violates a new constraint. The failed migration rolls back and deletes no data. 064 names the table and the constraint of a reference without a target in the same account. 069 and 070 name the table and the problem (a missing required value or a duplicate), but no rows. In that case:

1. Stop the Gateway, so that it does not retry.
2. Find the rows on protected storage. For 069 and 070, use the condition of the failed check in the file in `internal/storage/migrations/` as a `SELECT`. Record only keys and counts.
3. Do not delete or change rows without a decision from the developer. Then correct the rows and start the new release again, or return to the old release as in step 3 above.

The other migrations have no check that reports violations.

#### After the upgrade

- `GATEWAY_LOG_LEVEL` is new. The default is `info`, and the Gateway does not start with a value other than `debug`, `info`, `warn` or `error` ([Set the log level](gateway-compose.md#set-the-log-level)).
- Payment forms come from `/formas-recebimento` and `/formas-pagamento`. The publication of `/formas-recebimento` stays. `/formas-pagamento` reads through to Olist until its first list observation. A payment form sweep in progress starts again ([Catalogue and payment links](../olist-api.md#catalogue-and-payment-links)).
- Expect a backlog of details (see [First-load expectations](#5-first-load-expectations)).

### One-time upgrade to module levels

The migration `060_hierarchical_module_grants.sql` replaces one grant for each capability with one level for each module (D0086). A higher level includes the lower ones, so some credentials gain access: for example, a grant that only wrote now reads too. The migration runs only with the approval of the operator, and the Gateway does not start without it. A new database, or one without grants, needs no approval.

1. Check out the release and build the new image. Do not start it: `timeout 12m podman compose -f compose.yaml -f compose.backup.yaml build gateway`.
2. In the running release, open **Credentials** and record each **Access removed when permissions moved to modules** notice that you still need to act on. The upgrade keeps these notices in the column `credentials.grant_migration_loss_archive`, and the new dashboard does not show them.
3. Stop every Gateway instance that uses the database. Keep PostgreSQL running: `timeout 3m podman compose -f compose.yaml -f compose.backup.yaml stop gateway`.
4. Run the preflight on the host of the database. It only reads:

```sh
timeout 5m podman compose -f compose.yaml -f compose.backup.yaml run --rm --no-deps gateway grant-preflight
```

Without a container, set `GATEWAY_DATABASE_URL_FILE` and run `mise run grant-preflight`.

5. Review the report. It never prints a filter value.
   - **Grants that block the cutover**: two capabilities hold different values for one filter, or a filter belongs to a route that the level cannot include. Start the old release, correct these grants in **Credentials**, stop it and run the preflight again.
   - **Access that credentials gain**: every new capability. A gained capability has no fixed filter. This also applies when an earlier upgrade removed a filtered read and kept the write grant. If a credential must not gain access, remove its write level in the old release first.
   - **Levels that the module does not offer**: the level is lowered or removed.
   - **Fixed filters that stay**: the operations and parameter names.
6. Take the restore point before the migration, on protected storage, and keep the previous image:

```sh
umask 077
timeout 15m podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres pg_dump -Fc -d gateway > <protected-dir>/before-module-levels.dump
```

7. Start the new release with the digest of the report: `GATEWAY_GRANT_SNAPSHOT=<digest> timeout 12m podman compose -f compose.yaml -f compose.backup.yaml up -d gateway`. If the grants or the catalog changed after the preflight, the start stops and changes nothing: run the preflight again. This includes a newer release with another catalog. Later starts ignore the variable.
8. Check `/readyz` and one limited read.

To return to the previous release, restore the dump, because the old release cannot read the new grants. On the upgraded database it starts and reports ready, but requests with a credential fail. To restore:

1. Stop traffic at the tunnel and stop the Gateway.
2. Restore the dump into a new database and keep the upgraded one for the write list:

```sh
pg() { timeout 30m podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres "$@"; }
pg createdb gateway_restore
pg pg_restore --exit-on-error -d gateway_restore < <protected-dir>/before-module-levels.dump
pg psql -v ON_ERROR_STOP=1 -d postgres -c 'ALTER DATABASE gateway RENAME TO gateway_upgraded' -c 'ALTER DATABASE gateway_restore RENAME TO gateway'
```

3. Reconcile the writes after the restore point as in [Rollback](#8-rollback), steps 3, 4 and 6 to 8. Take the write list from the `write_log` table of `gateway_upgraded`.
4. Start the previous image.

## 3. Create the real-account credential with write grants

A credential holds one level for each Olist application module on each account: `read`, `insert_edit` or `delete` (D0041, D0086). A higher level includes the lower ones: `delete` includes `insert_edit` and `read`. The catalog maps each operation to one module and one capability (`internal/catalog/modules.json`). Grants only narrow the upstream scope. Nothing is granted by default (D0047).

Levels that the Gateway offers:

| modules | offered levels |
| --- | --- |
| account_information, deposits, intermediaries, payment_methods, receiving_methods, shipping_methods, users | read |
| brands, payables, picking, price_lists, purchase_orders, receivables, service_orders, shipping, stock | read, insert/edit |
| bank_statements, cash, categories, contacts, crm, invoices, orders, products, quotes, services | read, insert/edit, delete |

The modules `ads` and `triggers` have no route that the Gateway serves, so the dashboard does not show them.

1. In the dashboard open **Credentials**, create one credential for the real account. Save the token once; the Gateway stores only its hash (D0041).
2. For a read-only agent: choose **Read** on the needed modules for the real account only. Add fixed filters where the client must see a slice (for example `overdue_only` on receivables). A fixed filter is always applied; the caller cannot override it (D0041).
3. For a write agent: choose **Insert/edit** and, only where needed, **Delete** on the same modules. A level covers all routes of its capability and of the capabilities below it. A fixed filter limits one route; the level of the module must include that route.
4. Create a separate short-lived credential for the first manual write checks below. Revoke it when the checks are done.

Writes need one `Idempotency-Key` header per intended write (D0055). The key has 1 to 128 ASCII letters, digits, `-`, `.` or `_`, scoped to the credential and the account. A repeat with the same key and the same request replays the stored Olist result. A repeat with a different request returns `409`. A write without the key is refused. The Gateway never makes the key for the client.

## 4. Set the call budget from the Olist plan limit

Each Olist account has separate read and write limits per minute. All applications on the account share those limits. The Gateway applies one share to both limits, each taken from a successful `X-RateLimit-Limit` response. Before Olist reports a limit for a request type, the Gateway uses the lowest documented Olist plan limit. See the [Gateway runbook](gateway-compose.md#set-an-accounts-olist-budget) for upgrade steps.

| Variable | Default | Purpose |
| --- | --- | --- |
| `GATEWAY_BUDGET_DEFAULT_PERCENT` | 50 | Default share for reads and writes, from 1 to 100 percent |
| `GATEWAY_BUDGET_BURST` | 3 | Short-limit burst, from 2 to 4 |
| `GATEWAY_BUDGET_MAX_CONCURRENT` | 2 | Parallel upstream slots, from 2 to 4 |

In the account dialog, choose **Use environment default**, **Fixed share**, or **Schedule**. To clear a saved budget, select **Use environment default** and click **Save budget**. A fixed share from 1 to 100% applies at all times.

For a schedule of 10% during business hours and 90% at other times, set **Base share (%)** to 90. Add one exception window for Monday to Friday from `08:00` to `18:00` at 10%. Enter times in São Paulo time on a 24-hour clock, or use the clock button. An end before the start covers both ends of each selected day. Use `24:00` for the end of the day. Equal start and end times cover the full day. Check the **Weekly preview** before you save. If JavaScript is off, click **Update preview** to check your edits. The dashboard rejects overlapping exception windows and gives the first overlap with its two row numbers and time span.

Set 100% for an account that only the Gateway uses. The **Usage** page shows the current share, the effective calls per minute when known, and upstream attempts in the last minute. Background sync uses the share that clients leave available and keeps one token and one slot for clients.

`scripts/preflight` reports the default share and request controls from the running Gateway container. Set `GATEWAY_COMPOSE_FILE` if the deployment uses a different base file.

## 5. First-load expectations

The initial load of a resource runs in two phases: list pages first (100 items per call), then pending details, newest records first. The list and detail jobs of different resources take turns. Incremental sync uses overlapping update windows; other resources use periodic full scans. Each resource has a cadence class ([the cadence table](../olist-api.md#replica-sync-cadence)): the next list starts one list period after the last run completes, 15 minutes for orders, receivables, contacts and products, 30 minutes for payables and stock, 6 hours for documents, and 24 hours for reference data and CRM walks. A record whose detail fails waits for a retry (1 minute, doubled to at most 24 hours) while the other records continue, and the first load can complete before that retry. A `403` on the list or detail of a resource stops that job for 6 hours. A `403` on a referenced record, a child collection or a related route skips only that read, and the coverage of that resource records it. A record becomes a tombstone after two complete full scans miss it. A child row (for example an item or an installment) that a parent detail, or an unpaginated child route, omits is deleted at once; a child row of a list or a paginated route needs two complete observations without it. Contact types are an exception: each observed array replaces them at once, also from a list item. For resources with incremental sync, full scans start at least 24 hours apart. Retries and backlogs can increase the delay. A missing referenced record is fetched by the sync. A reauthorization pause stops jobs without retries. During the first load the API still answers: a missing record is read through Olist, stored and returned (D0058). Allow one day per 20,000 records at a conservative share; the dashboard **Sync** page shows coverage per account and resource, last sync, last error and pending details.

After the upgrade, expect a backlog of listed details older than their detail
round. The jobs check the oldest eligible details first after pending work.
The backlog uses the account's available sync share and can take longer than
one round to clear. [Replica sync cadence](../olist-api.md#replica-sync-cadence)

## 6. Back up before the first write

Follow [the backup runbook](postgres-backup.md) before any write on the real account (D0054): one encrypted off-host pgBackRest repository, full backup on Sunday 02:00 UTC, differential Monday to Saturday 02:00 UTC, 90-day point-in-time recovery, RPO 15 minutes, RTO 4 hours. Record the image digest, bucket, stanza `gateway` and keyring checksum in the recovery inventory. Size `BACKUP_WAL_RESERVE_KIB` from peak WAL generation rate times the time needed to restore repository access, with a margin, and set it before the pilot. Take the first full backup and confirm a green health result:

```sh
scripts/postgres-backup full
BACKUP_WAL_RESERVE_KIB=<kib> scripts/postgres-backup health
timeout 3m podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres pgbackrest --stanza=gateway info
```

Keep the Gateway keyring recovery copy separate from the database backup.

## 7. First manual write checks on fictional records

Run the checks on the real account with the short-lived credential. Each row in `docs/status.md` has its own manual step for the real account; follow that step for each module the credential grants. The quote cycle below is the example. Create a fictional test record, update it, then delete it. Never touch a real business record. Use a new idempotency key for each intended write. If a write returns `write_uncertain`, check Olist before you choose another key (D0055).

1. Create: `POST /v1/orcamentos?contas=<slug>` with `Content-Type: application/json` and a new `Idempotency-Key`. Use test data that the account accepts. Save the `200` response with the ID. Repeat the same request and key and verify the same status and ID (replay, no second record in Olist).
2. Read back: `GET /v1/orcamentos/<id>?contas=<slug>` and verify the mirror can read the new record.
3. Update: `PUT /v1/orcamentos/<id>?contas=<slug>` with a new key and a fictional change. Read back and verify the change.
4. Delete: `DELETE /v1/orcamentos/<id>?contas=<slug>` with a new key. Verify `204` with an empty body. Repeat with the same key and verify the same response. Confirm in Olist that the test record is gone.
5. For a `fail` or `candidate` row, wait for the sandbox check on `dev` to pass before you run the manual step.
6. Revoke the short-lived credential. Record only keys, types, counts and stages, never names, documents, amounts, emails or tokens.

## 8. Rollback

1. Disable write grants: in **Credentials** lower each level to **Read** or revoke the credential. New writes stop at once with `403`. Reads continue.
2. Stop traffic at the tunnel, then stop writers. Keep PostgreSQL running.
3. Choose an explicit UTC restore point before the bad write. On the stopped deployment's database, list the `write_log` entries with `intended_at` or `finished_at` at or after that point. Include all entries with `finished_at IS NULL`, even those started before the restore point. Keep the list on protected storage. If the database is unavailable, restore a separate copy through the latest available WAL to recover the write list. Keep traffic stopped while you resolve any gap in the list.
4. Make a separate list of uncertain writes from those entries. Select rows with `response_body IS NULL`. This includes unfinished writes (`finished_at IS NULL`) and finished writes with no saved response. A recorded `lookup_status` only describes a later read and cannot establish whether the write ran.
5. Restore PostgreSQL as in [the recovery runbook](postgres-backup.md#recover-after-host-loss). Fence the host, restore to a new empty volume with `pgbackrest restore`, start PostgreSQL with `archive_mode=off`, verify counts and timestamps, and reload the independently recovered keyring. Reauthorize accounts if restored refresh tokens predate a rotation.
6. Olist keeps any writes it accepted after the restore point. For each uncertain write, use `credential_id`, `account_id`, `intended_at`, `operation_id`, and `path` to identify the request with the client that sent it. Ask the client for the request time, the credential ID, and the original idempotency key from its records. Compare the SHA-256 digest of that key with `request_key` on protected storage. The log does not store the request body. For an uncertain create, it can also lack the new record ID. Use the client's request details to search the authorized Olist account by date, contact, or record number, as available. Confirm whether the write took effect before you make a correction.
7. Inspect the other affected records in the authorized Olist accounts. Correct the Olist state by hand as needed, and record the outcome of each uncertain write in the protected incident record. Never replay writes from either log. Keep traffic stopped until every uncertain result is resolved.
8. Keep the tunnel closed. Check that the restored credentials have no write grants. Permit Gateway access to Olist for sync. Let the Gateway sync the affected accounts and resources, then verify that the replica reflects the corrected Olist records. Check coverage and errors on the **Sync** page. Verify `/healthz`, `/readyz` and a limited read. Take a new full backup before you resume traffic.

## 9. What to watch

Dashboard: **Sync** (coverage per account and resource, last sync, last error, pending details), **Usage** (upstream attempts per account in the last minute, share use), **Credentials** (grants), **Access log** (one row per request with credential, account, operation, status and error code; read source and internal failures stay here, never in client answers per D0058), **Audit** (account budget changes, grant changes). Logs: `replica sync job completed`, `replica sync job failed` and `replica sync cycle completed` lines with `olist_calls`, `olist_429s` and `rate_limit_wait_ms`. The `replica sync job deferred` line has the debug level. To see it, set `GATEWAY_LOG_LEVEL=debug` (see [Set the log level](gateway-compose.md#set-the-log-level)). For the age of pending details, retry waits and failed jobs, see [Read sync health](gateway-compose.md#read-sync-health). Metrics (`/metrics` with its own bearer, `GATEWAY_METRICS_TOKEN_FILE`): `gateway_requests_total`, `gateway_request_duration_seconds`, `gateway_upstream_attempts_total`, `gateway_sync_oldest_pending_detail_seconds`, `gateway_sync_backoff_records`, `gateway_sync_job_dead`, `gateway_sync_job_last_error`. Page on failed backup, backup age over 26 hours (full over 170 hours), WAL lag over 8 minutes and free space below `BACKUP_WAL_RESERVE_KIB` (D0054).

## Commands used in this runbook

| command | source |
| --- | --- |
| `timeout 12m podman compose -f compose.yaml -f compose.backup.yaml up -d --build` | [the Gateway runbook](gateway-compose.md) |
| `curl --fail --max-time 5 http://127.0.0.1:8080/healthz` | [the Gateway runbook](gateway-compose.md) |
| `curl --fail --max-time 5 http://127.0.0.1:8080/readyz` | [the Gateway runbook](gateway-compose.md) |
| `timeout 30s podman compose -f compose.yaml -f compose.backup.yaml ps` | [the Gateway runbook](gateway-compose.md) |
| `scripts/preflight` | this issue, `scripts/preflight` |
| `gateway grant-preflight` (`mise run grant-preflight`) | `cmd/gateway/grants.go`, `scripts/grant-preflight` |
| `scripts/postgres-backup full` | [the backup runbook](postgres-backup.md) |
| `BACKUP_WAL_RESERVE_KIB=<kib> scripts/postgres-backup health` | [the backup runbook](postgres-backup.md), `scripts/postgres-backup` |
| `timeout 3m podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres pgbackrest --stanza=gateway info` | [the backup runbook](postgres-backup.md) |
