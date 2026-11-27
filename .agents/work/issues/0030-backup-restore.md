# 0030: Backup and restore of the PostgreSQL data

- status: open
- agent: -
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
Retention, RPO/RTO and storage target need the developer (PLAN.md section 7).

## Log

## Follow-ups

## Result
