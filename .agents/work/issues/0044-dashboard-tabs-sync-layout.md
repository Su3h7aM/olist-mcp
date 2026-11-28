# 0044: Tab indicator and Sync page on wide screens

- status: done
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

6. The Sync page must show progress, not only a state (developer and first live pilot, added during the work). During the pilot's initial load the operator could not see how far it was. The data exists: each sync job checkpoint holds the stage (`list` or `detail`), `Offset` and `Total` (the `paginacao.total` that Olist returned), and the replica tables hold the record counts.

7. Buttons are a little too big (developer, added during the work): reduce their size a little, not much.
8. Corner radius is consistent in the whole interface (developer, added during the work): not the same value everywhere, but the same logic.

Keep the simplicity rule of 0036: Datastar and Go, no new scripts unless there is no simpler way.

## Acceptance criteria
- [x] The active tab indicator is a straight line, the same in Light and Dark, at every width.
- [x] The Sync page uses a wide screen well: no large empty area, and an operator can compare accounts and resources at a glance. A phone keeps a readable stacked layout. (The developer's later request sets what shows at a glance: one line for each account. Resources are in the dialog.)
- [ ] Every resource has a human label from one shared source, the same label that other pages and the MCP use where they name resources. No raw table names on the page. (Partly: one source and no raw names; the MCP still says "customers" for contacts, see P0044-1.)
- [x] The demo's containers have a fixed name with `demo` in it.
- [x] `dashboard-ui` gets a rule for each new class of problem found (indicator shape, use of width on wide screens), in the same change as the fix.
- [x] Review evidence as in `dashboard-ui-review` (widths up to 2560 px, both themes, screenshots).
- [x] Filters: selects and checkboxes apply on change. A text field applies after a short pause in typing (debounce), not on every key, and Enter still works.
- [x] Filters: the address keeps the filter state, so a reload or a shared link shows the same filtered list. Infinite scroll and the live view respect the current filters. A row dialog that is open stays usable.
- [x] Filters: without scripts, the form still works with a plain submit.
- [x] Filters: the rule applies to every list with filters (the audit list has none yet: no new filters there).
- [x] `dashboard-ui` gets the rule "filters apply on change; one reset control; no Apply button" in the same change.
- [x] Filters: Datastar attributes and server rendering, no new script file.
- [x] Gate green.
- [x] Progress (item 6): for each account and resource, the records in the replica, the total that Olist reports (when known), the stage of the initial load (list or details), progress as a number and a bar, and a rough time left only when the observed rate gives it.
- [x] Progress: read through the admin layer with sanitized errors; no raw checkpoint JSON on the page. It fits the wide layout and a phone. The demo seeds a load in progress.
- [x] Controls are a little smaller, all by the same step, and controls in one row keep one height.
- [x] Radius: every part takes a step that derives from one value, by its role; no radius written as a value.

## Log

- 2026-11-28 (agent-4): Started in workspace `agent-4`. Plan: (1) straight tab indicator, (2) shared resource labels and an account × resource layout on Sync, (3) access log filters that apply on change, (4) a fixed demo container name. The coordinator added goal item 5 and its criteria during the first change.
- Outside `touches:`, expected: `internal/replica` (the shared label), `tests/integration` (a test reads the raw name on the page), `scripts/lib/postgres.sh` (container name).
- Tab indicator: cause is `rounded-sm` on the element that draws `border-b-2`. Now `rounded-t-sm`.
- Sync: raw names came from a label map in `internal/web/sync.go` that held only `Orders`. The label is now `replica.Resource.Label` (`internal/replica/coverage.go`, outside `touches:`): Orders, Receivables, Contacts, Products, Payables. `tests/integration/receivables_mirror_test.go` read the raw name on the page and now reads the label.
- Sync layout, first version: an account × resource table. The developer did not like it on a wide screen and asked for research and for a clean page: the important facts at a glance, the rest one click away, not heavy.
- Research (public pages and screenshots): Airbyte connection status (https://docs.airbyte.com/platform/cloud/managing-airbyte-cloud/review-connection-status), Fivetran connections (https://fivetran.com/docs/getting-started/fivetran-dashboard/connectors), Healthchecks.io check list (https://healthchecks.io/), Syncthing GUI (https://docs.syncthing.net/intro/gui.html), Argo CD, Uptime Kuma, NN/g data tables (https://www.nngroup.com/articles/data-tables/), and Impeccable `skill/reference/layout.md`, `operate.md`, `distill.md` (`.refs/impeccable`, `2fc5e14`). Common points: one row for each object with columns; a summary first and detail on demand; progress on the item that syncs.
- Sync layout, now: one row for each account (name, one status, one fact, data age) with the name filter. A click opens the account sync detail in a dialog at `/sync/{slug}` (the row detail rule of 0036): reason and next action, each resource, failed attempts, and "Open account". No `<details>`: the dialog is the pattern of every other list. "Initial load: Done" is gone, because Current and Behind say it.
- The one status of an account is `admin.AccountSync.Health` (outside `touches:`, with `DataAge`). `NeedsAttention` uses it and keeps its meaning.
- MCP: its tool descriptions say "orders", "customers" and "products". "Customers" reads every `contato` record, so the page says "Contacts". No MCP change here: see P0044-1.
- 2026-11-28 (agent-4): goal item 6 (load progress), added by the coordinator during the work. The data: the checkpoint of each scheduled job (`jobs.idempotency_key = kind`) and counts of the replica tables. The checkpoint type is now `sync.Checkpoint` with `ReportedTotal` and `JobKind` (`internal/sync/checkpoint.go`); `storage` reads the checkpoints and counts; `admin.Sync` computes `Records`, `OlistTotal` and `Load`. All outside `touches:`.
- Stage numbers: list = `Offset` of `Total` (unknown before the first page: no bar); details = listed records without a pending detail, of the listed records.
- Time left: the listed records that the stage saved in the last 10 minutes (or since the cycle started, at least 1 minute) give the rate. No saved record, a paused or stopped account, or a young cycle: no estimate. Limit: `synced_at` also changes when another sync saves the same contact or product, so the estimate of those two can be too short.
- The bar is a native `<progress>` (`components.Progress`): the DatastarUI bar needs an inline style. No live update: the dialog says to reload.
- Demo container: `olist-dashboard-demo-postgres-<port>` (`scripts/lib/postgres.sh`, outside `touches:`). The port is part of the name, so two demos on two ports can run at once.
- 2026-11-28 (agent-4): goal item 5 (filters). The access log is the only list with a filter form (Usage has period links, which already apply at once; accounts, credentials and Sync have the name filter). Each select sends the form on change, the date fields after 500 ms and on Enter; the same address answers Datastar with the whole log section, which the page morphs, and gives the browser the new address (`data-init`; an open dialog keeps its own). "Clear filters" is disabled at the defaults and keeps a live view. The developer saw it alone on a row: it is now the last cell of the filter row from 640 px (full width below that). The live stream and the next-page request use `requestCancellation: 'cleanup'`, so an answer of earlier filters cannot arrive later. The submit button is inside `<noscript>`.
- Limit of `<noscript>`: a browser that runs scripts but not Datastar (an old iPad without module support) shows no submit button. Before, "Apply filters" worked there.
- Browser check `.agents/scratch/0044/filters.mjs`: 48 of 48 at 1440 and 390 px and without scripts.
- 2026-11-28 (agent-4): items 7 and 8. Controls: 44 px to 40 px (button, input, select, theme control, close buttons, usage period), button padding 16 to 14 px, action width 176 to 160 px; one constant (`components.controlHeight`, `IconControl`). Tabs, list rows and touch rows keep their height. Radius: `styles/theme.css` derives `sm` 4, `md` 6, `lg` 8, `xl` 12 px from `--radius`; surfaces `xl` (the dialog was `lg`), blocks `lg`, controls `md`, small parts `sm` (the badge was `md`; `rounded-[4px]` and `rounded-[5px]` are gone). `internal/web/radius_test.go` holds the rule.
- 2026-11-28 (agent-4): final checks on the line rebased onto `dev` (`68f9ed90`): `mise run integration` and `mise run gate` pass. Browser (headless Chromium, demo on port 8814): `review.mjs` 280 renders (20 pages, 390, 639, 640, 1024, 1440, 1920 and 2560 px, Dark and Light): no horizontal overflow, header and card edges equal on the six tabs, 693 controls all 40 px, one radius for each role (surface 12, block 8, control 6, small 4 px), no clipped button or badge text, one console message (the 404 page). `flows.mjs` 23 of 23 (Sync dialog, keyboard, themes, no scripts, actions; lowest text contrast 5.17:1 Dark and 5.36:1 Light; progress bar 5.43:1 and 6.89:1). `filters.mjs` 48 of 48. `scroll.mjs`: the log loads to its end; the demo audit list is too short to page. `canvas.mjs`: the page color matches the theme before the stylesheet. All in `.agents/scratch/0044/`.
- Found by these checks and fixed: the account name did not line up (first layout); the return address was lost from the Sync dialog to the account dialog; "Clear filters" took a row alone.
- XERJ: `olistmcp-src` search found the label map; `dashboard-ui` gave nothing on Datastar behaviour, so I read the pinned bundle `internal/web/assets/datastar.js` (v1.0.5): request cancellation, `requestCancellation: 'cleanup'`, morph of field values, `data-preserve-attr`. No outside code copied.

## Follow-ups

- P0044-1: the name of the contact resource in the MCP.
- Live update of the Sync progress. It must not keep an unattended session alive.
- A better time left: let the sync record when a stage started and what it loaded, instead of the count of recently saved rows.
- `replica_coverage` has no time for `last_error` (from 0035).
- At 390 px in a desktop window with a scrollbar, the six main tabs take two rows (`layout.templ`; this issue did not change their width). Not verified on a phone, where the scrollbar takes no width.
- Filters for the audit list (from 0036).

## Result

Landed on `issue/0044-tabs-sync-layout`, six changes after `dev`:

1. `fix(web)`: the current tab has a straight indicator (`rounded-t-sm`).
2. `feat(web)`: Sync shows one line for each account (name, one status, one fact, data age) with a name filter. A click opens `/sync/{slug}` in a dialog: the reason and next action, failed attempts, each resource, and "Open account". Resource labels come from `replica.Resource.Label`.
3. `feat(sync)`: progress of the initial load: stage, records of the total, a native `<progress>` bar, the Olist total, and a time left only when recent saves give a rate.
4. `fix(build)`: the demo database is `olist-dashboard-demo-postgres-<port>`.
5. `feat(web)`: access log filters apply at once; one "Clear filters" in the filter row; no Apply button except without scripts.
6. `style(web)`: controls are 40 px; radius steps derive from `--radius`, one step for each role.

Use: `GATEWAY_DEMO_PORT=8814 scripts/dashboard-demo`. Open **Sync** (account `valley` shows a load) and **Access log**.

Known gaps: the time left is rough, and for contacts and products it can be too short, because another sync also saves those rows. Sync and the dialog need a reload to update. A browser that runs scripts but not Datastar cannot apply log filters. Controls are below the 44 px touch size, on the developer's request. Only Chromium ran: not Safari, Firefox, a real phone or iPad, or a screen reader; no blind review. The developer's visual inspection of the final state is pending.
