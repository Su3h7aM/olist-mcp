# 0068: Upgrade the pins that `mise run outdated` found behind

- status: in-progress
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

- [ ] `github.com/segmentio/asm` is at its latest stable release; `go mod tidy` keeps it there (if tidy moves it back, find which module pins it and say so in the log).
- [ ] The Impeccable and deeporg checkouts in `.refs/` move to the new release commit with jj (`jj -R .refs/<dir> git fetch`, `jj -R .refs/<dir> new <commit>`), and `.refs/REFERENCES.md` names the exact new commit in the same change. Read the changelog of each; note in the log anything that changes a rule we follow (dashboard skill for Impeccable, D0064 to D0066 for deeporg).
- [ ] `mise run outdated` reports no line for these three pins. `mise run gate` passes.

## Notes

- `.refs/` is shared by every workspace and the VCS ignores it: the move is a coordinator-approved exception to "never modify `.refs/`" for this issue only. Move the checkout pointer only; never edit files in it.
- Do not touch PostgreSQL pins (0067).

## Log

### `segmentio/asm` v1.1.3 → v1.2.1

- Who holds it: `go mod graph` shows that both `github.com/modelcontextprotocol/go-sdk v1.8.0` and `github.com/segmentio/encoding v0.5.4` require `github.com/segmentio/asm v1.1.3`. No newer release of either module exists, so the only way to move `asm` is our own requirement in `go.mod`. `go get github.com/segmentio/asm@v1.2.1` raised it to v1.2.1 and `go mod tidy` keeps it there: module graph selection takes the highest requirement, and tidy keeps the version of a module that is still needed. I ran tidy twice to be sure it does not move back.
- Checks: `go build ./...` and `go vet ./...` are clean. `go test -race ./internal/mcp/...` passes; that is the package that reaches `asm` through the go-sdk JSON parser.
- Security: `xerj code go-vulndb "segmentio/asm segmentio/encoding"` returned GHSA-q382-vc8q-7jhj (GO-2026-4770, high): go-sdk `<= 1.4.0` treats a JSON key with a trailing null character as its base key, and the fix uses the patched `segmentio/encoding v0.5.4`. Our go-sdk is v1.8.0 and our encoding is v0.5.4, so we are not affected. Cited: `corpus-go-vulndb-osv/data/reports/GO-2026-4770.yaml` (pack pin `5cd8418`), https://api.github.com/advisories/GHSA-q382-vc8q-7jhj.

## Follow-ups

## Result
