# 0030: Backup and restore of the PostgreSQL data

- status: done
- agent: agent-1
- branch: issue/0030-backup
- depends-on: 0024
- touches: scripts/, compose files, docs/runbooks
- docs: README, docs/runbooks

## Goal
The replica is our backup of the ERP data only if it can be restored. Phase G of `PLAN.md`.

## Acceptance criteria
- [x] Encrypted, off-host backups with point-in-time recovery (tool proposal to the coordinator first).
- [x] Restore drill script that restores into a throwaway PostgreSQL and checks row counts and the keyring.
- [x] Runbook: schedule, retention, key recovery, restore steps.

## Notes
Decided in D0054 (P0030-1): pgBackRest, 90-day PITR, RPO 15 min, RTO 4 h, passphrase on the host, keyring recovered separately. The S3-compatible provider is not named yet: build and drill against a local S3-compatible server in tests; the real target is configuration only.

## Log

- 2026-11-27: Compared pgBackRest, WAL-G, Barman and native PostgreSQL archiving. Submitted [P0030-1](../../PROPOSALS.md#p0030-1-use-pgbackrest-for-postgresql-recovery). See the [research notes](../research/0030/backup-options.md). Implementation and the restore drill depend on the tool and operating decisions.
- 2026-11-28: Implemented D0054 with a PostgreSQL image, a `postgres`-only Compose fragment, host timers, a health check and a recovery runbook. The workspace had no base Compose file. Issue 0013 owns the base file. `podman compose config` accepted the fragment with a fictional base service. MinIO tags were unavailable from the registries tested. The drill uses SeaweedFS 4.55 on a private network with certificate verification and no published ports.
- 2026-11-28: Drill passed with encrypted full and differential backups via TLS. The source volume was removed. PITR to `2026-11-28 15:04:55.394347+00` recovered 3 replica rows, 1 token and only the marker before the target. The emergency keyring opened the token. The health check passed and reported a failure when the WAL reserve exceeded available space. Restore took 3 seconds and the full drill took 27 seconds. pgBackRest mapped the source volume's `root` group to the restore user's group. Recovery and SQL checks passed. Local amd64 image manifest: `sha256:c222b54a700172969f91343e5ca236843ae13a61be3ed7e9c455e685c955c5ed`.
- 2026-11-28: `mise run gate` passed after rebasing onto `dev` at `a4acd230e1f0`. ShellCheck and `go vet ./scripts/backup/testdata/keyring` also passed. Checked that no drill containers, network or volumes remained.

## Follow-ups

- Before the pilot, integrate the fragment with issue 0013, publish and record the deployment image digest, configure the selected S3-compatible provider and external alert delivery, and measure recovery with the intended host and data volume. The local drill does not measure the production RTO.

## Result

The [backup runbook](../../../docs/runbooks/postgres-backup.md) covers deployment, monitoring, emergency access and recovery. `scripts/postgres-restore-drill` runs the isolated drill. `compose.backup.yaml` and `scripts/backup/` provide PostgreSQL WAL archiving, the encrypted S3 repository with 90-day PITR retention, Sunday full backups, differential backups on the other days and one-minute health checks. The drill verifies both backup types, point-in-time recovery and emergency key use. Production provider setup, image publication, alert routing and production-size recovery measurements remain pilot work.
