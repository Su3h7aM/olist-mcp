# References

The other files in `.refs/` are not versioned. This file is, so that anyone can fetch the same references again. Each row names one reference: what it is, where it comes from, and the exact commit we use.

Rules:

- Add a row when you add a reference. Update the commit in the same change that updates the checkout.
- Always pin a full commit hash, never a branch or a tag alone. Add the tag in the notes if it helps.
- Put each reference in its own directory in `.refs/`, named as in the `directory` column.
- References are read-only. Never modify them.

| directory | project | url | commit | purpose |
| --- | --- | --- | --- | --- |
| `deeporg/` | DeepORG (formerly GraphJin), tag `v3.23.1` | https://github.com/dosco/deeporg.git | `a1d7da65c1410935747ae9fab2bdcd21fda62d45` | Upstream MCP/GraphQL engine. Source of truth for the configuration checks in `docs/spike.md`. Apache-2.0. |
| Bundle only | Datastar, tag `v1.0.5` | https://github.com/starfederation/datastar | `fb03989a5fbb5584d15198e1a4bac151a848ef08` | Browser bundle in `internal/web/assets/`. SHA-256 in the asset README. MIT. |
| `datastarui/` | DatastarUI | https://github.com/CoreyCole/datastarui | `feb9af0c58ade31f8fefc1443b7e7e15ad413242` | Source of the dashboard components. No releases or tags. MIT. |
| `impeccable/` | Impeccable, tag `skill-v4.11.1` | https://github.com/pbakaus/impeccable | `2fc5e1459efbbf06d92c7306517c286bf12490cf` | Source of the Operate-mode, layout, polish and copy guidance condensed into `.agents/skills/dashboard-ui*`. Apache-2.0. |

## Fetching

Fetch a missing reference at its pinned commit, for example:

```sh
git clone <url> .refs/<directory>
git -C .refs/<directory> checkout <commit>
```

With Jujutsu: `jj git clone <url> .refs/<directory>`, then `jj -R .refs/<directory> new <commit>`.
