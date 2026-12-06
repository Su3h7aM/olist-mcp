# Go-live on the real account

Use this runbook to move from the pilot to production on the real Olist account. Do only steps that the 0101 sandbox has validated. Repeat the validated read and write checks on the real account with fictional test records. Never use real business records for a test. Never call the real Olist API from a test. Keep secrets in files outside the repository, as described in [the Gateway runbook](gateway-compose.md).

## 1. Build and deploy the release

1. Select the release commit on `dev` that passed `mise run gate`. The gate includes the integration suite. After the first push of this release, watch the first CI run (`.github/workflows/checks.yaml`): it runs the full suite, which adds about 3 minutes (UNCONFIRMED on the CI runner). For an existing database, also follow [Upgrade the pilot database to the squashed migrations](#upgrade-the-pilot-database-to-the-squashed-migrations).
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

`gateway serve` applies pending migrations at startup under an advisory lock (`internal/storage/storage.go`). `/readyz` returns success only when PostgreSQL is reachable, so a passed `/readyz` after a fresh start proves that the startup migration ran. The highest-numbered file in `internal/storage/migrations/` is the current version. `scripts/preflight` prints it and, when database access is configured, checks that `schema_migrations` lists it. Never edit a migration after `main`; add a new one.

### Upgrade the pilot database to the squashed migrations

This release replaces migrations `001` to `085` with `001_initial_schema.sql`. The pilot database already has that schema through `085_clean_code_lookup_placeholders.sql`, so the Gateway does not run the new file on it. At startup, `storage.Migrate` reads `schema_migrations`:

- It holds `085_clean_code_lookup_placeholders.sql`: the Gateway records `001_initial_schema.sql` as applied, changes no table, and then applies any later file (`002` and higher). The old rows stay.
- It is empty (a new database): the Gateway applies `001_initial_schema.sql` and every later file.
- It holds other rows, with neither `001_initial_schema.sql` nor `085_clean_code_lookup_placeholders.sql`: the database is older than the pilot. The Gateway refuses to start and changes nothing. Restore a backup from migration `085` or later. Do not edit `schema_migrations` by hand.

1. Build the new image: `timeout 12m podman compose -f compose.yaml -f compose.backup.yaml build gateway`.
2. Stop every Gateway process that uses the database, on all hosts: `timeout 3m podman compose -f compose.yaml -f compose.backup.yaml stop gateway`.
3. Take a restore point on protected storage and keep the previous image:

```sh
umask 077
timeout 15m podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres pg_dump -Fc -d gateway > <protected-dir>/before-squash.dump
```

4. Start the new release: `timeout 12m podman compose -f compose.yaml -f compose.backup.yaml up -d gateway`.
5. Wait for `/readyz`. This query returns one row:

```sh
timeout 30s podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres psql -d gateway -c "SELECT name FROM schema_migrations WHERE name = '001_initial_schema.sql'"
```

To return to the previous release, stop the Gateway and start the previous image. The schema does not change, and the old release ignores the extra row in `schema_migrations`. To go back to the data of the restore point, restore the dump as in [Rollback](#8-rollback).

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
| `scripts/postgres-backup full` | [the backup runbook](postgres-backup.md) |
| `BACKUP_WAL_RESERVE_KIB=<kib> scripts/postgres-backup health` | [the backup runbook](postgres-backup.md), `scripts/postgres-backup` |
| `timeout 3m podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres pgbackrest --stanza=gateway info` | [the backup runbook](postgres-backup.md) |
