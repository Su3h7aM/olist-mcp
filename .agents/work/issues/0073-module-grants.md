# 0073: Credential grants move from operations to modules

- status: done
- agent: agent-5
- branch: issue/0073-module-grants
- depends-on: -
- touches: internal/policy, internal/admin, internal/storage/migrations, internal/catalog (module map data), internal/web (credential screens), internal/proxy/document.go (remove the invoice-document special case), tests
- docs: ARCH.md (security; coordinator), docs/runbooks

## Goal

D0065: the unit of permission is the module plus the capability (read, insert/edit, delete). Today a credential stores operation grants with fixed filters per operation and account (P0060-1). The MCP cutover (0074) needs module grants.

## Acceptance criteria

- [x] The catalog maps every operation to one module and one capability as reviewed data; a coverage test names any unmapped operation.
- [x] A grant is `(account, module, capability)` plus fixed filters. Storage, policy and admin use it; the per-operation tables go away in the same migration.
- [x] Migration of existing grants: a credential receives a module capability only when it holds every operation of that capability in the module; any right it would lose or gain is listed for the operator, and a test proves the migration never widens a credential (fixed filters included).
- [x] `policy.Authorize` checks an operation through its module; the invoice document route (D0068) uses the invoice module read grant and its special case in `internal/proxy/document.go` is removed.
- [x] Dashboard credential screens edit module grants (follow the dashboard-ui skills).
- [x] `mise run gate` and `mise run integration` green.

## Log

- P0073-1 records seven proposed tag assignments that the published contract does not confirm. I checked `olist-api olist-api-v3/operations/get_categorias-receita-despesa.md:1`, `get_grupos-tags.md:1`, `get_contas-financeiras.md:1`, and `get_notas-idNota-comprovante.md:1` (all SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`) and `olistmcp-src docs/olist-api.md:49` (`e11e355d`).

- The coordinator accepted P0073-1 and assigned `Grupos de Tags` to Products. The catalog marks the seven assignments for a live check.
- `olistmcp-src internal/policy/policy.go:49`, `internal/storage/credentials.go:151`, `internal/storage/credential_filters.go:48`, `internal/storage/storage.go:103`, `internal/gateway/adapters.go:83` and `internal/proxy/document.go:24` (`e11e355d`) show the legacy authorization, storage and transaction paths. The cutover also changes the storage code, credential adapter and proxy call site because these load or use the grant keys.
- Migration 025 freezes all 232 catalog operation assignments. A check matched each entry to the module map. The migration test compares authorization and filters before and after migration and checks the loss report. The old invoice detail grant already gave access to its document. The migration counts that access when it checks completeness.
- The dashboard demo showed the credential list, editor page and dialog in Chromium at 390, 639, 640, 1024, 1440, 1920 and 2560 px in both palettes. The editor and dialog fit at each width. Visible buttons were 40 px high. Tested theme persistence, keyboard save, save with JavaScript disabled and the migration report. Console errors were absent in the measurements. Paint frames were not sampled.
- The integration budget test now has a one-second refill interval. The 50 ms interval could refill between requests on this host before the test could measure a wait.

## Follow-ups

- Check the seven unverified tag assignments with an authorized pilot application. See `docs/status.md`.

## Result

The Gateway stores and checks module capabilities per account. Each capability keeps the fixed filters of its routes. Migration 025 retains complete legacy capabilities, records dropped access in the credential detail and removes the old operation table. The invoice document uses the Invoices read capability.

`mise run gate` and `mise run integration` passed on the line based on `bf95e621`. Integration ran for 187.650 s against a disposable PostgreSQL 19 database. See the credential upgrade section of `docs/runbooks/gateway-compose.md` for the operator steps.
