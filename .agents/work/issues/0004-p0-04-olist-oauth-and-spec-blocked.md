# 0004: P0-04 Olist OAuth flow and official spec

- status: blocked
- agent: -
- branch: issue/0004-olist-oauth-spec
- depends-on: -
- touches: docs/olist/, docs/status.md
- docs: docs/status.md
- decision-ids: D0031-D0040

## Goal
Confirm the Olist OAuth endpoints, token lifetime, refresh behavior and redirect rules, and find or write the OpenAPI contract. See `PLAN.md` P0-04.

## Acceptance criteria
- [ ] Authorization and token endpoints confirmed in Olist documentation, with the page URL.
- [ ] Token lifetime and refresh rotation confirmed by one live test with an authorized account (manual step).
- [ ] Official OpenAPI document located, or a minimal spec written from official docs only.

## Notes
Blocked: needs an authorized Olist account and a developer decision on the app setup (max 5 apps per account, redirect URL). Documentation parts that do not need an account can proceed.

## Log
- Olist help page (API V3 apps) read: OAuth2 with `client_id`, `client_secret` and `redirect_url`; rate limits per account per minute, read and write counted separately and shared by all apps of the account; extensions of +120/+80 and +240/+160 per minute; max 5 apps per account.

## Follow-ups
- none

## Result
