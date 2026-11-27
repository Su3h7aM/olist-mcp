# 0032: Durable job runner in PostgreSQL

- status: open
- agent: -
- branch: issue/0032-durable-jobs
- depends-on: -
- touches: internal/jobs/ (new), internal/storage/migrations, tests/integration
- docs: ARCH.md (Sync), TESTING.md

## Goal
Sync, read-through and the write log need jobs that survive a restart without losing or repeating work (ARCH.md, Sync; D0051). Build the generic runner; the sync jobs come in 0026.

## Acceptance criteria
- [ ] Jobs table in the control schema: kind, account, idempotency key (unique per kind and account), payload, state, attempts, next run time, lease owner and expiry, last error (sanitized).
- [ ] Enqueue (idempotent), lease with `FOR UPDATE SKIP LOCKED`, heartbeat that extends the lease, completion, retry with backoff and a maximum, dead state.
- [ ] Checkpoint: a handler can commit its data and the job checkpoint in the same transaction (the runner gives the handler the transaction).
- [ ] Pause per account (for example an account that needs reauthorization) without spending attempts.
- [ ] Graceful stop: running handlers finish or release their lease within the stop timeout.
- [ ] Tests: restart while a job runs (lease expiry and pickup), duplicate enqueue, concurrent workers never run the same job, checkpoint rollback with the data, pause. Unit tests with a fake clock where possible; integration tests on PostgreSQL.
- [ ] Gate green.

## Notes
No external queue library: pgx and SQL are enough. Keep the package independent of Olist and of the replica.

## Log

## Follow-ups

## Result
