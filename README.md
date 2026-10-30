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

Registered in `internal/mcpserver`: `New` in `server.go` adds `olist_diagnostics`; `NewWithGateway` in `records.go` adds `list_records` and calls `addAccountToolsWithGateway` in `tools.go`. The daemon passes a non-nil gateway (`cmd/olist-mcp/app.go`), so `search_records` is registered too. There is no argument that forces a live read. `list_records` serves only `produtos`, `contatos` and `pedidos` from the replica (`internal/replicaread` knows only those three). `get_record` reads the replica for those three and calls Olist only on a miss. The other detail resources have no replica reader yet, so `get_record` gets a reader error, then fetches the record from Olist and saves it.

`account` is intersected with the token grant. When the token grants exactly one account, `account` may be omitted. Otherwise it is required.

| Tool | Arguments | Returns |
| --- | --- | --- |
| `olist_diagnostics` | none | `server`, `version`, `status`, `prototype`, `server_time`. No account data. |
| `list_accounts` | none | `accounts`: `id` and `display_name`. `display_name` is the account id. The replica has no account directory. |
| `list_records` | `account`, `resource` (`produtos`, `contatos`, `pedidos`), optional `view` (`summary` default, `full`), optional `limit` (1 to 100, default 50), optional `offset` (default 0) | `items` (`id`, `payload`, `observed_at`), `offset`, `limit`, `has_more`, `next_offset` when another page exists, `view`, `source` (`replica`), `coverage` (`status`, `last_success_at`, `complete`), and a `note` while coverage is incomplete. `total` is not set. |
| `get_record` | `account`, `resource` (the detail-endpoint names below), `id` | `id`, `payload`, `observed_at`, `source` (`replica` or `olist`). A live read may also set `replica_saved` and `replica_save_error`. |
| `search_records` | `account`, `resource` (`produtos`, `contatos`, `pedidos`), optional `view`, optional filters below, optional `limit` (1 to 25, default 10), optional `offset`, optional `newest_first`, optional `details` (default true) | One live page: `items`, `total`, `offset`, `limit`, `has_more`, `next_offset` when another page exists, `view`, `source` (`olist`), and `note` when the gateway sets one. |
| `sync_status` | `account` | For `produtos`, `contatos` and `pedidos`: `status` and `last_success_at`. The handler does not set `progress`. |

`get_record` `resource` is one of `caixa`, `categorias/todas`, `contas-pagar`, `contas-receber`, `contatos`, `crm/assuntos`, `crm/estagios`, `depositos`, `expedicao`, `extratos-bancarios`, `notas`, `orcamentos`, `pedidos`, `produtos`, `separacao`, `servicos`. There is one contacts table; contact types live in contact_types, linked by contact_type_links; the contatos resource is every contact, and the Olist GET /contatos endpoint has no type filter. `list_records` and `search_records` accept only `produtos`, `contatos` and `pedidos` (those names are the Olist path segments). For every other name in that `get_record` list, the replica reader is not built, so the tool answers from a live fetch and save rather than from a replica page.

`view` `summary` keeps a small field set. Products: `id`, `sku`, `descricao`, `gtin`, `situacao`, `unidade`, and `price` from `precos.preco`. Customers: `id`, `nome`, `cpfCnpj`, `email`, `telefone`, `situacao`. Orders: `id`, `numeroPedido`, `situacao`, `data` (or `dataCriacao`), `cliente` (`id` and `nome`), `valorTotalPedido` (or `valor`). A summary key is present only when the value is. `full` returns the stored object. Summary applies to `search_records` for those three resources; other detail resources have no summary projection.

`search_records` reads Olist, not the replica. Filters the handler accepts: `name`, `code`, `tax_id`, `email`, `number` (pedidos), `status`, `date_from`, `date_to` (pedidos, `YYYY-MM-DD`), `updated_since` (`YYYY-MM-DD HH:MM:SS`). Status values the handler allows: produtos `A`, `I`, `E`; contatos `A`, `B`, `C`, `E`, `I`, `L`, `P`; pedidos `0` through `10`. `newest_first` is sent only for `contatos` and `pedidos`. Output timestamps are RFC 3339 in `America/Sao_Paulo`.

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
