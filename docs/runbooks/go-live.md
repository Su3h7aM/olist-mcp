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

## 3. Create the real-account credential with write grants

Permissions are per credential: accounts plus module capabilities (D0041, D0065). The unit is the Olist application module plus `read`, `insert_edit` or `delete`. The catalog maps each operation to one module and one capability (`internal/catalog/modules.json`). Grants only narrow the upstream scope. Nothing is granted by default (D0047).

Module capabilities that Olist offers (`internal/catalog/modules.json`):

| modules | read | insert/edit | delete |
| --- | --- | --- | --- |
| account_information, deposits, intermediaries, payment_methods, receiving_methods, shipping_methods, triggers, users | yes | no | no |
| ads, brands, payables, picking, price_lists, purchase_orders, receivables, service_orders, stock | yes | yes | no |
| bank_statements, cash, categories, contacts, crm, invoices, orders, products, quotes, services, shipping | yes | yes | yes |

Eight modules are read-only. Nine modules offer read plus insert/edit without delete. Eleven modules offer all three capabilities. Seventeen modules have no delete. The dashboard shows only the capabilities that Olist offers for each module.

1. In the dashboard open **Credentials**, create one credential for the real account. Save the token once; the Gateway stores only its hash (D0041).
2. For a read-only agent: grant `read` on the needed modules for the real account only. Add fixed filters where the client must see a slice (for example `overdue_only` on receivables). A fixed filter is always applied; the caller cannot override it (D0041).
3. For a write agent: add `insert_edit` and, only where needed, `delete` on the same modules. A write grant covers all routes of that capability. Review **Access removed when permissions moved to modules** after an upgrade and re-select the needed capabilities.
4. Create a separate short-lived credential for the first manual write checks below. Revoke it when the checks are done.

Writes need one `Idempotency-Key` header per intended write on the mirror, or one `idempotency_key` argument per intended write on the MCP (D0055). The key has 1 to 128 ASCII letters, digits, `-`, `.` or `_`, scoped to the credential and the account. A repeat with the same key and the same request replays the stored Olist result. A repeat with a different request returns `409`. A write without the key is refused. The Gateway never makes the key for the client.

## 4. Set the call budget from the Olist plan limit

Each Olist account has its own per-minute limit, shared with other apps of that account (D0032, D0057). Reads and writes have separate limits. The value depends on the Olist plan (for example the pilot reports 60 reads per minute in `X-RateLimit-Limit`; extensions add capacity). The developer supplies the plan value. This runbook gives the rule, not a number.

Rule: set the per-account share in the dashboard **Accounts** page (read share and write share, default 50% each). The Gateway applies the share to the live limit from `X-RateLimit-Limit`. Until the first Olist response, it applies the share to the configured ceiling. It always keeps the reserve for other apps and for clients (D0057, D0040).

Ceilings and defaults (`internal/config/proxy.go:34`, [the Gateway runbook](gateway-compose.md#set-an-accounts-olist-budget)):

| variable | default | meaning |
| --- | --- | --- |
| `GATEWAY_BUDGET_PER_MINUTE` | 30 | global read ceiling per account |
| `GATEWAY_BUDGET_WRITE_PER_MINUTE` | 20 | global write ceiling per account |
| `GATEWAY_BUDGET_BURST` | 3 | short-limit burst (use 2 to 4) |
| `GATEWAY_BUDGET_MAX_CONCURRENT` | 2 | parallel upstream slots (use 2 to 4) |
| `GATEWAY_BUDGET_RESERVE` | 10 | remaining quota that forces a wait for the reset |

Inside the share, live requests and writes go first, read-through next, background sync last. Sync uses what clients leave, with a small part kept free for clients. Raise the share only for an account that only the Gateway uses. The **Usage** page shows upstream attempts per account in the last minute. `scripts/preflight` uses the deployment Compose file list to read the running Gateway container. Set `GATEWAY_COMPOSE_FILE` if the deployment uses a different base file. Each unset or empty value uses the Gateway default in the table.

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

1. Disable write grants: in **Credentials** remove `insert_edit` and `delete` or revoke the credential. New writes stop at once with `403`. Reads continue.
2. Stop traffic at the tunnel, then stop writers. Keep PostgreSQL running.
3. Choose an explicit UTC restore point before the bad write. On the stopped deployment's database, list the `write_log` entries with `intended_at` or `finished_at` at or after that point. Include all entries with `finished_at IS NULL`, even those started before the restore point. Keep the list on protected storage. If the database is unavailable, restore a separate copy through the latest available WAL to recover the write list. Keep traffic stopped while you resolve any gap in the list.
4. Make a separate list of uncertain writes from those entries. Select rows with `response_body IS NULL`. This includes unfinished writes (`finished_at IS NULL`) and finished writes with no saved response. A recorded `lookup_status` only describes a later read and cannot establish whether the write ran.
5. Restore PostgreSQL as in [the recovery runbook](postgres-backup.md#recover-after-host-loss). Fence the host, restore to a new empty volume with `pgbackrest restore`, start PostgreSQL with `archive_mode=off`, verify counts and timestamps, and reload the independently recovered keyring. Reauthorize accounts if restored refresh tokens predate a rotation.
6. Olist keeps any writes it accepted after the restore point. For each uncertain write, use `credential_id`, `account_id`, `intended_at`, `operation_id`, and `path` to identify the request with the client that sent it. Ask the client for the request time, the credential ID, and the original idempotency key from its records. Compare the SHA-256 digest of that key with `request_key` on protected storage. The log does not store the request body. For an uncertain create, it can also lack the new record ID. Use the client's request details to search the authorized Olist account by date, contact, or record number, as available. Confirm whether the write took effect before you make a correction.
7. Inspect the other affected records in the authorized Olist accounts. Correct the Olist state by hand as needed, and record the outcome of each uncertain write in the protected incident record. Never replay writes from either log. Keep traffic stopped until every uncertain result is resolved.
8. Keep the tunnel closed. Check that the restored credentials have no write grants. Permit Gateway access to Olist for sync. Let the Gateway sync the affected accounts and resources, then verify that the replica reflects the corrected Olist records. Check coverage and errors on the **Sync** page. Verify `/healthz`, `/readyz` and a limited read. Take a new full backup before you resume traffic.

## 9. What to watch

Dashboard: **Sync** (coverage per account and resource, last sync, last error, pending details), **Usage** (upstream attempts per account in the last minute, share use), **Credentials** (grants, migration losses), **Access log** (one row per request with credential, account, operation, status and error code; read source and internal failures stay here, never in client answers per D0058), **Audit** (account budget changes, grant changes). Logs: `replica sync job completed`, `replica sync job failed` and `replica sync cycle completed` lines with `olist_calls`, `olist_429s` and `rate_limit_wait_ms`. Metrics (`/metrics` with its own bearer, `GATEWAY_METRICS_TOKEN_FILE`): `gateway_requests_total`, `gateway_request_duration_seconds`, `gateway_upstream_attempts_total`. Page on failed backup, backup age over 26 hours (full over 170 hours), WAL lag over 8 minutes and free space below `BACKUP_WAL_RESERVE_KIB` (D0054).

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
