# 0049: Credential permissions that are quick to grant and easy to read

- status: in-progress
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

- 2026-11-28 (agent-4): Phase 1 started in workspace `agent-4`. Wrote `P0049-1`: 3 read views, 3 grant flows and 1 confirmation dialog. Recommended: summary-first read view (R2), two-zone editor (G1) and a confirmation for sensitive saves. No product code changed. Phase 2 waits for the answer.
- Catalog facts: 33 tags, 232 operations; 88 reads, 18 writes and 3 deletes can be granted; writes and deletes only in `Pedidos` and `Orcamentos`.
- Today, demo, 1 account with 109 grants: editor 20,845 px at 1440 and 24,317 px at 390; dialog 109 lines with no write or delete mark (`.agents/scratch/0049/before/`).
- Found by code reading, not run: a save with several accounts can remove a fixed filter of an account that the editor did not load; a save removes a stored grant that has no checkbox. Both have no message. `P0049-1` covers them (confirmation rules 2 to 4).
- Mockups: `.agents/scratch/0049/mock/` (`build.mjs`, `shoot.mjs`, `shots/`). Static HTML with the real catalog, theme and component classes. 390, 1440 and 2560 px: no horizontal page scroll. Light checked at the 3 widths, Dark at 1440. Behavior, keyboard, contrast and 639/640/1024/1920 px are not checked: that is phase 2 review.
- Used `olistmcp-src internal/web/permissions.go:20`, `internal/web/permissions.go:69`, `internal/admin/grants.go:54`, `internal/storage/credentials.go:211` (index commit `d2458284194d`, read in the workspace at `8267d5ac5075`).
- Used `dashboard-ui impeccable/skill/reference/critique-rubric.md:349`, `:66`, `impeccable/skill/reference/clarify.md:65` (`2fc5e1459efb`).

## Follow-ups

## Result
