# References

The other files in `.refs/` are not versioned. This file is, so that anyone can fetch the same references again. Each row names one reference: what it is, where it comes from, and the exact commit we use.

Rules:

- Add a row when you add a reference. Update the commit in the same change that updates the checkout.
- Always pin a full commit hash, never a branch or a tag alone. Add the tag in the notes if it helps.
- Put each reference in its own directory in `.refs/`, named as in the `directory` column.
- References are read-only. Never modify them.

| directory | project | url | commit | purpose |
| --- | --- | --- | --- | --- |
| Bundle only | Datastar, tag `v1.0.5` | https://github.com/starfederation/datastar | `fb03989a5fbb5584d15198e1a4bac151a848ef08` | Browser bundle in `internal/web/assets/`. SHA-256 in the asset README. MIT. |
| Used icons only | Solar Icons, Linear | https://github.com/saoudi-h/solar-icons | `93adbd26f653825f1193c258e1bdce084692e865` | Dashboard inline SVGs and favicon. CC BY 4.0, 480 Design. |
| `datastarui/` | DatastarUI | https://github.com/CoreyCole/datastarui | `feb9af0c58ade31f8fefc1443b7e7e15ad413242` | Source of the dashboard components. No releases or tags. MIT. |
| `impeccable/` | Impeccable, tag `skill-v4.11.1` | https://github.com/pbakaus/impeccable | `2fc5e1459efbbf06d92c7306517c286bf12490cf` | Source of the Operate-mode, layout, polish and copy guidance condensed into `.agents/skills/dashboard-ui*`. Apache-2.0. |
| `olist-api-v3/` | Olist ERP API v3 OpenAPI (`swagger.json`, OpenAPI 3.0.0, API 3.1) | https://erp.tiny.com.br/public-api/v3/swagger/swagger.json | sha256 `5a2bc5456c4f1965e34c7caf1e5eb16a5ffe7f232fc8a7d3c78f6abd9ebefc66` (fetched 2026-11-28, same as `docs/olist-api.md`) | The API contract; source of `internal/catalog`. Not a git project, so the pin is the SHA-256. `operations/` and `schemas/` are a split copy for the XERJ index (`python3 -I ~/.config/xerj/tools/split-openapi.py swagger.json .`). No licence file: contract only, never commit it. |
| `deeporg/` | deeporg (formerly GraphJin), tag `v3.28.0` | https://github.com/dosco/deeporg | `5cf7a98010c592dd2b926cf5209cac0b447c1c3f` | Reference for a typed query surface compiled to one SQL statement, and for module and role scopes enforced in the compiled plan. Study only: never copy the engine (review A4). Apache-2.0. |
| `mcp-dir-olist-mcp/` | mcp-dir/olist-mcp, tag `v0.1.0` | https://github.com/mcp-dir/olist-mcp | `be6723cdbf65047cbf2ff21d83108a10855aa8fd` | Reference for an agent-facing Olist MCP surface: 179 endpoint tools plus a tool-finder, the shape A1 and R1 reject. MIT. |
| `datacore/` | ErickSantos2002/DataCore | https://github.com/ErickSantos2002/DataCore | `5aecf770dcf5e018d14c2d0ef24785524c36536d` | Reference for Olist/Tiny data modelling and analytics: stock, receivables and cash projection in SQL and dbt. No licence file: adapt the approach, never copy the code. |

## Fetching

Fetch a missing reference at its pinned commit, for example:

```sh
git clone <url> .refs/<directory>
git -C .refs/<directory> checkout <commit>
```

With Jujutsu: `jj git clone <url> .refs/<directory>`, then `jj -R .refs/<directory> new <commit>`.

## XERJ corpora

Reference corpora that agents search with `xerj code <corpus>` (skill: `.agents/skills/xerj-code/SKILL.md`). The clones live outside the repository, in `~/.xerj-code/corpora/<corpus>/`, read-only; `corpus.json` there records the same commits. Add or move a row in the same change that adds or refreshes a corpus (`xerjctl ref add|update`).

| corpus | domain | project | url | commit | licence | reuse | indexed |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `olist-api` | Olist API contract | Olist ERP API v3 OpenAPI, split per operation and schema | `.refs/olist-api-v3/` (see above) | sha256 `5a2bc545…` | none stated | contract only | 2026-11-28 |
| `olist-erp` | Olist / Tiny ERP integrations | mcp-dir/olist-mcp: MCP server listing for the Olist Tiny API v3 (README, manifests, skill) | https://github.com/mcp-dir/olist-mcp | `be6723cdbf65047cbf2ff21d83108a10855aa8fd` | MIT | copy with attribution | 2026-11-29 |
| `olist-erp` | Olist / Tiny ERP integrations | ErickSantos2002/DataCore: Tiny ERP data system (FastAPI back end, React front end, dbt) | https://github.com/ErickSantos2002/DataCore | `5aecf770dcf5e018d14c2d0ef24785524c36536d` | none found | approach only, never copy code | 2026-11-29 |
| `mcp-go` | MCP protocol | Official Go SDK for the Model Context Protocol | https://github.com/modelcontextprotocol/go-sdk | `13d3c71f7f58d668d74ed67df680e686e9e09709` | Apache-2.0 | adapt the approach (own MCP server, `ARCH.md`) | 2026-11-28 |
| `dashboard-ui` | dashboard | DatastarUI, Impeccable (local clones of `datastarui/` and `impeccable/` above) | see rows above | same commits as above | MIT, Apache-2.0 | as above | 2026-11-28 |
| `dashboard-ui` | dashboard | datastar-go: Go SDK of Datastar (module `github.com/starfederation/datastar-go`) | https://github.com/starfederation/datastar-go | `60dc10ebdaad3207d71e4bd8c1f158e65bb4acb0` | MIT | copy with attribution | 2026-11-28 |
| `go-vulndb` | security of Go modules | Corpus Hub pack of the Go vulnerability database (signed pack, verified at pull) | https://hub.xerj.org/ (upstream https://github.com/golang/vulndb) | pin `5cd8418cf9c867d344fda07a73ea844b0f34bca2` (2026-10-05) | BSD-3-Clause | facts with attribution | 2026-11-28 |
| `deeporg` | agent query surface | dosco/deeporg: GraphQL-like query compiler over SQL with role, source-access and grant scopes (formerly GraphJin) | https://github.com/dosco/deeporg | `5cf7a98010c592dd2b926cf5209cac0b447c1c3f` | Apache-2.0 | adapt the approach, never copy the engine (A4) | 2026-11-29 |
