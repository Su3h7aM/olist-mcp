# 0032: Durable job runner in PostgreSQL

- status: done
- agent: agent-2
- branch: issue/0032-durable-jobs
- depends-on: -
- touches: internal/jobs/ (new), internal/storage/migrations, tests/integration
- docs: ARCH.md (Sync), TESTING.md

## Goal
Sync, read-through and the write log need jobs that survive a restart without losing or repeating work (ARCH.md, Sync; D0051). Build the generic runner; the sync jobs come in 0026.

## Acceptance criteria
- [x] Jobs table in the control schema: kind, account, idempotency key (unique per kind and account), payload, state, attempts, next run time, lease owner and expiry, last error (sanitized).
- [x] Enqueue (idempotent), lease with `FOR UPDATE SKIP LOCKED`, heartbeat that extends the lease, completion, retry with backoff and a maximum, dead state.
- [x] Checkpoint: a handler can commit its data and the job checkpoint in the same transaction (the runner gives the handler the transaction).
- [x] Pause per account (for example an account that needs reauthorization) without spending attempts.
- [x] Graceful stop: running handlers finish or release their lease within the stop timeout.
- [x] Tests: restart while a job runs (lease expiry and pickup), duplicate enqueue, concurrent workers never run the same job, checkpoint rollback with the data, pause. Unit tests with a fake clock where possible; integration tests on PostgreSQL.
- [x] Gate green.

## Notes
No external queue library: pgx and SQL are enough. Keep the package independent of Olist and of the replica.

## Log

- Confirmed the job contract in `olistmcp-agents DECISIONS.md:379 (01a6c65d3799)`. Reused the migration runner from `olistmcp-src internal/storage/storage.go:103 (01a6c65d3799)` and the database fixture from `olistmcp-src tests/integration/env_test.go:205 (01a6c65d3799)`. Checked `olistmcp-src internal/telemetry/errors.go:20 (01a6c65d3799)` and used fixed job failure messages so that handler errors cannot store data in `last_error`.
- The XERJ Hub had no queue reference. Checked PostgreSQL 18 `SELECT` locking clauses at https://www.postgresql.org/docs/18/sql-select.html#SQL-FOR-UPDATE-SHARE.
- The control tables use the same schema as `accounts`. Claims use PostgreSQL time. An advisory lock holds the job while its handler drains. A lease owner token protects each checkpoint and state change. A handler error spends a retry only while the lease is valid and the account is active for jobs.
- Rebased onto `dev` at `65496765`, which includes replica migration 006. `mise run gate` printed `gate: passed`. `mise run integration` passed against PostgreSQL 18, including migration 007 and the shutdown test with one pool connection.

## Follow-ups

- Issue 0026 registers sync handlers and connects the account pause and resume calls to OAuth status.

## Result

Migration `007_jobs.sql` creates `jobs` and `job_pauses`. Use `jobs.Queue.Enqueue` to schedule work and `jobs.Runner.Run` to start a worker for registered kinds. Use `Work.Save` to commit data and progress in one transaction, including completion where necessary. A handler can return `jobs.ErrPauseAccount` to release its job and pause the account in one transaction. Use `Queue.SetPaused` to resume it.

After a restart, another worker reads the last committed checkpoint. Handlers must honor cancellation and make external effects idempotent. A lost database session can interrupt a handler before its next checkpoint, and a retry can repeat that unfinished work.
