# Research 0070: extraction of the `GET` surface

Evidence for `docs/replica-parity.md`. The document is the map; this directory holds the raw extraction it was written from, so a reader can re-check a row without reading 89 operation files.

## `operations.tsv`

One row per documented `GET` operation of the pinned contract: operation ID, path, kind, tag, response item model and query parameters. `kind` follows the route shape as defined in `docs/replica-parity.md`; `-` means "none documented".

## How the extraction was made

Source: `.refs/olist-api-v3/swagger.json`, SHA-256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66` (the value recorded in `docs/olist-api.md:9`).

1. List the `GET` operations and their tags:

   ```sh
   jq -r '.paths | to_entries[] | select(.value.get) | [.key, .value.get.operationId, (.value.get.tags[0]//"-")] | @tsv' .refs/olist-api-v3/swagger.json
   ```

2. Resolve every `$ref` (including `allOf` parts) and walk the `200` schema; for a list, walk `itens.items`. This gives the leaf path, its type, its `$ref`, and whether the parent model lists it in `required` or marks it `nullable`. That walk is where sections 2.2 and 3.1 of the document come from: 89 operations, 234 reference-bearing fields, 1 of them `required`.

3. Read the update-date filter of each list operation from its own operation file in the `olist-api` corpus (`olist-api-v3/operations/`), because the parameter descriptions live there.

The walk was a read-only script; it is not part of the repository, and it changes nothing. A reader who needs the same data can repeat steps 1 and 2 with `jq` and a JSON walker of their choice.

## What this directory does not contain

- No copy of the OpenAPI document: `docs/olist-api.md:9` states that the document is not stored in the repository.
- No live response, no token, no account data. No call to the Olist API was made for issue 0070.
