# 0071: Typed parity and detail freshness for every replicated resource

- status: done
- agent: agent-1
- branch: issue/0071-detail-freshness
- depends-on: 0069
- touches: internal/sync, internal/replica, internal/storage/migrations, internal/storage (coverage), internal/web (sync status, if the lag display changes), tests
- docs: ARCH.md (sync; coordinator)

## Goal

Two defects found on 2026-11-29 (P0060-1 and the pilot):

1. The payables lag on the pilot is always 17 to 24 hours. `replica_coverage.lag` is `now - min(detail_checked_at)`, and the rolling detail refresh reloads about 20 details per lease with an hourly sweep over 1551 rows (`internal/sync/payable_details.go`). The list is current; the dashboard says "outdated" forever.
2. A known-ID order load stores the detail but leaves the typed columns (number, status, origin, value, creation date) to the list loader, and a list write updates `synced_at` without refreshing the detail. A typed column cannot prove the same answer after a cold load and after a full sync.

## Acceptance criteria

- [x] Every typed column is filled from whichever response carries the field (list or detail), with one mapping per field in the registry entry; a test loads a record only by known ID and only by list and gets the same typed row.
- [x] Detail freshness is recorded per record, independently of list writes. A detail is reloaded when its list row changes (update date or content) and otherwise on a bounded cycle; the cycle length is registry data per resource.
- [x] Coverage reports list freshness and detail freshness apart. The dashboard lag uses list freshness for the D0064 bound; detail age is shown separately. On a fake Olist with 1551 payables, the reported lag after one cycle is within the sync interval.
- [x] Orders, receivables, payables, contacts and products are checked for the same pattern; each fix is data in the registry, not a per-resource branch.
- [x] Coverage and resource keys are English: `Resource.Name` (the `replica_coverage.resource` value) becomes the table name for every resource (`orders`, `payables`, `contacts`, ...; today `pedido`, `conta_pagar`, `contato` next to `seller`, `deposit`). One migration rewrites the stored values; job kinds and checkpoints keep working.
- [x] `mise run gate` and `mise run integration` green.

## Notes

- 0069 put the detail policy in `replica.ResourceSpec.Detail` (`internal/replica/registry.go`) and the bounded refresh in `internal/sync/detail_refresh.go`. Change data there, not per resource.

## Log

- XERJ `olistmcp-src` at `bf95e621`: `internal/replica/registry.go:11`, `internal/replica/coverage.go:11`, `internal/replica/financial_accounts.go:181`, `internal/storage/sync_status.go:40`, and `internal/admin/sync_status.go:306`. The registry owns the scalar mappings and refresh policy. The existing status count query reports the oldest check for live list rows.
- XERJ `olistmcp-src` at `dbcb1e45`: `internal/query/agent.go:78` and `internal/query/read.go:47`. The MCP agent still used its old resource keys to find list coverage. The query package now uses the canonical names for that lookup and applies the sync interval to known-ID reads in the mirror and MCP.
- XERJ `olist-api`, SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`: `olist-api-v3/schemas/ListagemPedidoModelResponse.md:1`, `olist-api-v3/schemas/ObterPedidoModelResponse.md:1`, `olist-api-v3/schemas/EcommerceResponseModel.md:1`, `olist-api-v3/schemas/ListagemContasPagarResponseModel.md:1`, `olist-api-v3/schemas/ListagemContasReceberResponseModel.md:65`, `olist-api-v3/schemas/ObterContaReceberResponseModel.md:1`, and `olist-api-v3/schemas/ListagemContatoModelResponse.md:1`. The order detail uses `data` and `valorTotalPedido` where the list uses `dataCriacao` and `valor`. The contact list and detail share `BaseContatoModel`. The product detail contract lacks the list's `dataAlteracao`.
- The sync dialog displays list age and the oldest detail check separately. The small changes outside `touches` are in the sync status use case, the two read paths, and the coverage descriptions in `docs/olist-api.md` and `docs/replica-parity.md`.
- Migration 026 follows migration 025 from issue 0073. It changes coverage keys and keeps the existing job keys and checkpoint format. Orders that have a legacy detail without an order number are marked for reload through normal ingestion.

## Follow-ups

- Update the coverage description in `ARCH.md` during integration.

## Result

Order, receivable, payable, contact and product ingestion use the same typed field mappings for list and detail observations. A changed list row queues detail reload. A rolling sweep checks the other listed records in bounded batches. The mirror and MCP refresh stale known-ID details through their existing read-through path.

Coverage and the sync dialog report list age and the oldest detail check separately. List reads use one sync interval for the freshness limit. In a fake Olist replay with 1,551 payables, the list was within the interval after one cycle and the detail age still showed the old rows.

Migration `026_detail_freshness.sql` uses the English table names for coverage and preserves existing jobs and checkpoints. The migration test also verifies that legacy known-ID orders enter the detail queue for typed backfill.

`mise run gate` passed on `dev` at `d22e244ffa08`. `mise run integration` passed in 120.500 s on the same base. The sync dialog passed keyboard and overflow checks at seven widths in light and dark mode. The new detail-age text had contrast ratios of 6.12:1 and 6.43:1 respectively.
