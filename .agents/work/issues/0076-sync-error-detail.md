# 0076: A failed sync job says why, and the live deposits sync works

- status: done
- agent: agent-2
- branch: issue/0076-sync-error-detail
- depends-on: -
- touches: internal/jobs, internal/sync (error wrapping), internal/replica (deposit decoder), tests
- docs: -

## Goal

On the pilot (2026-11-29, first run after 0069), `sync-deposits` fails at once: `jobs.last_error` is `handler failed`, `replica_coverage.last_error` is `sync failed`, and the Gateway log has no line about it. Nobody can tell why. The contract documents no response schema for `GET /depositos` (`docs/replica-parity.md`, operations without a schema), so the decoder written in 0069 assumes an array; the live shape is probably different.

## Acceptance criteria

- [x] When a job handler returns an error, the worker writes one structured log line: job kind, account ID (not the slug if the slug is personal data; follow the existing log rules), stage, and the error chain. The error text never contains a response body, a field value or a token; a test checks that a decode error of a body with a fake secret value does not log the value.
- [x] Decode errors name the shape problem without values (for example `deposits list: expected array or page, got object with keys [itens paginacao]`). Keys are allowed; values are not.
- [x] The deposit decoder accepts both an array and the standard page object (`itens`, `paginacao`), because the contract does not say which one Olist returns. Tests with the fake Olist for both shapes.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- The coordinator checks the pilot after the merge and reports the live shape in the log of this issue.
- The live shape is now known (pilot, keys only, 2026-11-29): an object with `itens` and no `paginacao`, with the item keys `id`, `descricao`, `padrao`, `desconsideraSaldo`, `possuiReserva`, `tipo`, `conta`.

## Log

- 2026-11-29: Started. Plan: (1) `telemetry.Failure` declares a stage and a detail in fixed words, and `Describe` prints them, so no error text reaches the log; (2) the job runner reports every handler failure through `Config.OnFailure`, and the replica worker writes one log line with `kind`, `account_id`, `stage` and the error description; (3) the deposit decoder accepts a bare array or a page object and names a shape problem with the keys of the object; (4) the sync wraps a handler failure with the stage of its checkpoint.
- 2026-11-29: Found why nobody could tell: `lease.finish` recorded `handler failed` in `jobs.last_error`, and the runner returned the handler error to no one, so no log line existed. `replica_coverage.last_error` holds only fixed texts (`internal/replica/coverage.go`), so the reason goes to the log, not to that column.
- 2026-11-29: XERJ: `olist-api-v3/operations/get_depositos.md` (sha256 `5a2bc545…`) documents the `GET /depositos` answer as an array; `internal/replica/list.go:12` defines the page object (`itens`, `paginacao`) that the paged lists use. The coordinator reported the live shape on 2026-11-29: an object with `itens` and no `paginacao`. The decoder now accepts all three, and a test fixture holds the live shape with fictional values.
- 2026-11-29: The coordinator stopped gate and integration runs on the machine at about this time, and `dev` moved; a killed run is rerun, not a failure of the change.
- 2026-11-29: Rebased onto the new `dev`, which already has the parity groups. `internal/replica/list.go` now holds `decodeResourceArray` for the bare array, and `registry_a.go` holds `decodeReferenceItems` for an `itens` object (payment methods). The change reuses both: `decodeResourceList` accepts either shape, `decodeReferenceArray` is now a method on `Resource` so the shape problem names its resource, and `decodeReferenceItems` reads the object through the same helper. The registry line for `deposits` names the method.
- 2026-11-29: `mise run gate` and `mise run integration` are green on this line after the rebase onto `dev` (`b57201c1`). The integration suite took 223 s. The new tests are `TestDepositListShapes` (array, page, live object) and `TestFailedSyncJobIsLogged` (one line with kind, account, stage and the keys of the object, and no value of the body).

## Follow-ups

- The runner reports a handler failure only when the lease itself is healthy. A failure of the lease or of the heartbeat returns its own error, and the worker logs it without the job and the stage. Give the lease failure the same line if a pilot needs it.
- `docs/replica-parity.md` still lists `GET /depositos` without a response schema. Note the live shape there when the parity table is next edited.
- `decodeReferenceItems` (`/meios-recebimento`, payment methods) now reads its `itens` object through the same helper, so an object whose `paginacao.total` disagrees with its records is a reported failure instead of a silent short list. Check the live payment methods answer when the pilot runs.

## Result

- `internal/telemetry`: `Failure` carries a stage and a detail in words that the code builds, and `Describe` prints them; it still never prints the text of an error. `StageOf` returns the declared stage.
- `internal/jobs`: `Config.OnFailure func(Job, error)` reports every handler failure before the job is rescheduled.
- `internal/gateway`: the replica worker logs one line `replica sync job failed` with `kind`, `account_id`, `stage` and the description of the error chain. No response body, field value or token can reach it.
- `internal/sync`: a handler failure carries the stage of its checkpoint step: `start`, `list`, `detail`, `reference`, `checkpoint` or `unknown`.
- `internal/replica`: the deposit list decoder accepts a bare array, a page object (`itens`, `paginacao`) and the live object (`itens`, no `paginacao`). A shape problem names the keys of the object and no value, for example `deposits list: expected array or page, got object with keys [conta]`.
- How to use it: after a failed sync, the Gateway log has `"msg":"replica sync job failed"` with the stage and the reason. `replica_coverage.last_error` keeps its fixed text.
- Known gaps: each failed attempt writes one line, so a job that retries to death writes up to `MaxAttempts` lines. The lease failure path stays without the job line (see Follow-ups).
