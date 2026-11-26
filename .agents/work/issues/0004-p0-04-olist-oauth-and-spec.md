# 0004: P0-04 Olist OAuth flow and official spec

- status: blocked
- agent: -
- branch: issue/0004-olist-oauth-spec
- depends-on: -
- touches: docs/olist-api.md, docs/status.md, .agents/DECISIONS.md
- docs: docs/olist-api.md, docs/status.md
- decision-ids: D0031-D0040

## Goal
Confirm the Olist OAuth endpoints, token lifetime, refresh behavior and redirect rules, and find or write the OpenAPI contract. See `PLAN.md` P0-04.

## Acceptance criteria
- [x] Authorization and token endpoints confirmed in Olist documentation, with the page URL (`docs/olist-api.md`).
- [ ] Token lifetime and refresh rotation confirmed by one live test with an authorized account (manual step). Lifetimes are documented (4 h / 1 day); rotation is not.
- [x] Official OpenAPI document located (`docs/olist-api.md`).

## Notes
Documentation part done. Still blocked: the live test needs an authorized Olist account and the redirect URL.

## Log
- Olist help page (API V3 apps) read: OAuth2 with `client_id`, `client_secret` and `redirect_url`; rate limits per account per minute, read and write counted separately and shared by all apps of the account; extensions of +120/+80 and +240/+160 per minute; max 5 apps per account.

- 2026-11-26: Read the official docs at `api-docs.erp.olist.com` (index `llms.txt`): app creation, OAuth (Keycloak realm `tiny`, endpoints, 4 h access token, 1 day refresh token), request limits (`X-RateLimit-*` headers), webhooks, own-use rules. Downloaded the OpenAPI document. Recorded in `docs/olist-api.md`, D0031 and D0032.
- 2026-11-26: Earlier, I probed guessed URLs on the docs site and wrongly reported that the OAuth flow was not documented. The guide pages document it.

- 2026-11-26: Read every page in `llms.txt` (387 pages) and the Keycloak metadata of realm `tiny`. Added changelog 3.1.3 (any user can log in), PKCE S256, revocation endpoint, `offline_access`, and the API error body. Added PKCE and revocation to D0031. Rotation, token errors, over-limit status and maximum `limit` are in no page.

- 2026-11-26: Searched all pages again with Portuguese terms; my first keyword search used mostly English terms. New: `api-v2/limites` gives `429`, `x-limit-api`, 100 records per query and 1/4 concurrency for API v2 only. Recorded as a hint, not a v3 fact.

- 2026-11-26 (coordinator): first live authorization of the pilot account `empresa_01` succeeded. PKCE S256 accepted, loopback HTTP redirect accepted, `expires_in` about 4 h and `refresh_expires_in` 1 day returned, `GET /info` returned 200. Recorded in `docs/olist-api.md`. Rotation and the other open items need the refresh code of issue 0007 and the proxy wiring of 0009.

## Follow-ups
- Live test with one authorized account, still open: refresh rotation, token endpoint errors, over-limit status code, maximum `limit`, revocation, `offline_access`. Done: PKCE acceptance, lifetimes, loopback redirect.

## Result
