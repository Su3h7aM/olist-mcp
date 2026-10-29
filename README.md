# Olist ERP MCP

A Go MCP server for Olist ERP (Tiny API v3) with a local mirror per account. It is an MCP server only: there is no command-line client. Agents connect with a URL, sign in through OAuth, and read account-scoped data from the mirror.

## What runs

```
olist-mcp -config /etc/olist-mcp/config.json
```

One always-on daemon serves:

| Path | Purpose |
| --- | --- |
| `/mcp` | MCP Streamable HTTP, bearer-token protected |
| `/oauth/authorize`, `/oauth/token`, `/oauth/revoke` | Authorization server for MCP clients |
| `/oauth/register` | RFC 7591 dynamic client registration (grants nothing on its own) |
| `/.well-known/oauth-protected-resource[/mcp]` | RFC 9728 protected resource metadata |
| `/.well-known/oauth-authorization-server` | RFC 8414 authorization server metadata |
| `/admin` | Owner dashboard: accounts, mirror coverage, connect buttons |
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

`listen` must be loopback unless `allow_public_listen` is set, because TLS is expected from a proxy in front. Set `trust_proxy_headers` with `trusted_proxy_cidr` only when a proxy you control terminates TLS.

## Connecting an account

1. Open `/admin`, sign in with the owner password.
2. Press **Connect** next to an account. This starts the Olist OAuth flow.
3. Approve the application in Olist. The callback stores an encrypted token.

Access tokens last 4 hours and refresh tokens 1 day. The daemon refreshes proactively and persists the rotated token before using it. If refresh is rejected the account needs the owner to connect it again; sync reports `account requires reauthorization` and pauses for that account only.

## Connecting an MCP client

Point the client at `<public_url>/mcp`. It discovers the metadata, registers itself, then sends the owner to `/oauth/authorize`. The owner signs in, picks the accounts and whether the client may write, and approves. Registration alone grants nothing: the client is approved by that consent, and the tokens carry only the approved accounts.

Tokens are opaque and stored as hashes. Access tokens last 30 minutes; refresh tokens rotate on every use and replaying one revokes the whole family.

## Tools

| Tool | Arguments | Returns |
| --- | --- | --- |
| `list_records` | `account`, `resource`, optional `limit` (1 to 100, default 50), optional `offset` (default 0) | one page of mirrored records |
| `get_record` | `account`, `resource`, `id` | one record with its `observed_at` |
| `sync_status` | `account` | per-resource coverage: status, class, last success, cursor |
| `olist_diagnostics` | none | server version and prototype flag; no account data |

`resource` is one of `produtos`, `contatos`, `pedidos`. The `account` argument is always intersected with the token's grant, so a client cannot read an account the owner did not approve.

## Sync

The first pass for each resource copies everything: one list request per hundred records, then one detail request per record, all within the account's read budget (`reads_per_minute`). A large catalogue therefore takes a while to backfill, and a failed backfill starts over. `reads_per_minute` is your own cap, not Olist's: the real quota depends on your Olist plan, is shared with every other app on the account, and is reported in each response's `X-RateLimit-Limit` header. Raise the setting if your plan allows more. If Olist answers 429 anyway, a read waits for the time it names (`Retry-After` or `X-RateLimit-Reset`, at most two minutes) and retries up to three times before the pass fails.

After that, a pass asks Olist only for records changed since the previous pass began, minus one hour of overlap, using the documented `dataAlteracao` (produtos) and `dataAtualizacao` (contatos, pedidos) filters. The time is sent in São Paulo local time. A full pass runs again once a day, because a change filter cannot report deletions and trusts Olist's own timestamps; until then a record deleted in Olist stays in the mirror. The pass start times live in the coverage `cursor`.

Limitation: how Olist compares the filter value (at or after, versus the exact day) is not stated in its documentation and has not been checked against the live API. The daily full pass bounds the damage if it is stricter than assumed.

## Storage

| File | Holds |
| --- | --- |
| `data_dir/olist.db` | the mirror: records keyed by account and remote ID, plus sync coverage |
| `data_dir/control.db` | encrypted Olist tokens |
| `data_dir/oauth.db` | OAuth authorization requests, grants, refresh tokens, owner sessions |
| `data_dir/clients.db` | registered OAuth clients |

Mirror rows are never merged across accounts. Identity keys are a projection, and ambiguous keys are flagged rather than merged.

## Development

```
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./...
python3 -m unittest discover -s tests -v   # migration checks
```

The design documents are `ARCHITECTURE-v2.1-reconciled.md`, `ARCHITECTURE-v2.3-multiaccount-schema.md` and `DESIGN-client-oauth.md`. `openapi.json` is the Olist API v3 specification.
