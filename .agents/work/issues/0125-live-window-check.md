# 0125: Live check of the Olist list date filters (window mappings)

- status: done
- agent: agent-3
- branch: issue/0125-live-window-check
- depends-on: none
- touches: docs/status.md, docs/olist-api.md (findings only), .agents/scratch/0125/ (scripts and raw counts, not in VCS), this issue file
- docs: docs/status.md

## Goal

D0083 item 4 and 5: before a calendar-window mapping can prove coverage, a live read-only check must confirm how each Olist list date filter behaves. The developer authorized it (2026-11-30) with the pilot credential, which Olist limits to reads. This is a manual check, never part of tests or the gate.

## What to confirm, per resource (start with orders, then receivables and payables, invoices, cash entries, bank statements, quotes, purchase orders, service orders, shipments, picking orders)

- Which response field the filter (`dataInicial`/`dataFinal` or the documented names, see the P0123-1 coverage table) applies to. Compare the returned row date with the bounds.
- Inclusive or exclusive bounds; date-only or instant; time zone.
- Pagination inside a window: totals stable, no duplicate or missing IDs across pages, order on tied dates with and without `orderBy`.
- Empty window behavior; the largest window size that pages fully.
- Invoices: the developer says a note has a creation date and an authorization date (SEFAZ). Find which date the filter uses and which response fields (list and detail, for example `dataEmissao`, `dataInclusao`, an authorization field) hold each date.

## How to reach Olist

1. First choice: through the pilot Gateway (`http://127.0.0.1:8090`) with its read credential. The coordinator client `/home/su3h7am/Projects/olist-mcp/.agents/scratch/coordinator/mcp.py` shows how that credential is loaded (read inside the script only, never printed). Find with XERJ whether the HTTP mirror (`/v1/...`) forwards a request with these filters live to Olist (read-through, D0058/D0064) or answers from the replica. Use it only if the response is the live Olist list.
2. If the Gateway cannot give a live list, stop and report to the coordinator with the options. Do not read the sealed Olist token or the Gateway key files yourself.

## Rules

- Read requests only (GET). Keep to a small number of requests (each costs the pilot budget): plan the calls first, at most about 150 in total, and pace them.
- Record only dates, counts, IDs per page as counts or hashes, page and total facts, HTTP statuses. Never copy record values (names, documents, amounts, emails) or any token into the repository, a log or your report.
- Do not restart, stop or change the pilot. Do not write to the pilot database.

## Acceptance criteria

- [x] A table per resource in `docs/status.md` (section "Live window checks, 2026-11-30"): filter, date field it uses, bounds, zone, pagination result, tie order, verdict (window mapping usable or whole-list proof).
- [x] The invoice date question answered with evidence.
- [x] Gate green.


## Log

- 2026-11-30: XERJ repository hits `internal/query/orders.go:71`, `internal/query/mirror.go:19`, `internal/proxy/replica.go:49`, `internal/proxy/proxy.go:235` and `internal/proxy/list.go:72` show when the mirror returns upstream data and how one-account pages preserve order and pagination (`445fc73f`). Confirmed live with upstream rate-limit headers.
- 2026-11-30: Checked paired date filters from P0123-1 against the pinned `olist-api` contract (SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`). Invoice evidence uses `operations/get_notas.md:61`, `schemas/BaseNotaFiscalModel.md:69`, `schemas/ObterNotaFiscalModelResponse.md:65` and `operations/get_notas-idNota-xml.md:1`. Picking evidence uses `operations/get_separacao.md:45` and `internal/replica/registry_p.go:68` (`445fc73f`).
- 2026-11-30: 153 read requests. An incoming invoice matched its issue day and was absent from its inclusion day. An authorized NF-e XML exposed the SEFAZ protocol timestamp. A date window returned 86 pending invoices. Raw aggregate summaries and the manual scripts are in the ignored `.agents/scratch/0125/` directory.

- 2026-11-30, Round 2: 61 read requests. Seven empty probes passed. Tied paging passed in all supported sort modes. The cash sweep found 216 distinct IDs. The union of the eight service-order partitions matched the unpartitioned 153 IDs, with 115 IDs common to partitions `0` and `3`. XERJ located the partition filter in `internal/replica/registry_l.go:57` and the invoice mapping in `internal/replica/invoice_fields.go:9` (`445fc73f`). Eleven authorized invoices had matching issue and SEFAZ calendar days.

## Result

The table in `docs/status.md` gives the checked mapping, pagination, tie and empty-window evidence per resource. The table marks ten date mappings usable, including the invoice issue date and the service-order date with IDs deduplicated across partitions. Bank statements, shipments and picking orders still need whole-list proof. The invoice section names the issue, inclusion and authorization fields and gives the live comparisons. No window proof code changed.

## Follow-ups

- Complete the missing cases in the status table as part of any later mapping enablement. Verify the filter field across all supported picking origins. Use an authorized invoice with different issue and authorization days to confirm the filter behavior for that case.
