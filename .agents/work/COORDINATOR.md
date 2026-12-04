# Coordinator checklist

Notes for the coordinator (the main agent).

## Branches
- `main` belongs to the developer. The coordinator never moves it.
- `dev` belongs to the coordinator. Bring issue lines in by fast-forward after the gate passes. Commits on `dev` (after `main`) may be rewritten to keep the history clean: squash fixes into the commit they fix, reorder, abandon. Never rewrite `main` or what is behind it. Never move `dev` into a workspace other than the default one.
- Make edits to `dev` **inside** the merge lock, not before taking it. Editing first and then waiting for the lock leaves the primary checkout dirty while an agent's merge holds the lock, and its fast-forward fails after a full gate.
- Never leave `dev` dirty, but do not make a commit for each coordination edit. Issue notes, decisions and doc updates go into the feature commit they belong to: write them on the issue line before the merge, or squash them into the merged feature commit on `dev` (`jj squash --into`). A separate `docs` commit is only for work that is documentation and nothing else. Check `jj log -r 'main..dev'` after each merge: code commits must clearly outnumber `docs` and `chore` commits.

## Assigning an issue
0. Every sub-agent works in its own Jujutsu workspace, `.workspaces/agent-N` (`jj workspace add .workspaces/agent-N --name agent-N -r dev`), created by the coordinator. Never start a sub-agent in a host-made checkout (for example a T3 worktree) or in the default workspace. Two agents never share a workspace (developer rule, 2026-11-28).
1. Every issue gets a `docs:` line (pages it may affect, or `-`). Pages that the coordinator owns (see below) are updated by the coordinator, not by the agent.
2. Write the issue file under the merge lock. Commit it together with other pending coordination edits, and squash that commit into the issue's feature commit when the issue merges.
3. Switch the agent's permanent workspace to the new line. Check that the workspace is clean first, and that the old line is merged. Do this **in its own tool call** and wait for it to finish.
4. Configure the sub-agent with the **absolute** path of its workspace. Never in the same parallel batch as step 3: the configure call races the workspace switch.
5. Only then send the assignment, **in a separate tool call**: the agent reacts immediately and could create the branch itself.

## When an agent reports done
- **Never remove `.workspaces/gate`.**
- Before removing a workspace: the agent must be idle, the workspace clean and the line merged. Delete the line with the safe command (`git branch -d`, not `-D`; for jj, `jj bookmark delete`). Recover with the commit hash if needed.
- Check the history of `dev`, remove the workspace, and commit. Check `mise run board` for what is ready next.
- After every move of `dev`, run `~/.config/olist-mcp/bin/update-services` (developer request). It moves `.workspaces/deploy` to `dev`, rebuilds the pilot image, recreates the pilot containers (`olist-pilot.service`, data volume kept) and restarts the demo (`olist-dashboard-demo.service`, 127.0.0.1:8788). Both are enabled user units. Tell the developer that the demo password changed. Never remove `.workspaces/deploy`.
- Relay follow-ups that belong to other agents' areas.

## Dashboard UI approval
- Every dashboard brief names `.agents/skills/dashboard-ui` and `.agents/skills/dashboard-ui-review`. The implementer reports the review evidence (measurements, screenshots, deviations).
- The coordinator checks the evidence, then runs the demo as a user unit (see the review skill) and gives the developer the URL and test login. The developer's visual inspection approves the UI.
- A blind review by several models (the review skill describes it) runs only for a new surface or a large redesign, or when the developer asks.
- When a review finds a new class of problem, add the rule to `dashboard-ui` in the same change as the fix.

## Health checks (when an agent has been quiet for a while)
- Check each agent's status. An agent that is idle but has not reported may have lost its final message: read its last answer.
- List processes that run for more than ~15 minutes (test runners, servers, build tools). Probably a hang: kill it and tell the agent.
- Before you remove a container that looks left over, check that no running unit uses it (`systemctl --user status olist-dashboard-demo`): the dashboard demo starts the PostgreSQL container `olist-dashboard-demo-postgres-<port>`.
- Look at the agent's commits since `dev` and its uncommitted changes. An agent with no commits for a long time needs a nudge ("commit often").

## Model routing

Choose the harness, model and effort for each task by its kind (developer rule, 2026-11-29). Record each run below and refine the routing with the evidence. Allowed set (developer, 2026-11-29):
- codex (magpie-codex): gpt-6.2-sol [low, medium], gpt-6.1-terra [medium, high]
- pi: deepseek-v4.1-flash [high]
- opencode: hungerg-free [any]

## Developer feedback

- 2026-11-29: gpt-6.2-sol is better than gpt-6.1-terra.
- 2026-11-29: every allowed model is capable. deepseek-v4.1-flash is about as capable as terra, and hungerg-free is also good. Give the most important or complex tasks to sol; give other implementation work, complex work included, to deepseek, hungerg-free or terra.

## Current routing (refine with evidence below)

| task kind | first choice | alternatives |
| --- | --- | --- |
| most important or complex: query compiler, policy, schema, concurrency | codex gpt-6.2-sol medium | - |
| feature slice with clear acceptance criteria | pi deepseek-v4.1-flash high or opencode hungerg-free | sol medium, terra |
| small fix, review finding, rename, wiring | codex gpt-6.2-sol low | deepseek, hungerg-free |
| large reviewed data or text (translations, overrides, fixtures, docs) | opencode hungerg-free or pi deepseek | terra |
| read-only research, triage, second-opinion review | any model that did not write the change | - |

Spread parallel issues across harnesses. Split an issue when its parts differ in kind (0059: generator code to sol, the translation pass to hungerg-free).

## Record per run

Fields: issue, harness/model/effort, kind, result (gate first pass y/n), coordinator rework, rule violations, time, note.

| issue | harness/model/effort | kind | gate 1st | rework | violations | time | note |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 0065 | codex terra high | schema/migration | n/a | none | none | short | Stopped on a real ordering problem (D0067 startup check needs the 0060 descriptor). Correct, but asked instead of proposing the obvious split. |
| 0059 | codex terra high | generator + bulk translation (not split: coordinator mistake) | n/a | none | none | short | Stopped on a real conflict (labels feed MCP output) but recommended a duplicate catalog, against AGENTS.md. |
| 0064 | codex terra medium | feature slice (sol medium was a better fit) | n/a | none | none | short | Good: found the issue premise was wrong (no Go S3 client; backup is pgBackRest), found the `layout` parameter, stopped with proposal P0064-1 instead of adding a dependency. |
| 0065 | codex sol medium | schema/migration, after coordinator answer | y | none (nit: new columns mix English `phone`/`brand` with Portuguese `preco`; 0063 renames) | none reported | one run | Data-driven index loop over `pg_constraint`, catalog check without a Go relation list, measured index plans. Good. |
| 0064 | codex sol low | feature slice after coordinator rewrite | y | none (accepted: operation-ID special case in 3 places until module grants, 0060) | none reported | one run | Reused the mirror route instead of a new one, added CSP sandbox for upstream HTML unasked. Good for low effort. |
| 0059 step 1 | codex sol medium | generator + tests + review files | n/a (red by design: 1151 pending rows) | none | none reported | one run | Clean handoff: TSV review files, `--list-missing`, found a 292nd label the old lookup hid. |
| 0066 | pi deepseek high | tooling feature slice | y | none (accepted `internal/tooling/outdated` outside `touches:`, announced) | none reported | one run | Careful version-identity rule, offline tests, real findings (PostgreSQL 19.0 released; the issue note was wrong). Large for a tool (~1050 Go lines without tests). |
| 0059 step 2 | opencode hungerg-free | 1150 reviewed translations | y | 2 label slugs wrong by meaning (`Sem Pagamento` -> `unpaid`, `Sem Frete` -> `free_shipping`); coordinator fixed | none reported | one run | Glossary kept concepts consistent; found a missing resource row. Spot-check translations against the contract before merge. |
| 0067 | codex sol medium | major upgrade with data path | y | none | none reported | one run | Moved every PostgreSQL pin to one source (`compose.yaml`), upgrade drill with rollback, PITR drill on 19. Good. |
| 0068 | pi deepseek high | dependency and reference upgrades | y | none | none reported | one run | Checked go-vulndb, read both changelogs against our rules, found a broken object in the shared jj store. Good. |
| 0063 | codex sol medium | mechanical schema rename, 24 tables, 69 columns | y | 1 name: `orders.transaction_category_id` vs `revenue_expense_category_id` elsewhere for the same target; coordinator unified | none reported | one run | Catalog check in the gate, upgrade test kept heaps and relations. Review cross-table name consistency. |
| 0070 | pi deepseek high | research, contract inventory | n/a (docs) | none | none reported | one run | Thorough: 89 operations, tiers, cycles with breaks, 10 precise open questions, all cited. Good research model. |
| 0060 | codex sol medium | query compiler (core) | y | none | none reported | long, several steers | Found real prerequisites (P0060-1) and split cleanly; probe under the reader role. Good. |
| 0069 | codex sol medium | sync architecture refactor + 2 resources + parity test | y | none (nit: coverage keys still Portuguese, moved to 0071) | none reported | one run | Moved 5 hand-wired resources onto one registry, kept job keys and checkpoints, parity test lists 62 pending reads. Good. |
| 0072 | opencode hungerg-free | dashboard feature slice | y | none | none reported | one run | Full UI review evidence (non-UTC zone, widths, themes, no-JS), found a Datastar morph quirk and solved it in Datastar. Good. |
| 0075 | pi deepseek high | naming data + review-file format | y | none | none reported | one run | Did the full scope after the coordinator answer; made relation targets reviewed data instead of heuristics. Good. |
| 0073 | codex sol medium | security policy + migration + dashboard | y | none | none reported | one run, one proposal | Migration proven never to widen a credential; UI evidence complete. Good. |
| 0071 | codex sol medium | sync freshness + migration + dashboard | y | none | none reported | one run, no question | Typed fields as registry data; English coverage keys. Freshness bound is now exactly the interval (D0064). Good. |
| 0079 | codex sol medium | replica parity group (9 tables, 13 ops) | y | none | none reported | one run, no question | Generic array-page decoder; one per-resource branch (CRM subject update date) left in StoreReference. Good. |
| 0080 | codex sol low | catalog data + policy + migration + dashboard | y | none | one finding (5 DELETE routes), reported, not guessed | one run + one steer | Low effort was enough for a well-specified issue. Good. |
| 0074 | codex sol medium | MCP cutover: typed read tool, executor, cursor, delete legacy | y | none | none reported | one run, 3 clean commits | Large and correct. Gap found at review: list reads refuse with data_not_ready during each sync scan (freshness bound = interval), retry_after = whole interval; fixed in 0085. Good. |
| 0084 | codex sol low | test: demo seed in integration | y | none | none reported | one run | Shared seed function, regression proven by revert. Good. |
| 0082 | codex sol medium | replica parity group M (4 tables) | y | none | none reported | one run | Clean. Good. |
| 0077 | pi deepseek-v4.1-flash high | replica parity group A (9 tables, rename ecommerce) | y | none | 2 coordinator choices logged, not guessed | one run, two self-rebases | Thorough; admitted two shell searches (rule slip). Good. |
| 0078 | opencode hungerg-free | replica parity group B (4 tables) | y | none | none reported | one run | Took migration 028 already used on dev; one per-resource branch (brands) moved to registry data by coordinator at merge. Acceptable. |
| 0083 | pi deepseek-v4.1-flash high | replica parity group D (contacts, 25 typed columns, people) | y | none | P0083-1 (contact types array) | one run | Good report; claimed doc section 2.6 missing (it exists on dev). Good. |
| 0081 | opencode hungerg-free | replica parity group G (receipts) | y | none | none reported | one run | Data-driven child-collection hook; migration number collided again (029). Good. |
| 0085 | codex sol medium | sync scheduling + coverage generations + query | y | none | P0085-1 raised early, continued on the clear part | one run + one decision | Exactly the right moment to ask. Took migration 035 (assigned to F); renumbered. Good. |
| 0088 | codex sol medium | replica group F: invoices, items, installments, payments; generic related-read stage in sync | y | none | none reported | one run, one commit | Clean: generic `Detail.Related` stage (one lease per child read, checkpointed) instead of an invoice branch; first `onReferenceDetail` registry hook (direction of 0086). `dataInclusao` zone assumed America/Sao_Paulo, live check pending. Good. |
| 0092 | coordinator | shared typed cast: Olist zero date and competence month | y | none | - | one commit | Pilot-only failure: fake fixtures used full dates. Lesson: fixtures follow the contract examples and the live shapes, not a convenient form. |
| 0076 | pi deepseek-v4.1-flash high | sync failure log line (stage + SQLSTATE, no error text); deposits list shape | y | none | none | one run, 3 clean commits | Found the real gap: the runner dropped the handler error. Reused the existing decoders. Avoided jj split correctly under the editor=false config. Good. |
| 0091 | codex sol medium | MCP read model from registry + catalog metadata; plain entity names; index-backed relations | y | one review fix | P0091-1 (refused: keep 80-node budget) | two runs | Large and right shape. Review found enum scopes duplicated in a hand map; fixed by putting `enum` on the typed field. tools/list 40.7 KB to 114.3 KB (full grant). Good. |
| 0089 | opencode hungerg-free | replica group L: service orders, markers | y | none | none | one run, one commit | Small and clean; found live list shape is a page (contract says one record). Reused the shared timestamp cast. Good. |
| 0090 | pi deepseek-v4.1-flash high | replica group O: CRM actions, annotations, subject markers; parent-scoped child stage; shared child collection store | y | rebase conflicts sent back | none | two runs | Good refactor (receipts on the shared store, enum slug projection made shared). Resolved its own conflicts by hand, clean. Flagged the E/O overlap itself. Base was 0091, not 0089: coordinator rebased again (word-list conflict only). Good. |
| 0093 | codex sol medium | sync failure causes (204 receipts, service-order status partitions, ATIVO, CRM date-times, category tree array) + declared failure fields | y | none | none (coordinator decided partitions) | one run, many steers | Asked for live shapes at the right moments and corrected the coordinator's `conta` misread. Caught its own request-log privacy leak (record_id) via the security test. Good. |
| 0094 | codex sol medium | partitioned sweeps accept overlapping partitions (Olist situacao filter overlaps); sweep restart warn line | y | none | none | one run | Coordinator's 0093 partition decision assumed disjoint values; pilot showed 72/100 overlap. Fast, small, revert-checked. Good. |
| 0095 | coordinator | integration suite time limit 300 s to 600 s | y | none | - | one commit | Suite reached 290 s under -race; reported by agent-3. |
| 0087 | pi deepseek-v4.1-flash high | replica group E: eight product child tables; shared paging helper with StageChildren; parent-column ownership (D0073) | y | rework onto 0090 store + P0087-1 edge fix | P0087-1 (accepted, D0073) | three runs | Dropped its own parallel mechanism when dev moved; found the PathParams order bug in invoice items. Good. |
| 0096 | coordinator | service-order decoder: identity check only, accept undocumented keys | y | none | - | one commit | Found at once by the 0093 log line. Lesson: decoders never refuse added upstream keys. |
| 0097 | coordinator | service-order reference 0 means unset; shared numeric cast reads a decimal comma | y | none | - | one commit | Second pilot-only detail failure in a row; both from fixtures that did not use live forms. |
| 0098 | codex sol medium | clear `last_error` in the checkpoint transaction after a successful Olist read, not only at cycle end | y | none | - | one commit | Developer saw a stale failure notice for hours after recovery. Authorization errors clear only after a real read. |
| 0108 | codex sol medium (1st: terra medium, stopped on scope) | newest-first detail load; olist_calls, olist_429s, rate_limit_wait_ms per job and cycle | y | muse review: no blockers, 5 minor (index NULLS LAST, per-lease restart line) | none | one run | Terra stopped on a scope question with an obvious answer; sol finished in one run. |
| 0101 | codex sol medium (1st: terra high, stopped on P0101-1) | sandbox: pilot copy, new keyring, contract-driven fake Olist on internal network, read/write credential, sandbox-check | y | muse review: no leak; criteria 2+4 handed to 0110; 4 minors fixed | P0101-1 (D0075) | two runs + minors | First combined check: 64/143 writes verified. Isolation done in two layers as briefed. |
| 0099 | codex sol medium | write surface for all 143 contract mutations (mirror + MCP), contract body schemas, multipart, grants, post-write read-back | y | deepseek review: rebase blocker + 5 (408/425 uncertain, child 404 tombstone, explicit page limit, no body when none, multipart $ref) | none | one run + one fix round | Large and clean in one run; review found real double-write risk on 408. |
| 0110 (part 1) | codex sol medium (0101 thread) | sandbox write verification: 118/143 writes, 30/30 reads, 5 transport-only rows, docs/status.md table | y | muse review: no blockers; receivables refresh tests, op-ID branch removed | none (coordinator: transport-only rule for no-readable-effect mutations) | one run + one fix round | Intermediate merge; 25 rows wait on parity groups. |
| 0100 | codex sol medium | read fixes: list reads prove each observation by completion, reference edges carry their FK observation from registry data, contract guard for list references | y | deepseek review + 3 re-checks: reference include on old details, detail-only FKs declared list-written (invoices, cash entries) | P0100-1 (D0074) | four runs | Guard is skipped by the gate (no contract in gate workspace): follow-up issue makes the pinned contract a gate input. |
| 0104 | muse high (1st: terra high, stopped with findings only) | price lists with exceptions, order installments (mig 044, registry_j) | y | deepseek review: blocker embedded nome + 3 important; re-check passed, 2 rule fixes (object id parse, link pairs from Relations) | none | three runs | `parseChildLinkID` in registry_j.go moves to the shared decode.go helpers when 0109 lands. |
| 0113 | codex sol low | gate and CI run contract tests against the pinned contract (shared scripts/lib/contract.sh, hash from catalog.SpecSHA256, testsupport helper) | y | deepseek review: no blockers; duplicate sandbox lookup without hash merged into contract.sh + 4 minors | none (coordinator: D0076) | one run + one fix round | Follow-up: reverse registry guard (list stores that write undeclared references). |
| 0115 | codex sol medium | compact MCP tools/list (360 KB -> 45.7 KB full grant) and read-only `describe` for full schemas | y | deepseek review: no blockers; README stale, unit tests, grantedAccounts dup, error case fixed | P0115-1 (D0077) | one run + one fix round | Integration last run before the review round; merge.sh reruns it. |
| 0111 | pi hungerg high | pending-detail indexes (mig 049) matching registry order and predicate, EXPLAIN test via shared `sync.PendingDetailQuery`, cumulative restart counters, runbook note | y | sol review: no blockers; Incremental Sort accepted, copied WHERE clause -> fixed | none | one run + one fix round | |
| 0116 | muse high | go-live runbook (docs/runbooks/go-live.md) and read-only scripts/preflight | y | deepseek review: blocker wrong write routes (/v1/quotes?accounts) + module table, preflight budget source, minors fixed | none | one run + one fix round | Sandbox preflight run is a coordinator step before go-live. |
| 0112 | muse high | job runner releases the lease under its own deadline on stop timeout (real race); deterministic shutdown tests | y | deepseek review: no blockers; loose test bound, no failing-before test, duplicate release helper fixed | none | one run + one fix round (one empty turn resent) | TestGracefulShutdown no-defect conclusion unconfirmed. |
| 0107 | pi deepseek high | picking orders and items (mig 047, registry_p) | y | sol review + 3 re-checks: presence rule, negative IDs, text "-1", bare 0 before parser | none | four runs | `pickingReferenceID` moves to 0109 `olistReference` on 0109 rebase. |
| 0075 (1st) | codex terra high | naming data | n/a | none | none | short | Stopped on a partial-scope question with a clear answer (2nd terra stop of this kind). Prefer sol or deepseek for scoped work. |
| 0123 | codex sol medium | design proposal P0123-1 (windows, sort, groups, dimensions, multiempresa keys) | n/a | coordinator read; developer answered 5 questions | none | one run | Accepted with changes as D0083. |
| 0124 | codex sol medium | typed orders.created_at, business field indexes, canonical tax_id and seller CPF, sku keys (mig 053) | y | coordinator diff check | none | one run | Seller CPF from GET /vendedores contato.cpfCnpj. |
| 0122 | codex sol medium | MCP report fixes: limit and loading messages, has_more, child collection pages, money flags, olist_updated_at hidden, entity lists | y | coordinator diff check (no delegate review, small surface) | none | one run | `piece_count` now money (totalPecas as parts value): rename follow-up. |
| 0125 | codex sol medium | live check of Olist list date filters, 214 read-only GET via pilot mirror; 10 mappings usable | n/a | coordinator read; round 2 sent for empty and tied cases | none | two runs | Invoice filter is dataEmissao (contract says creation). Service order status partitions overlap (0 and 3). |
| 0127 | codex sol medium | order items collection observation, backfill queue, generated gross line_total (mig 054) | y | coordinator summary check | none | one run | MCP root follows dimensions and admission. |
| 0129 | codex sol low | parts_total rename (mig 056); policy checks grant before parameters | y | coordinator summary check | none | one run | - |
| 0126 | codex sol medium | typed date sort, period groups, group pages (75), metric rank, versioned cursor, total | y | terra review after merge (cursor and keyset risk) | none | one run | Follow-up: transactional change counters for cursor stability. |
| 0128 | codex sol medium | window coverage: proof table (mig 055), newest-first window jobs, window reconciliation and tombstone rules | y | terra high review before merge: no findings | none | one run | Admission (item D) uses sync.RequestWindows. |
| 0132 | codex sol medium | range-aware MCP admission: date spans proved by window coverage, window demand, cursor bound to proof generations | y | terra review in parallel with merge | none | one run | Developer main request (answer per loaded range). |
| 0130 | codex sol medium | to-one relation path dimensions (filter, group, id+label), multiempresa business keys, category path labels (mig 057) | y | coordinator summary check | none | one run | Discovery of paths lands with 0131 rebase. |
| 0131 | codex sol medium | compact describe: relation map, on-demand path selector, collection default limit 10; median 2,987 B, max 7,790 B (invoices) | y | coordinator summary check | none | one run, one steer on size bound | 0130 rebases and adds path dimensions to discovery. |
| 0133 | codex sol medium | per account and resource change counters (mig 058) bound into cursors with proofs, same snapshot | y | coordinator summary check (fix for terra 0132 blocker) | none | one run | - |
| 0134 | codex sol medium | order_items list-only MCP root under Orders grant, parent window proof, items observation per order, per-account SKU ranks | y | coordinator summary check | none | one run | Report example works in one call. |
| 0135 | codex sol medium | shared olistNumeric reads a trailing percent (purchase_orders desconto blocked the pilot sync) | y | coordinator diff check | none | one run | Pilot log finding 1; check pilot sync after deploy. |
| 0138 | codex sol medium | tools/list input schemas are objects (no boolean schema); compact write args `{}` within the 50 KB bound (P0138-1) | y | coordinator diff check | none | one run | Developer client rejected boolean property schemas. |
| 0139 | claude sonnet 5.5 high | one budget share for reads and writes plus a weekly schedule of time ranges per account (D0084) | y | coordinator diff check + dashboard review skill | none | one run | Developer request 2026-12-02. |
| 0141 | codex terra high | synthetic `<relation>_id` reference keys in `internal/query` (D0085, D0086, `ARCH.md:145`) | y | haiku 5.5 high review: deduplicate `referenceJoin`/`aliases.column`, drop dead `field.target` branches, strengthen SQL/PG assertions — fixed & squashed | none (3 scope stops on skill/file/PG) | one run + fix | Clean 2-commit line (`68091f8c..82ee8b3d`). |
| 0145 | codex terra high | JSON-string `body` unwrap, 4 MiB escaped wire cap / 2 MiB decoded cap, reviewed 143-op `write_destructive.tsv` (D0086) | y | haiku 5.5 high review: 0 blockers; deduplicated TSV parser / JSON-string / size checks, aligned 3 `settle`/`link` destructive rows, added exact 2 MiB test — fixed & squashed | none | one run + fix | Clean 2-commit line (`7bcd0c69..c4a3bf81`), zero conflict with 0140/0146. |
| 0146 | claude sonnet 5.5 high | AEAD `describe` pagination engine, `$defs` dedup & `property` selector in `internal/mcp/describe_paging.go` (D0086) | y | luna xhigh review: 1 blocker (`property` required intersection across `anyOf`/`oneOf` alternatives) — fixed & squashed into 1st commit (`0501cbfb..1247972d`) | none | one run + fix | All 143 write schemas fit in 1 reply at 32 KiB after dedup; zero conflict with 0140/0145. |
| 0140 | claude sonnet 5.5 high | hierarchical module grants (mig 060), preflight approval digest, fail-closed cutover, cursor scope, dashboard Olist matrix + Chromium UI review & restore drill (D0086) | y | luna xhigh review: all criteria verified (2 findings checked by coordinator: `access_log` FixedFilters is pre-existing D0046; `fixedPredicates` intentionally protects ID/include reads per D0065) | none (1 Python scan logged) | one run | Clean 4-commit line (`f3f5a0d7..5af23456`), zero conflict rebasing over 0141+0145+0146; also fixed idle editor buttons Tailwind scan bug. |
| 0148 | claude sonnet 5.5 high | resilient OAuth callback: drop `/info` check, structured failure logging, return `200 OK` on dashboard redirect (D0087) | y | luna xhigh review: 0 code findings; coordinator explicitly recorded D0036 callback-identity supersession in D0087 | none | one run | Clean 1-commit line (`e36e0b7c`); prevents Cloudflare 502 interception and unblocks multi-account onboarding. |
| 0149 | claude opus 5.5 medium | 24-hour `HH:MM` budget scheduler (`24:00` end alias, no AM/PM), editable Fixed share (1–100%) vs Schedule mode, form/focus/tie-breaker fixes + full dashboard UI review | y | gpt-6.2-sol medium analysis + luna xhigh review (0 code defects; full 7-width/3-theme/contrast/no-flash UI review + no-JS checkbox focus + fixed-share mode completed in round 2) | 1st run restarted deploy demo by pkill pattern (fixed in 2nd run by exact PID) | two runs | Clean 4-commit line (`91d92b16..649c4c14`), zero DB migration. |
| 0150 | claude opus 5.5 medium | within-day budget schedule semantics (D0088) + project-styled 24h `components.TimeInput` popover sharing base picker with `DateTimeInput` + full dashboard UI review | y | coordinator diff check + full 7-width/3-theme/contrast/no-JS UI review | none | one run | Clean 2-commit line (`93cecd51..415d242f`), shared `picker.go`/`picker.templ`/`field-picker.css`. |
| 0151 | codex sol medium | base share + non-overlapping exception windows (D0089, mig 061 schema-only), shared weekly timeline, read-only 7-day visual preview & reset to environment default | y | haiku 5.5 high review: 0 correctness/security blockers; unique clock accessible names per window, 4 negative SQLSTATE `23514` migration tests, `24:00`/`00:00` helper dedup — fixed & squashed | P0151-1 (approved as mig 061 in D0089) | one run + fix | Clean 2-commit line (`d7d6bd58..db666908`), 56-combo Chromium review passed. |

## Parallelism
- Parallel only when `touches:` are disjoint or the overlap is small, additive and announced to both agents.
- List the shared hot files of the project here, with how to treat each (regenerate, coordinate, append-only).

## Pushing
- Nobody pushes from this workflow without the developer's explicit request. The coordinator never moves `main`. Sub-agents never push.

## Decisions and architecture
- Only the coordinator writes `ARCH.md`, `.agents/DECISIONS.md`, `.agents/DECISIONS-INDEX.md`, `AGENTS.md`, `PLAN.md`, `.agents/work/README.md` and `.agents/work/COORDINATOR.md`. Sub-agents never edit them.
- Decision makers: the coordinator, alone or in agreement with the developer, depending on the task. Sub-agents never decide.
- Sub-agents propose decisions and architecture changes in `.agents/PROPOSALS.md`, with a line under `## Open` in `.agents/PROPOSALS-INDEX.md`. Check that index when an agent reports. Read the proposals, check them against `PLAN.md`, `ARCH.md` and existing decisions, then accept or refuse. Record an accepted decision in `.agents/DECISIONS.md` and its index, with the next free ID, and update `ARCH.md` if the design changes. Write the `Answer` and status in the proposal, move its index line to `Accepted`, `Refused` or `Withdrawn`, and tell the agent the result before it continues.
- Record decisions on `dev` (inside the merge lock), so every agent sees them after its next rebase.

## Docs
- After a merge, check that the pages named in the issue's `docs:` field still read true. Turn larger documentation updates into issues of their own.
- Keep `ARCH.md`, `TESTING.md` and `.agents/DECISIONS.md` coherent. After each merge, check that every new decision has a line in `.agents/DECISIONS-INDEX.md` under the right category, and merge categories that overlap.
