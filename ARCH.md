# Architecture

The design reference. Do not silently deviate from it. Only the coordinator edits this file. If the design must change, a sub-agent proposes it in `.agents/PROPOSALS.md`.

Scope and phases: `PLAN.md`. Direction: D0050. Shape of the API, MCP, replica, permissions and writes: D0051 (council review of 2026-11-27).

## Purpose

One Go service, the Gateway, and one PostgreSQL. The Gateway connects several Olist ERP API v3 accounts (six today), keeps a relational replica of their data, and serves it to clients in two ways:

- an **HTTP API with the same capabilities as the official Olist API v3**: every documented resource, filter, field and operation, with the same data and the same meaning, under our own names (D0062, D0063), with a Gateway credential instead of Olist OAuth and a way to choose one or several accounts;
- an **own MCP server designed for AI agents** (tools for agent tasks, structured filters and aggregates, labels instead of codes, read/write/destructive annotations), not a copy of the API.

Why a replica: a backup under our control (data survives an upstream loss), reads without the Olist rate limit (60 requests per minute per account, shared with other apps), and relational queries across tables and accounts.

Olist is the focus. The connector boundary stays clean so that other sources can come later; nothing is built for them now.

## Goals

In priority order. Each design decision traces to one of these.

- **G1.** Keep Olist credentials and tokens inside the Gateway. Never send them to a client or an agent.
- **G2.** Keep accounts isolated. The same Olist ID in two accounts never mixes data, in a row, a join, an aggregate or an error.
- **G3.** Always answer. A read is served from the replica; when the record is not replicated yet, the Gateway reads it from Olist, stores it and answers (read-through). The API and the MCP work with or without a complete replica.
- **G4.** Respect the request budget of each account. It is shared with other Olist apps of that account. Background sync never starves live requests or writes.
- **G5.** Give each client only what its credential grants (accounts, the application modules with read, insert/edit and delete, fixed filters), through the API and the MCP alike, and record what each credential did (D0065).
- **G6.** Cover the whole Olist API, reads and writes (D0047). Nothing is granted by default.
- **G7.** Writes go to Olist first. The replica changes only after Olist accepts. No write goes into the replica alone.
- **G8.** Derive routes, parameters, permissions and labels from the Olist OpenAPI document, not from hand-written lists.
- **G9.** Keep our data recoverable: the replica is backed up off-host and restore is tested.

## Non-goals

- A new API or new filters. The HTTP API carries the same capabilities and data as the official one under our own names (D0062); the only additions are the account choice and the account field on each item.
- Merging records across accounts, also under Olist multiempresa (D0050).
- Webhooks in the first version (the sync polls; webhooks can shorten the delay later).

## Overview

```mermaid
flowchart TD
    A[AI agents] -->|MCP, credential| CF[Cloudflare Tunnel, TLS]
    X[Partners, for example collection company] -->|HTTP API mirror, credential| CF
    U[Operator browser] -->|dashboard login| CF
    CF --> G[Gateway in Go]
    G -->|reads| R[(PostgreSQL: replica schema)]
    G -->|control data| C[(PostgreSQL: control schema: accounts, sealed tokens, credentials, users, logs, jobs)]
    G -->|sync, read-through, writes; OAuth per account| O[Olist API v3, six accounts]
```

### Read

1. A client calls the HTTP API (`GET /v1/{resource}`, optional `accounts`, see "HTTP API") or the MCP, with its credential.
2. The policy layer authenticates the credential and checks the grant: accounts, module capabilities (read, insert/edit, delete, only those that Olist offers for the module, D0071), fixed filters (always applied, never overridable).
3. An MCP read is a typed query compiled into one SQL statement over the replica (D0064): root entity, typed predicates, declared relations with their own predicates, grouping, metrics, a row limit and a cursor. Field, relation and enum names come from the descriptor; an unknown name or an out-of-enum value is a validation error.
4. The answer is computed by that SQL, inside a read-only transaction scoped to the granted accounts. An upstream filter never decides a row, a value or a total; it only reduces what must be loaded. One evaluator.
5. Freshness is the sync interval. A list read whose coverage is older is rechecked before it answers; a known-ID read older than the bound fetches that record through the normal ingestion path. When completeness cannot be proved, the call returns `data_not_ready` with a retry delay and a narrowing hint and registers the demand; it never returns the rows it happens to have.
6. One access-log row per request.

### Write

1. A client calls a write route of the mirror (`POST`, `PUT`, `DELETE` on the resource path) with an `Idempotency-Key` header, or a write tool of the MCP with an `idempotency_key` argument (D0055). Both use one shared write path (`internal/writes`).
2. The policy layer checks the grant. Writes are never granted by default.
3. The Gateway records the intent in the write log (durable), sends the request to Olist, and records the Olist result (for audit and for uncertain results).
4. On success it fetches the record from Olist (a create answers only with the ID and number, for example `POST /orcamentos` returns `id`, `numeroProposta`; an update answers `204` with no body), writes it into the replica in one transaction, and answers with the Olist result.
5. What counts is the Olist result. If Olist accepted but the fetch or the replica write fails, the answer is still the Olist success (with the ID). Nothing extra completes it: the record reaches the replica through the normal sync or the next read of that ID (read-through).
6. If the result is uncertain (timeout after the request was sent), the Gateway never resends it. It answers "uncertain" and checks Olist by a lookup when the operation allows it; otherwise the operator resolves it.

## Components

All in one module, `github.com/Su3h7aM/olist-mcp`, one binary (`cmd/gateway`).

| Package | Responsibility |
|---|---|
| `internal/olist`, `internal/oauth`, `internal/ratelimit`, `internal/retry` | The connector: the only code that talks to Olist. OAuth per account, token refresh (single flight), budget, retries for reads only. |
| `internal/catalog` | Operation catalog generated from the OpenAPI document: paths, methods, parameters, enums. Base for the mirror routes, permissions, MCP tools and labels. |
| `internal/policy` (new) | One authorization layer for API and MCP: credential, accounts, operations, fixed filters, translated to replica predicates. Fails closed. |
| `internal/replica` (new) | Replica schema (migrations), the mapping between Olist resources and tables, upserts, tombstones. |
| `internal/sync` (new) | Initial load, incremental sync, reconciliation, read-through fetches. Durable jobs with leases and checkpoints in PostgreSQL. |
| `internal/query` (new) | The query layer over the replica: own SQL with `pgx` behind a narrow interface. Runs Gateway-built queries only. Nobody sends SQL. |
| `internal/mirror` (new; today `internal/proxy`) | The HTTP API: routes, parameters and shapes from the catalog and the vocabulary, served from the replica or read-through, writes through the write path. |
| `internal/mcp` (new) | Own MCP server (Streamable HTTP on the api listener, Gateway credential). One typed `read` tool whose input schema is cut per credential by its module grants and runs on the `internal/query` compiler (D0064, D0065), the write tools, labels, annotations, size limits. |
| `internal/writes` (new) | Write path and durable write log (intent and Olist result). |
| `internal/labels` (new) | Label catalog for codes: generated from the OpenAPI (`x-enumDescriptions`, descriptions) plus a reviewed override file. Labels are English (D0063). |
| `internal/vocabulary` (new) | The one map between a documented Olist name (path, parameter, field, enum value) and ours: generated from the OpenAPI plus a reviewed override file, checked by a coverage test. The only place where an Olist name appears (D0062). |
| `internal/admin`, `internal/web` | Use cases and dashboard: accounts, OAuth, credentials and grants, sync status, write log, access log, audit (D0045). |
| `internal/storage`, `internal/config` | PostgreSQL access for control data; configuration from environment variables only (D0043). |

## HTTP API

- Capabilities, data, meanings and outcomes are those of the official Olist API v3, for every operation in the catalog. Names are ours: paths, query parameters, request bodies, response fields and enum values are English `snake_case` (D0063), produced from the vocabulary. No new filter, no new field in the data.
- Authentication: `Authorization: Bearer olgw_...` (D0041), not Olist OAuth.
- Account choice (the only additions, decided by the developer): one form, `/v1/{resource}`, with the parameter `accounts`. Without `accounts`, the request covers every account the credential is granted. With `accounts=a` or `accounts=a,b`, only those accounts (an ungranted or unknown account is the same 404). Each item carries the field `account` with the account slug. Paging (`limit`, `offset`, `total`) works over the combined result. Detail and write routes (`/v1/orders/{id}`) need exactly one account, because Olist IDs are per account.
- Fixed filters of a credential are documented parameters of the operation under our names (for example `overdue_only` on `/v1/receivables`). Served from the replica, a filter must return what Olist would return. Where Olist computes a value (for example "overdue" from the due date), the replica predicate reproduces it. A filter with no defined replica predicate is served read-through; never silently widened.
- Parity tests: for every route, the same request against the fake Olist and against the replica returns the same records and values, after the vocabulary maps both sides to our names. A completeness test asserts one route per catalog operation and one parameter per documented parameter.
- Document reads (`GET /notas/{id}/comprovante`, PDF, HTML and PNG) are fetched from Olist on each request, with no cache (D0068): type allowlist, upstream size and time limits, `Content-Security-Policy: sandbox`, and the parent invoice read policy. The MCP never returns document bytes: it returns the route URL (0060).

## MCP (for agents)

- The read surface is a typed query, not one tool per API route: root entity, typed predicates, declared relations with their own predicates, grouping, metrics, a row limit and a cursor, compiled to one SQL statement over the replica (D0064). Relations are part of the model, so a question that needs a join is one call, and a long range is one statement.
- A query is admitted only when every table and relation belongs to a module the credential may read (D0065); the tool input is cut by the same grant, so an out-of-slice name does not exist.
- `tools/list` advertises the tools and root entities granted to the credential, and the read-only `describe` tool returns the full input schema for one granted read entity or write tool; an ungranted name answers like an unknown one (D0077).
- Structural limits (depth 5, nodes, selected rows, offsets, lookahead) are checked before execution, and runtime bounds (statement timeout, request deadline, upstream-call cap, encoded bytes) stop a query that is too heavy; an over-limit query is refused with the limit it reached (D0066).
- A call ends in an answer or in an error that says what to do. The client cannot tell a replica answer from an answer that required loading, and no replica, sync or upstream state appears in a result (D0058, D0064).
- Codes become English slugs (D0063). The client sends and receives the slug, never an Olist code; an unmapped code is reported to the operator and never guessed.
- Business dates, statuses and keys are typed, indexed predicates; `order_by` sorts by one typed date with the immutable ID as tie-breaker inside a versioned cursor; `group_by` truncates dates to `day`, `week` or `month` in `America/Sao_Paulo` and pages groups by cursor; `total` is counted only on request (D0082, D0083).
- A dimension is a declared to-one relation path (`seller.id`, `customer.tax_id`, `product.sku`). Under multiempresa a read over several accounts filters and groups by business keys (`sku`, `tax_id`, seller CPF), never by an Olist ID, and returns groups per account; the agent adds totals (D0082, D0083).
- Every result states the accounts, the filters applied, and whether more pages follow. It never shows the replica, the Gateway, the source of the data or the sync state (D0058).
- Annotations: reads `readOnlyHint`, deletes `destructiveHint`, so the MCP host can ask for confirmation only on writes.
- The tool list shows only what the credential grants.
- Same policy layer, same access log and write log as the API.

## Replica

- Schema `replica`, separate from the control schema. Relational, with foreign keys, so the query layer can join: for example `orders` to `contacts`, `sellers`, `carriers`, `deposits`, `payment_types`; `order_items` to `orders` and `products`; `receivables` to `contacts`; `estoque` to `products` and `deposits`. Every replica table and column name is English `snake_case` (D0063, migration 023).
- Every relation the model exposes has four parts, all required (D0067): the foreign key, an index with `(account_id, <key>)` leading, the same-account trigger, and a typed target table for the exposed fields. The compiler joins and filters through the key; a stored payload path is never a join or a filter. The descriptor checks this at startup and a test asserts it per relation.
- Keys: each table has an internal surrogate key (`id bigint`), a unique `(account_id, olist_id)`, and single-column foreign keys between internal keys. Same-account references are enforced by the triggers below, not by composite foreign keys. Child rows without an Olist ID (for example order items) get a key derived from their parent and are replaced with the parent.
- One copy per account (D0050). Comparing accounts by SKU or CPF/CNPJ is a normal query.
- Typed columns for the fields used in filters, joins and aggregates; money as `numeric`. The full last Olist response in `raw jsonb`, hidden from the query layer and from clients.
- Codes stored exactly as Olist returns them. Labels live in `internal/labels`.
- Each row: `synced_at`, `olist_updated_at` (when Olist gives it), `deleted_at` (tombstone; nothing is hard-deleted because of an upstream loss), a revision for conditional upserts.
- Coverage per account and resource (keyed by the English table name): whether the initial load finished, last sync, when the last complete list was observed and how long it took, last error. List freshness is the age of that observation; each record also has its own `detail_checked_at`. A changed list row queues its detail, and a bounded sweep (registry data) checks the others. A resource runs a list job on its interval and a separate detail job: a list refresh never waits for detail work, a due list run is claimed before any due detail run (D0078), and after a completed run the next list starts at least half the interval later so details drain between lists; a running full sweep keeps the last complete generation readable until it publishes the new one (D0072). The initial load flag turns true once, at the first complete list observed with no detail pending, and never turns false again. The mirror and the MCP use list freshness to decide replica or read-through. A list read proves each detail observation by completion (loaded, not pending) and a separately fetched collection by its stage interval; a known-ID read uses the record's detail age and loads on demand (D0074). Each owned collection has its own observation, set only by a response that carries its array; a read needs it only when it reads by known ID or selects rows by the collection (D0079). Only the dashboard shows it; clients never see it (D0058).
- Coverage can also be proved per calendar window `(account, resource, date field, [start, end))` for a list date whose Olist filter passed a live check. Windows load newest first; a read whose date range lies in fresh windows answers before the whole resource is loaded; any other read uses the whole-list proof. Absence in a window counts only for rows with a proven date inside it (D0083).
- Schema changes are reviewed migrations. A generator compares the OpenAPI with the mapping and reports drift; it does not create tables by itself.

## Sync

- Durable jobs in PostgreSQL, with leases, idempotency keys and checkpoints committed in the same transaction as the data. A restart resumes; it never loses or repeats work.
- Initial load in two phases: list pages first (100 items per call), then details by priority (recent and open records first). Read-through fills gaps on demand.
- Incremental sync with the update filters (`dataAlteracao` / `dataAtualizacao` on pedidos, produtos, contatos, estoque, contas a receber) and overlapping time windows; periodic full scans for the other resources.
- Deletion: a record is tombstoned only after two complete successful scans without it. Errors, permission changes and partial pages never count as deletion.
- Dependency order (contatos and produtos before pedidos); a missing referenced record is fetched by the sync, not by a read.
- An older observation never overwrites a newer write (revision or update-time check). A sync observation that started before a confirmed write is discarded for that row.
- An account that needs reauthorization pauses its jobs without spending retries.

## Budget

- Per account: separate read and write limits (Olist has separate per-minute limits), the short limit (about 4 per second), and priority lanes: live requests and writes first, read-through next, background sync last. The operator sets per account the share of the Olist limit that the Gateway may use, one share for reads and writes, either the environment default or a weekly schedule of time ranges with a share each (D0080, D0084); sync uses the part of the share in effect that clients leave (D0057).
- One Gateway process owns the budget. A second process needs a shared budget first.

## Security

- The query layer runs as a PostgreSQL role that can only read the `replica` schema: no access to the control schema (tokens, credentials, users), no `BYPASSRLS`.
- Row-level security on every replica table, by account, set per transaction (`SET LOCAL`) from the policy layer: the transaction carries the granted account set, and every statement runs inside it. A set that is empty or unset reads nothing.
- One pure compiler builds every statement from the descriptor and the grant: tables, columns, join predicates, module scopes and the fixed filters, and returns the plan with it (D0065). A table or column of an ungranted module never appears in the SQL, with one narrow exception (D0086): for a requested synthetic `<relation>_id` field on a declared forward to-one relation, the compiler may add an account-local `LEFT JOIN` that selects or matches only `target.olist_id` (never target payload columns, target fixed filters, or target freshness checks). A fixed filter with no equivalent replica predicate makes the query inadmissible, never silently wider. Nobody sends SQL.
- The read-only role holds no privilege outside the `replica` schema, so the control schema is never reachable from a read query. Same-account reference triggers on every table that has a foreign key (`BEFORE INSERT OR UPDATE`, SQLSTATE `23514`) refuse a cross-account reference that single-column keys would allow.
- Structural limits checked before execution and runtime bounds during it: depth, nodes, selected rows, `statement_timeout`, request deadline, upstream-call cap, response bytes (D0066). Pool limits. No result cache until isolation is proven.
- Errors are sanitized: no table names, no SQL, no word about the replica, the sync or the source of the data, no hint of an account the credential does not see (an ungranted account is the same 404 as an unknown one, D0041).
- Write log and audit are durable. The access log may drop rows under overload (D0046); writes never depend on it.
- Isolation tests: two accounts with the same Olist IDs; joins, aggregates, details, errors, revocation.

## Invariants

- Account identity is the internal `account_id` and the unique `slug`. Olist IDs are never keys across accounts.
- Secrets sealed with the keyring (D0043); credential tokens and session IDs stored as hashes; passwords as Argon2id.
- Refresh runs at most once at a time per account; the new token pair is saved before use.
- Upstream hosts come from configuration only; the caller never supplies a host, URL or credential header. Forwarding headers are removed.
- A partial page is never reported as complete. 429, 5xx, timeout, expired credential, missing permission and "not replicated and Olist unreachable" are different results in the access log. Clients get the outcome Olist would give (mirror) or an agent-level error (MCP), never Gateway internals (D0058).
- Every request leaves an access-log row; every write a write-log row; every administrative action an audit row. None holds tokens.

## Operations

- Interfaces: api listener (mirror, MCP, `/healthz`, `/readyz`, `/metrics` with its own bearer) and web listener (dashboard, OAuth callback), both on loopback behind Cloudflare Tunnel (D0042).
- CLI: `serve` (applies migrations), `user create`, `user reset-password`.
- Backup: pgBackRest inside the `postgres` service, encrypted, off-host on an S3-compatible store that the operator chooses (local SeaweedFS example for tests), 90-day point-in-time recovery, RPO 15 minutes, RTO 4 hours; the Gateway keyring is recovered separately; restore drills before the real pilot, then quarterly (D0054).
- Deployment: Compose with `gateway` and `postgres` on a private bridge network. Only the two Gateway listeners are published, on host loopback (`127.0.0.1:8080` api, `127.0.0.1:8787` web); PostgreSQL has no host port. Secrets are files under `/run/secrets`. Non-root image, pinned by digest (`Containerfile`, `compose.yaml`, `docs/runbooks/gateway-compose.md`).
- Dependencies at the latest stable release, exact pins (D0048).
- The gate scans the change for secrets with Gitleaks, offline (D0056).

## Decisions

In `.agents/DECISIONS.md`. Current shape: D0050 (direction), D0051 (API mirror, agent MCP, replica, policy, writes). Still valid: D0001, D0003, D0011 (Gateway does Olist OAuth), D0031, D0032, D0035, D0036, D0037, D0038 (metrics part), D0039, D0040, D0041, D0042, D0043, D0044, D0045, D0046, D0047, D0048, D0052, D0053 (MCP SDK), D0054 (backup), D0055 (write idempotency key), D0056 (secret scan), D0057 (budget share per account), D0080 and D0084 (one share, environment default, weekly time ranges), D0058 (every read answers; no Gateway internals in answers), D0059 (dashboard as one application), D0060 (Datastar is the only JavaScript), D0061 (Solar icons), D0062 (capability parity, our names), D0063 (English `snake_case` identifiers), D0064 (typed queries over the replica, the upstream only loads), D0065 (permissions by Olist module, proven on the plan), D0066 (hard read budgets), D0067 (relations are foreign keys, indexed and used by the compiler).

Olist API facts with their sources: `docs/olist-api.md`.
