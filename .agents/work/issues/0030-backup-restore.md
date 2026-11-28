# 0030: Backup and restore of the PostgreSQL data

- status: in-progress
- agent: agent-1
- branch: issue/0030-backup
- depends-on: 0024
- touches: scripts/, compose files, docs/runbooks
- docs: README, docs/runbooks

## Goal
The replica is our backup of the ERP data only if it can be restored. Phase G of `PLAN.md`.

## Acceptance criteria
- [ ] Encrypted, off-host backups with point-in-time recovery (tool proposal to the coordinator first).
- [ ] Restore drill script that restores into a throwaway PostgreSQL and checks row counts and the keyring.
- [ ] Runbook: schedule, retention, key recovery, restore steps.

## Notes
Decided in D0054 (P0030-1): pgBackRest, 90-day PITR, RPO 15 min, RTO 4 h, passphrase on the host, keyring recovered separately. The S3-compatible provider is not named yet: build and drill against a local S3-compatible server in tests; the real target is configuration only.

## Log

- 2026-11-27: Compared pgBackRest, WAL-G, Barman and native PostgreSQL archiving. Submitted [P0030-1](../../PROPOSALS.md#p0030-1-use-pgbackrest-for-postgresql-recovery). See the [research notes](../research/0030/backup-options.md). Implementation and the restore drill depend on the tool and operating decisions.

## Follow-ups

## Result
