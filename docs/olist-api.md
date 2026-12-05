# Olist ERP API v3: facts for this project

Facts from the official documentation, read on 2026-11-26. Each fact names its page. The documentation index is `https://api-docs.erp.olist.com/llms.txt`; every page has a Markdown version (append `.md` to the URL).

Do not add a fact here without a source. Facts that need a live test are marked "not confirmed live".

## Contract

- Canonical OpenAPI document: `https://erp.tiny.com.br/public-api/v3/swagger/swagger.json`, served by the ERP's own Swagger UI (`https://erp.tiny.com.br/public-api/v3/swagger/`) and linked from the help center. OpenAPI 3.0.0, API version 3.1, 148 paths, 232 operations (89 GET).
- SHA-256 of the files read on 2026-11-26 (they are not stored in the repository): canonical `swagger.json` `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66`, Mintlify copy `f2b33d6d6d8273bd6c30eb61865206938872fcc77fa9a06db6e07e8546f5855b`. A different hash means the contract changed: check the changelog.
- Derived copy: `https://erp.olist.com/public-api/v3/swagger/swagger-mintlify.json`, rendered at `https://api-docs.erp.olist.com/api-reference`. Same paths, operations, servers and security. It moves the inline parameters to `components/parameters` (`$ref`). The canonical file also has a non-standard `parameter` key on parameters and `x-enumDescriptions`; the catalog and label generators (D0044, `internal/labels`) must handle both forms.
- Base URL: `https://api.tiny.com.br/public-api/v3` (OpenAPI `servers`).
- Security scheme in the spec: HTTP bearer (`bearerAuth`). The token is the OAuth access token below.
- Lists return `{"itens": [...], "paginacao": {"limit", "offset", "total"}}`. Query parameters `limit` (default 100) and `offset` (default 0). The maximum `limit` is not documented.
- `GET /ordem-servico` documents `ListagemOrdemServicoResponseModel`, one record with no `itens` or `paginacao`, but the operation is a list and accepts `limit` and `offset`. The live shape is a page. The replica decoder accepts both shapes (D0069; `docs/replica-parity.md` section 5).
- In the canonical OpenAPI, `GET /pedidos`, `GET /contatos` and `GET /produtos` do not document an ID cursor or guarantee ID order. The order list exposes a customer ID in `cliente.id`. It has no customer ID or product ID query parameter. `GET /pedidos/{idPedido}` exposes product IDs in `itens[].produto.id`. The contact and product lists accept partial `nome`. The product list accepts `codigo` for product code, and returns the SKU as `sku`.
- The changelog is listed in `llms.txt` (latest entry: 3.1.20).

## Observed list order

The pilot tested the first page of up to 100 items on one account on 2026-12-05.

| Route | Result without `orderBy` |
|---|---|
| `/pedidos`, `/contatos`, `/notas`, `/caixa`, `/contas-receber`, `/contas-pagar`, `/ordem-compra` | Descending ID |
| `/produtos`, `/estoque`, `/vendedores` | Ascending ID (`idProduto` for stock) |
| `/ordem-servico` | HTTP 400 without a filter or `orderBy` |

For `/ordem-servico`, the sync sends `situacao` on every page. One sweep reads each `situacao` value of the contract.

The pilot verified that `orderBy=asc` and `orderBy=desc` sort by ID on `/contatos`, `/notas` and `/caixa`. `/pedidos`, `/contas-receber` and `/ordem-servico` also returned the requested ID order. Their results left the sort key unconfirmed because the other fields followed the same order. The replica positions suggest that `/orcamentos` sorts by date, but this is unconfirmed.

On the pilot account, a stock movement did not change `dataAlteracao` on `/estoque`. The filter followed the product change time and missed a product with newer stock movements. The stock sync uses full sweeps.

## Update filters and deleted records

The pilot checked these rules on 2026-12-05.

- The order filter `dataAtualizacao` uses `America/Sao_Paulo` time with one-second precision. It accepts `YYYY-MM-DD HH:MM:SS` or `YYYY-MM-DD`. A date alone starts at local midnight.
- Olist sets `situacao=E` when a contact or product is deleted. The default lists still include these records. Use `situacao=E` to select them. The replica keeps the status, the row and its links.
- Deleted orders disappear from the order list, as confirmed in the ERP. The pilot verified HTTP `404` for nonexistent orders. The detail response for a known deleted order remains unconfirmed. The pilot confirmed that an invoice disappeared from the list and its detail returned `404`. During sync, a full list sweep uses a detail `404` to confirm a missing order or invoice before it sets `deleted_at`.
- An invoice can carry `origem.tipo=devolucao`. The pilot found no matching order, purchase order or invoice for the checked origin ID. The ID may belong to the ERP sales returns module. This target is unconfirmed, and the pinned Swagger defines no route for it. The replica keeps the origin type and ID without a foreign key. [Olist sales returns](https://ajuda.olist.com/pedidos/devolucoes-de-vendas)

## Products and services

The pilot checked the upstream facts on 2026-12-05, on one account.

- Products and services share one Olist ID space. `/produtos` also lists services and returns them by ID. `/servicos` lists only services, but `GET /servicos/{id}` also returns an ordinary product.
- The type `S` of a product record means `Simples`. The type `S` of an item object means service, and `P` means product.
- The replica keeps products in `products` and services in `services`. A record is in one table only.
- Only the `/servicos` list and an item of type `S` make a record a service. A `/servicos/{id}` response updates a known service only.
- When a service has a product row, the replica moves it. Links change from `product_id` to `service_id`. The product collections of the row are deleted, and a product whose parent it was has no parent.
- A row that names a catalogue record has `product_id` or `service_id`, not the two. A known service gets `service_id`. If not, the item type decides, and an item without a type names a product.
- `GET /produtos/{serviceId}` reads from Olist, because the stored service document does not have the product shape. The `/produtos` list also reads from Olist for an account that has a service in the replica. `GET /servicos/{id}` reads the replica for a known service only.
- Open: the effect of `POST /servicos/{id}/transformar-produto` is unconfirmed (checked: pinned Swagger only). The replica does not move a service back to `products`.

## Catalogue and payment links

- `/formas-pagamento` and `/formas-recebimento` share the `payment_forms` table. Only the receiving list supplies the form code. Both detail routes use the same detail shape.
- The two lists do not have to contain the same forms. One sweep reads both lists, and each mirror route serves its own records in the order of its own list. A form is a miss only when the two lists omit it, and a tombstone also needs `404` from the two detail routes. The pilot on one account found the same records in the two lists. If Olist can return different lists, or grant only one of them, is unconfirmed (checked: pinned Swagger and that pilot).
- If Olist returns `403` for one list, the sweep reads the other list only, and the refused route reads from Olist. A form that one detail route refuses gets no tombstone.
- Payable `formaPagamento.id` and receiving-list `forma` use the `payment_form_codes` lookup. Each Swagger definition includes its own selection of codes. `meioPagamento.id` identifies a payment channel from `/meios-recebimento`.
- An order can use payment form ID `1`, named `Múltiplas`. The replica can keep this ID as a stub with no form code. A sweep never deletes it. The installments hold the individual form IDs.

## Replica names

Migration 082 uses `contact_id` and `ecommerce_channel_id` for the links on orders. `product_categories.parent_category_id` links to the parent category, and `product_manufacturing_items` holds the components of a manufactured product. `contact_type_memberships` links contacts to the `contact_types` catalogue. The two tables represent the membership and the contact type from `/contatos/tipos`.

Monetary fields use `amount` or an `_amount` suffix. `total_amount` holds a document total. Service orders use `listed_amount` for the value in the list and `total_amount` for the total in the detail. Purchase orders use `freight_amount` for `frete` and `sale_freight_amount` for `pvFrete`. The meaning of `pvFrete` is unconfirmed. The pinned Swagger gives its type only.

Date fields use `date` or `_date`. Timestamps use `_at`. Orders use `order_date`, and service orders use `expected_at` for the timestamp in `dataPrevista`. Portuguese field names in HTTP responses follow Olist.

Purchase order installments use `(account_id, purchase_order_id, ordinal)` as their key. `ordinal` is the zero-based position in `parcelas`. `olist_id` holds the Olist ID when it is positive. An omitted or null `parcelas` keeps the stored rows. An empty array retires them.

## Replica list publication

The HTTP mirror serves the last fresh list while a full sweep runs. The sweep
publishes its summaries and positions together. Freshness starts when a full
or incremental list observation completes. A partial read-through can add or
update items, but it does not renew freshness. A merged item keeps its position
if it has one. Each published sweep sets the learned ID order of the resource
and account from its positions: `id_asc` if each positioned item has a larger
Olist ID than the item before it, `id_desc` if each has a smaller ID, and
`unknown` in all other cases. With `id_asc`, unpositioned items follow the
positioned items in ascending ID order. With `id_desc`, they come before the
positioned items in descending ID order. With `unknown`, the list reads through
to Olist while an unpositioned item exists. A request with an explicit sort
order reads through to Olist. Two
complete full sweeps must miss an item before periodic sync marks it deleted.

## Replica sync cadence

Each synced resource has one cadence class (`internal/replica/cadence.go`). The
next list run starts one list period after the previous run completes. A
resource with an update filter runs a full sweep when its last full sweep is
older than the full period, and otherwise an incremental run. A resource with
no update filter runs a full sweep each time. The mirror serves a list, and
the dashboard shows it as current, while the last complete list observation is
not older than the fresh period. The mirror serves a detail while its last
check is not older than the list period. The fresh period is at least two list
periods, which leaves time for a run. A slow run can still make the mirror read through.

| Class | Resources | List period | Full period | Fresh period | Detail round |
|---|---|---|---|---|---|
| changes | orders, receivables, contacts, products | 15 minutes, incremental | 24 hours | 1 hour | 7 days |
| open | payables, stock items | 30 minutes, full | each run | 1 hour | 7 days |
| documents | invoices, cash entries, quotes, purchase orders, service orders, bank statements, shipments, picking orders, CRM subjects | 6 hours, full | each run | 12 hours | 14 days |
| reference | the other 21 lists, for example sellers, deposits, users, tags and price lists | 24 hours, full | each run | 48 hours | 30 days |
| walk | CRM actions, CRM annotations (one call per CRM subject) | 24 hours | each run | 48 hours | pending only |

For resources that store details, new or changed records with pending details
come first. A listed record is due for a refresh when its last check is older
than the detail round or when it has no check time. The Gateway uses the
PostgreSQL clock and selects the oldest check first. The queue share, rate
limits, retries and a backlog can increase the time between checks. A record
whose check fails waits for a retry. A check also fails when the detail cannot
replace the stored record, for example when its change time is older than the
stored time. The wait starts at 1 minute and doubles to at most 24 hours. Other
records continue. An Olist outage also delays the
whole job. [Sync logs](runbooks/gateway-compose.md#read-sync-logs)

Missing references with a detail route can load as dependencies. Other new
reference records wait for the next list run.

A walk starts only after its parent list has a complete observation. When a list changes during a full sweep, the sweep starts again after 1 minute. The wait doubles for each restart in sequence, to at most 16 minutes. A walk that waits for its parent list uses the same wait. A completed list resets the wait.

## Contas a pagar

- The canonical `GET /contas-pagar` operation documents filters for issue date and due date. It defines no filter for the last update. `ListagemContasPagarResponseModel` and `ObterContaPagarModelResponse` have no update timestamp.
- The list uses `cliente` for the contact and the detail uses `contato`. Both list and detail may include `marcadores`. The separate `GET /contas-pagar/{idContaPagar}/marcadores` operation returns an array of `ObterMarcadorResponseModel`.
- The list documents `situacao=atrasadas` and `orderBy=asc|desc`. It gives no rule for the overdue boundary or the sort key.
- Payables use the `open` class. A detail-only change appears after a detail check or a read through to Olist. The mirror reads a payable detail through to Olist if its last check is older than 30 minutes. Coverage shows the age of the last complete list and the oldest detail check separately. The separate marker route is checked on demand.

## Route allowlist of the gateway

The Gateway serves catalog `GET` operations whose `200` response has `application/json` as its only content type (88 in the reviewed contract). It also forwards all 143 `POST`, `PUT`, `PATCH`, and `DELETE` operations in the pinned contract. The dashboard shows which operations are available and why an operation is unavailable. Each grant applies to one credential, account, module and capability. New credentials have no grants.

A mirror write requires exactly one account and an `Idempotency-Key` header. Use 1 to 128 ASCII letters, digits, `-`, `.`, or `_`. Reuse the key with the same request to replay the recorded Olist response. If the outcome is uncertain, the Gateway keeps the key occupied and returns `409`. A replay does not send a second mutation to Olist.

`GET /v1/notas/{idNota}/comprovante` requires one account with invoice read access. Grant read access to the Invoices module for that account. The Gateway sends `format` and `layout` to Olist on each request and records the request in the access log. The route accepts `application/pdf`, `image/png`, and `text/html`. It applies a browser sandbox to the response. It checks the complete response before it sends the document.

The document uses the standard upstream limits. `GATEWAY_UPSTREAM_MAX_RESPONSE_BYTES` defaults to 10 MiB after decompression, and `GATEWAY_UPSTREAM_TIMEOUT` defaults to 20 seconds per attempt. `GATEWAY_REQUEST_TIMEOUT` defaults to 60 seconds for the full request, including waits and retries. Document bytes stay out of the replica. [Olist OpenAPI](https://erp.tiny.com.br/public-api/v3/swagger/swagger.json)

- A path parameter must be 1 to 20 digits. All declared path parameters are integers. The document does not declare `idItem` in `/notas/{idNota}/itens/{idItem}`, or `idProduto` in `/produtos/{idProduto}/fabricado` and `/produtos/{idProduto}/kit`; the catalog uses integer for these parameters.
- The Gateway checks query parameters against the catalog.
- Some JSON responses hold links or file content, for example `/notas/{idNota}/link` and `/notas/{idNota}/xml`. `/usuarios` lists the users of the account.

To regenerate the catalog, download the canonical document into an ignored directory and run:

```sh
OLIST_SPEC=/absolute/path/swagger.json go generate ./internal/catalog
```

Review the contract and generated diff when the SHA-256 changes. Update the hash in this page after that review. The catalog test checks that the generated hash matches this page.

## Writes through the Gateway

A mirror write sends the pinned Olist request fields and enum values without change. The contract has no operation that deletes a sales order. To cancel one, set its status.

Five writes take multipart bodies. These import bank statements, import invoice XML, or cancel an invoice from XML. Send `multipart/form-data` to the HTTP mirror.

After Olist confirms the write, the Gateway reads the affected record through the replica registry when the pinned contract identifies the record and the registry has a store for it. A failed read-back leaves the Olist response successful and a later sync can update the replica.

## Applications

Source: `documentacao/comecando/criando-um-aplicativo`, `documentacao/clientes/orientacoes`, `documentacao/parceiros/homologacao`, and the help center page "Aplicativos API V3 - Configurações e Utilização".

- Create one application in each ERP account. The application screen sets the redirect URL, shows the keys (`client_id`, `client_secret`) and selects the permissions.
- Use in the own account needs no homologation. The application stays private. Only private applications exist in API v3.
- Permissions are saved when the user logs in through the application. After a permission change, the user must log in again.
- Access follows the permissions of the ERP user who logged in.
- An ERP account can have at most 5 applications (help center).

## OAuth 2.0

Source: `documentacao/comecando/autenticacao`.

- Identity provider: Keycloak realm `tiny` (OpenID Connect).
- Authorization endpoint: `https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/auth` with `client_id`, `redirect_uri`, `scope=openid`, `response_type=code`.
- Token endpoint: `https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/token`, form-encoded.
  - Code exchange: `grant_type=authorization_code`, `client_id`, `client_secret`, `redirect_uri`, `code`.
  - Refresh: `grant_type=refresh_token`, `client_id`, `client_secret`, `refresh_token`.
- API calls: `Authorization: Bearer {access_token}`.
- Lifetimes: access token 4 hours, refresh token 1 day.
- Who can log in: since version 3.1.3 any user of the account can log in to the application, and API access follows that user's ERP permissions. New permissions need a new login (changelog 3.1.3).

### Provider metadata

The guide names a Keycloak realm. Keycloak publishes its own metadata at `https://accounts.tiny.com.br/realms/tiny/.well-known/openid-configuration` (read on 2026-11-26). These values are realm-wide. Whether an Olist application client allows each one is not confirmed live.

- PKCE: `code_challenge_methods_supported` = `plain`, `S256`.
- Token endpoint client auth: `client_secret_post` (the method in the guide), `client_secret_basic`, and others.
- Revocation endpoint: `https://accounts.tiny.com.br/realms/tiny/protocol/openid-connect/revoke`. Logout endpoint: `.../openid-connect/logout`.
- Scopes include `offline_access`. An offline token could outlive the 1-day refresh token; the guide does not mention it.
- Grant types include `client_credentials` and token exchange; the guide documents only `authorization_code` and `refresh_token`.

### Live test, first authorization (2026-11-26)

One authorized pilot account, through `gateway account authorize` and the callback of issue 0006. No token value was printed or stored outside the sealed database columns.

- The authorization code flow with `scope=openid`, `client_secret_post` and PKCE `S256` succeeded. The application client accepts PKCE.
- The redirect URL `http://127.0.0.1:8787/oauth/callback` (loopback, plain HTTP) was accepted.
- The token response holds `refresh_token`, `expires_in` (access token valid about 4 hours) and `refresh_expires_in` (1 day). This confirms the documented lifetimes.
- `GET /info` with the new access token returned `200` with `razaoSocial` and `cpfCnpj`.

Through the Gateway proxy, same day (only status, headers and response shape were read; no record was stored):

- `GET /info`, `/produtos`, `/pedidos` and `/contatos` returned `200`. Lists have `itens` and `paginacao` (`limit`, `offset`, `total`).
- Every response carries `X-RateLimit-Limit`, `X-RateLimit-Remaining` and `X-RateLimit-Reset` (seconds). The pilot account has a read limit of 60 per minute.
- The maximum `limit` is 100: `limit=101` returns `400` with `detalhes[].mensagem` "Este valor deve ser menor ou igual a 100".

Refresh, same day (forced through the Gateway with a large access margin; a local relay recorded only field names, lifetimes and whether the refresh token changed):

- `grant_type=refresh_token` returned `200` with `access_token`, `refresh_token`, `id_token`, `expires_in` (14400), `refresh_expires_in` (86400), `scope`, `session_state`, `token_type`, `not-before-policy`.
- The refresh token rotates: every refresh returns a new one. Each refresh also restarts the 1-day refresh lifetime, so a daily refresh keeps an idle account authorized (D0031).
- The granted `scope` is `openid email offline_access`, although the Gateway requests only `openid`. The refresh token is still limited to 1 day.

Still not confirmed live: token endpoint error bodies (for example `invalid_grant` for a reused refresh token), revocation, and whether an explicit `offline_access` request gives a longer-lived token. The over-limit status is confirmed (see "Request limits").

### Not in the documentation

I read every page listed in `llms.txt` (guides, changelog 3.1 to 3.1.20, API v3 reference, API v2 pages) on 2026-11-26, and searched them with Portuguese terms (renovação, expirar, ultrapassar, exceder, máximo, paginação, permissão, erro). None of them describes:

- whether a refresh returns a new refresh token (rotation),
- the error body of the token endpoint,
- the HTTP status code when the v3 request limit is exceeded (only the v2 page states it, see below),
- the maximum `limit` on list endpoints (confirmed live: 100, see above).

These need the live test (issue 0004).

## Request limits

Source: `documentacao/comecando/limites-de-consulta` and the help center page.

- Limit per minute, per account (not per application). All applications of an account share it.
- Read (`GET`) and write (`POST`, `PUT`, `DELETE`) have separate limits; read is higher. The value depends on the plan; extensions add +120 read / +80 write or +240 read / +160 write per minute.
- On 2026-12-05, the pilot observed `X-RateLimit-Limit` values of 30 and 60 reads per minute on accounts with different plans. The pilot checked read requests.
- The lowest documented plan gives 30 reads and 30 writes per minute (checked 2026-11-30). The Gateway uses this base for each request type until a successful response reports that limit. [Olist plan limits](https://ajuda.olist.com/hubs-e-plataformas-via-api/aplicativos-api-v3-configuracoes-e-utilizacao#limites-disponveis-6)
- Response headers: `X-RateLimit-Limit` (limit per minute), `X-RateLimit-Remaining` (left in the current minute), `X-RateLimit-Reset` (seconds until reset).
- Over the limit, "the call returns an error". The documentation gives no status code, and the OpenAPI lists no `429`.
- Confirmed live (2026-11-26, pilot account, burst of 96 direct requests from 8 parallel clients):
  - Over the limit, the response is `429` with an empty body and no `Retry-After`. It has `X-RateLimit-Remaining: 0` and `X-RateLimit-Reset` (seconds).
  - A second, short limit exists that the documentation does not name: `429` with `X-RateLimit-Limit: 4`, `X-RateLimit-Remaining: 0` and `X-RateLimit-Reset: 1`. About 4 requests per second (or 4 in flight). Successful responses always report the per-minute limit (`60` for the pilot account).
  - Requests refused with `429` also use the per-minute quota: 12 successes and the refused requests brought `Remaining` from 59 to 0.
  - Through the Gateway with its default budget (30 per minute, burst 3, 2 in flight), 40 requests from 8 parallel clients took 75 s, and Olist returned no `429`.
- API error body (OpenAPI `ErrorDTO`): `{"mensagem": string, "detalhes": [{"campo", "mensagem"}]}`. The `401`, `403` and `503` responses have no schema in the spec.

### API v2 page (different API, for comparison only)

`api-v2/limites` documents the older API v2 (fixed token, host `api.tiny.com.br/api2`). It says: over the limit the response is HTTP `429`; the plan limit is in the header `x-limit-api`; at most 100 records per query; concurrent requests are limited to 1/4 of the per-minute limit. The v3 pages do not repeat these rules. Treat them as a likely hint for v3, not as a v3 fact, until the live test confirms them.

## Webhooks (not used in v0.1)

Source: `documentacao/webhooks/webhooks`.

- Needs the "Webhooks" app, available on some plans. Configured per account, not per application.
- Events: sales orders created or changed, orders shipped, stock entries, authorized invoices.
- Delivery is confirmed by HTTP 200. Up to 10 attempts, delay grows by 5 minutes per attempt.
