# Run the Gateway with Compose

Run the commands from the repository root. The examples use `podman compose` with a Compose provider. For Docker, set `CONTAINER_ENGINE=docker` and use `docker compose`.

## Prepare the host

1. Make a directory outside the checkout for deployment secrets. Set `GATEWAY_SECRET_DIR` to its absolute path. Keep the directory accessible only to the deployment operator and restrict access to the files. Create these files without putting their contents in the shell history or in a Compose environment file.

   | File | Contents |
   | --- | --- |
   | `postgres-password` | The password for the `postgres` database user. PostgreSQL reads it when it first initializes the volume. |
   | `database-url` | A PostgreSQL URL for user `postgres`, host `postgres`, port `5432`, and database `gateway`. URL-encode the password. Use `sslmode=disable` for this same-host private bridge. |
   | `encryption-keys` | A comma-separated list of `id:base64key` entries. Use 32 random bytes per key. Put the active key first and keep the recovery copy separate from the database backup. |

   The Gateway runs as UID and GID `10001` in the container. Make the `database-url` and `encryption-keys` files readable by that identity in the container. Compose providers that use bind mounts keep the host file permissions. For rootless Podman, use `podman unshare` to check the mapped ownership. PostgreSQL starts as container root and reads `postgres-password` during initialization.
2. Set `GATEWAY_PUBLIC_URL` to the dashboard HTTPS origin and `GATEWAY_MCP_ORIGIN` to the API HTTPS origin. Register `<GATEWAY_PUBLIC_URL>/oauth/callback` with Olist. Use `GATEWAY_API_PORT` and `GATEWAY_WEB_PORT` to change the host ports from `8080` and `8787` if necessary.
3. Configure Cloudflare Tunnel on the host, outside the Compose project. Route the API hostname to `http://127.0.0.1:8080` and preserve the API hostname in the `Host` header. Route the dashboard hostname to `http://127.0.0.1:8787`. Use the corresponding host ports if you changed them. The Compose port bindings accept host connections on loopback only. The Gateway binds inside its container so the bridge can deliver both published ports. The bridge allows outgoing connections for Olist and off-host backups. PostgreSQL has no published port.
4. For backup and recovery, follow the [PostgreSQL backup runbook](postgres-backup.md) before starting the Gateway. Use the same Compose file list for all lifecycle commands when the backup fragment is active.

## Start and check the services

```sh
timeout 12m podman compose up -d --build
curl --fail --max-time 5 http://127.0.0.1:8080/healthz
curl --fail --max-time 5 http://127.0.0.1:8080/readyz
timeout 30s podman compose ps
```

The Gateway applies database migrations at startup. `/healthz` checks that the Gateway responds, and `/readyz` also checks PostgreSQL. After both probes pass, start sending traffic through the tunnel. To stop the stack and keep its PostgreSQL data volume, run `timeout 205s podman compose stop`.

## Set an account's Olist budget

Open the account in the dashboard and set its read and write shares. Each share starts at 50%. The Gateway applies changes when you save. The Audit page records the change. The Usage page shows upstream attempts by account in the last minute.

`GATEWAY_BUDGET_PER_MINUTE` and `GATEWAY_BUDGET_WRITE_PER_MINUTE` set the global ceilings, with defaults of 30 and 20. Until the first successful Olist response with a limit header, the Gateway applies the share to the configured ceiling. It then applies the share to the reported limit, subject to the ceiling and the reserve for other applications. If the remaining quota reaches `GATEWAY_BUDGET_RESERVE`, the Gateway waits for the reset.

Use values from 2 to 4 for `GATEWAY_BUDGET_BURST` and `GATEWAY_BUDGET_MAX_CONCURRENT`. Background sync leaves one read token and one slot for clients. Remove `GATEWAY_BUDGET_SYNC_PERCENT` from deployments. The Gateway no longer reads it because sync uses the capacity that clients leave.

## Test a local stack with fictional data

To test PostgreSQL backup and recovery with a local S3 store, follow the [backup example](postgres-backup.md#try-the-local-s3-example).

Use a host with Podman and a Compose provider or Docker Compose, plus `curl` and `openssl`. Run `timeout 18m mise run gateway-smoke`. The script creates a separate Compose project and temporary secret files under `.agents/scratch/0041/`. It uses the base Compose file and publishes `19441` and `19442` on loopback. Use `SMOKE_API_PORT` and `SMOKE_WEB_PORT` if these ports are in use.

The script checks that the Gateway runs as UID `10001`, the healthcheck passes, `/healthz` and `/readyz` return success, the dashboard login is reachable and PostgreSQL publishes no port. It checks the service exit codes after `compose stop` and removes the test containers, network, volume and temporary secret files. It needs no tunnel or Olist account.

Podman keeps the image healthcheck for standalone builds when you build with `podman build --format docker -f Containerfile .`. Compose sets the healthcheck on the service for both image formats.

## References

- [Docker Compose network isolation](https://docs.docker.com/compose/how-tos/networking/) and [Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/).
- [Cloudflare Tunnel ingress configuration](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/do-more-with-tunnels/local-management/configuration-file/).
- [Docker Official Images for Go](https://hub.docker.com/_/golang), [Alpine](https://hub.docker.com/_/alpine) and [PostgreSQL](https://hub.docker.com/_/postgres).
