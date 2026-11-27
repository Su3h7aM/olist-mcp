# 0024: Replica foundation: schema, read-only role, jobs and budget lanes

- status: open
- agent: -
- branch: issue/0024-replica-foundation
- depends-on: 0022
- touches: internal/replica/ (new), internal/sync/ (new: job runner only), internal/ratelimit, internal/storage/migrations, cmd/gateway
- docs: ARCH.md (Replica, Sync, Budget), TESTING.md

## Goal
The base that every replicated resource uses. Phase C of `PLAN.md`, without the policy layer (0025) and labels (0027).

## Acceptance criteria
- [ ] Migrations: schema `replica`; read-only role for the query layer with access only to `replica`; row-level security pattern by account (helper used by every table). Control tables stay out of reach of that role (test).
- [ ] Conventions in code for a replicated table: surrogate `id`, unique `(account_id, olist_id)`, `raw jsonb`, `synced_at`, `olist_updated_at`, `deleted_at`, revision; conditional upsert that never lets an older observation overwrite a newer one.
- [ ] Durable job runner in PostgreSQL: enqueue, lease, heartbeat, retry with backoff, idempotency key, checkpoint committed with the data. Restart test.
- [ ] Coverage table per account and resource (initial load done, last sync, lag, last error).
- [ ] Budget: separate read and write limits per account, priority lanes (live and writes, read-through, sync) and a cap for sync. Existing proxy behavior unchanged for live reads.
- [ ] Gate green; integration tests on PostgreSQL.

## Notes
Use the spike result (0022) for the key form and the RLS mechanism. No resource tables here except a test fixture.

## Log

## Follow-ups

## Result
