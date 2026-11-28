# 0044: Tab indicator and Sync page on wide screens

- status: in-progress
- agent: agent-4
- branch: issue/0044-tabs-sync-layout
- depends-on: 0036
- touches: internal/web, .agents/skills/dashboard-ui, .agents/skills/dashboard-ui-review, tests/dashboarddemo, scripts/dashboard-demo
- docs: -

## Goal
Developer review of 0036 (screenshots: `.agents/scratch/briefs/0044-tabs.png`, `.agents/scratch/briefs/0044-sync-wide.png`, Dark theme, wide screen):

1. The highlight under the active main tab has rounded ends, so it does not look like a straight line. It looks wrong.
2. On a wide screen the Sync page leaves a very large empty area: the account name sits alone in a narrow left column, and each resource is a tall block with its three values spread far apart. The page looks like something is missing.
3. Found by the coordinator in the same screenshot: the Sync page shows "Orders" for one resource and raw table names (`conta_receber`, `contato`, `produto`, `conta_pagar`) for the others. With five resources per account and several accounts, the page is also very long.
4. The dashboard demo starts an unnamed PostgreSQL container. The coordinator removed it by mistake as a leftover. Give the demo's containers a name that shows they belong to the demo.
5. Filters apply at once (developer, added during the work). In the access log, the operator must not press "Apply": each change of a filter updates the list immediately. Remove the Apply button. Add one "Clear filters" (reset) button that sets all filters back to their defaults in one action; show it only when a filter is not at its default, or disable it then. The developer wants the interface fluid and dynamic, with a good experience.

Keep the simplicity rule of 0036: Datastar and Go, no new scripts unless there is no simpler way.

## Acceptance criteria
- [ ] The active tab indicator is a straight line, the same in Light and Dark, at every width.
- [ ] The Sync page uses a wide screen well: no large empty area, and an operator can compare accounts and resources at a glance. A phone keeps a readable stacked layout.
- [ ] Every resource has a human label from one shared source, the same label that other pages and the MCP use where they name resources. No raw table names on the page.
- [ ] The demo's containers have a fixed name with `demo` in it.
- [ ] `dashboard-ui` gets a rule for each new class of problem found (indicator shape, use of width on wide screens), in the same change as the fix.
- [ ] Review evidence as in `dashboard-ui-review` (widths up to 2560 px, both themes, screenshots).
- [ ] Filters: selects and checkboxes apply on change. A text field applies after a short pause in typing (debounce), not on every key, and Enter still works.
- [ ] Filters: the address keeps the filter state, so a reload or a shared link shows the same filtered list. Infinite scroll and the live view respect the current filters. A row dialog that is open stays usable.
- [ ] Filters: without scripts, the form still works with a plain submit.
- [ ] Filters: the rule applies to every list with filters (the audit list has none yet: no new filters there).
- [ ] `dashboard-ui` gets the rule "filters apply on change; one reset control; no Apply button" in the same change.
- [ ] Filters: Datastar attributes and server rendering, no new script file.
- [ ] Gate green.

## Log

- 2026-11-28 (agent-4): Started in workspace `agent-4`. Plan: (1) straight tab indicator, (2) shared resource labels and an account × resource layout on Sync, (3) access log filters that apply on change, (4) a fixed demo container name. The coordinator added goal item 5 and its criteria during the first change.
- Outside `touches:`, expected: `internal/replica` (the shared label), `tests/integration` (a test reads the raw name on the page), `scripts/lib/postgres.sh` (container name).

## Follow-ups

## Result
