# 0001: P0-01 Repository, Go toolchain, gate and documentation

- status: done
- agent: -
- branch: issue/0001-repository-setup
- depends-on: -
- touches: AGENTS.md, ARCH.md, TESTING.md, README.md, PLAN.md, go.mod, cmd/, scripts/, .mise/, .refs/REFERENCES.md, .gitignore, .agents/, docs/status.md
- docs: AGENTS.md, ARCH.md, TESTING.md, README.md
- decision-ids: D0001-D0010

## Goal
Close the repository setup for the Olist MCP project. Pin the toolchain, make the gate run, and adapt the guidance files. See `PLAN.md` section 14, P0-01.

## Acceptance criteria
- [x] `AGENTS.md`, `ARCH.md`, `TESTING.md`, `README.md` describe this project, not a template.
- [x] `.mise/config.toml` pins Go. `mise run gate` passes.
- [x] `scripts/gate` runs lint, tests and build, and fails on a finding.
- [x] `.refs/REFERENCES.md` pins DeepORG `v3.23.1` at a full commit.
- [x] `PLAN.md` is in the repository. Decisions are in `.agents/DECISIONS.md`.
- [x] `.gitignore` excludes build output, local secrets and `.env` files.

## Notes
Compose files are not part of this issue. They come with the DeepORG spike (0002), where the services are verified.

## Log
- 2026-11-26: Read `PLAN.md`, the repository guidance and the existing history. `main` had one setup commit. A `prototype` bookmark holds earlier work (D0004).
- 2026-11-26: Read DeepORG docs and source at `v3.23.1` (D0002, D0011, D0021).
- 2026-11-26: Adapted guidance, added `go.mod`, `cmd/gateway` (version flag and tests), scripts, and pins. Gate passed directly and through `mise`.
- 2026-11-26: The advisor tool was unavailable (rate limit) during planning. Plan was checked against sources instead.

## Follow-ups
- Confirm the module path `github.com/Su3h7aM/olist-mcp` (D0001).
- Confirm what to do with the `prototype` bookmark (D0004).

## Result
Setup closed. Go 1.27.4 is pinned in `.mise/config.toml`. `scripts/gate` runs `gofmt` check, `go vet`, `go test -race` and `go build`. Guidance files describe v0.1. DeepORG source is at `.refs/deeporg` (read-only).
