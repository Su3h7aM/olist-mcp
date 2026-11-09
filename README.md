# Olist MCP

An MCP endpoint for authorized agents. It reads six independent accounts of the Olist ERP API V3 through one connection. A Go Gateway owns the OAuth tokens and the request budget per account. DeepORG exposes the MCP tools and the GraphQL schema on top of the Gateway. The Olist ERP stays the source of truth.

Status: in development. v0.1 is read-only and has no replica. See `PLAN.md` for the phases and `docs/status.md` for open items and blocked steps.

## Using it

Not yet usable. The setup steps (register the six accounts, authorize them, connect an MCP client, revoke access) are documented in the README when v0.1 acceptance is reached (P2-04).

## Building and testing

Every task is a POSIX script in `scripts/`, so you can run it directly, for example `scripts/gate`.
If you use [mise](https://mise.jdx.dev/), `mise install` fetches the pinned tools, `mise tasks` lists the tasks and `mise run <task>` runs one. _(mise is optional)_
See `TESTING.md`.

## Further reading

- `PLAN.md`: the plan, phases and backlog.
- `ARCH.md`: the architecture.
- `TESTING.md`: how the project is tested.
- `docs/status.md`: pending items and blocked steps.
- `AGENTS.md`, `.agents/work/README.md`: how work is organized.
