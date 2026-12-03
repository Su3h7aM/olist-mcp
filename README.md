# Olist MCP

A Go Gateway for six independent accounts of the Olist ERP API V3. It owns the OAuth tokens and the request budget per account, keeps a relational replica of the data in PostgreSQL, and serves it through an HTTP API that mirrors the official Olist API and through an MCP server for AI agents. The Olist ERP stays the source of truth. See `ARCH.md`.

Status: in development. The replica covers orders and stores the customers and products that orders reference. See `PLAN.md` for the phases and `docs/status.md` for open items.

## Using it

### Gateway API listener

Send a Gateway bearer credential in the `Authorization` header. For example, use `GET /v1/pedidos?contas=a,b&limit=20&offset=0` to list orders from accounts `a` and `b`. Omit `contas` to use all accounts granted to the credential. Every selected account must grant the operation. An unknown or ungranted account gives the same `404` response. Detail and write routes require one account. For example, use `GET /v1/pedidos/123?contas=a` for order `123` in account `a`. Live writes are planned for a later phase.

Lists use the Olist response format and add `conta` to each item. The Gateway adds the same field to a detail record. The Gateway combines lists in slug order and keeps the Olist order within each account. `limit`, `offset` and `paginacao.total` apply to the combined list. Each combined page costs one Olist call per selected account before retries, even if an earlier account fills the page. If any account fails or returns an incomplete page, the Gateway returns an error for the whole request.

A grant can fix an official query parameter for one account and operation. The Gateway refuses a request that supplies that parameter. A fixed `limit` or `offset` limits that account's contribution to a combined list.

### Agent MCP

Connect a Streamable HTTP client to `/mcp` on the API listener. Send a Gateway bearer credential in `Authorization` on each request. This endpoint uses JSON POST requests and does not issue session IDs. For a public API listener behind Cloudflare Tunnel, set `GATEWAY_MCP_ORIGIN` to its HTTPS origin and preserve that host in the request to the Gateway. For example, use `https://api.example.test` as the origin and `https://api.example.test/mcp` as the client endpoint. The Gateway accepts loopback hosts for local clients and checks any `Origin` header against the corresponding origin.

`tools/list` returns one page. The compact `read` schema lists the root entities available to the credential and shows the common argument shapes. Call `describe` with `{"entity":"orders"}` for the full schema, including fields, filters and relations. For example, call `read` with `{"entity":"orders","accounts":["a"],"fields":["id","status"],"limit":10}`. For one record, specify one account and an `id`. For totals, use `count` or `sum`, with optional `group_by`. Fixed filters apply to the selected accounts. The Gateway refuses a filter override or a grant it cannot apply to the query.

Each row has an `account` and a `data` object. If the result has a `cursor`, send it with the same query to get the next page. If a list cannot be answered in full, the result gives `data_not_ready`, a `retry_after` delay in seconds, and a way to narrow the request.

Use `include` for related records. For example, `{"entity":"orders","fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limit":3}],"limit":1}` requests order items with each order. If a request returns `invalid_arguments`, use the entity and argument path in the message to find the argument to change. For example, `include[0].fields[1]` points to the second field of the first include. The message lists allowed values for short lists. Call `describe` for the entity to see all available choices.

Write tools cover orders and sales quotes (`orçamentos`). Each call requires one granted `account` and an `idempotency_key` of 1 to 128 ASCII letters, digits, hyphens, periods or underscores. Call `describe` with `{"tool":"create_quote"}` or another listed write tool name for its full input schema. Supply `id` for an existing record and `body` with the Olist fields when the schema requires it. For example, `create_quote` takes an Olist quote object as its `body`. Delete tools have the destructive annotation so the host can ask for confirmation.

Generate one key per intended write. Reuse the same key and arguments if you retry. The Gateway sends the write to Olist and records the result in the same log as the HTTP mirror. A different request on the same key returns `idempotency_conflict`. If the result is `write_uncertain`, check Olist before starting a new write. The recorded key cannot send a second request. The result gives the account, Olist status on a completed write and response body when it fits. An order write uses the same replica refresh as the mirror.

Read pages default to 10 root rows and allow up to 25. Each call can select up to 10 accounts. The combined budget of 100 rows includes related rows and pagination lookahead. An MCP POST has a 16 KiB limit. A write tool can also carry up to 2 MiB in its JSON `body` argument. Oversize requests receive HTTP 413. The tool result has a 128 KiB limit, including the text fallback.

### Gateway dashboard

1. Set `GATEWAY_PUBLIC_URL` to the HTTPS URL of the web listener. Publish that loopback listener through Cloudflare Tunnel. Register `<GATEWAY_PUBLIC_URL>/oauth/callback` with Olist.
2. Start `gateway serve`. This applies the database migrations.
3. Run `gateway user create operator < /path/to/protected/password-file`. The file is outside this repository. Use at least 15 characters.
4. Open the web URL and sign in. Add an account with its slug, name, OAuth client ID and OAuth client secret. Select the account in the list and select **Authorize in Olist**. After Olist returns the result, the dashboard shows the account again. The Gateway does not check which Olist company signed in, so sign in to Olist with a login of the company of this account.
5. Check the account status on the **Accounts** page. Select an account to see its token expiry, or to rename, reauthorize or disable it. A selected row of any list opens in a dialog over the list. The dialog has its own address.
6. Open **Credentials** and add a credential for each client. The dashboard shows its token once. A new credential has no grants. Open it, select **Add access**, then select the accounts and operations. The **Read** zone has one row for each Olist resource, and **Change data** holds the writes and deletes. **All reads**, **All writes** and **All deletes** select one level only, and **Copy access from** loads the access of another account. A new Olist operation is never granted by itself. The dashboard asks you to confirm a save that adds a write or a delete, changes a fixed filter, replaces access that the editor did not load, or removes a grant that no longer works. You can grant reads that return JSON and writes under `/pedidos` and `/orcamentos`. For an official query parameter, you can set a fixed filter. In the dialog of the credential, set an optional request rate per account, edit or remove the access to an account, or revoke the credential. A revoked credential cannot be restored.
7. Use **Access log** to search requests by credential, account, operation, status and period (times are UTC), open one request, or start the live view. A change of a filter applies at once; **Clear filters** sets every filter to its default. Older requests load as you scroll to the end of the list. The live view does not keep your session open: it ends when the session expires. **Usage** counts requests, errors and 429 answers per credential and account. **Audit** lists the administrative actions with their user, time and target. The log keeps rows for `GATEWAY_ACCESS_LOG_RETENTION` (default 90 days).
8. Open **Sync** to see one line for each account: its status (**Current**, **Loading**, **Needs attention**, **Not started**, or the account status), one fact, and the age of its data. A loading account shows its progress and, when the recent rate gives one, the time left. Select an account to see each resource (orders, receivables, contacts, products, payables): its state (**Not started**, **Incomplete**, **Current**, or **Behind**: a lag over twice the sync interval, 30 minutes), the records in the replica, the total that Olist reports, the stage and progress of the initial load (list, then details), and the last sync. The detail also shows the failed attempts since the last complete sync, and why the sync waits, with the next action. Reload the page to update it.

Use `gateway user reset-password operator < /path/to/protected/password-file` to set a new password and end the user's existing sessions. For local development, the loopback HTTP URL works without TLS.

Run `scripts/dashboard-demo` with Podman or Docker to review the dashboard locally. The script starts a temporary PostgreSQL container (`olist-dashboard-demo-postgres-<port>`) and a fake Olist server, seeds accounts, sync states, credentials and requests, sends a demo request every few seconds, and prints the URL and test login. Sign in with username `admin` and password `admin`. Press Ctrl+C to stop the demo and remove its database. To add an account in the demo, use a fake client ID and the client secret `local-demo-client`.

## Building and testing

Every task is a POSIX script in `scripts/`, so you can run it directly, for example `scripts/gate`.
If you use [mise](https://mise.jdx.dev/), `mise install` fetches the pinned tools, `mise tasks` lists the tasks and `mise run <task>` runs one. _(mise is optional)_
See `TESTING.md`.

## Further reading

- [MCP guide](docs/mcp.md) for tool discovery, reads and writes.
- `PLAN.md`: the plan, phases and backlog.
- `ARCH.md`: the architecture.
- `TESTING.md`: how the project is tested.
- `docs/status.md`: pending items and blocked steps.
- `AGENTS.md`, `.agents/work/README.md`: how work is organized.
