# 0002: P0-02 Mock Olist and DeepORG spike

- status: open
- agent: -
- branch: issue/0002-deeporg-spike
- depends-on: 0001
- touches: deeporg/, tests/mockolist/, docs/spike.md, compose.yaml, .refs/REFERENCES.md
- docs: docs/spike.md, ARCH.md, TESTING.md
- decision-ids: D0011-D0020

## Goal
Run DeepORG v3.23.1 against a fake Olist API with two accounts that share IDs and return different data. Confirm which parts of the configuration work. See `PLAN.md` sections 5 and 14 (P0-02).

## Acceptance criteria
- [ ] Fake Olist server (Go, `httptest`-style) with two accounts, same IDs, different responses. Fixtures are fictional.
- [ ] DeepORG runs from the pinned image or the pinned release binary. The image tag or digest is recorded.
- [ ] Confirm: whether an API-only `sources:` config starts without a database; spec import; root names; GET list and detail; parameters; envelope; pagination; MCP tools.
- [ ] A read through MCP returns data from the right account, using the same fake server.
- [ ] Operations skipped at import are listed.
- [ ] `docs/spike.md` lists commands, versions and limits. Every claim cites the doc or source line.

## Notes
- Service credential: DeepORG calls the Gateway with a static bearer (D0011). For the spike, the fake server checks that bearer.
- The DeepORG spike needs a container runtime or the release binary. Local `docker` is Podman; check `compose` support before writing `compose.yaml`.
- Olist OpenAPI spec: not found yet. If none is found, write a minimal spec from official Olist docs only (see `docs/status.md`).

## Log
- Not started.

## Follow-ups
- Decide the service credential rotation procedure.

## Result
