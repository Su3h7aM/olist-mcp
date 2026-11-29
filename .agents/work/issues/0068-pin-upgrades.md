# 0068: Upgrade the pins that `mise run outdated` found behind

- status: done
- agent: agent-1
- branch: issue/0068-pin-upgrades
- depends-on: -
- touches: go.mod, go.sum, .refs/REFERENCES.md, code that breaks because of the upgrade
- docs: .refs/REFERENCES.md, docs/status.md

## Goal

D0048. On 2026-11-29 `mise run outdated` (0066) reported, besides PostgreSQL (0067):

| pin | current | latest |
| --- | --- | --- |
| `go.mod` github.com/segmentio/asm | v1.1.3 | v1.2.1 |
| `.refs/REFERENCES.md` Impeccable | skill-v4.11.1 | skill-v4.12.0 |
| `.refs/REFERENCES.md` deeporg | v3.28.0 | v3.28.1 |

## Acceptance criteria

- [x] `github.com/segmentio/asm` is at its latest stable release; `go mod tidy` keeps it there (if tidy moves it back, find which module pins it and say so in the log).
- [x] The Impeccable and deeporg checkouts in `.refs/` move to the new release commit with jj (`jj -R .refs/<dir> git fetch`, `jj -R .refs/<dir> new <commit>`), and `.refs/REFERENCES.md` names the exact new commit in the same change. Read the changelog of each; note in the log anything that changes a rule we follow (dashboard skill for Impeccable, D0064 to D0066 for deeporg).
- [x] `mise run outdated` reports no line for these three pins. `mise run gate` passes.

## Notes

- `.refs/` is shared by every workspace and the VCS ignores it: the move is a coordinator-approved exception to "never modify `.refs/`" for this issue only. Move the checkout pointer only; never edit files in it.
- Do not touch PostgreSQL pins (0067).

## Log

### `segmentio/asm` v1.1.3 → v1.2.1

- Who holds it: `go mod graph` shows that both `github.com/modelcontextprotocol/go-sdk v1.8.0` and `github.com/segmentio/encoding v0.5.4` require `github.com/segmentio/asm v1.1.3`. No newer release of either module exists, so the only way to move `asm` is our own requirement in `go.mod`. `go get github.com/segmentio/asm@v1.2.1` raised it to v1.2.1 and `go mod tidy` keeps it there: module graph selection takes the highest requirement, and tidy keeps the version of a module that is still needed. I ran tidy twice to be sure it does not move back.
- Checks: `go build ./...` and `go vet ./...` are clean. `go test -race ./internal/mcp/...` passes; that is the package that reaches `asm` through the go-sdk JSON parser.
- Security: `xerj code go-vulndb "segmentio/asm segmentio/encoding"` returned GHSA-q382-vc8q-7jhj (GO-2026-4770, high): go-sdk `<= 1.4.0` treats a JSON key with a trailing null character as its base key, and the fix uses the patched `segmentio/encoding v0.5.4`. Our go-sdk is v1.8.0 and our encoding is v0.5.4, so we are not affected. Cited: `corpus-go-vulndb-osv/data/reports/GO-2026-4770.yaml` (pack pin `5cd8418`), https://api.github.com/advisories/GHSA-q382-vc8q-7jhj.

### References: Impeccable `skill-v4.12.0`, deeporg `v3.28.1`

- Both checkouts were plain git clones with no `.jj`, so `jj -R .refs/<dir>` resolved to the surrounding repository. I converted each one with `jj git init --colocate`, the state `datacore` and `mcp-dir-olist-mcp` already have, then ran `jj git fetch --remote origin --tag …` and `jj new <commit>`. git HEAD is now the release commit and the working copy is one empty change on top of it. No file inside the checkouts was edited.
- Impeccable `2fc5e145` → `e8bb4435` (tag `skill-v4.12.0`): the diff changes the CLI and the engine (Rust), the engine checksums and the version fields. `skill/reference/` — the Operate-mode, layout, polish and copy guidance that `.agents/skills/dashboard-ui*` condenses — is unchanged, so no rule changes. The only content change in the skill itself is the version field.
- deeporg `5cf7a980` → `dd775e05` (tag `v3.28.1`): two commits, `fix: the data agent is told why its final was not accepted` (`86329eb1`) and the version bump. The fix is in the data-agent protocol, not in the compiler, the budgets or the scope checks, so D0064 to D0066 keep the same evidence. It supports the D0064 rule that a refusal names its reason.
- `mise run outdated` after both moves reports no line for the three pins. The only line left is the postgres image (0067).

## Follow-ups

- The XERJ corpora `dashboard-ui` and `deeporg` still index the old commits, and their rows in `.refs/REFERENCES.md` name those commits on purpose. The coordinator refreshes them (`xerjctl ref update dashboard-ui`, `xerjctl ref update deeporg`) and then moves the two rows and their index dates; starting a node or an index is not an agent step.
- `datastarui/` is still a plain git clone. Convert it to colocated jj the next time its pin moves, as done here for `impeccable/` and `deeporg/`. It has no release, so the outdated check never reports it.
- `jj git fetch` fails in the shared store from this workspace: `Could not read ec49993b1293ced2928b41cf8d0e398002fdfd85`, then `fatal: unable to parse commit`. The object is absent from `.git/objects`, no local ref names it, and `.git/FETCH_HEAD` dates from 2026-11-27. Local `dev` did not move, so this issue needed no rebase. The coordinator must repair the store before a round trusts `dev@origin` again.

## Result

`github.com/segmentio/asm` is at v1.2.1 in `go.mod` and `go.sum`, and `go mod tidy` keeps it. The Impeccable checkout is at `e8bb44356318379e054dc61c46b1340060945d4f` (tag `skill-v4.12.0`) and the deeporg checkout at `dd775e05d1dc0a66c1c10038edbfa76f9b3bbf99` (tag `v3.28.1`); `.refs/REFERENCES.md` names both commits. `mise run outdated` reports no line for the three pins; the postgres image line of 0067 is the only one left.

Use: nothing in the Gateway changes. To move a reference later, run `jj -R .refs/<dir> git fetch --remote origin --tag <tag>`, then `jj -R .refs/<dir> new <commit>`, then update the row in `.refs/REFERENCES.md` in the same change.

Known gaps: the two XERJ corpora of these references are one release behind until the coordinator refreshes them. `datastarui/` is still a plain git clone.
