# 0005: P1-01 Config, migrations and account storage

- status: open
- agent: -
- branch: issue/0005-config-storage
- depends-on: 0001
- touches: internal/config, internal/accounts, internal/storage, migrations/, cmd/gateway
- docs: ARCH.md, README.md
- decision-ids: D0041-D0050

## Goal
Configuration loading, PostgreSQL migrations for accounts, OAuth state and encrypted credentials, and account registration. See `PLAN.md` section 6.1.

## Acceptance criteria
- [ ] Migrations for `accounts`, `oauth_credentials`, `oauth_states` (names may change; record in ADR).
- [ ] Encryption with AEAD (AES-GCM), unique nonce, key ID, documented rotation. Keys are read from a file outside the repository.
- [ ] Slug and `account_id` are unique. Two accounts with the same external ID coexist.
- [ ] Registration by CLI. No admin HTTP endpoint.
- [ ] Unit tests use a fake PostgreSQL or an integration test skipped unless `GATEWAY_TEST_DSN` is set.

## Notes
Storage choice (`pgx`, migration tool) is a dependency decision. Record it in `.agents/DECISIONS.md` before adding it.

## Log
- Not started.

## Follow-ups
- none

## Result
