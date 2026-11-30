# 0117: Faster integration suite

- status: done
- agent: agent-10
- branch: issue/0117-integration-speed
- depends-on: -
- touches: tests/integration (harness and setup only, not test intent), scripts/integration, TESTING.md
- docs: TESTING.md

## Goal

The integration suite is now the main limit on project speed. One run takes 300 to 415 s and needs so much RAM (31 GB machine) that runs must go one at a time under `.agents/scratch/integration.lock`; at 07:00 on 2026-11-30, seven runs waited in the queue (about 45 min wait each). Make one run faster and lighter, so more agents can finish per hour. Never weaken the gate: every test still runs with `-race`, and no test is skipped or removed.

## Acceptance criteria

- [x] Measure first and log it: wall time per test (`go test -json`), peak RSS of the test binary and of PostgreSQL, and the slowest 15 tests with their main cost (database setup, migrations, sleeps, timeouts, fake servers).
- [x] Fix the largest costs in the harness: for example migrate once and clone per test with `CREATE DATABASE ... TEMPLATE`, replace fixed sleeps with channel or poll waits, run independent tests with `t.Parallel()` where the harness isolates them, cap memory (`GOMAXPROCS`, `GOMEMLIMIT`, PostgreSQL settings in the test container) only where it does not change test meaning.
- [x] Report before/after wall time and peak RSS from two runs each. Target: under half the wall time, and peak RSS low enough that two runs can share the machine (state the number); if two runs can share it, propose in the log how the lock should change (the coordinator decides).
- [x] No test intent changes; no test is skipped; `-race` stays.
- [x] `mise run gate`, focused race checks and full suite at merge (coordinator).

## Log

- The initial race run of three tests took 35.97 s. `TestDashboardDemoSeed` took 18.54 s, `TestMCPReadParity` took 15.45 s, and `TestReplicaIdentifiers` took 0.92 s. A second focused run sampled 2.19 s of Go CPU over 31.18 s of wall time. A session with `synchronous_commit=off` took 33.71 s for the three tests. The harness keeps the default commit settings.
- Full baseline runs use an unchanged source snapshot at `0acc44bff393`. Both wait for the shared lock. The benchmark records Go JSON, GNU time maximum RSS for the test binary, and PostgreSQL process RSS sampled every 100 ms. The sum of PostgreSQL process RSS counts shared pages more than once.
- XERJ showed the common setup in `olistmcp-src tests/integration/env_test.go:114 (b5dd18e93898)` and `olistmcp-src tests/integration/orders_replica_test.go:17 (b5dd18e93898)`. The fresh-schema path stays available for migration tests and the CLI test (`olistmcp-src cmd/gateway/main_test.go:66 (b5dd18e93898)`).
- The template uses the same embedded migrations and goes away after the test process exits. The Gateway, replica pool, jobs and demo setup use private copies. A focused run on the published port took 0.14 s for `TestOrderReplicaObservations` after the template was ready. The fresh-schema `TestReplicaIdentifiers` took 0.92 s. PostgreSQL had no test databases after cleanup.
- The network trace showed 12.08 s in `CredentialByTokenHash` during the MCP parity test. Three reads through the published port took about 208 ms each. PostgreSQL reported 0.62 ms execution time for the same query. Direct loopback reads took 2.67 to 3.61 ms and reduced MCP parity to 3.74 s. The demo seed still took 17.00 s because it inserts its full data set. XERJ references are `olistmcp-src internal/storage/credentials.go:87 (b5dd18e93898)`, `olistmcp-src tests/integration/mcp_read_parity_test.go:19 (b5dd18e93898)` and `olistmcp-src tests/dashboarddemo/fixture/seed.go:24 (b5dd18e93898)`.
- `mise run gate` passed on `a1a11963`. The focused race run with `GOMAXPROCS=4` passed in 55.264 s. `TestServeMigratesForUserCommands` passed in 2.963 s. The focused pattern is `^(TestDashboardDemoSeed|TestMCPRead.*|TestGatewayMCP|TestOrderReplica(Observations|Queries)|TestJobs.*|TestReplica(Foundation|Identifiers)|TestIndexedRelations|TestSixAccountsDoNotMixData|TestRestartKeepsTheTokens|TestStoredCredentialsAreSealed|TestOnlyAuthorizedAccountsRead|TestDetailFreshnessMigrationKeepsJobsAndCoverage|TestCredentialGrantsMigrationDoesNotWidenAccess)$`.
- The coordinator stopped full `mise run integration` runs by agents. Issue 0117 retains one shared-lock request at a time for its full benchmarks. The coordinator runs `mise run integration` at merge.
- A same-port comparison isolated the template change. With `GOMAXPROCS=4`, `TestJobsEnqueueIsIdempotent`, `TestOrderReplicaQueries` and `TestOrderReplicaObservations` took 4.784 s before and 2.912 s after. The first optimized test paid the migration cost. The next two each took 0.13 s, down from 1.31 s and 1.49 s.
- `TestRefreshTimeout` uses the real 15 s OAuth HTTP client timeout. `TestTypedMCPRequestDeadline` uses the real typed query deadline. Both keep those deadlines because the tests check the Gateway response when each expires. XERJ references are `olistmcp-src tests/integration/refresh_test.go:138 (b5dd18e93898)` and `olistmcp-src internal/oauth/oauth.go:68 (b5dd18e93898)`.
- After the rebase to `b5dd18e9`, the gate passed again. The same focused integration command passed in 63.608 s, and the CLI migration test passed in 3.332 s.

- The Gateway fixtures use `t.Setenv` and capture both process-wide default loggers. The script sorts the top-level test, example and fuzz names and sends alternate names to two Go test processes. A shell probe gave each name to exactly one process and returned exit 7 when that process failed. XERJ references are `olistmcp-src tests/integration/env_test.go:3 (b5dd18e93898)` and `olistmcp-src scripts/integration:2 (b5dd18e93898)`.

- Each worker holds a PostgreSQL session lock while it owns test databases. On startup, the worker drops idle test databases whose run no longer holds its lock. Cleanup leaves the legacy database names alone because those names do not identify an owner. The focused regression check covers an abandoned database and an idle database from a live run. XERJ reference for session lock cleanup: `olistmcp-src internal/storage/storage.go:116 (16f69767)`.

## Baseline profile

The full baseline runs passed 295 tests and subtests each. This table ranks top-level tests by mean elapsed time from `go test -json`. The last column gives the main work in each test. The profile in the log confirms PostgreSQL waits for the demo seed and MCP read parity. The other entries follow from the test bodies.

| Test | Run 1 (s) | Run 2 (s) | Main work |
| --- | ---: | ---: | --- |
| `TestDashboardDemoSeed` | 22.11 | 29.93 | Inserts the demo replica rows and sync state. |
| `TestRefreshTimeout` | 17.03 | 19.10 | Waits for the 15 s OAuth HTTP client deadline. |
| `TestMCPReadParity` | 15.76 | 17.03 | Sends MCP reads for all entities. PostgreSQL credential replies account for most of the traced wait. |
| `TestMirrorMutationReplayAcrossFamilies` | 13.92 | 13.79 | Sends repeated authenticated writes through the Gateway and fake Olist. |
| `TestContactProductMirrorParity` | 13.43 | 13.50 | Repeats authenticated list and detail reads, filters and paging across two accounts. |
| `TestReceivablesMirrorParity` | 12.26 | 12.33 | Repeats authenticated reads plus a poll for current sync state. |
| `TestPayablesMirrorParity` | 11.13 | 10.52 | Repeats authenticated list, detail and marker reads across two accounts. |
| `TestSixAccountsDoNotMixData` | 9.70 | 9.88 | Authorizes six accounts and sends concurrent authenticated requests. |
| `TestDepositListShapes` | 8.31 | 9.79 | Creates three full environments and waits for their sync jobs. |
| `TestGatewayMCPWrites` | 8.50 | 8.40 | Discovers tools and sends authorized, refused and replayed writes. |
| `TestPathTraversalAndForeignHosts` | 7.65 | 7.75 | Sends authenticated raw HTTP requests and checks their handling. |
| `TestRefreshFailure` | 4.01 | 10.33 | Creates two full environments and exercises provider errors and retries. |
| `TestTypedMCPRequestDeadline` | 7.01 | 7.07 | Waits for the typed query deadline with a hanging fake upstream. |
| `TestContactProductMCPCoverage` | 6.73 | 6.74 | Reads MCP records and waits for sync coverage in two accounts. |
| `TestIndexedRelations` | 5.47 | 7.09 | Applies historical migrations, seeds rows and checks relation plans. |

## Benchmark results

All four runs used the same source base (`0acc44bff393`), Go 1.27.4, and the pinned PostgreSQL 19.0 image. The baseline used the published port and one race binary. The optimized runs used direct loopback, one migrated template per worker and two race workers with `GOMAXPROCS=4` each. A single optimized worker with direct loopback and a template took 264.09 s. The final optimized commands include format, vet and contract checks. Wall times exclude the lock wait. The JSON results contain the same 295 passing test and subtest names in each run. PostgreSQL reported no test databases after the optimized runs.

| Run | Wall (s) | Largest test binary peak RSS (MiB) | Combined test peak RSS (MiB) | PostgreSQL peak RSS sum (MiB) | PostgreSQL peak cgroup memory (MiB) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Baseline 1 | 388.91 | 512 | 512 | 580 | 342 |
| Baseline 2 | 425.11 | 556 | 556 | 594 | 448 |
| Optimized 1 | 159.91 | 503 | 852 | 862 | 459 |
| Optimized 2 | 165.52 | 503 | 819 | 928 | 419 |

GNU `time` measured each test binary peak. The combined test RSS and PostgreSQL metrics use 100 ms samples. The PostgreSQL RSS sum counts shared pages more than once. The largest measured PostgreSQL process used 147 MiB RSS in the optimized runs and 135 MiB in the baselines. PostgreSQL cgroup memory includes file cache.

Mean wall time fell from 407.01 s to 162.72 s, a 60.0% reduction. Peak RSS per binary fell from 556 MiB to 503 MiB, while the total for the two workers rose to 852 MiB. Adding the largest PostgreSQL RSS sum gives a conservative estimate of 1.74 GiB per suite for the processes measured, or 3.48 GiB for two suites. That estimate excludes the compiler and other host activity. The full benchmarks ran one at a time under the coordinator's lock. They do not confirm the runtime or system peak of two concurrent suites on the 31 GiB host.

## Follow-ups

- Keep the merge lock for now. If the coordinator wants two full suite slots, use a two-slot semaphore with a separate disposable PostgreSQL instance per suite. First measure full process and container memory for two concurrent runs under typical host load. Each full suite already uses two Go workers. The original single-lock queue had up to ten waiters with runs around six minutes each. `flock` does not guarantee first-in, first-out order.

## Result

The integration task runs two race workers and uses a migrated template in each worker. Each test still has a private database. `TESTING.md` gives a loopback setup that avoids the measured Podman forwarding delay. The mean benchmark time fell by 60.0%. There is no proposal or migration. The full integration command on current `dev` runs at merge under the coordinator's rule.

`mise run gate` passed on `5147e2e4`. The focused race run on the same base passed in 56.323 s. The CLI migration test passed in 3.078 s.

The orphan cleanup review fix passed `mise run gate` and eight focused race tests on `16f69767`. PostgreSQL reported zero run databases after the checks.
