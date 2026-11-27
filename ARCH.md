# Architecture

The design reference. Do not silently deviate from it. Only the coordinator edits this file. If the design must change, a sub-agent proposes it in `.agents/PROPOSALS.md`.

Source of truth for the scope and phases: `PLAN.md`. This file describes the design of v0.1 and the boundaries that keep the v1.0 replica possible.

## Purpose

A hub for the six independent accounts of the Olist ERP API V3. The Gateway holds the Olist OAuth logins and exposes one API to several clients, each limited by its own credential to granted accounts, operations and filters. One client is DeepORG, which gives MCP access to authorized agents; others are partners (for example a debt-collection company that reads overdue receivables). An operator manages accounts, credentials and permissions, and reads the access log, in the Gateway's dashboard. The target is the whole Olist API, reads and writes, limited per credential (D0047). Reads come first. There is no local copy of commercial data.

## Goals

In priority order. Each design decision below should trace to one of these.

- **G1.** Keep Olist credentials and tokens inside the Gateway. Never send them to DeepORG or to an agent.
- **G2.** Keep the six accounts isolated. The same external ID in two accounts must never mix data.
- **G3.** Respect the request budget of each account. The budget is shared with other Olist apps of that account.
- **G4.** Cover the whole Olist API, reads and writes, and limit each client by configuration. No write or delete is granted by default. Reads are built first (D0047).
- **G5.** Use one Go implementation for all accounts. Do not copy the API client per company.
- **G6.** Keep the boundaries needed for a later replica (read path, sync path, database roles) without building them now.
- **G7.** Give each client only what its credential grants (accounts, operations, fixed filters), and record what each credential did.
- **G8.** Derive routes, permissions and filters from the Olist OpenAPI document, not from hard-coded routes.

## Non-goals

- Replication, historical load, local commercial tables, webhooks, and jobs (v0.2 and later).
- An own MCP server. The MCP surface is DeepORG.
- A fork of DeepORG. We use the upstream image at a pinned version.
- Guaranteed offline queries, and backups of commercial data.

## Overview

```mermaid
flowchart TD
    A[Authorized agents] -->|MCP| D[DeepORG]
    D -->|credential: deeporg| CF[Cloudflare Tunnel, TLS]
    X[Partners, for example collection company] -->|credential: partner| CF
    U[Operator browser] -->|dashboard login| CF
    CF -->|api listener| G[Gateway in Go]
    CF -->|web listener: dashboard, OAuth callback| G
    G -->|OAuth 2.0 tokens, per account| O[Olist API V3, six accounts]
    G --> P[(PostgreSQL: accounts, sealed secrets, credentials, permissions, users, access log, audit)]
```

Flow of one read:

1. A client (DeepORG or a partner) calls `GET /v1/accounts/{slug}/{route}` with its credential bearer.
2. The Gateway authenticates the credential (D0041), matches the route against the operation catalog (D0044), and checks the grant: account, operation, fixed filters (applied, never overridable).
3. It takes the account's budget (and the credential's rate, when set), gets a valid access token (refreshing if needed), and calls Olist.
4. It returns the Olist response unchanged, or a typed error. It never returns a token.
5. It writes one access-log row for the request (D0046).

Replica boundary (v0.2 and later, not built now): a Sync Engine uses the same Go client, OAuth manager and budget as the Gateway. DeepORG will get a read-only database role for the replica. Live queries stay explicit. There is no silent fallback to Olist.

## Components

### gateway (`cmd/gateway`, `internal/...`)

Responsibility: the only process that talks to Olist. It owns accounts, OAuth, token storage, refresh, the operation catalog, the per-account budget, credentials and permissions, the dashboard, the access log and the audit trail.

Layers:

- `internal/admin`: the use cases (accounts and OAuth authorization, credentials and permissions, users, audit). The dashboard and the CLI call it; they hold no business rules (D0045).
- `internal/web`: the dashboard (Datastar, templ, DatastarUI components, Tailwind; D0045).
- `internal/proxy`, `internal/olist`, `internal/ratelimit`, `internal/oauth`, `internal/catalog`: the read path.
- `internal/storage`: PostgreSQL. `internal/config`: environment variables only (D0043).

Interfaces (both listeners bind to loopback and are published only through Cloudflare Tunnel, D0042; no TLS in the Gateway):

- api listener: `GET /v1/accounts/{slug}/{route}` for credentials; `/healthz`, `/readyz`; `/metrics` with its own bearer.
- web listener: the dashboard (own login) and the OAuth callback.
- CLI: `serve` (applies migrations at start), `user create`, `user reset-password`. Everything else is in the dashboard.

Invariants:

- Account identity is the internal `account_id` (UUID) and the unique `slug`. External IDs are never keys across accounts.
- Client secrets, tokens and the company identity are sealed (AEAD, per-record nonce, key ID). Keys come from `GATEWAY_ENCRYPTION_KEYS` (D0043). Credential tokens and session IDs are stored only as hashes; passwords as Argon2id hashes.
- Refresh runs at most once at a time per account. The new token pair is saved before any consumer uses it.
- Upstream hosts come from trusted configuration only. The caller never supplies a host, a URL or a credential header. Forwarding headers from Cloudflare are removed, never forwarded.
- A credential reaches only its granted accounts and operations, with its fixed filters always applied. Until writes are built, only `GET` is forwarded; a write is forwarded only when the credential is granted that operation (D0047).
- Every api request leaves one access-log row; every administrative action leaves one audit row. Neither holds tokens or response bodies.
- Errors keep their meaning: 429, 5xx, timeout, expired credential, and missing permission are different results. A partial page is never reported as complete.

### deeporg (upstream image, pinned)

Responsibility: MCP endpoint, GraphQL over the OpenAPI sources, RBAC, response cache.

Verified behavior of v3.23.1 (see `.agents/DECISIONS.md` D0002 and D0021, source in `.refs/deeporg`):

- Configuration is the `sources:` form. An API source declares `specs_dir` and one entry per spec.
- OpenAPI `GET` operations become query fields. Mutations are opt-in per operation. Binary, async, and non-JSON responses are skipped at boot.
- Supported auth for API specs: static bearer, basic, API key, OAuth2 `client_credentials`, and `token_exchange`. The OAuth2 `authorization_code` flow that Olist uses is not supported. The Gateway does that flow. DeepORG uses only a fixed service credential to reach the Gateway.
- The response cache is in memory by default. Its TTL is global (`caching.ttl`, `caching.fresh_ttl`). It is not per source or per root. Anonymous queries (no operation name, no APQ key) are not cached.
- Remote fragments are cached with a key that includes the role and the spec scope. A remote fragment is not stored when the caller forwards its own credentials.
- The built-in `rate_limiter` is per client IP. It is not the Olist budget. The Gateway owns the Olist budget.

Open items for the DeepORG spike are listed in `docs/status.md`.

### postgres

Responsibility: durable state of the Gateway (accounts, sealed secrets, OAuth state, credentials and permissions, dashboard users and sessions, access log, audit trail). Possible metadata database of DeepORG, in a separate database and role if the upstream needs one (to be verified in the spike).

Invariant: DeepORG never gets a role that can read the credential tables.

### Future components (not in v0.1)

- `sync` package in the same Go module, run by a worker process. It reuses the Gateway's client and budget. Not built before v0.2.
- Redis: optional cache profile. Not a backup.

## Decisions

Decisions that shape this design are in `.agents/DECISIONS.md`:

- D0001: Go module and toolchain.
- D0002: DeepORG pinned to v3.23.1.
- D0003: decisions and status live in `.agents/` and `docs/status.md`, not `docs/adr/`.
- D0004: the prototype branch is not reused without a new decision.
- D0011: the Gateway performs Olist OAuth; DeepORG uses a fixed service credential.
- D0021: DeepORG cache behavior verified from source.
- D0031: Olist OAuth flow as documented, with a daily refresh deadline.
- D0032: Gateway budget follows the Olist rate-limit headers.
- D0035: Gateway dependencies (pgx v5, x/oauth2, x/time/rate) and embedded SQL migrations.
- D0036: Gateway schema and key file.
- D0037: the proxy consumes a token interface; `cmd/gateway` wires OAuth and proxy.
- D0038: own Prometheus-format metrics (its listener and auth parts are superseded).
- D0041: hub for several clients, permissions per credential.
- D0042: TLS at Cloudflare, Gateway behind Cloudflare Tunnel, api and web listeners.
- D0043: configuration only from environment variables.
- D0044: operation catalog generated from the OpenAPI document.
- D0045: dashboard stack and management through the dashboard.
- D0046: persistent access log per credential.

Olist API facts with their sources: `docs/olist-api.md`.

- D0034: only the coordinator or the developer decides; sub-agents write proposals in `.agents/PROPOSALS.md`.
