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
- Status: accepted | superseded by D0002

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

### D0002: DeepORG pinned to v3.23.1

- Date: 2026-11-26
- Issue: 0001
- Category: Upstream DeepORG
- Status: accepted

**Context.** `PLAN.md` names GraphJin, but the project is now published as DeepORG (`github.com/dosco/deeporg`, CLI `deeporg`, alias `graphjin`). The latest release is `v3.23.1`, tag commit `a1d7da65c1410935747ae9fab2bdcd21fda62d45`, license Apache-2.0. The install script downloads release archives named `deeporg_<version>_<os>_<arch>`.

**Decision.** Pin the upstream to tag `v3.23.1` and to that full commit. The source is in `.refs/deeporg` (read-only, listed in `.refs/REFERENCES.md`). The configuration reference is its `CONFIG.md` at that commit. The container image tag and digest are fixed in issue 0002 after the image is pulled and checked.

**Consequences.** Upgrades need a new decision and a re-run of the spike. Docs on the website may describe a newer version; the pinned source wins.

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

### D0011: The Gateway performs Olist OAuth; DeepORG uses a fixed service credential

- Date: 2026-11-26
- Issue: 0002
- Category: Security
- Status: accepted

**Context.** Olist uses OAuth 2.0 per account (`client_id`, `client_secret`, `redirect_url`, see the Olist help page on API V3 applications). DeepORG's OpenAPI auth schemes are `bearer`, `basic`, `api_key`, `oauth2_client_credentials` and `token_exchange` (`CONFIG.md`, OpenAPI section). It has no `authorization_code` flow. Per-request credential pass-through is documented as not yet working (`token_from_request` is "reserved").

**Decision.** The Gateway runs the authorization code flow, stores and refreshes the tokens, and calls Olist. DeepORG authenticates to the Gateway with one static bearer token, read from a secret file. Olist tokens and client secrets never reach DeepORG or an agent.

**Consequences.** The Gateway is the single place for Olist credentials. The service token must be rotated by an operator. DeepORG's per-user RBAC still decides which agent may call which account source.

### D0021: DeepORG response cache behavior verified from source

- Date: 2026-11-26
- Issue: 0003
- Category: Caching
- Status: accepted

**Context.** `CONFIG.md` describes an in-memory LRU response cache, on by default, with `caching.ttl` (default 3600 s) and `caching.fresh_ttl` (default 300 s). Cache entries are keyed by operation name, query, variables, role and database scope. Anonymous queries are not cached. Source reading (`core/cache_key.go`, `core/cache_fragment.go`, `core/remote_join.go`, `core/gstate.go`, tag `v3.23.1`) shows:

- Remote fragments from OpenAPI roots are cached too. Their key includes role, namespace, query name, source, scope (spec key), operation fingerprint, id and selection.
- A remote fragment is not stored when the bridge uses the caller's own credentials. `UsesRequestCredentials` (`core/openapi/request_headers.go`) is true only for `bearer` or `api_key` with `token_from_request` set. A static bearer token, basic auth and OAuth2 client credentials do not set it.
- The TTL is global. Only the filesystem source has per-source cache options in the code path read.

**Decision.** Use the response cache with named operations only. Accept that TTLs are global. Per-resource TTLs from `PLAN.md` are not configurable in v3.23.1 and are not promised. The final cache setting (global TTL, or cache disabled) is decided after the runtime test in issue 0003 counts upstream calls.

**Consequences.** Cache isolation by account depends on the spec key (scope) being unique per account. The spike must test it with two accounts that share IDs. Agents must send named operations to benefit from the cache.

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

**Context.** The developer wants the Gateway to serve more than DeepORG. Example: a debt-collection partner must read only the overdue receivables of the six accounts, through one API, instead of handling six Olist OAuth logins. D0038 has one static service bearer for one caller. Supersedes the service-authentication part of D0038.

**Decision.**

- Callers are **credentials** stored in PostgreSQL: name, status (active, revoked), SHA-256 hash of a random bearer token (shown once at creation, never stored in clear), a short prefix for display, timestamps. DeepORG is one credential among others.
- A credential has **permissions**: a set of accounts (by slug) and a set of operations from the operation catalog (D0044). An operation that is not granted gives `403`; an account that is not granted gives the same response as an unknown account (`404 account_not_found`: same status, headers and body), so a credential cannot discover other accounts.
- An operation grant can carry **fixed filters**: query parameters with a fixed value, taken from the parameters that the catalog lists for that operation and validated against their type and enum. The Gateway always applies them. A caller that sends a fixed parameter gets `403`. Filters apply to the request only; a detail route (`/x/{id}`) cannot be filtered, and the dashboard warns when such a route is granted next to a filtered list.
- The permission knows the HTTP method of each operation, so read and write are distinct. The Gateway forwards only `GET` until a later decision enables writes (G4); write operations are shown but cannot be granted.
- An optional per-credential request rate per account, inside the account budget, so one credential cannot use all of an account's budget.
- Logs, metrics and the audit trail name the credential.

**Consequences.** One Gateway serves DeepORG and partners. Permissions do not depend on hard-coded Olist routes: a new spec gives a new catalog. Filtering by response content (for example on detail routes) is not supported.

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
**Consequences.** Operators expose only the callback listener through the ingress. A later need for histograms with many series or exemplars may justify the Prometheus client, with a new decision.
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

**Context.** The developer wants the Gateway to serve more than DeepORG. Example: a debt-collection partner must read only the overdue receivables of the six accounts, through one API, instead of handling six Olist OAuth logins. D0038 has one static service bearer for one caller. Supersedes the service-authentication part of D0038.

**Decision.**

- Callers are **credentials** stored in PostgreSQL: name, status (active, revoked), SHA-256 hash of a random bearer token (shown once at creation, never stored in clear), a short prefix for display, timestamps. DeepORG is one credential among others.
- A credential has **permissions**: a set of accounts (by slug) and a set of operations from the operation catalog (D0044). An operation that is not granted gives `403`; an account that is not granted gives the same response as an unknown account (`404 account_not_found`: same status, headers and body), so a credential cannot discover other accounts.
- An operation grant can carry **fixed filters**: query parameters with a fixed value, taken from the parameters that the catalog lists for that operation and validated against their type and enum. The Gateway always applies them. A caller that sends a fixed parameter gets `403`. Filters apply to the request only; a detail route (`/x/{id}`) cannot be filtered, and the dashboard warns when such a route is granted next to a filtered list.
- The permission knows the HTTP method of each operation, so read and write are distinct. The Gateway forwards only `GET` until a later decision enables writes (G4); write operations are shown but cannot be granted.
- An optional per-credential request rate per account, inside the account budget, so one credential cannot use all of an account's budget.
- Logs, metrics and the audit trail name the credential.

**Consequences.** One Gateway serves DeepORG and partners. Permissions do not depend on hard-coded Olist routes: a new spec gives a new catalog. Filtering by response content (for example on detail routes) is not supported.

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
- Issue: 0002, 0010, 0011
- Category: Security
- Status: accepted (developer)

**Context.** G4 and `PLAN.md` sections 1, 7 and 13 made the product read-only, with writes as an optional extension after v1.0. The developer needs a complete MCP: an agent reads products and also, for example, creates an orçamento (`POST /orcamentos`) in Olist.

**Decision.**

- The target is the whole Olist API: every operation the API offers (GET, POST, PUT, PATCH, DELETE) is reachable through the Gateway and through the MCP. Nothing is excluded by design. Only operations that the transport cannot carry (for example binary responses) are documented as gaps.
- Access is limited by configuration, not by the product: each Gateway credential is granted accounts and operations (D0041), . A write or delete is never granted by default. The operator grants it per credential, account and operation in the dashboard.
- Order of work: reads first (the current v0.1 path), then writes. The design of each step must not block writes later.
- Confirmation before a write is the job of the MCP host (the client where the developer configures the MCP). The MCP must let the host tell reads from writes and deletes (tool annotations `readOnlyHint`, `destructiveHint`, or separate tools). The Gateway does not ask for a confirmation.
- Writes are never retried automatically by the Gateway after an uncertain result (a request that may have reached Olist). Every write leaves an access-log row with its result.
- Tests use the fake Olist only. No Olist test account exists; a live write check is a manual step on production with a test record that is deleted afterwards, recorded in `docs/status.md`.

**Consequences.** Supersedes G4 and the read-only parts of `PLAN.md` (sections 1, 7 and 13). The Gateway must forward non-GET methods with a request body, a body size limit and content-type checks. Write operations are part of the catalog from the start. The cache must not serve stale data after a write. Open: the MCP shape of each write (issue 0029).
