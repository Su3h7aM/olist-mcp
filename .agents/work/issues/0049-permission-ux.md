# 0049: Credential permissions that are quick to grant and easy to read

- status: done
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
- [x] Phase 1, design: a proposal `P0049-1` in `.agents/PROPOSALS.md` (and its index line) with two or three concrete options for (a) the read view of a credential's permissions and (b) the grant flow, each with a mockup (screenshot of a prototype on your own demo, or an ASCII or HTML mock in `.agents/scratch/0049/`), the trade-offs, and a recommendation. Cover: bulk grant (all reads, all writes, a whole resource group, per account), how fixed filters and destructive operations stay visible and deliberate, how "new operations in a later Olist contract" behave, and phone to ultrawide layouts. Then stop and report to the coordinator. Do not build phase 2 before the coordinator answers.
- [x] Phase 2, build the accepted option, with tests, following `.agents/skills/dashboard-ui` (Datastar and Go, the simplest way that works; fluid, changes apply without an Apply button where that is safe; details in a dialog; no flash on navigation; responsive with a sensible maximum width).
- [x] Review evidence from `.agents/skills/dashboard-ui-review`. Gate and integration green.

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

- 2026-11-28 (agent-4): Phase 2. The coordinator chose R2 and G1, the 3 extra confirmation cases, separate "All writes" and "All deletes", and "Copy access from".
- The 0050 revision check in storage stays the only guard of fixed filters. A confirmed plan sends the revisions of the filters that it showed; a refused revision opens the dialog again with the stored values. This replaces the 0050 error "Open the account separately". `tests/integration/dashboard_credentials_test.go` covers it.
- Developer review of the preview, 2026-11-28, in this order. Each point replaces earlier design where they differ:
  - Centre the permission editor (same width) and the main tabs.
  - Credential dialog 1024 px; the editor opens in the same dialog; confirmation above it (D0059).
  - Much less text. Writes show as counts by resource and names are in "Details" (this differs from `P0049-1`, which showed writes by name).
  - Dialog height follows the content (this differs from "at the same size" in D0059). One color rule; account list with a state column; one notice for each block.
  - `Add access` and `Revoke…` side by side: at the end of the status row from 1024 px, and in one row under it below that.
- Outside `touches:`, on developer or coordinator request or because the change needs it: `.agents/skills/dashboard-ui/SKILL.md` (3 rules), `internal/web/layout.templ` (tabs), `internal/web/detail.*` and `assets/form.js` (editor in the dialog, unsaved guard), `internal/web/components` (`CheckMark`, `Notice`, `WideDialog`), `internal/web/log.templ` (uses `admin.Resources`), `README.md`.
- Datastar 1.0.5 morph sets `checked` only when the attribute presence differs. A bulk change thus replaces the checkboxes; a change by the operator patches only counts and notes.
- Found and fixed in review: a bulk button that disabled itself lost the focus (now `aria-disabled`); a long confirmation opened scrolled to its end; the editor address held the Datastar query; the secret scan flagged generated code (renamed the condition, no new exception).
- Review evidence: `.agents/scratch/0049/review/` (scripts `*.mjs`, results `*.out` and `*.json`, screenshots). Widths 390, 639, 640, 1024, 1440, 1920 and 2560 px: no horizontal scroll, controls 40 px, radius steps as the skill says. Light, Dark and System: text contrast 5.17:1 or more, control borders 3.24:1 or more; the page color without the stylesheet follows the theme. Keyboard: each stop has a ring and none is under a sticky part; a dialog keeps the focus; Escape returns it. Flows with and without scripts, a stale confirmation, and no console errors.
- Not checked: paint-frame capture of a tab change, an old browser (fallbacks of `:has`, `dvh` and container queries), a real phone, a screen reader.
- Phase 2 used 2 `xerj code dashboard-ui` searches; no hit shaped the code. Datastar behavior comes from `internal/web/assets/datastar.js`.

## Follow-ups

- Coordinator: D0059 says that the editor replaces the detail "at the same size". The developer then asked that the height follow the content. Adjust the decision text.
- The confirmation plan is computed before the storage transaction. Only fixed filters are checked inside it. A grant that another operator saves in that short window is replaced without a new confirmation. To close it needs a storage change.
- The editor reads the latest denials with 1 query for each account on each change. A query for all accounts needs a change in `internal/storage`.
- The editor page holds the filter fields of all list operations (about 0.8 MB, measured before the text cut). Load them on demand if it is slow.
- The add-account and add-credential pages stay at the left of the column. The developer did not answer whether to centre them.

## Result

A credential shows, for each group of accounts with equal access: the accounts with their state, how far Read, Write and Delete reach, the fixed filters, one notice, and "Details" with names, denials and filter warnings. `Edit` and `Add access` open the editor in the same dialog; its address also works as a page and without scripts.

The editor has a Read zone and a Change data zone, one row for each resource. Bulk buttons select all reads, all writes, all deletes or one level of one resource, all accounts, or copy the access of one account. A save asks for confirmation when it adds a write or a delete, changes a fixed filter, replaces access that the editor did not load, or removes a grant that no longer works. No change to storage, the schema, `internal/policy` or `internal/catalog`.

Demo: `scripts/dashboard-demo`, credential "Operations agent".
