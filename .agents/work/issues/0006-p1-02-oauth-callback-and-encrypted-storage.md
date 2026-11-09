# 0006: P1-02 OAuth callback and encrypted token storage

- status: open
- agent: -
- branch: issue/0006-oauth-callback
- depends-on: 0005, 0004
- touches: internal/oauth, internal/olist, internal/storage, cmd/gateway
- docs: ARCH.md, docs/status.md
- decision-ids: D0051-D0060

## Goal
Authorization code flow with `state`, callback, token exchange and atomic storage. See `PLAN.md` section 6.2.

## Acceptance criteria
- [ ] `state` is random, expires, is single-use and is bound to the account.
- [ ] Callback exchanges the code and stores access token, refresh token and expiry in one transaction.
- [ ] Tests use a fake Olist OAuth server. No real endpoint is called in tests.
- [ ] Endpoint URLs come from configuration until P0-04 confirms them.

## Notes
Blocked in part by 0004 for the real endpoint values.

## Log
- Not started.

## Follow-ups
- none

## Result
