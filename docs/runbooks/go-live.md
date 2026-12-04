# Go-live on the real account

Use this runbook to move from the pilot to production on the real Olist account. Do only steps that the 0101 sandbox has validated. Repeat the validated read and write checks on the real account with fictional test records. Never use real business records for a test. Never call the real Olist API from a test. Keep secrets in files outside the repository, as described in [the Gateway runbook](gateway-compose.md).

## 1. Build and deploy the release

1. Select the release commit on `dev` that passed `mise run gate` and `mise run integration`.
2. Prepare the host as in [the Gateway runbook](gateway-compose.md): set `GATEWAY_SECRET_DIR` with the three secret files, set `GATEWAY_PUBLIC_URL` and `GATEWAY_MCP_ORIGIN`, and route the two Cloudflare Tunnel hostnames to `http://127.0.0.1:8080` (API) and `http://127.0.0.1:8787` (web) (D0042). PostgreSQL has no public port. The Gateway image runs as UID `10001`, non-root, pinned by digest (`compose.yaml`, `Containerfile`).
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
8. Check `/readyz` and one limited read. Tell clients that read cursors from the old release are invalid.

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

Writes need one `Idempotency-Key` header per intended write on the mirror, or one `idempotency_key` argument per intended write on the MCP (D0055). The key has 1 to 128 ASCII letters, digits, `-`, `.` or `_`, scoped to the credential and the account. A repeat with the same key and the same request replays the stored Olist result. A repeat with a different request returns `409`. A write without the key is refused. The Gateway never makes the key for the client.

## 4. Set the call budget from the Olist plan limit

Each Olist account has separate read and write limits per minute. All applications on the account share those limits. The Gateway applies one share to both limits, each taken from a successful `X-RateLimit-Limit` response. Before Olist reports a limit for a request type, the Gateway uses the lowest documented Olist plan limit. See the [Gateway runbook](gateway-compose.md#set-an-accounts-olist-budget) for upgrade steps.

| Variable | Default | Purpose |
| --- | --- | --- |
| `GATEWAY_BUDGET_DEFAULT_PERCENT` | 50 | Default share for reads and writes, from 1 to 100 percent |
| `GATEWAY_BUDGET_BURST` | 3 | Short-limit burst, from 2 to 4 |
| `GATEWAY_BUDGET_MAX_CONCURRENT` | 2 | Parallel upstream slots, from 2 to 4 |

The Gateway uses the default for an account that has no budget of its own. In the account dialog, the mode "Fixed share" sets one share from 1 to 100% for all times; it shows the default until you save. Saving keeps that share for the account, also when the default changes later. Choose "Schedule" to set the share by weekday and time (São Paulo time), for example 10% from Monday to Friday between 08:00 and 18:00 and 90% the rest of the week. Type each time on a 24-hour clock as `HH:MM`, or pick it with the clock button of the field. Each range applies only inside the days you select and never goes on into the next day (D0088). An end of `24:00` is the end of that day; an end of `00:00` means the same. An end that is earlier than the start covers two parts of each selected day: from `00:00` to the end and from the start to `24:00`. Equal start and end times cover the whole day. For example, Monday to Friday `07:00` to `19:00` at 25%, Monday to Friday `19:00` to `07:00` at 75% (so `00:00` to `07:00` and `19:00` to `24:00` on each of those days), and Saturday and Sunday `00:00` to `24:00` at 100%. The ranges must cover the whole week. Set 100% for an account that only the Gateway uses. The **Usage** page shows the share in effect now, the effective calls per minute when known, and upstream attempts in the last minute. Background sync uses the share that clients leave available and keeps one token and one slot for clients.

`scripts/preflight` reports the default share and request controls from the running Gateway container. Set `GATEWAY_COMPOSE_FILE` if the deployment uses a different base file.

## 5. First-load expectations

The initial load runs in two phases: list pages first (100 items per call), then details by priority (recent and open records first). Incremental sync uses overlapping update windows; other resources use periodic full scans. A record becomes a tombstone only after two complete scans miss it. A missing referenced record is fetched by the sync. A reauthorization pause stops jobs without retries. During the first load the API and the MCP still answer: a missing record is read through Olist, stored and returned (D0058). Allow one day per 20,000 records at a conservative share; the dashboard **Sync** page shows coverage per account and resource, last sync, last error and pending details.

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

Dashboard: **Sync** (coverage per account and resource, last sync, last error, pending details), **Usage** (upstream attempts per account in the last minute, share use), **Credentials** (grants), **Access log** (one row per request with credential, account, operation, status and error code; read source and internal failures stay here, never in client answers per D0058), **Audit** (account budget changes, grant changes). Logs: `replica sync job completed`, `replica sync job failed` and `replica sync cycle completed` lines with `olist_calls`, `olist_429s` and `rate_limit_wait_ms`. Metrics (`/metrics` with its own bearer, `GATEWAY_METRICS_TOKEN_FILE`): `gateway_requests_total`, `gateway_request_duration_seconds`, `gateway_upstream_attempts_total`. Page on failed backup, backup age over 26 hours (full over 170 hours), WAL lag over 8 minutes and free space below `BACKUP_WAL_RESERVE_KIB` (D0054).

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
