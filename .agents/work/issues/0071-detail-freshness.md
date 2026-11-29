# 0071: Typed parity and detail freshness for every replicated resource

- status: open
- agent: -
- branch: issue/0071-detail-freshness
- depends-on: 0069
- touches: internal/sync, internal/replica, internal/storage/migrations, internal/storage (coverage), internal/web (sync status, if the lag display changes), tests
- docs: ARCH.md (sync; coordinator)

## Goal

Two defects found on 2026-11-29 (P0060-1 and the pilot):

1. The payables lag on the pilot is always 17 to 24 hours. `replica_coverage.lag` is `now - min(detail_checked_at)`, and the rolling detail refresh reloads about 20 details per lease with an hourly sweep over 1551 rows (`internal/sync/payable_details.go`). The list is current; the dashboard says "outdated" forever.
2. A known-ID order load stores the detail but leaves the typed columns (number, status, origin, value, creation date) to the list loader, and a list write updates `synced_at` without refreshing the detail. A typed column cannot prove the same answer after a cold load and after a full sync.

## Acceptance criteria

- [ ] Every typed column is filled from whichever response carries the field (list or detail), with one mapping per field in the registry entry; a test loads a record only by known ID and only by list and gets the same typed row.
- [ ] Detail freshness is recorded per record, independently of list writes. A detail is reloaded when its list row changes (update date or content) and otherwise on a bounded cycle; the cycle length is registry data per resource.
- [ ] Coverage reports list freshness and detail freshness apart. The dashboard lag uses list freshness for the D0064 bound; detail age is shown separately. On a fake Olist with 1551 payables, the reported lag after one cycle is within the sync interval.
- [ ] Orders, receivables, payables, contacts and products are checked for the same pattern; each fix is data in the registry, not a per-resource branch.
- [ ] Coverage and resource keys are English: `Resource.Name` (the `replica_coverage.resource` value) becomes the table name for every resource (`orders`, `payables`, `contacts`, ...; today `pedido`, `conta_pagar`, `contato` next to `seller`, `deposit`). One migration rewrites the stored values; job kinds and checkpoints keep working.
- [ ] `mise run gate` and `mise run integration` green.

## Notes

- 0069 put the detail policy in `replica.ResourceSpec.Detail` (`internal/replica/registry.go`) and the bounded refresh in `internal/sync/detail_refresh.go`. Change data there, not per resource.

## Log

## Follow-ups

## Result
