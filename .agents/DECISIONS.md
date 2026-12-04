# Decisions

Decisions made during implementation. Append only: never rewrite or reorder an entry. To change a decision, add a new entry that supersedes it and cite the old ID.

Every entry also gets a line in `DECISIONS-INDEX.md`, grouped by category, so readers can find a decision without reading this whole file. The index has the rules.

Only the coordinator writes entries. Sub-agents propose decisions in `PROPOSALS.md` (see `AGENTS.md`). IDs are sequential; entries before D0034 used per-issue ranges, so those numbers have gaps.

## Format

```markdown
### D0001: Short title

- Date: YYYY-MM-DD
- Issue: NNNN
- Category: the heading used in `DECISIONS-INDEX.md`
- Status: accepted | superseded by D0003

**Context.** The problem and the constraints.

**Decision.** What we chose.

**Consequences.** What gets easier, what gets harder, what to watch.
```

## Log

### D0001: Go toolchain, module and checks

- Date: 2026-11-26
- Issue: 0001
- Category: Build and tooling
- Status: accepted

**Context.** The Gateway is written in Go. The repository had no toolchain pin and no code. `PLAN.md` asks for pinned versions and a clean gate.

**Decision.** Pin `go = "1.27.4"` in `.mise/config.toml`. The module path is `github.com/Su3h7aM/olist-mcp`, taken from the LICENSE holder and the Git user; change it if the repository moves. The lint step is `gofmt -l` plus `go vet`, with any finding treated as failure. No third-party linter is added yet. The gateway uses the standard library until a dependency saves real work (recorded here when added).

**Consequences.** Lint is strict but small. A staticcheck or golangci-lint step needs its own decision and pin. `scripts/*` run with `go` from `PATH` or from mise.

### D0003: Decisions and status live in .agents/ and docs/status.md

- Date: 2026-11-26
- Issue: 0001
- Category: Process
- Status: accepted

**Context.** `PLAN.md` section 1 asks for decisions in `docs/adr/` and status in `docs/status.md`. This repository already has `.agents/DECISIONS.md` and `.agents/work/`, and `PLAN.md` also says to preserve conventions already adopted.

**Decision.** Record decisions in `.agents/DECISIONS.md` with an index line in `.agents/DECISIONS-INDEX.md`. Use `docs/status.md` only for pending items and blocked steps. Track phase progress with the checkboxes in `PLAN.md`. `docs/adr/` is not created.

**Consequences.** One decision log for agents and humans. Readers of `PLAN.md` must map `docs/adr/` to `.agents/DECISIONS.md`. `AGENTS.md` says so.

### D0004: Prototype branch is not reused

- Date: 2026-11-26
- Issue: 0001
- Category: Process
- Status: accepted

**Context.** The repository has a bookmark `prototype` with about 130 earlier commits (October to November 2026). It is a Go implementation with its own MCP server, a replica and an admin page. It does not match the v0.1 design in `PLAN.md`. `main` starts from the setup commit only.

**Decision.** Leave `prototype` unchanged. Do not copy code from it into v0.1 without a new decision. Whether to keep, archive or delete it is the developer's choice.

**Consequences.** Code that already exists for OAuth or budgets is written again here. The developer must confirm this choice before any code is taken from the prototype.

### D0011: The Gateway performs and owns the Olist OAuth flow

- Date: 2026-11-26
- Issue: -
- Category: Security
- Status: accepted

**Context.** Olist uses OAuth 2.0 per account (`client_id`, `client_secret`, `redirect_url`, see the Olist help page on API V3 applications). The authorization code flow needs interactive consent per account, a stored refresh token and a refresh schedule when several accounts run unattended. A client must never hold an Olist credential.

**Decision.** The Gateway runs the authorization code flow, stores and refreshes the tokens, and calls Olist. A client authenticates to the Gateway with its own Gateway credential (D0041). Olist tokens and client secrets never leave the Gateway.

**Consequences.** The Gateway is the single place for Olist credentials. One account needs a new consent when its refresh token expires (D0031).

### D0031: Olist OAuth flow as documented, with a daily refresh deadline

- Date: 2026-11-26
- Issue: 0004
- Category: Olist API
- Status: accepted

**Context.** The Olist guide `documentacao/comecando/autenticacao` documents OAuth 2.0 on Keycloak (`accounts.tiny.com.br`, realm `tiny`): authorization code with `scope=openid`, code exchange and refresh at the token endpoint with `client_id` and `client_secret`. The access token lasts 4 hours and the refresh token 1 day. The guide does not document PKCE, `state` handling, refresh token rotation or token error responses. The Keycloak metadata of the realm (`/.well-known/openid-configuration`) advertises PKCE (`plain`, `S256`), a revocation endpoint and the `offline_access` scope; realm metadata does not prove that an Olist application client allows them.

**Decision.** The Gateway uses these endpoints from configuration, with the documented values as defaults. It sends PKCE `S256` and its own random `state` with every authorization request, and checks both; if the live test shows that the client rejects PKCE, a setting turns PKCE off. It treats every refresh response as possibly rotating: it stores the returned refresh token when present and keeps the old one only when none is returned. Each account is refreshed before its refresh token is 1 day old, even when idle, so an unused account does not need a new consent. Revoking an account calls the revocation endpoint, then deletes the stored tokens. `offline_access` is not requested until the live test shows whether it removes the 1-day deadline.

**Consequences.** A background refresh loop is required in v0.1 (P1-03). If the Gateway is down for more than 1 day, every account needs a new consent; the readiness and status output must show `reauthorization_required`. A live test (issue 0004) must confirm rotation, error behavior, PKCE, revocation and `offline_access`.

### D0032: Gateway budget follows the Olist rate-limit headers

- Date: 2026-11-26
- Issue: 0004
- Category: Olist API
- Status: accepted

**Context.** The Olist guide `documentacao/comecando/limites-de-consulta` says the limit is per account and per minute, with separate read and write limits, shared by all applications of the account. Responses carry `X-RateLimit-Limit`, `X-RateLimit-Remaining` and `X-RateLimit-Reset`. The over-limit status code is not documented, and the OpenAPI lists no `429`.

**Decision.** The per-account budget starts from a configured conservative read rate, below the plan limit. The Gateway reads the three headers on every response and waits for `X-RateLimit-Reset` when `X-RateLimit-Remaining` reaches the reserve that other applications need. It treats `429`, and any error response with `X-RateLimit-Remaining: 0`, as a limit error with a bounded retry after the reset time.

**Consequences.** The budget adapts to the real plan without a per-account setting. The exact over-limit status must be confirmed in the live test. Write limits are irrelevant in v0.1 (read-only).

### D0034: Only the coordinator decides and edits the governing files

- Date: 2026-11-26
- Issue: -
- Category: Process
- Status: accepted

**Context.** The first workflow let each sub-agent append its own decisions to `.agents/DECISIONS.md` and propose edits to `ARCH.md`, with a decision ID range per issue. The developer set a different rule: sub-agents implement their task; decisions and architecture belong to the coordinator and the developer. Proposals need one place with a short index, like the decision log, so they are easy to review without reading every issue.

**Decision.** Only the coordinator writes `ARCH.md`, `.agents/DECISIONS.md`, `.agents/DECISIONS-INDEX.md`, `AGENTS.md`, `PLAN.md`, `.agents/work/README.md` and `.agents/work/COORDINATOR.md`. The decision makers are the coordinator and the developer: they agree in conversation, or the coordinator decides alone when the task allows. A sub-agent that needs a decision writes a proposal in `.agents/PROPOSALS.md` (append only, ID `P<issue>-<n>`), adds one line under `## Open` in `.agents/PROPOSALS-INDEX.md`, and tells the coordinator. The coordinator answers in the proposal, moves its index line, records accepted proposals as decisions on `dev`, and updates `ARCH.md` when the design changes. Decision IDs are now sequential; the `decision-ids` field is removed from issues.

**Consequences.** One owner keeps the decision log and the architecture coherent, and issue lines do not conflict on these files. Parallel agents append proposals without ID collisions; conflicts in the two proposal files are resolved by keeping both sides. A sub-agent may wait for an answer before it continues work that depends on a decision.


### D0035: Gateway dependencies for storage, OAuth and budget

- Date: 2026-11-26
- Issue: 0005
- Category: Build and tooling
- Status: accepted

**Context.** P1-01 to P1-04 need a PostgreSQL driver, schema migrations, the OAuth 2.0 authorization code flow with PKCE, and a token bucket. `PLAN.md` section 4 names `pgx`, Goose, `golang.org/x/oauth2` and `golang.org/x/time/rate`. `AGENTS.md` asks for a minimal set of dependencies.

**Decision.** Add these modules, at the latest stable version when the issue adds them:

- `github.com/jackc/pgx/v5` (with `pgxpool`): the PostgreSQL driver. No ORM, no query builder.
- `golang.org/x/oauth2`: authorization URL, PKCE (`GenerateVerifier`, `S256ChallengeOption`, `VerifierOption`), code exchange and refresh requests. The Gateway owns token storage, locking and the refresh schedule; it does not use `oauth2.ReuseTokenSource` or an auto-refreshing client.
- `golang.org/x/time/rate`: the per-account token bucket.

Migrations do not use Goose. They are plain SQL files embedded with `embed`, applied in order by a small runner in `internal/storage`, in one transaction per file, recorded in a `schema_migrations` table, under a PostgreSQL advisory lock. Migrations only go forward; a fix is a new migration.

**Consequences.** Three modules (plus their own dependencies) instead of four. The migration runner is our code and needs its own tests. Any other module needs a new decision.

### D0036: Gateway schema and key file of v0.1

- Date: 2026-11-26
- Issue: 0005
- Category: Security
- Status: accepted; key file format superseded by D0043

**Context.** Issue 0005 created the first migration and the keyring. The table names and the key file format are now a contract for 0006, 0007 and operators.

**Decision.** Tables: `accounts` (UUID `id`, unique `slug`, `name`, `status`, and the sealed company identity: the digits of `cpfCnpj` from `GET /info`, bound at the first authorization and compared in constant time on every later one, so a login to another company is refused; it is sealed, not hashed, because a CPF is personal data and a hash of 11 digits is reversible), `client_credentials` (client ID and sealed client secret), `oauth_tokens` (sealed access and refresh tokens, `access_expires_at`, nullable `refresh_expires_at`, `obtained_at`, `version` for optimistic checks), `oauth_authorization_states` (hash of `state`, sealed PKCE verifier, expiry; the row is deleted on use), and `schema_migrations`. Every sealed value is three columns (key ID, nonce, ciphertext) and its associated data is `account_id` plus a typed field name (`storage.Field`). The key file is JSON with an `active` key ID and a `keys` map of base64 32-byte AES keys; rotation adds a key, makes it active, and keeps old keys for opening until the rows are sealed again.

**Consequences.** Changes to these tables need a new forward migration. Re-sealing rows after a rotation needs an operator command (follow-up of 0005, not in v0.1 scope unless needed). The replica read-only role gets no grant on these tables (ARCH.md, Security).

### D0037: The proxy depends on a token interface; the serve command is wired in 0009

- Date: 2026-11-26
- Issue: 0008
- Category: Process
- Status: accepted

**Context.** The backlog chain 0006 → 0007 → 0008 is serial. The proxy (route allowlist, request validation, budget, retries) needs a valid access token for one account, but not the details of OAuth or refresh.

**Decision.** `internal/proxy` declares the small interface it consumes (for example `Token(ctx, accountID) (string, error)` and a way to report a rejected token after a `401`). `internal/oauth` implements it in 0006 and 0007. The proxy is developed against a fake of that interface. `internal/proxy` exposes an `http.Handler`; it does not edit `cmd/gateway`. Issue 0006 adds the `serve` command with the OAuth callback; issue 0009 mounts the proxy handler and health routes in it. Both 0006 and 0008 may add fields to `internal/config`; the changes are additive and are merged by keeping both sides.

**Consequences.** 0006 and 0008 run in parallel. The interface is owned by the consumer, so `internal/oauth` does not import `internal/proxy`; the wiring in `cmd/gateway` connects them.

### D0038: Gateway listeners, service authentication and metrics

- Date: 2026-11-26
- Issue: 0009
- Category: Security
- Status: accepted; service authentication superseded by D0041, listeners and exposure by D0042

**Context.** Issue 0008 delivered the proxy handler without caller authentication; it refuses an `Authorization` header. Issue 0006 serves the OAuth callback on `GATEWAY_LISTEN_ADDR`. The callback must be reachable by the operator's browser (through an ingress in production), while the proxy, health and metrics must stay on the private network (ARCH.md, gateway component). `PLAN.md` asks for Prometheus metrics; the Prometheus client library brings many modules for a few counters.

**Decision.**

- Two listeners in `gateway serve`. The internal API (`GATEWAY_LISTEN_ADDR`, default `127.0.0.1:8080`) serves the proxy, `/healthz`, `/readyz` and `/metrics`. The callback listener (`GATEWAY_CALLBACK_LISTEN_ADDR`, default `127.0.0.1:8787`) serves only the OAuth callback path. The variable of issue 0006 is renamed accordingly.
- Service authentication on the proxy: one static bearer token read from `GATEWAY_SERVICE_TOKEN_FILE` (D0011), compared in constant time. The middleware removes the `Authorization` header before the proxy handler runs. A missing or wrong token gives `401` with the typed JSON error of the proxy. `/healthz` and `/readyz` need no token and return no account data. `/metrics` needs the bearer from `GATEWAY_METRICS_TOKEN_FILE`; without that file `/metrics` is not served.
- Readiness checks the database only. It does not depend on any account being authorized.
- Metrics: a small own implementation in `internal/telemetry` (counters, gauges and fixed-bucket histograms with labels, Prometheus text exposition format 0.0.4). No new module. Labels never carry tokens, query strings or personal data; the account label is the slug.
- Logs: `log/slog` JSON to stderr, one line per proxied request with request ID, slug, route template (not the raw path), status, attempts, duration and error code. Never tokens, query strings, bodies or headers.

**Consequences.** Operators expose only the callback listener through the ingress. A later need for histograms with many series or exemplars may justify the Prometheus client, with a new decision.

### D0039: Refresh retry policy after an uncertain result

- Date: 2026-11-26
- Issue: 0007
- Category: Olist API
- Status: accepted

**Context.** Proposal P0007-1. A timeout or a `5xx` from the token endpoint can happen after the provider rotated the refresh token. The Olist guide does not say whether refresh tokens rotate (D0031). The provider is Keycloak, where a rotated (revoked) refresh token that is used again gives `invalid_grant`.

**Decision.** Retry with the same refresh token, with a small bound (for example 3 attempts in total) and backoff with jitter, for transport errors, timeouts and `5xx`. The outcome of each attempt decides:

- Success: store the new pair (D0031 rotation rule) in the same locked transaction.
- `invalid_grant` (or `invalid_client`, `unauthorized_client`): definite. Set `reauthorization_required`. Never try that refresh token again.
- Still uncertain after the last attempt: do not change the account status and do not delete the tokens. Return a temporary error to the caller (the proxy maps it to `upstream_unavailable`), record the failure, and let the next request or the background loop try again later. The account goes to `reauthorization_required` only on a definite answer or when the refresh token is past its known expiry.
- A successful provider refresh followed by a failed local commit: set `reauthorization_required` (the new pair is lost, and the old one may be revoked), as the issue says.

A retry after an uncertain result is safe because its worst outcome (`invalid_grant`, then reauthorization) is the same as the outcome of not retrying, and its best outcome keeps the account working without a new consent.

**Consequences.** A short outage of the token endpoint does not force operators to re-consent all accounts. The live test (issue 0004) must confirm the `invalid_grant` answer for a reused refresh token and whether Olist rotates at all.

### D0040: The budget adapts only to the per-minute limit

- Date: 2026-11-26
- Issue: 0015
- Category: Olist API
- Status: accepted

**Context.** The live burst test (`docs/olist-api.md`, request limits) found a second, undocumented Olist limit: a `429` with `X-RateLimit-Limit: 4` and `X-RateLimit-Reset: 1`. D0032 reads `X-RateLimit-Limit` on every response as the per-minute limit, so one such `429` would set the account rate to the minimum (1 per minute) until a later success restores it. Refused requests also use the per-minute quota, so a client that bursts and retries makes the block longer.

**Decision.** The budget sets the account rate from `X-RateLimit-Limit` only on successful (`2xx`) responses, where Olist reports the per-minute limit. A limit response (`429`) still blocks the account until its reset (1 s for the short limit) and never changes the rate. The burst stays at or below 3 and the default concurrency at 2, below the short limit; configuration validation refuses a burst or a concurrency above 4. Retries after a `429` wait for the reset first (already the case: the next `Acquire` waits for the block).

**Consequences.** One short-limit `429` costs at most one second for that account. The value 4 is from one account; if another account reports a different short limit, the validation bound becomes a setting.

### D0041: The Gateway is a hub for several clients, with permissions per credential

- Date: 2026-11-26
- Issue: 0018
- Category: Security
- Status: accepted

**Context.** The developer wants the Gateway to serve several clients: agents, partners and the dashboard. Example: a debt-collection partner must read only the overdue receivables of the six accounts, through one API, instead of handling six Olist OAuth logins. D0038 has one static service bearer for one caller. Supersedes the service-authentication part of D0038.

**Decision.**

- Callers are **credentials** stored in PostgreSQL: name, status (active, revoked), SHA-256 hash of a random bearer token (shown once at creation, never stored in clear), a short prefix for display, timestamps. Each client, the MCP server included, is one credential among others.
- A credential has **permissions**: a set of accounts (by slug) and a set of operations from the operation catalog (D0044). An operation that is not granted gives `403`; an account that is not granted gives the same response as an unknown account (`404 account_not_found`: same status, headers and body), so a credential cannot discover other accounts.
- An operation grant can carry **fixed filters**: query parameters with a fixed value, taken from the parameters that the catalog lists for that operation and validated against their type and enum. The Gateway always applies them. A caller that sends a fixed parameter gets `403`. Filters apply to the request only; a detail route (`/x/{id}`) cannot be filtered, and the dashboard warns when such a route is granted next to a filtered list.
- The permission knows the HTTP method of each operation, so read and write are distinct. The Gateway forwards only `GET` until a later decision enables writes (G4); write operations are shown but cannot be granted.
- An optional per-credential request rate per account, inside the account budget, so one credential cannot use all of an account's budget.
- Logs, metrics and the audit trail name the credential.

**Consequences.** One Gateway serves agents, partners and the dashboard. Permissions do not depend on hard-coded Olist routes: a new spec gives a new catalog. Filtering by response content (for example on detail routes) is not supported.

### D0042: TLS ends at Cloudflare; the Gateway runs behind Cloudflare Tunnel

- Date: 2026-11-26
- Issue: 0018
- Category: Security
- Status: accepted

**Context.** The Gateway runs on the developer's VPS and is reached through Cloudflare Tunnel. HTTPS, DDoS protection and IP rules are the responsibility of that layer. The proxy of issue 0008 refused `X-Forwarded-*` and `Forwarded` with `400`, but Cloudflare always adds them. Supersedes the exposure part of D0038.

**Decision.**

- The Gateway serves plain HTTP and listens on loopback by default. It has no TLS code.
- Two listeners: **api** (credential clients: `/v1/accounts/{slug}/...`, `/healthz`, `/readyz`, `/metrics`) and **web** (the dashboard and the OAuth callback). Each gets its own Cloudflare hostname.
- `CF-Connecting-IP` gives the client IP for logs and the audit trail. `X-Forwarded-*`, `Forwarded` and `CF-*` headers are removed before the proxy runs; they never reach Olist and never cause a refusal.
- Dashboard session cookies are `Secure`, because the browser always sees HTTPS.

**Consequences.** Less code. A deployment without Cloudflare must add its own TLS proxy. A direct connection that bypasses the tunnel is prevented by the loopback bind, not by the Gateway.

### D0043: Configuration only from environment variables

- Date: 2026-11-26
- Issue: 0016
- Category: Build and tooling
- Status: accepted

**Context.** The developer wants no configuration file in the Gateway: it runs in a container configured by Compose. The key file of D0036 is JSON. Supersedes the key file format of D0036.

**Decision.** Every setting is an environment variable `GATEWAY_*`. Each secret (`GATEWAY_DATABASE_URL`, `GATEWAY_ENCRYPTION_KEYS`, `GATEWAY_METRICS_TOKEN`) can also come from a file named by the same variable with `_FILE`, like the official PostgreSQL image; setting both is an error. One shared helper reads that pair. `GATEWAY_ENCRYPTION_KEYS` is a comma-separated list `id:base64key`; the first key is active (seals), all keys open. `GATEWAY_PUBLIC_URL` is the public base URL of the web listener; the OAuth redirect URL is derived from it. `gateway serve` applies pending migrations at start, under the existing advisory lock.

**Consequences.** No config files to mount. Key rotation: put the new key first, keep the old one after it, restart.

### D0044: Operation catalog generated from the OpenAPI document

- Date: 2026-11-26
- Issue: 0017
- Category: Olist API
- Status: accepted

**Context.** Permissions, filters and the dashboard need the list of Olist operations and their query parameters. The developer requires no hard-coded routes, so that a spec change or a v4 needs only a regeneration.

**Decision.** A generator reads the canonical OpenAPI document and writes a Go source file in `internal/catalog`: for each operation its ID, method, path template, tag, summary, response type, and query parameters (name, type, enum, description). The proxy matches requests against the catalog, replacing `routes.txt`. Operations with non-JSON responses are marked and never forwarded. The generator is reproducible and checked by a test that the committed file matches the spec hash in `docs/olist-api.md`.

**Consequences.** One source of truth for routes, permissions and the dashboard. A new spec is one command plus review of the diff.

### D0045: Dashboard stack and management through the dashboard

- Date: 2026-11-26
- Issue: 0019
- Category: Build and tooling
- Status: accepted

**Context.** The developer wants the operation of the Gateway in a web dashboard, with its own login, and only a minimal CLI. The developer chose Datastar.

**Decision.**

- UI: server-rendered HTML with **Datastar** (official Go SDK `github.com/starfederation/datastar-go`), templates in **templ** (`github.com/a-h/templ`), components copied from **DatastarUI** (MIT; copied code, not a dependency), styles with **Tailwind CSS** through its standalone CLI pinned in mise (no Node). Generated templ code and the built CSS are committed and embedded in the binary; the gate checks that they are up to date.
- Login: Gateway users with passwords hashed with Argon2id (`golang.org/x/crypto/argon2`), server-side sessions in PostgreSQL (only a hash of the session ID stored), `HttpOnly`, `Secure`, `SameSite=Strict` cookies, CSRF protection on every state change, a login rate limit. An audit trail records every administrative action, without secrets.
- One application layer, `internal/admin`, holds the use cases (accounts, OAuth authorization, credentials and permissions, users, audit). The dashboard (`internal/web`) calls it; it holds no business rule of its own.
- CLI: only `serve`, `user create` (first user), `user reset-password`, `--help` and `--version`. Accounts, OAuth authorization, credentials and permissions are managed in the dashboard only. The `account` and `migrate` commands are removed.

**Consequences.** New dependencies: `datastar-go`, `templ`, `golang.org/x/crypto`, `golang.org/x/term` (the CLI reads a password from a terminal without echo), and the Tailwind CLI as a build tool. The web listener must not be published without the dashboard login.

### D0046: Persistent access log per credential, with a dashboard page

- Date: 2026-11-26
- Issue: 0018
- Category: Security
- Status: accepted

**Context.** Credentials go to third parties (for example the debt-collection partner). When something goes wrong, the operator must see what a credential read, how and when. The JSON request lines of D0038 go to stderr and are not searchable from the dashboard.

**Decision.**

- Every request on the api listener writes one row to an `access_log` table: time, request ID, credential (or the failed-authentication case with the token prefix only), client IP (`CF-Connecting-IP`, D0042), account slug, operation ID, method, path with its IDs, query string, fixed filters applied, status, error code, attempts, duration, response size. Never tokens, `Authorization` headers or response bodies.
- Writes are asynchronous and batched, so the log never slows or blocks a request; if the buffer is full, rows are dropped and a metric counts them.
- Retention is configurable (`GATEWAY_ACCESS_LOG_RETENTION`, default 90 days); a background job deletes older rows. The query string can hold personal data (for example a CPF filter), so the retention limit is the LGPD control, together with the dashboard login.
- The dashboard has a log page: filter by credential, account, operation, status and period; detail of one request; a live view of new requests (Datastar server-sent events). The administrative audit trail of D0045 is a separate page.

**Consequences.** Each request costs one batched insert. The table grows with traffic; an index on (credential, time) and on time supports the page and the purge.

### D0047: The MCP covers the whole Olist API; access is limited by configuration

- Date: 2026-11-27
- Issue: -
- Category: Security
- Status: accepted (developer)

**Context.** G4 and `PLAN.md` sections 1, 7 and 13 made the product read-only, with writes as an optional extension after v1.0. The developer needs a complete MCP: an agent reads products and also, for example, creates an orçamento (`POST /orcamentos`) in Olist.

**Decision.**

- The target is the whole Olist API: every operation the API offers (GET, POST, PUT, PATCH, DELETE) is reachable through the Gateway and through the MCP. Nothing is excluded by design. Only operations that the transport cannot carry (for example binary responses) are documented as gaps.
- Access is limited by configuration, not by the product: each Gateway credential is granted accounts and operations (D0041). A write or delete is never granted by default. The operator grants it per credential, account and operation in the dashboard.
- Order of work: reads first (the current v0.1 path), then writes. The design of each step must not block writes later.
- Confirmation before a write is the job of the MCP host (the client where the developer configures the MCP). The MCP must let the host tell reads from writes and deletes (tool annotations `readOnlyHint`, `destructiveHint`, or separate tools). The Gateway does not ask for a confirmation.
- Writes are never retried automatically by the Gateway after an uncertain result (a request that may have reached Olist). Every write leaves an access-log row with its result.
- Tests use the fake Olist only. No Olist test account exists; a live write check is a manual step on production with a test record that is deleted afterwards, recorded in `docs/status.md`.

**Superseded in part (2026-11-29).** The sentence that claims reachability of every operation through both interfaces is replaced by D0062 and D0064: the HTTP API targets every documented operation; the MCP grows by supported read descriptors and named mutation tools; an unsupported capability has an explicit status and, where applicable, a transport gap such as the binary document reads.

**Consequences.** Supersedes G4 and the read-only parts of `PLAN.md` (sections 1, 7 and 13). The Gateway must forward non-GET methods with a request body, a body size limit and content-type checks. Write operations are part of the catalog from the start. The cache must not serve stale data after a write. Open: the MCP shape of each write (issue 0029).

### D0048: Always use the latest stable release of every dependency

- Date: 2026-11-27
- Issue: 0021
- Category: Build and tooling
- Status: accepted (developer)

**Context.** Pins had fallen behind: Go, modules, dashboard tools and references stayed on the version of the day they were added. The developer wants the project current.

**Decision.** Go, every module, every tool in `.mise/config.toml` and every pinned reference use the latest stable release. Pins stay exact (version and checksum or commit), so builds are reproducible. A pin is never left behind on purpose: when a new stable release appears, upgrade, run the gate and fix what breaks. Pre-releases are not used.

**Consequences.** Upgrades are routine work, not decisions (issue 0021 did the first round). A dependency that cannot move because of a break gets a note in `docs/status.md` with the reason. New dependencies still need their own decision (D0035 rule).

### D0050: The Gateway is the core: replica, own API and MCP

- Date: 2026-11-27
- Issue: -
- Category: Architecture
- Status: accepted (developer)

**Context.** The earlier design put an upstream query engine in front of a caching proxy. The engine did not fit Olist OAuth, account isolation or writes, and the cache gave no backup and no relational queries. The developer needs the data under our control, reads without the Olist rate limit, and queries across tables and accounts.

**Decision.** The Gateway (one Go service) and one PostgreSQL are the product. The Gateway keeps a relational replica of the Olist data of each connected account, and serves it through its own HTTP API and its own MCP server. Reads use SQL that the Gateway builds itself over pgx (`internal/query`); no outside query engine. One copy per account, also under Olist multiempresa: records are never merged across accounts, and comparing accounts (by SKU, CPF/CNPJ) is a normal query. The replica covers only what the API exposes; it is not a full copy of the ERP.

**Consequences.** `ARCH.md` and `PLAN.md` are rewritten around the replica. The upstream engine reference and its issues are dropped. Coverage, freshness and backup of the replica become Gateway responsibilities (sync, coverage table, backup issue 0030).

### D0051: API mirror, agent MCP, read-through replica, policy layer and durable writes

- Date: 2026-11-27
- Issue: -
- Category: Architecture
- Status: accepted (developer, after the council review of 2026-11-27)

**Context.** D0050 sets the direction. The shape of the API, the MCP, the replica keys, the permissions and the writes needed one decision, so that issues 0024 to 0033 build on the same base.

**Decision.**

- **HTTP API:** a mirror of the official Olist API v3, path form `/v1/{olist path}`: same paths, parameters, filters, bodies, JSON shapes and codes. The only additions are the parameter `contas` (none: every granted account; `contas=a,b`: only those; ungranted or unknown is the same 404) and the field `conta` on each item. Paging works over the combined result. Detail and write routes need exactly one account. The form `/v1/accounts/{slug}/...` is replaced. Parity tests compare the replica answer with the fake Olist answer.
- **MCP:** designed for agent tasks, not one tool per route: search, detail, relations and aggregates with structured filters, labels instead of codes (unknown code is reported, never guessed), completeness in every result, `readOnlyHint` and `destructiveHint` annotations, tool list limited to the grant. Same policy, access log and write log as the API.
- **Reads:** from the replica; a record or resource not replicated yet is read from Olist, stored and returned (read-through). Aggregate queries have no read-through and report completeness.
- **Policy:** one layer (`internal/policy`) for API and MCP: credential, accounts, operations, fixed filters (official parameters, never overridable). Fails closed. A fixed filter with no replica predicate is served read-through or refused, never widened.
- **Replica keys and isolation:** surrogate `id bigint`, unique `(account_id, olist_id)`, single-column foreign keys. Same-account references are enforced by `BEFORE INSERT OR UPDATE` triggers (SQLSTATE `23514`), not by composite foreign keys sharing `account_id`. Child rows without an Olist ID are keyed from the parent and replaced with it. Row-level security by account on every replica table, from one transaction-local setting with the granted account set; empty or missing setting reads nothing. The query role is `NOSUPERUSER NOBYPASSRLS` with access to the `replica` schema only. Rows carry hidden `raw jsonb`, `synced_at`, `olist_updated_at`, `deleted_at` and a revision for conditional upserts.
- **Sync and jobs:** durable jobs in PostgreSQL with leases, idempotency keys and checkpoints in the same transaction as the data. Initial load in two phases, incremental sync with overlapping windows, tombstone only after two complete scans.
- **Writes:** Olist first, with a durable write log (intent and Olist result). Then fetch the record and write it to the replica; if that fails, the answer is still the Olist success. An uncertain result is never resent.
- **Budget:** per account, separate read and write limits, priority lanes (live and writes, read-through, sync) with a cap on sync.

**Superseded in part (2026-11-29).** The clause that required the same paths, parameters, filters, JSON shapes and codes is replaced by D0062 (capability parity under our names). The sentence that the MCP SDK choice waits for a spike is closed by D0053.

**Consequences.** New packages: `internal/policy`, `internal/replica`, `internal/sync`, `internal/query`, `internal/mirror`, `internal/mcp`, `internal/writes`, `internal/labels`. `ARCH.md` holds the detail. The MCP SDK choice waits for a spike (Phase D).

### D0052: XERJ is the local knowledge tool for agents

- Date: 2026-11-28
- Issue: -
- Category: Build and tooling
- Status: accepted (developer)

**Context.** Agents explore a growing repository, the Olist API contract (232 operations) and outside projects. They guessed APIs and read whole files. The developer asked for a local search, reference-coding and memory tool that every agent (Claude Code, Codex, pi, opencode) uses through MCP and the shell, with no paid API and no data sent out.

**Decision.**

- One XERJ node per machine (official release, checksum verified, systemd user service, loopback only, API key on, feedback and telemetry off, Hub "hosted" mode off). It is machine setup, not a project dependency: nothing in `go.mod`, the gate or CI uses it. Operations: `xerjctl` (outside the repository).
- This repository has two prefixes, `olistmcp-src` (the root, minus `.xerjignore`) and `olistmcp-agents` (`.agents/` minus `scratch/`). Watchers keep them current.
- Reference corpora live outside the repository (`~/.xerj-code`), pinned in the "XERJ corpora" table of `.refs/REFERENCES.md`: `olist-api`, `olist-erp` (two projects), `mcp-go`, `dashboard-ui`, `go-vulndb`, `deeporg`. Before a new local corpus, agents check the Corpus Hub.
- Project files: `.mcp.json`, `.codex/config.toml`, `opencode.json`, `.xerjignore` and the skill `.agents/skills/xerj-code`. `.pi/mcp.json` stays local (the developer's global git ignore covers `.pi/`).
- **XERJ is the primary way to find code, decisions and references in this repository** (amended 2026-11-29, developer). The order is: (1) XERJ — `xerj_search` or `xerj_def` on `olistmcp-src`, `olistmcp-agents` for decisions, issues and skills, `xerj_code_search` for a corpus; (2) a file you already know, or one symbol in an open package: read that file, or use LSP or grep on it; (3) a file you cannot name: the file finder, then read the result. A blind search of the whole tree with `find`/`grep` is the last resort, not the first move.
- The node is a systemd user service with a live reindex per prefix: a new session needs no setup, and the index follows the default workspace, not a sub-agent workspace.
- Memory namespaces `olist-mcp` and `shared` hold short, verified facts with evidence. They add to this log, issue logs and code, and never replace them. The node's memory, second-brain and feedback tools are hidden in the clients: project memory is Magpie, and a field report sends data outside.

**Consequences.** Agents retrieve contracts and peer code before they write, and cite `path:line`. A search hit is a pointer: agents read the file before they rely on it. A new session is necessary to load the MCP tools. XERJ is a release candidate (`1.0.0-rc.105`): an upgrade can change flags; `xerjctl upgrade` then `xerjctl health` and `xerjctl mcp-check`. Without the node, nothing in the build changes; agents fall back to grep, LSP and file reads.

### D0053: The MCP server uses the official Go MCP SDK

- Date: 2026-11-28
- Issue: 0034
- Category: Build and tooling
- Status: accepted (coordinator, from P0034-1)

**Context.** D0051 puts our own MCP server on the api listener, with Gateway credentials and the policy layer. The spike of issue 0034 compared the official Go SDK, `mark3labs/mcp-go` and a standard-library implementation over a real `httptest` socket. All three passed grant-filtered lists and calls, annotations, structured results, request size, session ownership and revocation. The official SDK needed the smallest adapter (72 lines), reuses four modules the Gateway already has, and supports the current and the sessionless protocol versions.

**Decision.** Add `github.com/modelcontextprotocol/go-sdk` `v1.8.0` (commit `3f3b699b2b67e1ed033a63d6651671dab53c2d32`, module sum `h1:KIvahhYqwtbeniWVPs3TcXEA7b8jEtwfBpOTAI+Urx4=`) as the only MCP dependency, in `internal/mcp` only. Credential lookup, the tool list per grant, tool policy, size limits, labels and the access log stay Gateway code; the SDK carries the protocol and the transport. Start with bounded JSON responses and one page for the grant-filtered tool list (the SDK makes its cursor before filtering, and the cursor can carry a hidden tool name). Legacy sessions and SSE are enabled only after issue 0028 shows that session IDs are stored as hashes, sessions have a capacity limit, and the target clients need them. Host and Origin checks are verified through the api listener and the tunnel.

**Consequences.** D0048 applies: the SDK moves to each new stable release, and the `mcp-go` XERJ corpus moves to the same release. The licence is in transition to Apache-2.0 with some MIT contributions; record the licence of the pinned release in issue 0028. Replacing the SDK later touches only `internal/mcp`.

### D0054: Backups with pgBackRest, 90-day PITR, RPO 15 minutes, RTO 4 hours

- Date: 2026-11-28
- Issue: 0030
- Category: Operations
- Status: accepted (developer, from P0030-1)

**Context.** The replica and the control data (accounts, sealed tokens, credentials, logs) are recoverable only from an off-host, encrypted backup with a tested restore (G9). P0030-1 compared pgBackRest, WAL-G, Barman and native tools and asked the developer five questions.

**Decision.**

- Tool: pgBackRest, latest stable release (2.60.1 when checked), source pinned by SHA-256 and the image by digest, added to the PostgreSQL image. A host timer runs the backups inside the existing `postgres` service; no third service.
- Repository: one encrypted (repository cipher) off-host repository on an S3-compatible object store, reached over TLS. The operator of each deployment chooses the provider, region and account; the project names none (developer, 2026-11-28). The repository ships a local SeaweedFS service as the example store for tests and the restore drill (MinIO is no longer maintained; SeaweedFS is Apache 2.0 and widely used as its replacement).
- Retention: point-in-time recovery for 90 days. Weekly full and daily differential backups. pgBackRest expiry keeps complete chains, so the oldest data can live about one week longer than 90 days.
- RPO 15 minutes: `archive_timeout` 5 minutes, alert before 15 minutes of unarchived WAL. RTO 4 hours from incident to a validated Gateway, including key access and provisioning.
- Key custody: the repository passphrase is on the host as a mounted secret (a host compromise can expose it; accepted). The passphrase and the Gateway keyring (`GATEWAY_ENCRYPTION_KEYS`) are distinct secrets with distinct access, each with an off-host emergency copy held by the developer and one named alternate. The keyring is never stored only with the backup. Old keys stay until no recoverable point needs them.
- Monitoring: backup age, WAL archive lag and free space for pending WAL.
- Restore drill: before the real pilot, then quarterly and after material changes.

**Consequences.** Issue 0030 implements this. The LGPD deletion deadline is not set; 90 days plus one chain is the current retention. The storage provider is configuration of each deployment, not a project blocker.

### D0055: Mirror writes require an Idempotency-Key header

- Date: 2026-11-28
- Issue: 0029
- Category: Security
- Status: accepted (coordinator, from P0029-1)

**Context.** A write sent twice creates two records in the ERP. The Olist contract has no client idempotency key, and the Gateway request ID changes on each attempt, so the Gateway cannot tell a retry from a new write without help from the client (D0047, D0051).

**Decision.** Every mirror write (`POST`, `PUT`, `PATCH`, `DELETE`) needs exactly one `Idempotency-Key` header: 1 to 128 ASCII letters, digits, `-`, `.` or `_`, unique per intended write. The key is scoped to the credential and the account, and stored only as a hash. The same key with the same method, target, effective parameters, content headers and body replays the recorded Olist result without a new Olist call. The same key with a different request returns `409`. A key whose write has no safe result (uncertain) returns `409` with the code `write_uncertain`, never a resend. The header is never forwarded to Olist. This is the only addition to the Olist request shape besides `contas`. MCP write tools take the same key as a required `idempotency_key` argument, with the same format and scope; the host or agent makes one key per intended write and sends the same key and arguments on a retry. The Gateway never makes the key itself, because a key made per call cannot recognize a retry after a lost response (P0039-1).

**Consequences.** Clients must send the header; a write without it is refused with a clear error. The write log keeps the Olist result (status, a few headers, body) for replay; it never holds tokens.

### D0056: Gitleaks scans the change for secrets in the gate

- Date: 2026-11-28
- Issue: 0041
- Category: Build and tooling
- Status: accepted (coordinator, from P0041-1)

**Context.** The gate and CI need a secret scan (PLAN.md section 6). Repository files must never go to an outside service, and project-made rules for many credential formats would be costly to keep correct.

**Decision.** Gitleaks v8.30.1 (MIT), pinned in mise with the release checksums in `.mise/mise.lock`. `scripts/secret-scan` copies the files of the current working tree that the VCS tracks and runs `gitleaks dir --redact=100` on that copy, with the built-in rules and no network. A finding or a scanner error fails the gate. An exception in `.gitleaks.toml` names an exact path, rule and value, with a comment that gives the reason; no global allowlist and no path glob. Prefer to change a fixture over adding an exception. A found secret is never printed.

**Consequences.** Local secret files and ignored files stay outside the scan, so the scan does not replace the rule to keep secrets out of the repository. A new fictional fixture that looks like a credential needs a reviewed exception or a different value. The tool follows D0048 (latest stable release).

### D0057: The Gateway share of the Olist limit is set per account; sync uses what clients leave

- Date: 2026-11-28
- Issue: 0045
- Category: Olist API
- Status: accepted (developer and coordinator, first live pilot)

**Context.** Each Olist account has its own per-minute limit, and other automations of that account can use the same limit. Some accounts have automations, some have only the Gateway. The budget had one global configuration for all accounts and a fixed sync cap (25% of the read rate). In the first pilot (about 23,700 records) the initial load would take about one day at 15 requests per minute, while 75% of the limit stayed unused.

**Decision.**

- Per account, the operator sets in the dashboard the share of the Olist per-minute limit that the Gateway may use (a percentage, separately for reads and writes; default 50%, so a new account leaves room for unknown automations). The operator raises it for an account that only the Gateway uses. The limit itself still comes from `X-RateLimit-Limit` (D0032, D0040); the environment values stay as the global ceiling and the default for new accounts.
- The header reserve stays: when `X-RateLimit-Remaining` falls to the reserve because other applications use the limit, the Gateway waits for the reset, whatever its share.
- Inside the Gateway share, the lanes keep their order (live and writes, read-through, sync). Sync has no fixed cap: it may use the part of the share that clients do not use, but a small part of the share always stays free for clients, so a live request never waits behind sync for more than one short-limit interval.
- A change takes effect without a restart, is audited, and the Usage page shows the share and the use per account.

**Consequences.** D0051's "cap on sync" becomes "sync uses what clients leave, with a client reserve". D0032's "without a per-account setting" is replaced by the per-account share. One Gateway process still owns the budget.

### D0058: Every API and MCP read answers; clients never see the replica or the Gateway internals

- Date: 2026-11-29
- Issue: 0047
- Category: Architecture
- Status: accepted (developer)

**Context.** A live MCP test on the pilot (2026-11-28) found that the MCP reads only the replica. `get_order` returned an empty result for 172 of 425 orders whose details were still queued, the same answer as for an ID that does not exist. MCP results also carried `coverage` (initial load, last sync, lag) and errors such as "filter has no supported replica predicate". The developer decided: the MCP and the API always work, and the Gateway may not limit a client because the replica is not synchronized yet. The Gateway is responsible for keeping the data current; clients do not need to know that a Gateway or a replica exists.

**Decision.**

- A read that the replica cannot answer completely goes to Olist for that account through one shared read-through path (the connector, budget lane `read-through`). The Gateway stores the result in the replica and answers. The HTTP API and the MCP use the same path; no copy per interface.
- Detail tools and routes: a record that is missing or whose detail is not loaded is read from Olist. Only an Olist "not found" is "not found".
- Search, count and aggregate tools: when the replica is not complete for the account and resource, or a filter needs data that the replica does not hold yet, the tool reads from Olist with the equivalent official parameters (a count can use `paginacao.total`). A tool never refuses or answers empty because of the sync state.
- Nothing that a client receives shows the Gateway internals: no replica, no sync or coverage state, no source of the data (replica or Olist), no table, column or predicate names. The HTTP API preserves the documented data and outcomes under D0062 and D0063, with the Gateway's account selection (`accounts`, `account`) and its own error format. The MCP is designed for agents: its results and errors are useful to an agent (stable error code, a message that says what to do, for example "Olist rate limit reached, retry after 20 s" or "this filter value is not valid; valid values: ..."), and they describe the ERP data, not how the Gateway got it. Paging ("more pages follow") is result information and stays.
- The source of each answer, coverage (list and detail completeness per account and resource, last sync, lag, last error), read-through counts and every internal failure go to the access log and the dashboard only. The coverage the dashboard shows tells the truth.

**Superseded in part (2026-11-29).** The sentences that forbid any refusal of an MCP read and that call for an equivalent upstream query are replaced by D0064. The HTTP API keeps answering through its 1:1 conversion per route.

**Consequences.** Replaces the sentences of D0051 and ARCH.md that let the MCP answer only from the replica, that put replica freshness and coverage in results, and that refused a filter without a replica predicate (now read-through). Read-through uses budget, so a client can slow the initial load; D0057 lanes already put read-through ahead of sync. The read-through path moves out of `internal/proxy` into a package that the mirror and the MCP share.

### D0059: The dashboard behaves as one application: in-place navigation and stacked dialogs

- Date: 2026-11-29
- Issue: 0053
- Category: Build and tooling
- Status: accepted (developer and coordinator)

**Context.** The developer tested the dashboard: each tab or menu change feels like a browser reload and a new page, and "Edit" on a credential leaves the credential dialog for a separate page. The dashboard must feel like one fluid application, while it stays server-rendered (D0045).

**Decision.**

- Navigation inside the dashboard happens in place. A tab, menu or in-app link asks the server for the new content through Datastar and patches only the region that changes (the main content, and the active tab). The URL changes with the History API, Back and Forward work, and the page title and focus follow the content. The layout, header and tabs never repaint as a whole. The server renders every fragment; there is no client-side router or client-side templates.
- The same URLs still serve a full page, so a direct link, a reload, a new tab and use without JavaScript keep working. One template renders both the full page and the fragment; no second copy.
- Work on one object stays in one dialog. A detail dialog that leads to an editor (for example credential detail → permission editor) replaces its content in place, at the same width; the height follows the content, up to the window, and only then the body scrolls. Save or Cancel returns to the detail in the same dialog, with the saved state. A confirmation opens above it and returns to it.
- Transitions are short and calm (CSS view transitions or an equivalent), with no layout shift, no flash of a blank or unstyled page, and `prefers-reduced-motion` respected.

**Consequences.** Every page handler can answer a full page or a fragment. Session expiry, errors and redirects during an in-place request need a defined behaviour (for example a fragment that leads to the sign-in page). The `dashboard-ui` skill carries these rules for every later change.

### D0060: Datastar is the only JavaScript in the dashboard

- Date: 2026-11-29
- Issue: 0053
- Category: Build and tooling
- Status: accepted (developer)

**Context.** Issue 0053 added a hand-written script (`assets/nav.js`) for in-place navigation, next to older scripts (`theme.js`, `form.js`, `copy.js`). The developer: "avoid using js, try use datastar or templ/go when possible. the goal is only datastar as js dependencie, with really rare exceptions".

**Decision.**

- Dashboard behaviour is written as Datastar attributes and actions that Go and templ render, or as plain HTML and CSS. No project-written JavaScript files, no inline scripts beyond Datastar expressions, and no other JavaScript dependency.
- A rare exception needs a reason that Datastar, HTML and CSS cannot cover (for example, applying the theme before the first paint to avoid a flash), a short file, and a line in the `dashboard-ui` skill that names it and its reason. The coordinator accepts each exception.
- Datastar actions that change state (`@post`, `@put`, `@patch`, `@delete`) never retry automatically (`retry: 'never'`), so a lost connection cannot repeat a create or a change.

**Consequences.** `nav.js` is replaced before 0053 is merged. A new issue assesses `theme.js`, `form.js` and `copy.js` and removes what Datastar can do. The `dashboard-ui` skill carries the rule.

### D0061: The dashboard uses the Solar icon set, vendored as inline SVG

- Date: 2026-11-29
- Issue: 0056
- Category: Build and tooling
- Status: accepted (developer)

**Context.** The developer asked to use the Solar icons (https://solar-icons.dev/) in the dashboard. The dashboard has a few hand-drawn SVG icons today. Solar is by 480 Design under CC BY 4.0. Its packages target JavaScript frameworks, and D0060 allows no JavaScript dependency other than Datastar.

**Decision.**

- The dashboard uses Solar for every icon. One style (the agent proposes it in the issue log; the coordinator confirms it) is used everywhere.
- Only the icons that the dashboard uses are copied into the repository, as inline SVG in one templ component package, rendered by Go. No npm package, no icon font, no sprite fetched at run time, no JavaScript.
- The source is pinned: project, URL, exact commit or version, in `.refs/REFERENCES.md`. The CC BY 4.0 attribution (author, licence, link) is kept next to the SVG files and in the dashboard's notices.
- Icons that only decorate are `aria-hidden`; a control with only an icon has an accessible name.

**Consequences.** Hand-drawn icons are replaced. A new icon is added by copying its SVG from the pinned source.

### D0062: Our API has the capabilities of the Olist API, under our own names

- Date: 2026-11-29
- Issue: 0059
- Category: Architecture
- Status: accepted (developer)

**Context.** D0051 defined the HTTP API as a mirror of the official Olist API v3: "same paths, parameters, filters, JSON shapes and codes". The developer corrected the intent on 2026-11-29: our API does not replace the upstream API for its users, and it is not a field-for-field copy. "When I say our API mirrors the upstream, it means it has all the resources, everything we can search and get upstream; it does not mean the same names." The upstream names are also inconsistent: the pinned spec has 504 distinct JSON property names (326 in camelCase, 178 without a separator) and 72 query parameters (46 in camelCase), so a literal copy would carry the upstream's disorder into the Gateway.

**Decision.**

- The contract of our HTTP API is capability parity: every documented Olist resource, filter, field and operation is available, with the same meaning, the same data and the same outcome. Names are ours (D0063).
- One vocabulary maps each documented Olist name to our name. It is generated from the pinned OpenAPI document plus a reviewed override file, and it is the only place where an Olist name appears. A coverage test fails when the upstream adds a path, parameter, field or enum value without a translation. The payload keys inside a stored upstream body (`raw`, `detail`, `list_item`, `markers`) are data, not identifiers: they stay as Olist returns them, and the descriptor maps them at the SQL boundary.
- Parity tests compare records and values, not names: the same request against the fake Olist and against the replica returns the same data after the vocabulary maps both sides.
- No new filter and no new field: parity is by capability, not by extension.

**Consequences.** The mirror routes, parameters and response fields are renamed; the clause of D0051 that required identical paths, parameters and shapes is replaced by this decision. Parity tests are rewritten to compare data through the vocabulary. A client of `/v1/...` that follows the Olist documentation must move to our names; no such client is in production.

### D0063: Identifiers are English in snake_case; account values stay as they are

- Date: 2026-11-29
- Issue: 0059
- Category: Architecture
- Status: accepted (developer)

**Context.** The exposed surface mixed languages. Our own additions were Portuguese (`contas`, `conta`), responses carried Olist's Portuguese field names, the upstream itself mixes English and Portuguese (`limit` next to `nomeCliente`), labels were Portuguese (291 distinct, 2 224 entries, empty override file), and internal types were named `pedido` and `contato`. The developer: "we deal with the upstream's language mess, but our side exposes only English; otherwise we standardise nothing".

**Decision.**

- Identifiers are English in `snake_case`: tool names, JSON properties, query parameters, enum slugs, error codes, and the names in the Go model and the replica. No camelCase, no exception for a familiar upstream name.
- Values that come from the account stay as the account returns them (a customer name, a product description, a free-text note). They are data, not schema.
- Labels and enum slugs are English, lowercase and without accents (`not_approved`, `partially_paid`, `overdue`). An unknown upstream code is reported to the operator, never guessed.
- Formats: money as a decimal string (`"1200.00"`), dates as `YYYY-MM-DD` with `format: date`, instants as RFC 3339 with offset, ranges as `*_from` and `*_to`, booleans as an adjective or a past participle (`active`, `cancelled`). Pagination is `limit`, `offset` and `total` on the HTTP API, and `limit`, `cursor` and `total` on tools. An error is `error.code` in `snake_case` plus `error.message`.
- Paths are plural resources: `/v1/orders`, `/v1/orders/{id}/items`. HTTP headers keep their conventional form (`Authorization`, `Idempotency-Key`, `Content-Type`).
- A monetary value carries its currency. The contract is single-currency (BRL), so a combined total across accounts is allowed; an account in another currency is refused until conversion is specified.
- A date range declares its business timezone and whether each endpoint is included. A date-only value is a calendar date; an instant carries an explicit offset. A range becomes a fetch predicate only when it matches the documented field, and the upstream behaviour is verified on a live account first.
- A reviewed dictionary plus a format and collision check guard the naming rule; a mechanical test proves the format, not that a word is English.

**Consequences.** `contas` and `conta` become `accounts` and `account`; the 291 labels are translated in the reviewed file; `internal/labels` keeps the code-to-slug map; `internal/vocabulary` holds the names; the MCP input stays as it is today because it is already `snake_case`. This decision sets the format of every later surface change.

### D0064: MCP reads are typed queries over the replica; the Olist API only loads data

- Date: 2026-11-29
- Issue: 0060
- Category: Architecture
- Status: accepted (developer)

**Context.** The MCP was designed as "tools per agent task over the replica", but its filters were derived from the documented Olist query parameters, so the upstream contract set the ceiling of what an agent could ask. The developer, 2026-11-29: the Gateway runs 24/7 and keeps the replica current, so a normal read is answered from the replica; the upstream is consulted only when the data is not loaded yet, and then the query is decomposed into the upstream requests that fill the gap, the data is stored, and the query runs. "The client does not need to know, and must not know, that a replica or an upstream call exists. It made a request and wants an answer." Long ranges (a year of a customer's orders, the cost history of a product) are the reason the replica exists: the upstream would need hundreds of rate-limited calls.

**Decision.**

- The MCP exposes a **typed query** over our model: a root entity, typed predicates, declared relations with their own predicates, grouping and metrics, a row limit and a cursor. The Gateway compiles it to one SQL statement against the replica.
- Field, relation, operator and enum names come from the generated schema. No free-text name is accepted; an unknown name or an out-of-enum value is a validation error, before any SQL exists.
- **The answer is always computed by our SQL on the replica.** An upstream filter is only a fetch optimisation: it reduces what must be loaded. It never decides a row, a value or a total. One evaluator, not two.
- When the replica cannot answer yet, the compiler produces a **demand plan**: the extents that must exist, with the upstream request for each. The Gateway loads them through the normal ingestion path and then runs the query. A fetch must be a **superset** of the demand; a partial list in the replica is never treated as complete.
- **Freshness is the sync interval.** The Gateway rechecks each account every configured interval (default 10 minutes), so the worst-case age of an answer is that interval. A list read whose coverage is older is rechecked before it answers; a known-ID read older than the bound fetches that record. An account in its initial load is not a stale read: its coverage is absent.
- A cold query whose completeness cannot be proved returns `data_not_ready` with `retry_after` and a narrowing hint, and registers the demand so a repeat succeeds. It never returns the rows it happens to have. The retention policy of a demand is still open.
- Paging takes the root records first by an immutable key (`account_id`, `olist_id`); each child is ordered by a parent-relative key. The cursor is bound to the account, the query and the grant, and is invalidated when the coverage generation changes.
- Every Olist ID in a lookup, a join or a cursor is interpreted in its account; a single-record read names exactly one account.
- A call ends in an **answer** or in an **error that says what to do**. Never in a short answer. No replica, sync, upstream or Gateway state appears in the response (D0058), so a replica read and a read that required loading look the same to the client.
- The HTTP API keeps its simple 1:1 conversion per route. The demand planner is the MCP path.

**Consequences.** The read-through code (a second evaluator in `internal/mcp/erp_read.go`) is deleted. The resource descriptor gains relations, per-field predicates, demand expressions, index obligations and a coverage gate. Coverage is checked per table the statement touches; a table that is not verified for the demanded extent stops the query before execution. The exception path (new account, initial load) returns a retryable error with a concrete delay instead of attempting a long fetch.

### D0065: Permissions mirror the Olist module scopes, and the compiled plan proves the slice

- Date: 2026-11-29
- Issue: 0060
- Category: Security
- Status: accepted (developer)

**Context.** Several agents connect to one Gateway, each with a slice of the domain: one sees finance, one sees CRM. The first version of this decision asked for per-field and per-relation scopes. The developer corrected it on 2026-11-29 with the Olist application permission screen: the upstream already gates access by **module** — 28 modules (Contacts, Products, Invoices, Shipping, Orders, Picking, Brands, Stock, Price lists, Shipping methods, Payment methods, Intermediaries, Categories, Account information, Triggers, Receivables, Payables, Service orders, Purchase orders, Services, Receiving methods, CRM, Users, Deposits, Quotes, Ads, Cash, Bank statements) with three capabilities: read, insert/edit, delete. "It makes no sense to refine further than what the official API already has. If the official API does not release it, we cannot do it either."

**Decision.**

- The unit of permission is the **module** plus the capability (read, insert/edit, delete). The catalog maps every operation to one module and one capability; that map is reviewed data, checked by a coverage test, not code.
- A credential grant is `(account, module, capability)` plus fixed filters, which stay our addition. The effective scope is the intersection with what the Olist application allows, so a grant can only narrow.
- A read query is admitted when every table and relation it touches belongs to a module with read for the selected account. A record that belongs to its parent (an order item) inherits the parent's module; a reference to another module (a product, a contact) needs that module. A mutation needs insert/edit or delete on the operation's module.
- There is no field-level and no relation-level grant: the upstream does not offer them, so the Gateway does not invent them.
- One pure function compiles a request: `(credential, query) -> (sql, tables, modules, predicates | error)`. Nothing in it touches a database.
- Tests assert, per credential and without a database: no table of an ungranted module appears in the SQL; the account predicate is present on every table; a relation to an ungranted module is an error; a refusal returns a code, never empty rows or null.
- Discovery is the same grant projected: the one-page tool list and the exposed schema show only granted modules.

**Consequences.** The descriptor carries the module of each field and relation; the tag-to-module map becomes reviewed data in 0059. Existing per-operation grants migrate by module: a credential receives a capability only when it holds every operation of that capability in the module, and the operator confirms the rest. PostgreSQL row-level security stays as the account backstop. The proof stays static and cheap; the granularity matches what Olist can actually enforce.

### D0066: Every read has a hard budget: depth, nodes, rows and time

- Date: 2026-11-29
- Issue: 0060
- Category: Architecture
- Status: accepted (developer)

**Context.** A composed query can join for six levels and multiply rows at each level. deeporg's counterexample shows the failure (A4 F4): its limit applies only when the caller omits one, `first: 100000` compiles, and there is no statement timeout. Several agents share one replica and one connection pool.

**Decision.**

- Fixed maxima, never defaults: relation depth 5 (the root is depth 1), a total node budget for a query, rows per selector, total response bytes, and a per-credential `statement_timeout` set with `SET LOCAL` inside the read transaction.
- The compiler checks the **structural** limits before execution: depth, nodes, selected rows, offsets, `IN` values and the lookahead rows of each child selector. These are provable from the request. Rows scanned, group counts, output bytes and upstream pages are not, so runtime bounds hold them: `statement_timeout`, a request deadline, a cap on upstream calls inside one load, and a byte cap on the encoded result.
- A query over a structural limit is refused, stating the limit and how to narrow it. A query that reaches a runtime bound stops and returns an error, never partial rows.
- Depth 5 is the design maximum for a business question (customer -> orders -> items -> product -> cost history). A deeper query is not a business question; it is rejected and the agent is told to split it.
- The access log records the structural estimate, the elapsed time and the rows returned.

**Consequences.** The descriptor carries the relation graph, so the compiler can compute depth and nodes. Limits are tested per credential. A limit change is a decision, not a constant edited in place.

### D0067: A relation exists only when the database can prove it, and the compiler uses it

- Date: 2026-11-29
- Issue: 0065
- Category: Architecture
- Status: accepted (developer)

**Context.** The developer, 2026-11-29: "our database must have the correct relations — an order relates to its customer, to its products — and those relations must exist in the database so we can query them." Measured on the migrations: 22 foreign-key declarations and the same-account triggers exist (`008_orders.sql:36-49`, `:93-94`, `012_receivables.sql:5-7`, `016_payables.sql:20-22`), but **no index covers any foreign-key column** (the only replica indexes are `list_position` and the partial pending-detail ones), the 16 reference tables created by the loop in `008_orders.sql` carry only `nome` plus the raw body, `produto.preco` is a generated `text` column (`011_agent_reference_fields.sql:9`), and the read code filters through JSON paths instead of the key: `list_item->'cliente'->'id'` (`internal/query/agent.go:183`), `list_item#>'{vendedor,id}'` (`internal/query/mirror.go:68`, `:128`), `list_item->'vendedor'->'id'` (`internal/query/orders.go:91`). The relation is therefore a field in the payload, not a fact of the schema.

**Decision.**

- A relation in the model has four parts, all required: a declared foreign key, an index whose leading columns are `(account_id, <foreign-key column>)`, the same-account trigger, and a typed target table for the fields the model exposes.
- The compiler joins and filters through the key. A stored payload path is never a join and never a filter; the payload stays the stored upstream body.
- The descriptor checks these four facts at startup and fails fast; a test asserts them from `pg_constraint` and `pg_indexes` for every declared relation.
- A reference table gets the typed columns its exposure needs (contact: name, code, document, status, person type, email, phone; product: name, SKU, status, price as `numeric`, brand), and an exposed numeric value is never stored as `text`.
- A relation that the upstream cannot guarantee (a reference that arrives only inside a payload) is loaded by the record's dependency list, not exposed until it has a table.

**Consequences.** One migration adds the missing indexes and typed columns. Joining by customer, seller, deposit or product becomes an index scan inside the account partition instead of a scan of that partition. The JSON-path predicates disappear with the rewrite in 0060. The descriptor and the schema cannot drift: a relation without its key and index fails a test, not a query at run time.

### D0068: Documents are fetched from Olist on each request, with no cache

- Date: 2026-11-29
- Issue: 0064
- Category: Olist API
- Status: accepted (developer)

**Context.** Issue 0064 planned a document cache in the S3 store of the backups. The Gateway has no S3 client: the backup S3 is pgBackRest inside the PostgreSQL container, and `go.mod` has no S3 module. The pinned contract gives no validator or change signal for `GET /notas/{idNota}/comprovante`, so a cache could not tell a rewritten document from a current one (P0064-1).

**Decision.** The mirror serves `GET /v1/notas/{idNota}/comprovante` by a fetch from Olist on each request. `format` and `layout` pass through. Only `application/pdf`, `text/html` and `image/png` are accepted, under the standard upstream size and time limits, and the complete response is checked before it is sent. The response carries `Content-Security-Policy: sandbox`. The route uses the read policy of the parent invoice operation and writes one access-log row per request. Document bytes never enter the replica, the read compiler or an MCP tool result; the MCP gives the route URL in the invoice descriptor (0060). No S3 client is added.

**Consequences.** Each document read costs one Olist call. A cache is a later issue, only if the Olist rate limit makes it necessary, and it needs its own decision for storage and freshness.

### D0069: Replica parity is parity of the data, built by tier on one sync registry

- Date: 2026-11-29
- Issue: 0070
- Category: Architecture
- Status: accepted (coordinator, on the developer's priority)

**Context.** The developer, 2026-11-29: replica parity comes first. Everything the Olist API exposes must be in the replica, with correct relations, before the MCP and the API grow; production target Monday 2026-12-01. Issue 0070 mapped 89 GET operations, 41 resources, 20 relation edges, six tiers, three cycles and ten open questions (`docs/replica-parity.md`, P0070-1).

**Decision.**

- The target is parity of the data, not of the routes: every documented record and field is in a typed table with its relations. A resource with no route of its own (carriers, freight methods, transaction types, ecommerce channels) or no detail route is filled from the parent responses that embed it.
- Tables are built in tier order on the sync registry (0069): one registry entry, one migration and tests per resource. Names come from one naming pass (0075): plural English `snake_case`, child tables `<parent singular>_<child plural>`, scan tables `<table>_scan`, foreign keys `<target singular>_id`.
- A polymorphic reference (invoice `origem`) is stored as data (`origin_type`, `origin_id`), never as a foreign key; the reference from the other side (order to invoice) is the relation. A self-reference (product parent, kit item) is a nullable foreign key filled after the parent row exists.
- A reference to something the API cannot read (`fornecedores[].id`, `contaContabil`, `idContaContabil`, `idOrigemVinc`) is a plain number with no foreign key and no join.
- `/contas-pagar` and `/ordem-servico` keep their list behaviour (the live shape is a page); the contract gap goes to `docs/olist-api.md`.
- Marker lists stay a `markers jsonb` column; a child table is added only when a query needs to filter on a marker.
- A response shape the contract does not document is captured by the coordinator with one read through the pilot Gateway, recorded as key structure only (no values), before the table is designed. Agents never call the live API.
- An update filter keeps the format the code sends today unless a live read proves another; the registry records the format per resource.

**Consequences.** The parity backlog is visible as the registry coverage test (0069). The groups of section 4 of `docs/replica-parity.md` become issues after 0069 and 0075 merge, two to four in parallel.

### D0070: Timestamps are stored in UTC and shown in the viewer's time zone, 24-hour clock

- Date: 2026-11-29
- Issue: 0072
- Category: Dashboard
- Status: accepted (developer)

**Context.** The developer, 2026-11-29: a time shown in another zone without a label is read as local and confuses the viewer. The database keeps UTC as good practice.

**Decision.** The database, the API and exports keep UTC. The dashboard renders every absolute timestamp through one component (`components.Time`): a `<time>` element with the RFC 3339 UTC value, a full UTC `title`, a labeled UTC fallback before Datastar runs, and a Datastar expression that writes the value with the browser's locale and time zone and a 24-hour clock (`hourCycle: 'h23'`). Relative values and durations keep their text. No settings menu for now.

**Consequences.** A test fails when a display time is formatted outside the component. A later settings menu changes only the component.

### D0071: Module capability sets come from the Olist application screen; tag-to-module assignments by logic

- Date: 2026-11-29
- Issue: 0080
- Category: Security
- Status: accepted (developer)

**Context.** D0065 made the module plus the capability the unit of permission, and 0073 offered read, insert/edit and delete for every module. The Olist application screen ("Permissões do aplicativo", reference PDF from the developer, 2026-11-29) shows the capabilities that Olist really offers per module: eight modules are read only and nine have no delete. The pinned OpenAPI does not say which module covers seven tags, and a manual check per module on the pilot was pending.

**Decision.**

- `internal/catalog/modules.json` gives each of the 28 modules its capability set, copied from that screen. A grant for a capability that a module lacks is rejected by the policy layer and is not offered by the dashboard.
- The seven open tags keep their module by logic (developer: where the data is used and which module is closest): Vendedores → `users` (a seller is a user with `tipo: "vendedor"`), Categorias de receita e despesa and Contas Financeiras → `cash`, Contas Bancárias → `bank_statements`, Tags de Produtos and Grupos de Tags → `products`, Meios de recebimento → `receiving_methods`. They are no longer marked unverified.
- Five `DELETE` routes sit in modules without delete (payable, receivable, purchase-order and service-order markers, a product in a price list). They edit their parent record, so they map to `insert_edit` through a reviewed per-operation override in `modules.json`.
- Migration 028 removes stored grants for capabilities that a module lacks and never widens a grant.

**Consequences.** A wrong assignment shows as an Olist 403 for a granted route; the fix is a data edit in `modules.json` plus a migration. The capability table in migration 028 is a frozen copy of the data at that time, as every migration is.

### D0072: A list read stays answerable while its resource syncs

- Date: 2026-11-29
- Issue: 0085 (P0085-1)
- Category: Architecture
- Status: accepted (coordinator)

**Context.** D0064 bounds the age of a list answer by the sync interval. After 0071 and 0074 the bound was exact, so the age passed it when the next cycle started, and a full sweep marked the list not ready from its first page. Every cycle of every resource then refused typed MCP list reads with `data_not_ready`, and told the client to wait the whole interval. Most resources have no update filter, so they sweep fully every cycle.

**Decision.**

- A cycle starts early by the last measured list duration plus a 5-second margin, so its observation normally completes before the previous one passes the bound. One rule for every resource.
- A running sweep does not revoke the last complete list observation. Rows that the sweep writes are newer valid observations, and a tombstone needs two complete sweeps, so the last complete sweep plus the newer writes is still a complete answer for a read that does not depend on the upstream list order. The new generation is published atomically when the sweep completes (a coverage switch, no staging copy of the data). Cursors stay valid until that publication.
- The typed MCP read uses the last complete generation. The HTTP mirror's default list, which keeps the upstream order, reads through during a full sweep.
- `data_not_ready.retry_after` is the expected time until the list is observed (1 to 60 s), not the interval.

**Consequences.** List call volume grows only by the early-start share (fixture: 4.000 to 4.114 calls per hour). An account whose scan was incomplete at upgrade needs one complete sweep before typed list coverage exists.

### D0073: Only the parent column owns a child collection

- Date: 2026-11-30
- Issue: 0087 (P0087-1)
- Category: Architecture
- Status: accepted (coordinator)

**Context.** D0067 declares every foreign key of a replica table as a relation, and the 0091 read model turned every relation from a child to its parent's table into a collection edge of the parent. A kit line and a production line name two products: the product that carries the list and the component. Both are foreign keys to `replica.products`, so the parent got two collection edges with one name, and both direct edges got the one reviewed relation name of the pair.

**Decision.**

- A relation forms the parent's owned collection edge only when its column is the child's parent column (`ResourceSpec.ParentColumn`). Any other relation to the same target is a plain reference: a forward edge and no collection edge, also no inverse edge.
- When a table has two or more relations to the same target, each forward edge is named from its column (`parent_product`, `product`). A table with one relation per target keeps its reviewed name.
- The parent relation comes first in `Relations`; the registry tests lock `ParentColumn` per child.

**Consequences.** Both foreign keys and both joins stay. No per-table branch in `internal/query`.

### D0074: A list read proves each observation by completion; a known-ID read by age

- Date: 2026-11-30
- Issue: 0100 (P0100-1)
- Category: Architecture
- Status: accepted (coordinator)

**Context.** The MCP refused list reads that used detail-only fields, owned collections or reference includes whenever a parent detail was older than the resource interval. On the pilot, 380 of 425 orders had older details, so `orders` with `items` never answered. Detail checks can take longer than the list interval, so an age check on every row contradicts D0072.

**Decision.**

- A list read proves each observation it uses on its own: a detail-only field or an owned collection (D0073) needs the row's detail loaded once and `detail_pending` false; a collection with its own fetch needs a completed fetch within the interval of its sync stage (receipts: the parent detail refresh policy, one hour), or the resource interval when the stage has none.
- A reference include proves the parent's foreign key by the observation that writes it (registry data): a key from the list page by the list, a key from the detail by the completion rule above. The target proves its own observations.
- Precondition: an owned collection is written in the same transaction as the parent detail, and `detail_pending` is set when the parent payload changes.
- A known-ID read keeps the age limit and loads on demand.
- The answer carries no data-age field yet; D0058 keeps freshness internal (follow-up if a contract field is wanted).

**Consequences.** Nested list reads answer during the first detail load and long detail sweeps. A list answer can include a detail that is older than the resource interval but complete; the sync keeps bounding it.

### D0075: The sandbox fake serves fictional documents

- Date: 2026-11-30
- Issue: 0101 (P0101-1)
- Category: Testing
- Status: accepted (coordinator)

**Context.** The 0101 sandbox fake answers every contract GET from the copied replica. The replica stores no document bytes (D0068).

**Decision.** For invoice IDs that exist in the seed, the fake serves fixed fictional document bytes with the content type of the contract. No document bytes come from real data.

**Consequences.** The sandbox tests document transport, not document content.

### D0076: The gate runs every contract test against the pinned contract

- Date: 2026-11-30
- Issue: 0113 (from the 0100 re-check)
- Category: Testing
- Status: accepted (coordinator)

**Context.** Contract tests (registry list-reference guard, olistfake contract test) skipped when `OLIST_SPEC` was unset. `.refs/` exists only in the primary checkout; the gate runs in `.workspaces/gate` and CI in a fresh tree, so neither ran them.

**Decision.** `scripts/test` finds the pinned contract (`OLIST_SPEC`, else the primary checkout's `.refs/olist-api-v3/swagger.json`, else in CI a download from the pinned URL), checks its SHA-256 against `catalog.SpecSHA256`, and exports `OLIST_SPEC`. A missing contract or a different hash fails the gate. Contract tests read it through one shared test helper and never skip silently in the gate. The contract is never committed.

**Consequences.** A wrong contract declaration fails the gate. CI needs network access to the contract URL; a new upstream contract fails CI until the pin moves (D0048).

### D0077: MCP tools list compact schemas; `describe` returns the full schema on demand

- Date: 2026-11-30
- Issue: 0115 (P0115-1)
- Category: Architecture
- Status: accepted (coordinator)

**Context.** The full-grant `tools/list` was 360 KB (read 145 KB, 143 writes 215 KB) and grew with every entity and write. Every client paid it in context per session.

**Decision.** `tools/list` keeps each tool's name, description, annotations and required argument names, and the read tool's root entity enum, with compact argument shapes. A read-only `describe` tool returns the full schema of one entity or one write tool, filtered by the caller's grants (D0065); an ungranted name answers like an unknown one. Server validation is unchanged (D0064 to D0066, write validation and stable keys). Compact and full forms come from one generator over the read model and the write catalog.

**Consequences.** Clients lose list-time validation and autocomplete for fields, predicates, relations and write bodies until they call `describe`. Errors name the entity or tool and point to `describe`. The listing grows by about one enum value or one compact tool per addition.

### D0078: The list refresh never waits for detail work

- Date: 2026-11-30
- Issue: 0114 (answers P0114-1)
- Category: Architecture
- Status: accepted (coordinator)

**Context.** One job per resource ran list, detail and finish in sequence, and the next list started only in finish. On the pilot the first invoice detail load ran for many hours (about 39 details per hour within the shared budget), so the last complete list aged far past its 15-minute interval and even list-only reads answered `data_not_ready`.

**Decision.** Each resource has a list job on its interval and on demand, and a separate detail job driven by `detail_pending` rows and the bounded sweep. They share no cursor; a list run does not reset detail progress and detail work does not hold the next list start. Only a completed list run creates detail rows; the scheduler never does. A due list job is claimed before any due detail job, with no fairness rule; one detail lease does a bounded batch and requeues, so a due list waits at most one batch. A list job never requeues itself in a loop: after a completed list run the next start is `max(started + interval - lead, completion + interval/2)`, where lead is the measured run duration plus a margin (the D0072 early start), so detail jobs run between lists. Only the one requeue after an invalidated sweep is immediate. Demand keeps that gap; a detail gap wakes the detail job. Lock order: account replica lock, then coverage, then job row. D0072 still holds: the last complete generation stays readable until a new one publishes. `initial_load_done` turns true once, at the first complete list observed with no detail pending, and is never reset.

**Consequences.** List-only reads stay within the list interval during long detail loads. Detail-only fields of pending rows still answer `data_not_ready` (D0074). Rejected: a longer age bound for list-only reads, because it serves day-old lists.

### D0079: Each owned collection carries its own observation

- Date: 2026-11-30
- Issue: 0105 (re-checks 3 to 5; applies to every owned collection)
- Category: Architecture
- Status: accepted (coordinator)

**Context.** The first rule (a null owned collection keeps the parent `detail_pending`) made a parent pending forever when an optional array is always omitted (simple products omit `kit`), and it did not cover list-only parents (quote templates), whose items stayed readable after `itens: null`.

**Decision.**

- Each owned collection (D0073) has its own observation per parent row: the time and revision of the last response that carried an array for it (`[]` included). Only an array sets it and may replace rows; `null` sets nothing and replaces nothing. An absent key is registry data per collection: `unknown` (default: no observation) or `empty` (only where the contract or a live capture shows Olist omits empty arrays). `detail_pending` covers the parent's own fields only.
- A read requires a collection's observation when it reads by known ID (with the age limit, D0074) or when it uses the collection to select or filter rows. A projection-only include in a list read returns every parent; embedded collections prove a list read by presence of the observation, not by age. A collection fetched by its own route keeps its stage interval.
- A sweep that leaves a collection without an observation keeps its normal schedule; demand does not loop on it.
- Rows stored before the observation columns existed take the parent's detail check time and revision in the migration; a parent never detailed stays unobserved.
- References: in a list item, an object without `id` (a partial summary) is no observation and keeps the stored key; in a detail it fails the observation. `null`, `0`, `"0"` and `{"id":0}` clear; numeric text is normalized.
- The mechanism is shared and registry-driven (`ResourceSpec.Collections`, `internal/replica/decoded`).

**Consequences.** One missing optional array no longer blocks reads of the parent. Follow-ups: shipment packages and other collections added before this rule adopt it; a per-row "unknown" marker for unobserved collections in projection-only includes.

### D0080: One budget setting per account: its share, with an environment default

- Date: 2026-11-30
- Issue: 0119 (developer decision)
- Category: Olist API
- Status: accepted (developer)

**Context.** The per-account share in the dashboard (D0057) was cut by a separate per-minute ceiling and a reserve from the environment, so the pilot share of 75% gave 30 calls per minute.

**Decision.** The budget of an account has one setting: its read and write share of the limit Olist reports. `GATEWAY_BUDGET_DEFAULT_READ_PERCENT` and `GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT` (default 50) set the share of an account with no dashboard value; a share set in the dashboard overrides it, up to 100%. No ceiling or reserve applies. Before Olist reports a limit, the base is the lowest documented Olist plan limit, a code constant. The removed variables (`GATEWAY_BUDGET_PER_MINUTE`, `GATEWAY_BUDGET_WRITE_PER_MINUTE`, `GATEWAY_BUDGET_RESERVE`) stop the Gateway at start.

**Consequences.** Room for other applications on the account is set by lowering the share. Refines D0032 and D0057.

### D0081: Live documents are available through the HTTP API and MCP

- Date: 2026-11-30
- Issue: 0121 (answers P0121-1)
- Category: Olist API
- Status: accepted (developer)

**Context.** D0068 fetches documents from Olist on each request, but only the invoice proof had a route, and MCP clients could reach none of the five routes the replica does not store (invoice XML, link and proof; shipment group labels and shipment labels). The developer requires every one of them in both the HTTP API and MCP.

**Decision.** The five document routes are catalog data with one live fetch path for HTTP and MCP: account resolution, module grants (D0065), the live rate-limit lane, upstream size and time limits, and per-kind response checks. HTTP serves the mirror paths under `/v1`. MCP has one read-only tool, `read_document`, with the kind, account and owner ID; text documents return as text and the proof as an embedded resource up to 128 KiB, with the HTTP route for larger files. No cache and no replica write (D0068 holds).

**Consequences.** Each document read costs one Olist call on the live lane. An agent finds the kinds through the tool listing and `describe`.

### D0082: MCP read surface after the agent usage report

- Date: 2026-11-30
- Issue: 0122, 0123
- Category: Architecture
- Status: accepted (developer)

**Context.** An agent tested the MCP on the pilot with about 280 calls (`.agents/scratch/report-review/`). Two reviews (gpt-6.2-sol, sonnet) found message and schema defects, and query gaps for business questions: dates, sort, period groups, seller, customer and product dimensions. The developer accepted the coordinator's recommendations and added the multiempresa identity rule.

**Decision.**
1. Pages state `has_more` explicitly. `total` is sent only when the caller asks for it (it costs a count). Refines D0063.
2. Replica bookkeeping (`olist_updated_at`) leaves the read surface. A public data-age field, if needed, comes with range coverage.
3. `describe` gives a flat relation map per entity (name, target, cardinality, default limit) and the full selector schema of a relation on demand. Detail-only fields are marked.
4. Date and status predicates, period groups (`day`, `week`, `month`), a group limit above 25, `order_by` on typed dates with the immutable ID as tie-breaker inside the cursor (refines D0064 paging), and answers per covered date range are one design (issue 0123, a proposal before code).
5. Seller and customer dimensions group and filter through the to-one relation; no copied columns. Order items become a root entity; the line total is quantity times unit price unless the Olist contract gives a total or discount per line.
6. Multiempresa identity. Under Olist multiempresa, accounts share contacts and products, but each account has its own Olist ID for the same record. The cross-account identity is the product `sku`, the contact `tax_id` (CPF or CNPJ) and, for a seller, the seller's CPF. Records stay one copy per account (D0050). A read over more than one account filters and groups by these business keys, never by an Olist ID. An Olist ID is valid only with its account.
7. A compact response (no `account` per row for a single-account read; no duplicate text copy when the client reads the structured result) is decided after a client check.

**Consequences.** Issue 0122 fixes the messages, money marks and schema text. Issue 0123 writes the design for item 4 to 6 and splits it into issues. Data that Olist v3 does not expose (bank account balance, commission on orders and sellers) stays out; the MCP says so.

### D0083: Business dates, window coverage and dimensions in MCP reads

- Date: 2026-11-30
- Issue: 0123 (answers P0123-1)
- Category: Architecture
- Status: accepted (developer, with changes)

**Context.** P0123-1 designs D0082 item 4 to 6: typed date and key predicates, coverage per calendar window, sort, period groups, group paging, dimensions through to-one relations, multiempresa keys, an `order_items` root, `total` on request and a compact `describe`.

**Decision.** P0123-1 is accepted, with these changes from the developer:
1. Personal data is returned as stored. `tax_id` is a normal field under the module grants (D0065): no opaque group identifier, no redaction in echoes. A separate proxy of the developer masks personal data before agents see it; the Gateway does not duplicate that.
2. A seller is the same person across accounts when the seller's CPF is the same. Seller groups and filters across accounts use that CPF. If the replica does not store it, the implementation adds it from the documented seller or contact model.
3. No `group_scope: "combined"`. A read over several accounts returns its groups per account, keyed by business keys (`sku`, `tax_id`, seller CPF); the agent adds totals across accounts. Stock is per account. The MCP does not compute what an agent can add.
4. The developer authorizes the live checks of the window mappings with the pilot credential, which Olist limits to reads. Each check is a manual, read-only step outside tests and the gate, recorded in `docs/status.md` with dates, counts and page facts only, never record values. A mapping proves coverage only after its check.
5. An invoice has a creation date and an authorization date (SEFAZ). The live check finds which date the list filter uses and which field holds each date. A window applies only to the date the filter really uses; the other date uses whole-list proof.

**Consequences.** Implementation follows the P0123-1 split (A to H), without the redaction and combined-scope parts. ARCH.md gains the window coverage, sort and dimension rules. Refines D0063 (total), D0064 (paging order) and D0072 (coverage unit).

### D0084: One budget share per account, with weekly time ranges

- Date: 2026-12-02
- Issue: 0139 (developer decision)
- Category: Olist API
- Status: accepted (developer)

**Context.** D0080 gives each account a read share and a write share. The developer wants one share for reads and writes, and a share that changes with the time of day: for example 10% in business hours and 90% at night.

**Decision.**
1. One share applies to reads and writes. `GATEWAY_BUDGET_DEFAULT_PERCENT` (1..100, default 50) replaces `GATEWAY_BUDGET_DEFAULT_READ_PERCENT` and `GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT`; a removed variable stops the Gateway at start and names the replacement. The read and write limits that Olist reports stay separate; the share applies to each.
2. Per account, the operator chooses one of two forms in the dashboard: "use the default" (the environment share, all the time), or a schedule. A schedule is a list of ranges, as many as the operator wants. Each range has a set of weekdays, a start time, an end time (minute precision) and a share of 1..100%. Times are in America/Sao_Paulo. A range whose end is not after its start crosses midnight into the next day.
3. A schedule covers the whole week: no gaps and no overlaps. The dashboard and the storage layer reject a schedule that leaves a gap or has an overlap, and name the first gap or overlap.
4. The budget changes its rate at each range boundary, without clearing blocks, tokens or queued work (same as a share change today). The dashboard shows the share in effect now and the effective calls per minute.
5. Migration: an account with an explicit share gets one range for the whole week with the lower of its read and write share (an explicit value with an inherited other side uses the explicit value). An account with no explicit share keeps "use the default".

**Consequences.** Replaces the read and write split of D0080; the rest of D0080 (no ceiling, no reserve, base limit before Olist reports one) still holds. Sync still uses what clients leave of the share in effect (D0057).


### D0085: The replica models every reference as a declared relation

- Date: 2026-12-02
- Issue: P0140 (developer decision)
- Category: Architecture
- Status: accepted (developer)

**Context.** Plan v5 of P0140 proposed to copy the customer summary of an order into the `orders` table, so that an orders read without the contacts grant could show it. The developer rejected this: the replica is a relational database, and its value is the relations between its tables.

**Decision.**
1. Each Olist record lives in the table of its own resource. A record that refers to another record stores the reference as a declared relation (`ResourceRelation`) to the target table, so that reads can filter, group and include through it. No column copies data of another resource.
2. A reference that Olist sends in a payload and that the replica can resolve is a declared relation, not only raw JSON.
3. Exception: a legal document keeps the data as it was when it was issued. An invoice keeps the recipient data as authorized by SEFAZ (migration 035) **and** a relation to the contact, for the current data. These columns are data of the document, not copies.
4. Without the grant of the related module, a read shows only the related record's Olist ID (the relation key). The related fields come only through `include`, filters or groups, under that module's grant (refines P0140 decision 3).

**Consequences.** Extends D0082 item 5 ("no copied columns") to the whole replica. P0140 plan v6 drops the orders projection. An audit lists the references that are not declared relations yet; the coordinator creates issues from it.


### D0086: MCP tools and hierarchical grants grouped by Olist module and capability

- Date: 2026-12-03
- Issue: 0140, 0141, 0142, 0143, 0144 (P0140, developer decision)
- Category: Architecture
- Status: accepted (developer)

**Context.** The MCP server exposed 146 tools (`read`, `describe`, `read_document`, and 143 write tools), and credential grants stored independent rows per capability. End users could not toggle tools by Olist module and capability in the MCP client without overwhelming tool lists and token cost.

**Decision.**
1. **Hierarchical grants.** Each `(credential, account, module)` stores one capability level (`read`, `insert_edit`, or `delete`), where higher levels include lower levels (`delete >= insert_edit >= read`), matching the Olist application permission screen. Fixed filters stay keyed by operation ID. Modules offer only levels that have at least one catalog operation or read root. Cutover uses a read-only preflight approval digest, `LOCK TABLE`, fail-closed startup without `GATEWAY_GRANT_SNAPSHOT`, and `grant_migration_losses` archival.
2. **Module × capability tool set (56 tools).** Expose `<module>_read` (26), `<module>_write` (19), `<module>_delete` (10), and shared `describe` (1), built from the catalog and read model. Documents move into `<module>_read` (`invoices_read`, `shipping_read`). Client tool switches control which tools the agent sees; credential grants enforce data isolation on every call.
3. **Synthetic `<relation>_id` reference keys.** Every declared forward to-one relation exposes `<relation>_id` under the owning entity's module grant via an account-local `LEFT JOIN` selecting only `target.olist_id` (amends `ARCH.md:145`), without target grants, fixed filters, payload columns, or freshness checks. Target-table change counters conservatively invalidate open cursors when `<relation>_id` is used.
4. **Discovery, runtime validation, and `describe`.** Separate compact discovery schemas (`< 50,000 B` hard bound, `<= 45,000 B` target on real transport, all four annotations serialized) from envelope-only runtime schemas so grant resolution precedes strict field/body validation and unknown/denied/wrong-module selectors return unified public refusals. `describe` supports `entity`, `action`, `document`, `relations`, `property` subsection selection, `$defs` deduplication, and AEAD-authenticated stateless pagination (Mode 1 fragments, Mode 2 chunks).
5. **Write parity.** `<module>_write` and `<module>_delete` accept native JSON or JSON-string `body` (2 MiB decoded `writes.MaxBodyBytes`, 4 MiB wire cap for escaped strings) while preserving the existing outgoing-request fingerprint for JSON and multipart replays.

**Consequences.** Replaces related parts of D0051, D0062, D0065 (grants by module and capability), D0077, and P0138-1. Amends `ARCH.md:145` for project-only scalar reference-ID lookups. Single-step cutover with no legacy tool aliases. Full specification in `.agents/scratch/mcp-modules/plan.md` (v11).


### D0087: OAuth callback authenticates only (no `/info` check), logs every failure, and never returns 502 to the browser

- Date: 2026-12-03
- Issue: 0148 (developer decision)
- Category: Olist API
- Status: accepted (developer)

**Context.** During real multi-account onboarding behind Cloudflare Tunnel, `CompleteAuthorization` called `GET /public-api/v3/info` after the OAuth token exchange, failed silently without logging the cause, and the dashboard callback returned HTTP `502 Bad Gateway` on the HTML redirect page. Cloudflare intercepted the `502` and replaced the dashboard redirect with a generic Cloudflare error page, hiding the error from the operator. Calling `/info` during OAuth also mixes authentication with data-endpoint permissions: an account that does not grant `/info` could never authenticate.

**Decision.**
1. **No `/info` call during OAuth callback.** OAuth authorization only validates the state, exchanges the authorization code for tokens, validates the token response, and stores the tokens. Any endpoint permission or data error is handled later by sync or reads, never by blocking OAuth authentication.
2. **Structured logging on every authorization failure.** `oauth.Manager.CompleteAuthorization` logs every failure with `stage` (`state`, `provider_error`, `code`, `credentials`, `exchange`, `token_response`, `save_tokens`), `account_id` (when known), upstream `http_status` (when present), and a sanitized `reason` — never logging tokens, client secrets, or personal data.
3. **Browser callback never returns `502` on dashboard redirect.** When the account `slug` is known, `dashboard.callback` returns `200 OK` for `callbackRedirect` so reverse proxies (Cloudflare) never replace the redirect page; the recorded failure is displayed on the account card. When `slug` is unknown, return `400 Bad Request` for invalid state/request errors (never `502`).

**Consequences.** Refines D0031 and supersedes the OAuth-callback `/info` company-identity check of D0036 (explicit developer decision: authentication must not depend on data-endpoint permissions). `SaveTokens` no longer requires an Olist `/info` identity payload to save tokens (optional/nil identity). Existing accounts keep their stored data; `mozarlandia`, `crixas`, and accounts without `/info` permission can authenticate cleanly and report clear diagnostics if any OAuth step fails.


### D0088: Budget schedule ranges apply within each selected weekday, with a project-styled 24-hour time picker

- Date: 2026-12-04
- Issue: 0150 (developer decision)
- Category: Olist API
- Status: accepted (developer)

**Context.** Under D0084, a range whose end was earlier than its start (such as `Mon–Fri 19:00–07:00`) spilled into the following calendar day (`Sat 00:00–07:00`) while leaving `Mon 00:00–07:00` uncovered. Operators expect `Mon–Fri 07:00–19:00` + `Mon–Fri 19:00–07:00` + `Sat–Sun 00:00–24:00` to cover 100% of the week with no gap and no overlap. Replacing `<input type="time">` with plain text inputs also removed the clock picker UI; the dashboard needs a custom 24-hour time picker matching the project's `DateTimeInput` component styling.

**Decision.**
1. **Within-day range semantics.** Each budget range applies strictly within each selected weekday `d` (never spilling into unselected days):
   - `Start < End` (or `End == 24:00` / `00:00` with `Start > 0`): covers `[Start, End)` (or `[Start, 1440)`) on day `d`.
   - `Start > End` with `End > 0` (e.g. `19:00–07:00`): covers the wrap-around hours **within day `d`**, i.e. `[00:00, End)` and `[Start, 24:00)` on day `d`.
   - `Start == End` (e.g. `00:00–00:00` or `00:00–24:00`): covers the full day `[00:00, 24:00)` on day `d`.
2. **Project-styled 24-hour time picker (`components.TimeInput`).** Build a reusable 24-hour time input + popover picker in `internal/web/components/` following `DateTimeInput` (`date_time.templ`): themed `popover="auto"` card (`bg-card`, `border`, `text-foreground`, `shadow-lg`), Solar clock icon trigger, 24-hour hour (`00`–`23`, plus `24:00` for End) and minute selection, Datastar-only (D0060), zero native `<input type="time">` AM/PM popup, and direct `HH:MM` keyboard typing with full no-JS fallback.

**Consequences.** Refines D0084 item 2 (replaces cross-midnight next-day spillover with within-day wrap-around on each selected weekday). Keeps the existing JSON storage format and migrations unchanged.


### D0089: Budget schedules use a base share plus exception windows with a read-only weekly preview

- Date: 2026-12-04
- Issue: 0151 (developer decision)
- Category: Olist API
- Status: accepted (developer)

**Context.** Requiring operators to partition all 168 hours of the week manually creates unnecessary gap-validation errors when they only want to set a normal share and a few peak or weekend windows. Independent research across real bandwidth/quota editors confirmed that a base share plus non-overlapping exception windows eliminates gap errors, and a read-only 7-day visual preview makes active shares, base coverage, and overlaps immediately obvious.

**Decision.**
1. **Base share plus exception windows.** A budget schedule consists of a `base_share` (`1–100%`, applied to all minutes not covered by any exception window) and zero or more non-overlapping exception ranges (using D0088's within-day weekday semantics). Uncovered minutes fall back to `base_share`, so gap errors no longer exist; only overlapping exception windows are rejected.
2. **Backward-compatible JSON storage (schema-only migration 061, answers P0151-1).** Migration `061` updates the `CHECK` constraint on `accounts.budget_schedule` (from migration 059) to accept `NULL`, a legacy nonempty JSON array (`[]BudgetRange`), or the new JSON object form (`{"base_share": N, "ranges": [...]}`). Existing rows stay untouched; `accounts.BudgetSchedule` JSON unmarshaling accepts both formats, new saves write the object format, and reset stores `NULL`.
3. **Read-only 7-day weekly preview.** The dashboard schedule editor renders a read-only 7-row (Mon–Sun) 00:00–24:00 visual preview built from the same expansion helper that runs validation and runtime evaluation, labeling each band with its share percentage (never color alone) and highlighting overlaps.
4. **Reset to environment default.** Operators can return an account with a saved fixed share or schedule back to the environment default (`GATEWAY_BUDGET_DEFAULT_PERCENT`).

**Consequences.** Refines D0084 item 3 (replaces full-week gap rejection with base-share fallback; overlap rejection stays strict) and builds on D0088 (`TimeInput` 24-hour picker and within-day range semantics).
