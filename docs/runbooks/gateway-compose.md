# Run the Gateway with Compose

Run the commands from the repository root. The examples use `podman compose` with a Compose provider. For Docker, set `CONTAINER_ENGINE=docker` and use `docker compose`.

## Prepare the host

1. Make a directory outside the checkout for deployment secrets. Set `GATEWAY_SECRET_DIR` to its absolute path. Keep the directory accessible only to the deployment operator and restrict access to the files. Create these files without putting their contents in the shell history or in a Compose environment file.

   | File | Contents |
   | --- | --- |
   | `postgres-password` | The password for the `postgres` database user. PostgreSQL reads it when it first initializes the volume. |
   | `database-url` | A PostgreSQL URL for user `postgres`, host `postgres`, port `5432`, and database `gateway`. URL-encode the password. Use `sslmode=disable` for this same-host private bridge. |
   | `encryption-keys` | A comma-separated list of `id:base64key` entries. Use 32 random bytes per key. Put the active key first and keep the recovery copy separate from the database backup. |

   The Gateway runs as UID and GID `10001` in the container. Make the `database-url` and `encryption-keys` files readable by that identity in the container. Compose providers that use bind mounts keep the host file permissions. For rootless Podman, use `podman unshare` to check the mapped ownership. PostgreSQL starts as container root and reads `postgres-password` during initialization.
2. Set `GATEWAY_PUBLIC_URL` to the dashboard HTTPS origin. Register `<GATEWAY_PUBLIC_URL>/oauth/callback` with Olist. Use `GATEWAY_API_PORT` and `GATEWAY_WEB_PORT` to change the host ports from `8080` and `8787` if necessary.
3. Configure Cloudflare Tunnel on the host, outside the Compose project. Route the API hostname to `http://127.0.0.1:8080` and preserve the API hostname in the `Host` header. Route the dashboard hostname to `http://127.0.0.1:8787`. Use the corresponding host ports if you changed them. The Compose port bindings accept host connections on loopback only. The Gateway binds inside its container so the bridge can deliver both published ports. The bridge allows outgoing connections for Olist and off-host backups. PostgreSQL has no published port.
4. For backup and recovery, follow the [PostgreSQL backup runbook](postgres-backup.md) before starting the Gateway. Use the same Compose file list for all lifecycle commands when the backup fragment is active.

## Start and check the services

```sh
timeout 12m podman compose up -d --build
curl --fail --max-time 5 http://127.0.0.1:8080/healthz
curl --fail --max-time 5 http://127.0.0.1:8080/readyz
timeout 30s podman compose ps
```

The Gateway applies database migrations at startup. `/healthz` checks that the Gateway responds, and `/readyz` also checks PostgreSQL. After both probes pass, start sending traffic through the tunnel. To stop the stack and keep its PostgreSQL data volume, run `timeout 205s podman compose stop`.

## Upgrade operation grants to module grants

1. Stop the old Gateway before you start the release that uses module grants. Take a database backup with the [backup runbook](postgres-backup.md). Use that backup if you must run the old release again.
2. Start the new Gateway. The migration retains a module capability for an account when the credential had every operation in that capability. It copies each retained route's fixed filters with their values. Partial access is removed. The migration adds no access.
3. When grants remain, this release also needs the [one-time upgrade to module levels](go-live.md#one-time-upgrade-to-module-levels), so the first start stops and names its preflight. Before you approve it, read what the upgrade to module grants removed, with the account, route and reason of each loss: `timeout 60s podman compose exec -T -u postgres postgres psql -d gateway -c 'SELECT name, grant_migration_losses FROM credentials WHERE grant_migration_losses IS NOT NULL'`. When no grant remains, the Gateway starts at once and the column is named `grant_migration_loss_archive`. Check the client's needs before you grant access again.
4. Check representative requests with limited credentials before you resume traffic.

## Upgrade an existing PostgreSQL 18 volume

Use a maintenance window for this standalone Gateway cluster with one `gateway` database and no custom tablespaces. A logical dump and restore needs downtime and space for both volumes and the dump. It keeps the 18 volume available for rollback. Run `timeout 8m mise run postgres-upgrade-drill` first. For an installation with additional databases or tablespaces, include them in a separate upgrade plan.

1. Record the active Compose project name, PostgreSQL 18 volume name, image digests, environment, and Gateway keyring checksum. Keep the old release and its Compose files available for rollback. Run the [PITR drill](postgres-backup.md#run-the-drill) on the new backup image. Reserve a separate empty S3 bucket for the 19 backup chain. Retain access to the old bucket and the 18 recovery image for the old chain's recovery window.
2. Stop tunnel traffic, all database writers, and Gateway backup timers. Stop the Gateway in the 18 deployment. On the PostgreSQL 18 deployment, use the original backup environment and run `pgbackrest --stanza=gateway check` as `postgres`. Take a full backup with `scripts/postgres-backup full` and verify it with `pgbackrest --stanza=gateway info`. Verify the emergency keyring and passphrase copies before you proceed.
3. Run the commands below from the original Compose deployment directory with its original environment. Set `project` to the recorded Compose project name. Set `dump_dir` to an absolute path in a directory with mode `700` on protected storage. Keep the dump and logs there because they can contain data and password hashes. If the deployment has additional Compose files, use its full file list in `old`. PostgreSQL 19 requires standard-conforming strings when loading a dump made with older tools. `PGOPTIONS` sets this mode on the dump connections.

    ```sh
    old() { timeout 2h podman compose -p "$project" -f compose.yaml -f compose.backup.yaml "$@"; }
    umask 077
    old exec -T -u postgres postgres env 'PGOPTIONS=-c standard_conforming_strings=on' \
        pg_dumpall -U postgres --globals-only > "$dump_dir/globals.sql" 2> "$dump_dir/globals.log"
    old exec -T -u postgres postgres env 'PGOPTIONS=-c standard_conforming_strings=on' \
        pg_dump -U postgres --format=custom gateway > "$dump_dir/gateway.dump" 2> "$dump_dir/dump.log"
    ```

    Check that both commands succeeded and record control and replica row counts for validation. Stop the old stack with `old down` to free the service names and ports. Keep the original volume for rollback.
4. In the new deployment directory, set `POSTGRES_BACKUP_IMAGE` to the tested 19 backup image digest and set the S3 configuration for the new bucket. Keep the same Gateway secrets and keyring. Set `POSTGRES_UPGRADE_VOLUME` to a new name. Use `podman volume exists` to confirm the name is unused, then create it with `podman volume create "$POSTGRES_UPGRADE_VOLUME"`. Store this override as `postgres-volume.yaml`. It is part of the 19 deployment configuration.

    ```yaml
    services:
      postgres:
        environment:
          POSTGRES_DB: postgres
    volumes:
      postgres-data:
        external: true
        name: ${POSTGRES_UPGRADE_VOLUME:?Set the PostgreSQL 19 volume name}
    ```

    Use the same `project` value as for 18. Start PostgreSQL alone. Inspect the container mount at `/var/lib/postgresql` to confirm that it uses the new volume. Confirm that `SHOW server_version` reports 19 and that the `gateway` database is absent. Create the stanza in the new bucket with `new exec -T -u postgres postgres pgbackrest --stanza=gateway stanza-create`.

    ```sh
    new() { timeout 2h podman compose -p "$project" -f compose.yaml -f compose.backup.yaml -f postgres-volume.yaml "$@"; }
    new up -d postgres
    new exec -T -u postgres postgres psql -X -U postgres -d postgres -c 'SHOW server_version'
    ```

5. Restore the roles and database. The new cluster already has the `postgres` bootstrap role. Remove only its `CREATE ROLE` line from the globals dump and keep its attributes and grants. Stop if any restore command fails. To retry, use a new empty target volume.

    ```sh
    sed '/^CREATE ROLE postgres;$/d' "$dump_dir/globals.sql" > "$dump_dir/roles.sql"
    new exec -T -u postgres postgres psql -X -v ON_ERROR_STOP=1 -U postgres -d postgres \
        --single-transaction -f - < "$dump_dir/roles.sql" > "$dump_dir/roles-restore.log" 2>&1
    new exec -T -u postgres postgres pg_restore -U postgres --create --exit-on-error --dbname=postgres \
        < "$dump_dir/gateway.dump" > "$dump_dir/restore.log" 2>&1
    new exec -T -u postgres postgres vacuumdb -U postgres --analyze-in-stages gateway
    ```

6. Compare control and replica row counts and verify the reader role and grants. Keep Olist access and tunnel traffic blocked during Gateway startup and health checks. Verify `/readyz`, dashboard access, and a known replica read with a limited credential. Run `pgbackrest check`, take a full 19 backup, and check backup health before you resume traffic. Configure automated lifecycle commands to use the 19 volume override. For the backup timer's `GATEWAY_COMPOSE_FILE`, use a deployment base file that includes the override and set `COMPOSE_PROJECT_NAME` to `project` in its environment. Restart the backup timers with the 19 backup image and bucket settings. Verify the next timer result.
7. For rollback before you reopen writes, stop the 19 stack with `new down`. Use the original deployment directory, Compose files, environment, image digests, and 18 backup bucket. Start PostgreSQL alone with `old up -d postgres` and verify the original volume and database version. Verify database contents and backup health, then start the old Gateway and resume its timers and traffic. Keep the 19 volume for investigation. If the 19 Gateway already accepted writes or refreshed OAuth tokens, fence traffic and reconcile those changes before you switch back. The 18 volume contains the data from the maintenance window.

[PostgreSQL 19 migration notes](https://www.postgresql.org/docs/release/19.0/#RELEASE-19-MIGRATION)

## Set an account's Olist budget

An account has one share of the Olist limit for reads and writes. `GATEWAY_BUDGET_DEFAULT_PERCENT` accepts 1 to 100 and defaults to 50. In the account dialog, select **Use environment default** and click **Save budget** to clear a saved account budget. Select **Fixed share** to set one share for all times.

Select **Schedule** to set a **Base share (%)** and add exception windows if necessary. Each window has a set of weekdays, a start time, an end time and a share. Enter times as `HH:MM` in São Paulo time. With a base share of 90%, one Monday to Friday window from `08:00` to `18:00` at 10% gives 90% at all other times. `24:00` and `00:00` are equivalent as end times. An end before the start covers the periods on both sides of midnight within each selected day. Equal start and end times cover the full day. The weekly preview shows each band's share and marks overlaps. Use **Update preview** when JavaScript is off.

Changes take effect when you save and appear on the **Audit** page. The **Usage** page shows the current share, known rates and upstream attempts by account in the last minute. At each share change, the Gateway keeps active blocks, tokens and queued requests.

The Gateway applies the share to the limit from a successful Olist response, for reads and for writes. Before Olist reports a limit for that request type, the Gateway uses the lowest documented Olist plan limit. When Olist reports zero requests remaining for a request type, the Gateway waits for its reset.

Before an upgrade, unset `GATEWAY_BUDGET_PER_MINUTE`, `GATEWAY_BUDGET_WRITE_PER_MINUTE`, `GATEWAY_BUDGET_RESERVE`, `GATEWAY_BUDGET_DEFAULT_READ_PERCENT` and `GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT`, and set `GATEWAY_BUDGET_DEFAULT_PERCENT` if the default must not be 50. Startup fails if any removed variable is set, even to an empty value. The migration gives an account with a share of its own one range for the whole week, with the lower of its read and write share (the explicit one when the other side used the default). Stored 50% values stay set as a range of 50%, which the dashboard shows as a fixed share. Migration 061 keeps existing schedule arrays. New saves use a JSON object with a base share and an array of exception windows. Reset stores SQL `NULL`.

Use values from 2 to 4 for `GATEWAY_BUDGET_BURST` and `GATEWAY_BUDGET_MAX_CONCURRENT`. Background sync leaves one read token and one slot for clients. Remove `GATEWAY_BUDGET_SYNC_PERCENT` from deployments. The Gateway no longer reads it because sync uses the capacity that clients leave.

## Set the log level

`GATEWAY_LOG_LEVEL` sets the lowest level that `gateway serve` writes: `debug`, `info`, `warn` or `error`. The default is `info`, and the Gateway does not start with another value. Compose passes the variable from your environment. To change it, set it and make the container again: `GATEWAY_LOG_LEVEL=debug timeout 3m podman compose up -d gateway`. Use the same Compose file list as for the other lifecycle commands. The `debug` level adds the `replica sync job deferred` lines and one line for each successful probe request (`/healthz`, `/readyz`, `/metrics`), so use it only while you examine a problem.

## Read sync health

You do not need SQL. On the **Sync** page, open an account. Each resource shows these facts when they apply:

- **Oldest pending detail waits**: how long the pending detail that waits longest has waited. It also grows during a large load, because newer records load first. If it grows for a long time after the load, some record does not get its detail: check the retry waits and the job lines. The time of a record that was already pending starts at the upgrade. Other existing records get the upgrade time too, but the status uses the time only while a record is pending.
- **waiting to retry**: records in a retry wait after a failure.
- **List job** or **Details job**, **failed** or **stopped**: the last attempt of the job failed. A stopped (dead) job used all its attempts. The scheduler starts it again after its retry wait, so this state is short. The text after the colon is the saved error of the job. The line goes away when the job saves its next step, also when that step puts one record in a retry wait.

`/metrics` has the same facts when `GATEWAY_METRICS_TOKEN` or `GATEWAY_METRICS_TOKEN_FILE` is set (`compose.yaml` sets neither). Labels are `account` and `resource`, and for jobs `stage` (`list` or `detail`):

| Metric | Value |
| --- | --- |
| `gateway_sync_oldest_pending_detail_seconds` | Age of the oldest wait. Absent when no detail is pending. |
| `gateway_sync_backoff_records` | Records in a retry wait. |
| `gateway_sync_job_dead` | 1 for a dead job. Absent otherwise. |
| `gateway_sync_job_last_error` | 1 when the job has a saved error. Absent without an error. |
| `gateway_sync_scrape_success` | 0 when the scrape could not read the sync status. |

The metrics share a sync status result for 30 seconds. A refresh counts the records of all replica tables, with a limit of 5 seconds. The time on production data is UNCONFIRMED.

## Read sync logs

Up to 8 sync workers run at the same time, and not more than half of `GATEWAY_POOL_MAX_CONNS`. One account uses one worker at most, so an account that waits for its budget does not stop the others. The job that has been ready for the longest time runs first. The first Olist request of a sync job lease waits 30 seconds at most. If the wait is longer (pacing at a low share, an Olist limit block, or client traffic that holds the request slots), the job releases its worker at once. This loses nothing, because the lease has no data yet. After the first response, each request of the lease waits until it can go, also for a 429 response, but 10 minutes at most. Thus a job with several requests completes at a low share and with client traffic. A longer wait releases the job. A failure that is not a limit response and asks for a pause of more than 30 seconds ends the request, and the retry rules of the job or record apply. When the end of the wait is known (an Olist limit block of the account, or the pacing of its share), the job runs again within 5 seconds after that end. Otherwise it runs again after 15 seconds. This is not a failure: it adds no attempt, no coverage error and no `replica sync job failed` line. It writes one `replica sync job deferred` line with the account, the job kind and the reason. This line has the debug level, so you see it only when you [set the log level](#set-the-log-level) to `debug`.

A sync job treats 3 requests in sequence that end in a 5xx status, a transport error or a timeout as an Olist outage. Each job counts its own requests. An answer from Olist resets the count, except for a 429. A job that has no reads to make also resets the count. An outage delays the whole job. A record that fails also gets its own retry wait, even during an outage. The job wait starts at up to 1 minute and doubles to at most 30 minutes, with a random part of up to half. The wait does not use a job attempt. A completed list can start its detail job before the wait ends.

A full list reads the detail of each record that it missed two times, one time for each list, in ID order. If an outage stops these checks, the job records a coverage error and continues from its saved position after the wait. A record without an answer (a failure or a 403) is not marked as deleted. Like a record that the list missed one time, it is not in the published list, and its detail stays readable. The next full list checks it again, so one record that always fails does not stop the list. A second list miss can mark a record with a detail route as deleted only after a detail 404. A record whose detail read succeeds stays in the published list, also when the Gateway cannot store that detail. The record then gets a retry wait.

Pending details load by the newest date the resource list supplies. When dates match or are missing, the larger Olist ID comes first. After pending details, the job checks listed details due for refresh, oldest check first. It uses the age on the PostgreSQL clock and the resource's detail round. Both selections skip records that are waiting to retry. [Replica sync cadence](../olist-api.md#replica-sync-cadence)

The `replica sync job completed` and `replica sync job failed` log lines report counters for one lease. The `replica sync cycle completed` line sums the saved counters for all leases in that cycle, including failed attempts that saved a checkpoint.

- `olist_calls` counts attempts to send an Olist API request, including retries.
- `olist_429s` counts HTTP 429 responses from Olist.
- `rate_limit_wait_ms` measures time spent in the account budget queue in milliseconds, including waits for a concurrency slot and wait already accumulated when a lease is canceled. Retry backoff and OAuth token renewal are outside this measurement. A released job reports no counters, so its wait does not appear here.

## Test a local stack with fictional data

To test PostgreSQL backup and recovery with a local S3 store, follow the [backup example](postgres-backup.md#try-the-local-s3-example).

Use a host with Podman and a Compose provider or Docker Compose, plus `curl` and `openssl`. Run `timeout 18m mise run gateway-smoke`. The script creates a separate Compose project and temporary secret files under `.agents/scratch/0041/`. It uses the base Compose file and publishes `19441` and `19442` on loopback. Use `SMOKE_API_PORT` and `SMOKE_WEB_PORT` if these ports are in use.

The script checks that the Gateway runs as UID `10001`, the healthcheck passes, `/healthz` and `/readyz` return success, the dashboard login is reachable and PostgreSQL publishes no port. It checks the service exit codes after `compose stop` and removes the test containers, network, volume and temporary secret files. It needs no tunnel or Olist account.

Podman keeps the image healthcheck for standalone builds when you build with `podman build --format docker -f Containerfile .`. Compose sets the healthcheck on the service for both image formats.

## References

- [Docker Compose network isolation](https://docs.docker.com/compose/how-tos/networking/) and [Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/).
- [Cloudflare Tunnel ingress configuration](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/do-more-with-tunnels/local-management/configuration-file/).
- [Docker Official Images for Go](https://hub.docker.com/_/golang), [Alpine](https://hub.docker.com/_/alpine) and [PostgreSQL](https://hub.docker.com/_/postgres).
