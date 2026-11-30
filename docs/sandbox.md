# Pilot sandbox

Use the sandbox to run MCP reads and writes on a private copy of the pilot replica. The sandbox needs Podman, `ss` from iproute2, access to the local pilot database container, and the pinned Olist `swagger.json` under `.refs/olist-api-v3/`. Set `OLIST_SPEC` to use another local copy of the same file.

```sh
mise run sandbox-up
mise run sandbox-check
mise run sandbox-reset
mise run sandbox-down
```

`mise run sandbox-up` takes a read-only dump and restores it in a new database. It builds the Gateway and fake Olist from the current workspace. By default it selects the first active account by slug. Set `SANDBOX_ACCOUNT` to select a different account from the copy. One credential receives each module capability that the current Gateway serves for that account.

| Service | Default host URL | Port setting |
| --- | --- | --- |
| MCP | `http://127.0.0.1:18090/mcp` | `SANDBOX_API_PORT` |
| Gateway dashboard | `http://127.0.0.1:18787/` | `SANDBOX_WEB_PORT` |
| Fake Olist | `http://127.0.0.1:18788/public-api/v3` | `SANDBOX_FAKE_PORT` |

Read the MCP bearer token from `.agents/scratch/sandbox/token`. Keep the file private. The dump, seed, keyring, and token remain in the same ignored directory. The sandbox uses a fresh keyring and replaces the selected account's OAuth credentials. It disables the other accounts and revokes copied Gateway credentials. The services share an internal Podman network. The start script accepts only the two fixed loopback URLs for its Olist API and OAuth token endpoint. The host can reach the three published listeners on loopback.

The sandbox clears the selected account's copied request budget overrides. The Gateway uses its full share of the fake's reported limit of 240 reads and 240 writes per minute. The Gateway still applies its short request limit and handles injected `429` responses.

`sandbox-reset` restores the original dump. It generates a new credential and removes writes made in the sandbox. `sandbox-down` removes the pod, network, and local state. The pod name is shared by workspaces. Use the workspace that started the sandbox to reset it or take it down.

`sandbox-check` lists the available tools and uses `describe` to get the schema for each read entity and write tool. See [MCP tool discovery](mcp.md). It reads one record per entity with a seeded ID or requests one list page. It sends a fictional request to each available write, reads the affected entity through MCP when possible, and checks the replica snapshot. A `fail` result names the stage that failed, including an absent tool. An `ok (transport only: …)` result means the contract gives no way to identify the affected record. For those writes, the checker verifies one successful upstream call and repeats the same MCP call and idempotency key to verify that the Gateway returns the saved result. For service-order stock posting, a second row checks the fake stock balance for a part supplied in the fictional service order. Use `sandbox-reset` before a new full run.

The fake serves list pages and known records from the replica seed. For a stock position with only a list or a detail observation, it uses that observation to supply both response shapes. It applies filters when the seed includes the required field. It returns `404` for unavailable individual records and serves fictional PDF, HTML, or PNG invoice proofs for known invoice IDs. For known invoice and shipping records, the fake returns fictional invoice XML, invoice links, and shipping label URLs. The example URLs use `example.invalid`. The fake records the operation and HTTP status for each call at `GET /_sandbox/calls`. To make a route return `429` for the next two calls, specify its catalog operation ID.

```sh
curl --noproxy '*' --fail --silent --max-time 5 \
  --json '{"operation":"ListarPedidosAction","count":2}' \
  http://127.0.0.1:18788/_sandbox/rate-limit
```
