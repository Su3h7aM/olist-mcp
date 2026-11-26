# 0017: Operation catalog generated from the OpenAPI document

- status: in-progress
- agent: terra
- branch: issue/0017-catalog
- depends-on: -
- touches: internal/catalog (new), internal/proxy (route matching), internal/proxy/routegen (removed), docs/olist-api.md (allowlist section)
- docs: docs/olist-api.md

## Goal
Apply D0044. Replace `routes.txt` and `routegen` with a catalog of all operations, generated from the canonical OpenAPI document, that the proxy, the permissions (0018) and the dashboard (0020) use.

## Acceptance criteria
- [ ] Generator (`go generate` in `internal/catalog`) reads the spec (path from `OLIST_SPEC`) and writes `catalog_gen.go`: for each operation the operation ID, method, path template, tag, summary, whether the success response is JSON, and its query parameters (name, type, enum values, array or not, description). Path parameters with their type. Deterministic output (sorted), gofmt-clean.
- [ ] Handles both forms seen in the spec: inline parameters and `$ref` to `components/parameters`, and the non-standard keys (`parameter`, `x-enumDescriptions`); see `docs/olist-api.md`.
- [ ] A small typed API: list operations, find an operation by method + escaped path (segment match as today: literals equal, path parameters digits only unless the spec says otherwise), look up a query parameter and validate a value against its type and enum.
- [ ] The proxy uses the catalog for matching (`GET` operations with JSON responses only, as today); `routes.txt` and `routegen` are removed. Every proxy security test still passes.
- [ ] A test checks that the generated file was built from the spec whose SHA-256 is in `docs/olist-api.md` (store the hash in the generated file).
- [ ] `docs/olist-api.md` allowlist section updated: how to regenerate, what is excluded and why.

## Notes
The local copy of the spec is `.agents/scratch/0004/tiny-swagger.json` (check its SHA-256 against `docs/olist-api.md`). Write operations (POST, PUT, DELETE) are in the catalog too, marked by method; they are never forwarded (G4). No new modules.

## Log

- Verified the canonical spec SHA-256 and the proxy test baseline.

## Follow-ups

## Result
