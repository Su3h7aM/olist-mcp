# Olist MCP

A Go Gateway for six independent accounts of the Olist ERP API V3. It owns the OAuth tokens and the request budget per account, keeps a relational replica of the data in PostgreSQL, and serves it through an HTTP API that mirrors the official Olist API and through an MCP server for AI agents. The Olist ERP stays the source of truth. See `ARCH.md`.

Status: in development. v0.1 is read-only and has no replica. See `PLAN.md` for the phases and `docs/status.md` for open items and blocked steps.

## Using it

### Gateway dashboard

1. Set `GATEWAY_PUBLIC_URL` to the HTTPS URL of the web listener. Publish that loopback listener through Cloudflare Tunnel. Register `<GATEWAY_PUBLIC_URL>/oauth/callback` with Olist.
2. Start `gateway serve`. This applies the database migrations.
3. Run `gateway user create operator < /path/to/protected/password-file`. The file is outside this repository. Use at least 15 characters.
4. Open the web URL and sign in. Add an account with its slug, name, OAuth client ID and OAuth client secret. Open **Manage** for the account and select **Authorize**. After Olist returns the result, select **Return to accounts**.
5. Check the account status and token expiry on the **Accounts** page. Use **Manage** to rename, reauthorize or disable an account.

Use `gateway user reset-password operator < /path/to/protected/password-file` to set a new password and end the user's existing sessions. For local development, the loopback HTTP URL works without TLS.

Run `scripts/dashboard-demo` with Podman or Docker to review the dashboard locally. The script starts a temporary PostgreSQL container and a fake Olist server, then prints the URL and test login. Press Ctrl+C to stop the demo and remove its database. To add an account in the demo, use a fake client ID and the client secret `local-demo-client`.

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
