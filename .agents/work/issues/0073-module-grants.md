# 0073: Credential grants move from operations to modules

- status: in-progress
- agent: agent-5
- branch: issue/0073-module-grants
- depends-on: -
- touches: internal/policy, internal/admin, internal/storage/migrations, internal/catalog (module map data), internal/web (credential screens), internal/proxy/document.go (remove the invoice-document special case), tests
- docs: ARCH.md (security; coordinator), docs/runbooks

## Goal

D0065: the unit of permission is the module plus the capability (read, insert/edit, delete). Today a credential stores operation grants with fixed filters per operation and account (P0060-1). The MCP cutover (0074) needs module grants.

## Acceptance criteria

- [ ] The catalog maps every operation to one module and one capability as reviewed data; a coverage test names any unmapped operation.
- [ ] A grant is `(account, module, capability)` plus fixed filters. Storage, policy and admin use it; the per-operation tables go away in the same migration.
- [ ] Migration of existing grants: a credential receives a module capability only when it holds every operation of that capability in the module; any right it would lose or gain is listed for the operator, and a test proves the migration never widens a credential (fixed filters included).
- [ ] `policy.Authorize` checks an operation through its module; the invoice document route (D0068) uses the invoice module read grant and its special case in `internal/proxy/document.go` is removed.
- [ ] Dashboard credential screens edit module grants (follow the dashboard-ui skills).
- [ ] `mise run gate` and `mise run integration` green.

## Log

- P0073-1 records seven proposed tag assignments that the published contract does not confirm. I checked `olist-api olist-api-v3/operations/get_categorias-receita-despesa.md:1`, `get_grupos-tags.md:1`, `get_contas-financeiras.md:1`, and `get_notas-idNota-comprovante.md:1` (all SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`) and `olistmcp-src docs/olist-api.md:49` (`e11e355d`).

## Follow-ups

## Result
