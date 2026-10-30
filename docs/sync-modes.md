# Sync modes

Replica endpoints use one of five modes. Scheduling belongs to the caller; the API does not specify a reconciliation cadence.

| Mode | Behavior |
| --- | --- |
| timestamp | The first pass is unfiltered. After a clean pass, the update filter uses a watermark derived from that pass's start. |
| window | The first pass has no date parameters. Incremental passes use document-date ranges; a separate reconciliation pass reads without date parameters. |
| child | `RunChildPass` reads children only for the parent IDs supplied by the caller from the current cycle. `Run` skips children and `RunEndpoint` rejects them. |
| dimension | Read the complete reference list; detail requests are made for newly seen IDs where configured. |
| single | Read the account object in full. |

## Timestamp and window bounds

All date arithmetic uses the America/Sao_Paulo calendar. For date-precision update filters, the watermark is the prior clean pass start's Brasília date minus one full day, formatted `Y-m-d`. Instant-precision update filters use the start minus one hour, formatted `2006-01-02 15:04:05`. The API's examples do not prove that instant filtering works in production; the one-hour overlap is an implementation assumption. Only the stock update filter explicitly documents a greater-than-or-equal comparison.

For window endpoints, an incremental pass uses the prior clean pass start's Brasília date minus one full day through today's Brasília date, both formatted `Y-m-d`, with the endpoint's configured parameter names. For example, a pass starting on 2026-10-29 gives a lower bound of 2026-10-28. Payables use separate emission and due requests with the same bounds. First passes omit date parameters; the API documents no maximum range for these endpoints.

`RunReconciliation` reads a window endpoint without date parameters and keeps its own progress key. Its cadence is an open owner decision. Incremental document-date windows can miss later changes to old records between reconciliations, including edits to service orders emitted outside the window. An unfiltered read does not by itself identify remote deletions.

The service-order list documentation describes a single object despite specifying limit and offset parameters. The implementation reads that documented object without paging; the response shape and paging rule remain unverified.

Each account cycle runs parent passes before child passes. Children receive only IDs successfully written in that cycle for that account; empty parent results do not start a child pass. Parent failures can still leave successfully written IDs for child refresh, while child failures are recorded against the child and parent ID and do not prevent other child endpoints from running.

A pass advances its watermark only when no records were rejected. Interrupted passes retain their original start. Timestamps written by this package use RFC 3339 in America/Sao_Paulo, normally with offset `-03:00`.

The invoice `/notas/{idNota}/comprovante` and `/notas/{idNota}/xml` endpoints are not replicated: they return PDF or HTML and XML document bodies respectively, rather than relational data.

The invoice item detail path contains `{idItem}`, but its OpenAPI parameter list documents only `idNota`. The sync obtains item IDs from the invoice's documented item records; the missing parameter definition remains unverified.
