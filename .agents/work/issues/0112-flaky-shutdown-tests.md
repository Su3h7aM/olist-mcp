# 0112: Shutdown tests are stable under load

- status: done
- agent: agent-1
- branch: issue/0112-flaky-shutdown-tests
- depends-on: -
- touches: internal/jobs (tests, and the code only if the test proves a real defect), internal/gateway (tests, same rule), tests/integration (the two tests only)
- docs: -

## Goal

Tonight, with ten agents on one machine, two tests failed once and passed on a rerun: `TestJobsShutdownRollsBackActiveCheckpoint` (an extra "context deadline exceeded" error) and a `TestGateway*` shutdown timing test (0104 run). A flaky gate wastes everyone's time and can hide a real shutdown defect (a checkpoint that is not rolled back, or a job that outlives shutdown).

## Acceptance criteria

- [x] Find the cause of each failure. Decide in the log: test timing assumption, or a real race in shutdown (D0055-adjacent: a lease or checkpoint must never commit after shutdown starts).
- [x] A real defect is fixed in the code with a test that fails before the fix.
- [x] A timing assumption is replaced by synchronization (channels, explicit hooks, a fake clock), not by a longer sleep or a larger timeout.
- [x] Each test passes 50 times in a row under `-race` with CPU load (for example `go test -race -count=50 -run <name>` while `stress` or a parallel `go test ./...` runs). Record the command and result in the log.
- [x] `mise run gate` and `mise run integration` green (integration under the shared flock).

## Notes

- Read `internal/jobs` (shutdown, lease, checkpoint), `internal/gateway` (shutdown order), TESTING.md.
- Small issue; one run. No migration.

## Log

- 2026-11-30 Cause of `TestJobsShutdownRollsBackActiveCheckpoint`: real race in `internal/jobs/runner.go` `runLease`. The lease release shared the handler drain deadline (`finishCtx` from `stopDeadline`). Under load, with `MaxConns=1` the release waits for the canceled `pg_sleep` transaction to free the only connection, the shared deadline expires, and the worker returns `ErrStopTimeout` joined with `context deadline exceeded`. Reproduced before the fix: `go test -race -tags integration -run TestJobsShutdownRollsBackActiveCheckpoint -count=20` with `stress-ng --cpu 6` failed with that joined error. Fix: both release paths (stop-timeout and already-canceled parent) release under one named budget (`jobs.ReleaseTimeout`, 5s) through one `releaseContext` helper. No new commit is accepted after the cancel: `Work.save` runs under the canceled handler context, so its commit fails and the transaction rolls back (a COMMIT already in flight cannot be recalled).
- 2026-11-30 Cause of the gateway shutdown timing test (`TestGracefulShutdown`, the gateway shutdown test): no defect found. It already synchronizes on channels (`olist.arrived`, `release`, `g.stopped`) and polls listeners with a 20s `eventually` backstop. It passed 20 times in a row under `-race` with `stress-ng --cpu 6` before any change. No edit. Unconfirmed: there is no record of the original failure, so this conclusion rests on the code reading and the passing runs, not on a reproduced flake.
- 2026-11-30 Test timing fix in `tests/integration/jobs_test.go` (both shutdown tests): the `StopTimeout+125ms` wait bound timed out under load. The return stays synchronized on the worker result channel, now bounded by the contract (`StopTimeout` + `jobs.ReleaseTimeout` + 2s margin); the suite backstop still bounds a hung shutdown. The rollback handler sleeps 300ms past the cancel while it holds the only connection, so the old shared-deadline code misses the release every run; it also closes an `ended` channel, and the row and data reads wait for it, so they never race the still-running handler.
- 2026-11-30 Revert-check: with the stop-timeout path temporarily back on the shared drain deadline, `TestJobsShutdownRollsBackActiveCheckpoint -count=3` fails 3/3 with the joined `context deadline exceeded` (no load); with the fix it passes 3/3. Review follow-ups applied: one `releaseContext` helper with one named budget (`jobs.ReleaseTimeout`), contract-derived test bounds, `ended` synchronization before the rollback reads, and the unconfirmed mark on the `TestGracefulShutdown` conclusion.

## Result

- Real defect: `internal/jobs/runner.go` `runLease` released the lease under the handler drain deadline. Under load the release missed the deadline and the worker returned `ErrStopTimeout` joined with `context deadline exceeded`. Fix: both release paths release through one `releaseContext` helper under one named budget (`jobs.ReleaseTimeout`, 5s). No new commit is accepted after the cancel: `Work.save` runs under the canceled handler context, so its commit fails and the transaction rolls back (a COMMIT already in flight cannot be recalled).
- The gateway shutdown timing test (`TestGracefulShutdown`) needed no change: it already synchronizes on channels (`olist.arrived`, `release`, `g.stopped`) with a 20s poll backstop, and passed 20 times in a row under load before any change.
- Test timing fix in `tests/integration/jobs_test.go` (both shutdown tests): the `StopTimeout+125ms` wait bound is replaced by a contract-derived bound (`StopTimeout` + `jobs.ReleaseTimeout` + 2s margin) on the worker result channel; the suite backstop still bounds a hung shutdown. The rollback handler holds the only connection 300ms past the cancel and signals `ended`; the row and data reads wait for it. Revert-check: old code fails the test 3/3, fixed code passes 3/3, no load.
- Verification under `stress-ng --cpu 6`: `TestJobsShutdownRollsBackActiveCheckpoint -count=50` green, `TestGracefulShutdown -count=50` green, `TestJobsShutdownReleasesLease -count=20` green; `TestServeWaitsForRequestsInFlight` and `TestServeCutsRequestsAfterTheWriteTimeout -count=50` green; `mise run gate` and `mise run integration` green on `dev` 0acc44bf.
- Verification under `stress-ng --cpu 6`: `TestJobsShutdownRollsBackActiveCheckpoint -count=50` green, `TestGracefulShutdown -count=50` green, `TestJobsShutdownReleasesLease -count=20` green; `TestServeWaitsForRequestsInFlight` and `TestServeCutsRequestsAfterTheWriteTimeout -count=50` green. After the review rework and the rebase onto `dev` a1a11963: `mise run gate` green, focused `go test -tags integration -race -count=1 -p 1 -run '^(TestJobs|TestGracefulShutdown)'` green with the own container and no lock (per the 2026-11-30 integration rule; the coordinator runs the full suite at merge).
- Follow-ups: none. No proposal: the fix stays inside the decided shutdown design.
