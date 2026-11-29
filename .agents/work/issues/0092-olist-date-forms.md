# 0092: Typed dates read the Olist zero date and the competence month

- status: done
- agent: coordinator
- branch: issue/0092-olist-date-forms
- depends-on: 0080, 0088
- touches: internal/replica (typed casts), tests/integration (fixtures)
- docs: -

## Goal

Found on the pilot after the 0088 merge (coordinator, 2026-11-29). Two syncs failed on every cycle with "handler failed"; the PostgreSQL log gave the cause:

- `invoices`: `date/time field value out of range: "0000-00-00"`. Olist writes the zero date for an unset date (live: `dataPrevista`).
- `cash_entries`: `invalid input syntax for type date: "2025-11"`. `dataCompetencia` is a competence month; the contract example is `2024-01`.

The fake Olist fixtures used full dates, so the suite did not see either form.

## Acceptance criteria

- [x] One rule in the shared typed cast: an empty or zero date (`0000-00-00...`, `0000-00`) is NULL for `date`, `timestamp` and `timestamptz` columns, and for the invoice local timestamp.
- [x] A `date` column reads a competence month as its first day.
- [x] The fixtures use the live forms; revert-check: both tests fail on the old cast.
- [x] `mise run gate` and `mise run integration` green.

## Log

- 2026-11-29: `payloadValue` casts `date` with `to_date(v,'YYYY-MM-DD')` after `olistTemporal(v)`, and timestamps with `olistTemporal(v)::type`. `invoiceTimestamp` uses the same helper. Checked on PG 19: `to_date` reads `2025-11` as 2025-11-01 and `2025-11-15 10:20:30` as 2025-11-15.
- Revert-check: with the old cast, `TestCashAndBankStatementSync` and `TestInvoiceSync` fail; with the fix both pass.

## Follow-ups

- 0076 must put the SQL error in the job `last_error`: both causes were only in the PostgreSQL log.

## Result

The pilot syncs `invoices` and `cash_entries` again. A competence month is stored as the first day of the month in `accrual_date`.
