# Architecture

The design reference. Do not silently deviate from it. Only the coordinator edits this file. If the design must change, a sub-agent proposes it in `.agents/PROPOSALS.md`.

Source of truth for the scope and phases: `PLAN.md`. This file describes the design of v0.1 and the boundaries that keep the v1.0 replica possible.

## Purpose

An MCP endpoint for authorized agents. The agents query six independent accounts of the Olist ERP API V3 through one connection. v0.1 is read-only and has no local copy of commercial data.

## Goals

In priority order. Each design decision below should trace to one of these.

- **G1.** Keep Olist credentials and tokens inside the Gateway. Never send them to DeepORG or to an agent.
- **G2.** Keep the six accounts isolated. The same external ID in two accounts must never mix data.
- **G3.** Respect the request budget of each account. The budget is shared with other Olist apps of that account.
- **G4.** Expose only read operations in v0.1. No write route exists.
- **G5.** Use one Go implementation for all accounts. Do not copy the API client per company.
- **G6.** Keep the boundaries needed for a later replica (read path, sync path, database roles) without building them now.

## Non-goals

- Replication, historical load, local commercial tables, webhooks, and jobs (v0.2 and later).
- Writes to the ERP (future, optional, see `PLAN.md` section 13).
- An own MCP server. The MCP surface is DeepORG.
- A fork of DeepORG. We use the upstream image at a pinned version.
- Guaranteed offline queries, and backups of commercial data.

## Overview

```mermaid
flowchart TD
    A[Authorized agents] -->|MCP over HTTP, service credential| D[DeepORG v3.23.1]
    D -->|GET /v1/accounts/slug/route, fixed service bearer| G[Gateway in Go]
    G -->|OAuth 2.0 tokens, per account| O[Olist API V3, six accounts]
    G --> P[(PostgreSQL: accounts, encrypted credentials, OAuth state)]
    D -. response cache, in memory .-> D
```

Flow of one read:

1. An agent calls an MCP tool of DeepORG. DeepORG checks the caller's role.
2. DeepORG maps the tool to an OpenAPI operation of one account source (`empresa_01`, ...).
3. DeepORG calls the Gateway route for that account, with a fixed service bearer token.
4. The Gateway resolves the slug to an account, checks the route allowlist, takes the account's budget, gets a valid access token (refreshing if needed), and calls Olist.
5. The Gateway returns the Olist response unchanged, or a typed error. It never returns a token.

Replica boundary (v0.2 and later, not built now): a Sync Engine uses the same Go client, OAuth manager and budget as the Gateway. DeepORG will get a read-only database role for the replica. Live queries stay explicit. There is no silent fallback to Olist.

## Components

### gateway (`cmd/gateway`, `internal/...`)

Responsibility: the only process that talks to Olist. It owns accounts, OAuth, token storage, refresh, the route allowlist and the per-account budget.

Public interface (internal network only):

- `GET /v1/accounts/{slug}/{route}`: allowlisted read routes, one per Olist resource, forwarded to the account's Olist host. The `{slug}` is a stable account slug (for example `empresa_01`), not a CNPJ and not a token.
- `GET /healthz` and `GET /readyz`: liveness and readiness. Readiness does not require all six accounts to be authorized.
- OAuth callback route for account consent, on its own listener (D0038). Only this listener is exposed through the ingress.
- Every proxy request needs the service bearer (D0038).

Invariants:

- Account identity is the internal `account_id` (UUID) and the unique `slug`. External IDs are never keys across accounts.
- Tokens and client secrets are stored encrypted (AEAD, per-record nonce, key ID). The key comes from a file or secret store outside the repository.
- Refresh runs at most once at a time per account. The new token pair is saved before any consumer uses it.
- Upstream hosts come from trusted configuration only. The caller never supplies a host, a URL or a credential header.
- Only `GET` is forwarded in v0.1.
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

Responsibility: durable state of the Gateway (accounts, encrypted credentials, OAuth state). Possible metadata database of DeepORG, in a separate database and role if the upstream needs one (to be verified in the spike).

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
- D0038: two listeners (internal API, OAuth callback), service bearer on the proxy, own Prometheus-format metrics.

Olist API facts with their sources: `docs/olist-api.md`.

- D0034: only the coordinator or the developer decides; sub-agents write proposals in `.agents/PROPOSALS.md`.
