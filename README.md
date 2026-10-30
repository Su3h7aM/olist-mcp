# Olist ERP MCP

A Go MCP server for Olist ERP (Tiny API v3). It is an MCP server only: there is no command-line client. Agents connect with a URL, sign in through OAuth, and read account-scoped data from the local replica.

## What runs

```
olist-mcp -config /etc/olist-mcp/config.json
```

The binary is `cmd/olist-mcp`. Flags are `-config`, `-generate-owner-secret` and `-generate-token-key`. One always-on process serves:

| Path | Purpose |
| --- | --- |
| `/mcp` | MCP Streamable HTTP, bearer-token protected |
| `/oauth/authorize`, `/oauth/token`, `/oauth/revoke` | Authorization server for MCP clients |
| `/oauth/register` | RFC 7591 dynamic client registration (grants nothing on its own) |
| `/.well-known/oauth-protected-resource` and `/.well-known/oauth-protected-resource/mcp` | RFC 9728 protected resource metadata |
| `/.well-known/oauth-authorization-server` | RFC 8414 authorization server metadata |
| `/admin` | Owner dashboard: accounts, replica coverage, connect buttons |
| `/admin/login`, `/admin/logout` | Owner password session |
| `/admin/consent` | Approves an MCP client and the accounts it may read |
| `/admin/connect`, `/oauth/olist/callback` | One-time Olist consent per account |

## First start

Generate the two secrets. Neither belongs in the config file:

```
olist-mcp -generate-owner-secret   # password on stdout, hash on stderr
olist-mcp -generate-token-key      # 32-byte key, base64
```

Then write `config.json` (JSON, unknown fields rejected):

```json
{
  "listen": "127.0.0.1:8080",
  "public_url": "https://olist.example.com",
  "data_dir": "/var/lib/olist-mcp",
  "owner_password_hash": "$argon2id$v=19$m=65536,t=3,p=4$...",
  "token_key_file": "/run/secrets/olist-token-key",
  "sync_interval_minutes": 15,
  "accounts": [
    {
      "id": "loja-a",
      "display_name": "Loja A",
      "client_id": "…",
      "client_secret_file": "/run/secrets/loja-a-secret",
      "reads_per_minute": 30
    }
  ]
}
```

`public_url` must be an https origin with no path: it is the OAuth issuer, the token audience and the base of the Olist redirect URI. That redirect URI, `<public_url>/oauth/olist/callback`, must be registered in every Olist app.

`listen` must be loopback unless `allow_public_listen` is set. Set `trust_proxy_headers` together with `trusted_proxy_cidr` only when a proxy you control terminates TLS. `reads_per_minute` is optional and defaults to 60; it is the budget used before Olist's first quota report. `rate_limit_percent_day` defaults to 50 and `rate_limit_percent_night` defaults to 80 (see `docs/replica-design.md`). `rate_limit_percent` is accepted and ignored.

## Connecting an account

1. Open `/admin`, sign in with the owner password.
2. Press **Connect** next to an account. This starts the Olist OAuth flow.
3. Approve the application in Olist. The callback stores an encrypted token in `control.db`.

The daemon renews an Olist access token from the expiry Olist returns and persists the rotated token before using it. If renewal is rejected the account needs the owner to connect it again. The error text is `account requires reauthorization`.

## Connecting an MCP client

Point the client at `<public_url>/mcp`. It discovers the metadata, registers itself, then sends the owner to `/oauth/authorize`. The owner signs in, picks the accounts and whether the client may write, and approves. Registration alone grants nothing.

MCP access tokens are opaque, stored as hashes, and last 30 minutes. MCP client renewal tokens last 30 days, rotate on every use, and replaying one revokes the whole family.

## Tools

Reads use SQLite first and fall back to the Olist API only for missing records. `list_records` pages the replica; missing referenced records may be fetched when expansion is enabled. API responses are saved to the account's replica. A failed save does not fail a direct record read and is reported in `replica_saved`.

`account` is intersected with the token grant. When the token grants exactly one account, `account` may be omitted. Otherwise it is required.

| Tool | Arguments | Returns |
| --- | --- | --- |
| `olist_diagnostics` | none | Server diagnostics without account data. |
| `list_accounts` | none | Granted account IDs and display names. |
| `list_records` | `account`, `resource` (`produtos`, `contatos`, `pedidos`), optional `expand` (boolean, default false), `limit` (1 to 100, default 50), `offset` (default 0) | Replica page, pagination and coverage. |
| `get_record` | `account`, `resource`, `id`, optional `expand` (boolean, default false) | Record, source, and save status on an Olist fetch. |
| `sync_status` | `account` | Replica coverage for produtos, contatos and pedidos. |

With `expand=false`, the payload has the Olist response shape with foreign keys as IDs only. With `expand=true`, each foreign-key reference is resolved to the related record; a missing reference is fetched from Olist and saved first. If Olist cannot return a reference, it remains an ID and is marked unresolved. Resolved data is the current replica value, not the snapshot Olist returned when the parent was created. The server does not let callers pick fields.

`get_record` supports the configured Olist detail-endpoint resource names. `list_records` supports `produtos`, `contatos` and `pedidos`. Output timestamps are RFC 3339 in `America/Sao_Paulo`.

## Sync

`sync_interval_minutes` is how often each account is synced. Endpoint modes after the first backfill are `docs/sync-modes.md`. The day and night rate budget is `docs/replica-design.md`.

## Storage

| File under `data_dir` | Holds |
| --- | --- |
| `replica.db` | the replica (`internal/runtime`) |
| `control.db` | encrypted Olist tokens (`internal/tokenstore`) |
| `oauth.db` | authorization requests, grants, MCP renewal tokens, owner sessions |
| `clients.db` | registered OAuth clients |

Rows are keyed by account. The replica code does not merge rows across accounts.

## Development

```
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./...
```

Replica layout: `docs/replica-design.md` and `docs/replica-schema.md`. Sync modes: `docs/sync-modes.md`. `openapi.json` is the Olist API v3 specification shipped in this repository.
