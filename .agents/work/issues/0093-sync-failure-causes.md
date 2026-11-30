# 0093: Every sync failure has a cause in the log, and the pilot failures are fixed

- status: done
- agent: agent-7
- branch: issue/0093-sync-failure-causes
- depends-on: 0076
- touches: internal/telemetry (failure description), internal/sync, internal/replica, internal/jobs (failure reporting), internal/gateway (logger wiring), tests
- docs: ARCH.md (observability; coordinator), docs/replica-parity.md, docs/status.md (live checks)

## Goal

Found on the pilot after 0076 (coordinator, 2026-11-29). 0076 logs one line per failed sync attempt (`replica sync job failed`, with `kind`, `account_id`, `stage`, `error`). `telemetry.Describe` never prints error text, so it is safe, but for an error that our own code builds (`errors.New`, `fmt.Errorf`) the line says only `type *errors.errorString`. Four syncs fail on every cycle on the pilot and the log cannot tell why:

- `sync-receivables`: stage `detail`
- `sync-crm_subjects`: stage `list`
- `sync-product_categories`: stage `list`
- `sync-services`: stage `list`

The developer asks for a more robust log system: with good logs we debug faster and with more certainty. The 0092 date bug took a manual read of the PostgreSQL log, because the job log had no cause.

## Acceptance criteria

- [x] Diagnose each of the four pilot failures from evidence (pilot log, read-only replica and job queries, the contract, the code) and fix the cause in the shared code path, not with a per-resource branch. Each fix has a fake-Olist regression test that fails on the old code (revert-check, noted in the log). If a cause is in live data that the contract does not describe, record the key-only shape in the log and in `docs/replica-parity.md`. The live category shape is a follow-up approved by the coordinator.
- [x] Every error that our own code builds in `internal/sync`, `internal/replica`, `internal/jobs` and the Olist client carries a declared, fixed description that the log may print (for example `telemetry.Failure` detail, or a small set of sentinel errors), with no values, tokens or personal data. Error text from libraries stays out of the log, as now. One mechanism, no duplicated wording: the words are defined once and the tests use the same definitions.
- [x] The failure line names enough to act on: resource, stage, operation ID (when a request failed), HTTP status (when one exists), SQLSTATE and the constraint or column name for a database error (names only, never values), the page offset or record ID that failed, and the attempt number. A test checks every field and checks that a planted private value in the response and in the database error never appears in the line.
- [x] Other failure paths log the same way: lease and heartbeat failures (0076 follow-up), detail and related reads, marker reads. Successful cycles log one info line at the end of a cycle (resource, records, duration), so a silent stall is visible. Keep the volume bounded: no line per record or per page at info level.
- [x] `last_error` in `jobs` and `replica_coverage` keeps a fixed text (the dashboard shows it), but it is now the declared description, not `handler failed`, when the description is safe. If this needs a design change, write a proposal first.
- [x] `mise run gate` and `mise run integration` green.

## Log

- Pilot, first read: Gateway logs confirm `receivables` fails at `detail` and `crm_subjects`, `product_categories`, and `services` fail at `list`. All four report `*errors.errorString`. The database log has no corresponding SQLSTATE in the 30-minute window. Each has one coverage row with `last_error` set. The same window also shows `service_orders` failures at `list`, outside the four original cases. The first read gave no root cause.
- Coordinator capture through the pilot mirror confirms `ObterRecebimentosContaReceberAction` returns HTTP 204 with zero bytes for 4 of 14 requests, including 2 paid receivables. The sync child reader accepts only HTTP 200, so it rolls back the parent detail for an empty collection. The pilot has 892 receivable details and zero receipt checks and receipt rows. Nonempty replies have the documented array and `idConta` string. The mirror adds `conta` to each row.
- CRM subject paging matched the request and the record count. `proximaAcao.data` is a string in `YYYY-MM-DD HH:MM:SS` format. `crmDate` accepts only `YYYY-MM-DD`, so it rejects the row. `data` and `dataAtualizacao` use formats the parser already accepts. All three observed enum codes are in the contract.
- Service paging matched the request and the record count. `itens[].situacao` is a string containing the response word `ATIVO`. The list filter uses the code `A` for the same state. The storage projection resolves only the filter codes, so it rejects the row.
- The category mirror returns HTTP 502 with code `upstream_invalid_response`. Two request log lines record `*json.UnmarshalTypeError` from the object decoder in `tagDetail`. This confirms valid non-object JSON for the mirror requests. The pilot has zero category rows. An array of roots is consistent with both observations. The exact upstream shape is unconfirmed because the mirror failed before it forwarded the body. The coordinator approved object and array support in one decoder for both paths.
- XERJ code paths verified at base `b57c5a0f`: `olistmcp-src internal/sync/cycle.go:64`, `internal/replica/catalogue_b.go:9`, `internal/replica/foundations.go:1`, `internal/replica/registry_c.go:25`, `internal/proxy/fetch.go:17` and `internal/proxy/list.go:91`. Contract checked at SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`: `olist-api operations/get_categorias-todas.md:1`, `operations/get_contas-receber-idContaReceber-recebimentos.md:37`, `operations/get_servicos.md:97`, `operations/get_crm-assuntos.md:1` and `schemas/CrmProximaAcaoModel.md:1`.

- Service orders were a fifth failure. The pilot rejects a list with no filter and rejects a date filter outside the plan's rolling period of approximately 12 months. All eight contract `situacao` values returned HTTP 200. The coordinator selected status partitions for the full sweep. The worker uses the values in the catalog, continues from the saved page and partition, and publishes one complete sweep. A duplicate across partitions restarts the sweep. Two complete missed sweeps are required to tombstone an order that moves between partitions. Contract: `olist-api operations/get_ordem-servico.md:1` at the same pin.
- The regression fixtures failed before the fixes. `TestFinancialReceiptsSync` stopped in `detail` for both resources when the empty collection returned 204. `TestFinancialFoundationsSync` stopped in the CRM `list` after the local date-time fixture, then in the service `list` after the `ATIVO` fixture. `TestProductCatalogueSync` stopped in `list` when the second account returned an array. `TestServiceOrderSync` stopped in `list` when the fake required a filter. All five tests passed with their fixes.
- Rebased onto `dev` `958138b7`. In the files shared with 0090, kept the child collection store, marker keys, child stage, and path ordering. Changes to `internal/replica/registry_o.go` and `internal/replica/child_collection.go` declare fixed causes. `internal/sync/children.go` adds request coordinates and a cycle record count. Adjacent proxy and server changes preserve upstream HTTP status and cause, use the tree decoder in the mirror, and report read-through failures.

- An HTTP read-through regression caught caller record IDs in the request log. The route template now supplies the request context. The worker keeps the observed record ID for background failures.
- The shutdown regression first showed that the stop timeout had no per-job failure line. The worker now reports the stop stage and still releases the lease. The shutdown and heartbeat tests passed together under the race detector.
- `mise run gate` passed, including the schema check and secret scan. `mise run integration` passed in 285.713 s against a disposable database. Two earlier overlapping runs reached the 300 s suite timeout.

## Follow-ups

- After deployment, confirm the category response shape and successful cycles on the pilot. Check that the service-order sweep completes across all status partitions.

## Result

The worker records fixed failure descriptions with the resource, stage, attempt, and request and database coordinates when present. The same fixed description is stored in `jobs.last_error` and `replica_coverage.last_error` when the error declares one. The worker logs one completion line after the cycle commits. The HTTP request log keeps route templates and omits caller-supplied record IDs.

The replica accepts empty receipt collections, CRM next-action date-times, and the observed service status spelling. The sync and mirror share the category-tree decoder. The service-order sweep covers the catalog status partitions. The coordinator will verify the category shape and sync results after deployment.
