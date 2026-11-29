# PostgreSQL backup and recovery

The Gateway backs up the entire PostgreSQL cluster, including the replica and control data. pgBackRest encrypts base backups and WAL before upload to one off-host S3-compatible repository over TLS. The recovery point objective (RPO) is 15 minutes. The recovery time objective (RTO) is four hours from the incident to a validated Gateway.

## Set up the repository and backup host

1. Create a dedicated bucket at the selected provider. Record the endpoint, region, bucket, repository path (`/olist-gateway`), stanza (`gateway`), database major version and Gateway release in the recovery inventory. Give the backup identity list, read, write and delete access to this repository. Expiry needs delete access. If possible, use a separate read-only identity for recovery. Use a trusted endpoint certificate. Review provider lifecycle rules and versioning with the retention owner. A lifecycle rule must never expire current objects from a pgBackRest chain.
2. Build and drill the PostgreSQL image. Build from the repository root with the commands in [the local example](#try-the-local-s3-example). The release process must publish the tested image to the deployment registry and record its manifest digest and architecture in the recovery inventory. Use `registry/path@sha256:…` for `POSTGRES_BACKUP_IMAGE` on both the source and the replacement host. The [base Compose file](../../compose.yaml) records the PostgreSQL image digest. The [backup Containerfile](../../scripts/backup/Containerfile) records the verified pgBackRest release hash. Test each image change with the drill before deploy.
3. Put the repository passphrase and S3 credentials outside the checkout in `BACKUP_SECRET_DIR`. Name the files `backup-passphrase`, `backup-s3-key` and `backup-s3-key-secret`. The PostgreSQL OS user in the container must be able to read them. Limit access on the host to the deployment user and the mapped PostgreSQL OS user. For a rootless Podman deployment, use `podman unshare` to check mapped file ownership. The pinned image uses PostgreSQL UID and GID 70. Use these mounts on both the source and replacement host.
4. Set `POSTGRES_BACKUP_IMAGE`, `BACKUP_SECRET_DIR`, `PGBACKREST_REPO1_S3_ENDPOINT`, `PGBACKREST_REPO1_S3_REGION` and `PGBACKREST_REPO1_S3_BUCKET`. The endpoint is a DNS name. The fragment uses path-style S3 requests and port 443. For a provider with a different port or CA, also pass `PGBACKREST_REPO1_STORAGE_PORT` or `PGBACKREST_REPO1_STORAGE_CA_FILE` into the `postgres` service and mount any required CA as read-only. Keep certificate verification on.
5. Prepare the base Compose settings and secret files in the [Gateway runbook](gateway-compose.md). Add `-f compose.backup.yaml` after the base Compose file for every lifecycle command. The backup fragment supplies the `postgres` image, archive settings and mounts. The base service supplies the PostgreSQL credentials, network and persistent volume at `/var/lib/postgresql`. The backup jobs use local database superuser `postgres` over `/var/run/postgresql`. If the base service has custom PostgreSQL options, include them when you merge the `command` list. Leave the PostgreSQL port private.
6. Start `postgres`. Create the stanza once on the live cluster, run `check`, then take the first full backup. Keep the Gateway stopped until these commands succeed.

    ```sh
    podman compose -f compose.yaml -f compose.backup.yaml up -d postgres
    timeout 3m podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres pgbackrest --stanza=gateway stanza-create
    timeout 3m podman compose -f compose.yaml -f compose.backup.yaml exec -T -u postgres postgres pgbackrest --stanza=gateway check
    scripts/postgres-backup full
    ```

7. Install the service and three timer units under `scripts/backup/` for the systemd manager that owns the Compose project. Use the same user and project directory that started the containers. For rootless Podman, use the user manager with linger enabled so timers run across logouts and reboots. Set `WorkingDirectory` and `ExecStart` in the service for the deployment path if it differs from `/opt/olist-mcp`. Put the Compose environment from step 4 and `BACKUP_WAL_RESERVE_KIB` in `/etc/olist-mcp/backup.env`, or change `EnvironmentFile` to the deployment file. This file contains paths and non-secret configuration. Set `GATEWAY_COMPOSE_FILE` if the base file has a different name. Enable the timers with `systemctl --user enable --now gateway-backup-full.timer gateway-backup-diff.timer gateway-backup-health.timer` for a user deployment. Verify timer activation and the first health result in the journal.

## Try the local S3 example

Use SeaweedFS only for local trials with fictional data. The fragment sets the Compose network to internal and publishes no PostgreSQL or S3 ports. Use a separate project name, a new secret directory, and a host with Podman, a Compose provider and OpenSSL.

Run from the repository root. The setup command creates the trial secret files and the certificate for `backup-s3`. Use a directory with mode `700`. You can run the command again with the same directory. It keeps existing files. To use a fresh certificate after expiry, start a new trial with a new directory.

```sh
export BACKUP_SECRET_DIR="$(mktemp -d)"
export GATEWAY_SECRET_DIR="$BACKUP_SECRET_DIR"
export GATEWAY_PUBLIC_URL=http://127.0.0.1:8787
export POSTGRES_BACKUP_IMAGE=localhost/olist-postgres-backup
export PGBACKREST_REPO1_S3_ENDPOINT=backup-s3
export PGBACKREST_REPO1_S3_REGION=us-east-1
export PGBACKREST_REPO1_S3_BUCKET=backup-trial

timeout 30s scripts/backup-example-prepare "$BACKUP_SECRET_DIR"
. scripts/lib/postgres.sh
pg_image=$(postgres_image)
timeout 15m podman build --build-arg "POSTGRES_IMAGE=$pg_image" -f scripts/backup/Containerfile -t "$POSTGRES_BACKUP_IMAGE" scripts/backup
trial() {
    timeout 6m podman compose -p olist-backup-trial \
        -f compose.yaml -f compose.backup.yaml -f compose.backup-example.yaml "$@"
}
trial up -d postgres backup-s3
trial ps
```

SeaweedFS creates the example bucket at startup. When PostgreSQL is healthy and `trial logs backup-s3` shows the store is ready, create the stanza and run a backup. pgBackRest trusts the trial certificate and verifies the server name.

```sh
trial exec -T -u postgres postgres pgbackrest --stanza=gateway stanza-create
trial exec -T -u postgres postgres pgbackrest --stanza=gateway check
trial exec -T -u postgres postgres pgbackrest --stanza=gateway --type=full backup
trial exec -T -u postgres postgres pgbackrest --stanza=gateway info
```

Use `trial down` to stop the trial and keep its data, or `trial down --volumes` to delete the trial database and backups. After the trial, remove its temporary secret directory if you no longer need it.

For a deployment, use the base and backup Compose files and follow the repository setup steps. Set the endpoint, region and bucket for your provider. Put its access keys and the deployment passphrase in the deployment secret directory. Use the system trust store for a publicly trusted endpoint. For a private CA, mount its CA file read-only in `postgres` and set `PGBACKREST_REPO1_STORAGE_CA_FILE` to the path inside the container. Keep certificate verification on.

## Schedule and alerts

| Signal | Schedule or alert |
|---|---|
| Full backup | Sunday at 02:00 UTC. |
| Differential backup | Monday through Saturday at 02:00 UTC. |
| Recovery history | pgBackRest expiry keeps the full chain that covers 90 days, including WAL since its base. The oldest retained data can exceed 90 days by about one full-backup interval. Expiry runs after successful backups. |
| Backup age | Page on a failed scheduled backup, latest successful backup age of 26 hours, or latest full backup age of 170 hours. |
| WAL archive lag | PostgreSQL switches active WAL after at most five minutes when there is activity. Page when the oldest `.ready` WAL has waited eight minutes, or the expected archive settings are missing. One-minute polling leaves time before the 15-minute RPO. An idle database can have an old last archive timestamp with no pending WAL. |
| WAL free space | Page below `BACKUP_WAL_RESERVE_KIB`. Size this value from peak WAL generation rate times the time needed to restore repository access, with a margin for other use of the filesystem. Measure and set it before the pilot. |

The health timer runs `scripts/postgres-backup health`. The journal records metric names, values and threshold failures. Configure the external alert receiver to page on a failed `gateway-backup@health.service`, a failed full or differential service, or two minutes without a successful health result. Test delivery before the pilot, including an unreachable host and an unreachable repository. Inspect the service journal, PostgreSQL archive errors and provider status after a page. Restore repository access before the WAL reserve is exhausted. Keep pending WAL files in place. Run `pgbackrest --stanza=gateway check` as the PostgreSQL user after the fix and confirm that the queue drains and health becomes green.

## Keys and emergency access

The developer and one named alternate each need emergency access to two independently protected off-host copies. Record the alternate and the lookup instructions in the recovery inventory before the pilot. Use separate access controls for the repository passphrase and the Gateway keyring. Restore the passphrase to the PostgreSQL secret mount. Restore the Gateway keyring to a separate file supplied as `GATEWAY_ENCRYPTION_KEYS_FILE` to the Gateway. Keep the key IDs and all keys needed to open sealed values present at any retained recovery point. Verify the emergency copies after a key change. Record a SHA-256 checksum of the exact keyring file with its emergency copy and verify it during recovery. Keep these secrets out of the repository, command arguments, the incident log and object storage. Store recovery credentials for the bucket separately in the recovery inventory.

## Recover after host loss

Start a clock at incident declaration. Record the completion time of each checkpoint and the selected recovery point. The times below are cumulative. Escalate if a checkpoint slips or the validated database cannot meet the RPO.

| Elapsed | Checkpoint |
|---|---|
| 30 minutes | Obtain the two emergency secrets, bucket access and the recorded image digest. Isolate the source and select the UTC target. |
| 60 minutes | Prepare the replacement host and empty volume. Confirm the correct bucket and usable base backup. Start restore. |
| 3 hours | Finish downloading and replaying. Confirm the target and check database contents. |
| 4 hours | Validate the Gateway and resume access. |

1. Fence the original Gateway and database. Keep the replacement Gateway stopped and its Olist and Cloudflare connections blocked. Collect the latest known good transaction or incident time in UTC. For recovery before a bad write, use an explicit UTC target before that write. For host loss with no bad write, recover to the end of available WAL. Note any loss since that point.
2. Recreate the documented Compose project with a **new empty PostgreSQL volume**. Do not initialize it. Mount the recovered backup passphrase and recovery credentials. Pull the recorded image by digest. `pgbackrest info` lists backup sets and their times. Check that the chosen base predates the target and belongs to the expected stanza and cluster. Use the original PostgreSQL major version and compatible architecture throughout recovery.
3. Run the following in the Compose project directory. Set `target` to the selected timestamp including seconds and `+00` for UTC. For end-of-WAL recovery, use `--type=default` in place of `--type=time --target="$target" --target-action=promote`. Keep the quarantine settings in either case.

    ```sh
    compose() { timeout 125m podman compose -f compose.yaml -f compose.backup.yaml "$@"; }
    compose run --rm --no-deps --user postgres --entrypoint timeout postgres 3m pgbackrest --stanza=gateway info
    compose run --rm --no-deps --user root --entrypoint sh postgres \
        -ec 'mkdir -p "$PGDATA"; chmod 700 "$PGDATA"; chown postgres:postgres "$PGDATA"; exec gosu postgres timeout 2h pgbackrest "$@"' restore \
        --stanza=gateway --type=time --target="$target" --target-action=promote --archive-mode=off \
        '--recovery-option=restore_command=pgbackrest --stanza=gateway archive-get "%f" "%p"' restore
    ```

4. Start PostgreSQL alone with `archive_mode=off` and no public port. Use a temporary Compose command override for the `postgres` service. Review the PostgreSQL recovery log for the chosen target and successful promotion. Confirm `SELECT pg_is_in_recovery()` returns false. If PostgreSQL cannot reach the target, keep clients fenced. Choose a viable target and restore to a fresh volume again.
5. Compare replica and control counts and recent timestamps with the recovery inventory and the expected target. Load the independently recovered Gateway keyring after you verify it against its recorded checksum. Check that key IDs in the restored sealed records exist in the emergency keyring. Start the Gateway without Olist access or tunnel traffic. Verify `/healthz`, `/readyz`, dashboard access and a known replica read under a limited credential. Review restored credentials, revoked access, unfinished jobs and uncertain writes before reopening access. Do not resend writes based on the restored log. Restored OAuth refresh tokens can predate rotation at Olist. Reauthorize affected accounts as needed after controlled access is permitted.
6. Switch from recovery credentials to the backup identity. Restore the archive command and `archive_mode=on` in the Compose settings and remove the `archive_mode=off` restore override in `postgresql.auto.conf` while PostgreSQL is stopped. Restart PostgreSQL. Run `pgbackrest check`, take a full backup on the new timeline and verify the health result. Confirm the write fence on the old host before resuming traffic. Record outage duration, recovery point and any data gap.

## Run the drill

Run `timeout 18m mise run postgres-restore-drill` before the pilot, quarterly and after a material backup or deployment change. Use a host with Podman, a Compose provider, Go, OpenSSL and access to the public image and source registries. The drill is also the end-to-end test for the local example. It starts PostgreSQL and SeaweedFS from the same Compose files. It verifies that the network is internal, the services publish no ports and pgBackRest rejects an untrusted certificate. It takes an encrypted full and differential backup with fictional data, writes markers on both sides of a UTC target, removes the source volume, and restores into a new volume using the emergency passphrase copy. It checks row counts, excludes the later marker and uses the emergency Gateway keyring copy to open the restored sealed value. It removes the drill containers, network, volumes and secret files when it exits.

Record the drill result, image digests, time to retrieve emergency copies, provisioning time, base download time, replay time and validation time. The local drill measures only a small fictional load. Before the pilot, verify the chosen provider and measure restore throughput on representative data with the replacement host and storage path. Review the result against the four-hour objective.

## References

- [pgBackRest user guide](https://pgbackrest.org/user-guide.html), [configuration and retention](https://pgbackrest.org/configuration.html), and [2.60.1 source release](https://github.com/pgbackrest/pgbackrest/releases/tag/release%2F2.60.1).
- [PostgreSQL 19 continuous archiving and point-in-time recovery](https://www.postgresql.org/docs/19/continuous-archiving.html).
- [SeaweedFS 4.55 release](https://github.com/seaweedfs/seaweedfs/releases/tag/4.55) and [quick start](https://github.com/seaweedfs/seaweedfs/blob/4.55/README.md).
