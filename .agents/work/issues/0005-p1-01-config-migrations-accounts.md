# 0005: P1-01 Config, migrations and account storage

- status: open
- agent: terra
- branch: issue/0005-config-storage
- depends-on: 0001
- touches: internal/config, internal/accounts, internal/storage, internal/keyring, cmd/gateway, go.mod, go.sum
- docs: ARCH.md, README.md

## Goal
Configuration loading, PostgreSQL migrations for accounts, OAuth state and encrypted credentials, and account registration. See `PLAN.md` section 6.1.

## Acceptance criteria
- [ ] Migrations for accounts, client credentials, OAuth tokens and OAuth authorization state (table names are yours; list them in `## Result`, the coordinator records them).
- [ ] Encryption with AEAD (AES-GCM), unique nonce, key ID, documented rotation. Keys are read from a file outside the repository.
- [ ] Slug and `account_id` are unique. Two accounts with the same external ID coexist.
- [ ] Registration by CLI. No admin HTTP endpoint.
- [ ] Unit tests use a fake PostgreSQL or an integration test skipped unless `GATEWAY_TEST_DSN` is set.

## Notes
Dependencies are decided: D0035 (`pgx/v5` with `pgxpool`, embedded SQL migrations with an own runner in `internal/storage`, no Goose). Add no other module.

Design guidance from the coordinator (ARCH.md invariants apply):

- `internal/keyring`: AES-256-GCM seal/open with a key ID stored next to each ciphertext, a random 96-bit nonce per seal, and associated data that binds the ciphertext to its row and column (for example `account_id` + field name), so a ciphertext copied to another account or field fails to open. A keyring holds one active key for sealing and older keys for opening (this is the rotation path; document the rotation steps in the package doc). Keys come from a file outside the repository (path from config). No key material in errors or logs.
- `internal/config`: process configuration from environment variables; secrets only by file path (`..._FILE`). Olist endpoint defaults are the documented values in `docs/olist-api.md` (D0031), overridable. Validate at load; fail fast with clear errors.
- `internal/accounts`: the account domain type (UUID `account_id`, unique `slug` matching `^[a-z0-9_]{1,40}$`, name, status). Status values: `pending_authorization`, `active`, `reauthorization_required`, `disabled`. No Olist external IDs as keys.
- `internal/storage`: pgx repository for accounts, sealed client secret, and the token/state tables that 0006 and 0007 will use (create the tables now; 0006 writes the code that fills them). Token rows carry a version number for optimistic checks in 0007. UUIDs from `gen_random_uuid()`. Migrations embedded, forward only, advisory lock.
- `cmd/gateway`: subcommands `migrate`, `account add` (client secret read from a file or stdin, never a flag value), `account list`, `account disable`. Keep `main.go` thin: wiring only.
- Tests: unit tests for keyring, config and slug validation without a database. Storage tests run against PostgreSQL only when `GATEWAY_TEST_DSN` is set and skip with a message otherwise. To run them locally, start a throwaway container with a timeout, for example `timeout 600 docker run --rm -d --name pg-0005 -e POSTGRES_PASSWORD=test -p 127.0.0.1:55432:5432 postgres:18-alpine`, and stop it when done. Put logs in `.agents/scratch/0005/`.
- If the design needs something not covered here or in ARCH.md, write a proposal (AGENTS.md workflow step 4).

## Log
- Not started.

## Follow-ups
- none

## Result
