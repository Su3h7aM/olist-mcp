# 0049: Credential permissions that are quick to grant and easy to read

- status: open
- agent: agent-4
- branch: issue/0049-permission-ux
- depends-on: 0048
- touches: internal/web (credentials, permissions), internal/admin (grants, only if the form model must change), tests/dashboarddemo, tests/integration (dashboard credentials)
- docs: README (if it describes grants)

## Goal
Developer review of the credential permission screens after 0048:

1. Granting is too much work. The operator ticks operations one by one among about 90 reads and the supported writes. There must be a way to grant, for example, all reads at once or all writes at once.
2. The credential detail shows the granted permissions as one long list of text. It does not make sense to a person; the UX is poor.

First design a better way to show what a credential may do and a better way to grant it; then build it. The model stays as decided: grants per credential, account and operation, with optional fixed filters (D0041); nothing granted by default; writes and deletes granted only on purpose (D0047); the policy layer (`internal/policy`) is unchanged. The catalog groups operations by Olist tag (Pedidos, Contatos, Produtos, Contas a receber, ...) and by method; use what the catalog already gives.

## Acceptance criteria
- [ ] Phase 1, design: a proposal `P0049-1` in `.agents/PROPOSALS.md` (and its index line) with two or three concrete options for (a) the read view of a credential's permissions and (b) the grant flow, each with a mockup (screenshot of a prototype on your own demo, or an ASCII or HTML mock in `.agents/scratch/0049/`), the trade-offs, and a recommendation. Cover: bulk grant (all reads, all writes, a whole resource group, per account), how fixed filters and destructive operations stay visible and deliberate, how "new operations in a later Olist contract" behave, and phone to ultrawide layouts. Then stop and report to the coordinator. Do not build phase 2 before the coordinator answers.
- [ ] Phase 2, build the accepted option, with tests, following `.agents/skills/dashboard-ui` (Datastar and Go, the simplest way that works; fluid, changes apply without an Apply button where that is safe; details in a dialog; no flash on navigation; responsive with a sensible maximum width).
- [ ] Review evidence from `.agents/skills/dashboard-ui-review`. Gate and integration green.

## Notes
- A bulk action must not grant writes or deletes as a side effect of "all reads", and must show what it will grant before it saves when the action includes writes or deletes.
- Keep the 0048 behaviour: unsupported operations stay visible with a reason; the latest Olist `403` for an account and operation stays visible.

## Log

## Follow-ups

## Result
