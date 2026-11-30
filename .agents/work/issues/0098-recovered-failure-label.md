# 0098: A sync failure message clears when the sync recovers

- status: done
- agent: agent-2
- branch: issue/0098-recovered-failure-label
- depends-on: 0093
- touches: internal/sync (cycle failure and success paths), internal/web (sync status text), tests
- docs: -

## Goal

Developer, 2026-11-30, on the pilot dashboard: "A sync attempt failed: Invoices, Cash entries, Service orders. The sync retries by itself. This message clears after the next complete sync." The three syncs recovered hours ago (0092, 0096, 0097). The message stays because `replica_coverage.last_error` is set on a failed attempt (`internal/sync/cycle.go`, error path) and cleared only in `finish`, at the end of a complete cycle. The first complete cycle of invoices takes about a day under the shared Olist rate limit, so the dashboard reports a failure that no longer exists. That is wrong.

## Acceptance criteria

- [x] `last_error` clears on the first successful step of the same job after a failure (any stage: list page, detail, children, related, markers), in the same transaction as that step's checkpoint when possible, and with no extra query on a step when no error is recorded (for example a condition on the stored value, or knowledge from the job that the last attempt failed). One rule in one place for every resource; no per-resource branch.
- [x] `CoverageAuthorizationRequired` follows the same rule: a successful Olist read proves the account is authorized again.
- [x] A failure that repeats sets the message again; a job that only fails keeps it. A job that goes dead keeps it.
- [x] Dashboard text (`internal/web/sync.go`, around the three "clears after the next complete sync" strings): say that the message clears when the sync works again, not after a complete sync. Follow `.agents/skills/dashboard-ui/SKILL.md` and `.agents/skills/dashboard-ui-review/SKILL.md`. Text only, no layout change.
- [x] Integration test with the fake Olist: a resource fails one detail attempt, the message is set, the next attempt succeeds while the cycle is still incomplete, and the message is gone before `finish`. Revert-check: the test fails on the current code. Update the tests that assumed the old rule; do not weaken what they check about the failure itself.
- [x] `mise run gate` and `mise run integration` green.

## Log

- XERJ showed the failure writer and the cycle-end clear in `olistmcp-src internal/sync/cycle.go:112` and `:275`, and the shared transaction in `olistmcp-src internal/jobs/work.go:101` (index commit `00ee2fc8a545`). The dashboard text and its tests came from `olistmcp-src internal/web/sync.go:319` and `internal/web/sync_test.go:219` (same index commit).
- A successful step clears a stored failure in the checkpoint transaction. The conditional update needs no separate lookup and changes only a row with an applicable error. A local-only step preserves an authorization error until a successful Olist read.
- The fake Olist regression test failed before the fix. A second contact detail request had started after the retry, but coverage still held `unexpected Olist response status`. The test also checks that the first successful list clears an authorization error and that a later failure sets the error again. With the final test and the `dev` sync source, the authorization error also stayed after the successful list.
- Chromium rendered the active retry notice in both system color schemes at 390, 639, 640, 1024, 1440, 1920 and 2560 px. The notice fit inside the dialog at all widths. Enter opened the dialog and Escape returned focus. The web response tests cover the disabled and reauthorized text.

## Follow-ups

## Result

The first successful sync step clears the failure before the cycle ends. An authorization error clears after a successful Olist read. If a later step fails, the sync records the new failure. The dashboard says that the message clears when the sync works again.

`mise run gate` passed. `mise run integration` passed in 306.934 s with a disposable database and fake Olist. The coordinator will verify the change on the pilot after deployment.
