# 0021: Upgrade Go, modules, tools and references to the latest releases

- status: done
- agent: sol
- branch: issue/0021-upgrades
- depends-on: -
- touches: go.mod, go.sum, .mise/config.toml, internal/web/assets (Datastar JS), generated files, .refs/REFERENCES.md
- docs: .agents/DECISIONS.md (D0048)

## Goal
Apply D0048: everything on its latest stable release.

## Acceptance criteria
- [x] Go stays on the latest stable release (1.27.4 on 2026-11-27; check again).
- [x] Run `go get -u ./... && go mod tidy`. All direct and indirect requirements in `go.mod` are current. See the log for modules listed only in the upstream graph.
- [x] Every tool in `.mise/config.toml` (templ CLI, Tailwind, others) on its latest release; templ CLI and module on the same version.
- [x] Datastar JS bundle and DatastarUI reference checked for newer releases; update and record in `.refs/REFERENCES.md`.
- [x] Regenerate the dashboard files. Run the full gate and start the dashboard demo.

## Log
- Checked the workspace and started the release audit.
- Confirmed Go 1.27.4 and Datastar v1.0.5 are the latest stable releases. The bundled JS has the same SHA-256 as the file at the release commit. DatastarUI has no release or tag. Its default branch still ends at the pinned commit. Impeccable `skill-v4.11.1` matches the pinned commit.
- Updated templ (module and CLI) to v0.3.1118 and Tailwind to v4.3.5. Generated the mise lockfile with archive checksums and regenerated the dashboard assets. `scripts/generate --check`, `go mod verify`, and the dashboard race tests passed.
- Ran `go get -u ./...` and `go mod tidy`, then requested each update still listed by `go list -m -u all` and ran tidy again. Every version in `go.mod` is current for its module path. Tidy removed nine explicit upgrades. These modules are listed by upstream `go.mod` files but `go list -test -tags integration -deps ./...` found no package from them. `go mod tidy -diff` passed.

| Module in the upstream graph | Selected version | Available version |
| --- | --- | --- |
| `cloud.google.com/go/compute/metadata` | v0.3.0 | v0.10.0 |
| `github.com/dlclark/regexp2` | v1.11.5 | v1.12.0 |
| `github.com/klauspost/pgzip` | v1.2.6 | v1.3.0 |
| `github.com/kr/pretty` | v0.3.0 | v0.3.1 |
| `github.com/santhosh-tekuri/jsonschema/v6` | v6.0.2 | v6.0.3 |
| `github.com/stretchr/objx` | v0.5.0 | v0.8.0 |
| `github.com/ulikunitz/xz` | v0.5.11 | v0.5.17 |
| `golang.org/x/net` | v0.62.0 | v0.63.0 |
| `golang.org/x/tools` | v0.52.0 | v0.53.0 |

- `mise run gate` passed after the rebase onto `dev` at `77993fd6fb72`. The PostgreSQL integration tests passed before the rebase. The dashboard demo started on port 19811. Chromium passed sign-in, theme switching and keyboard focus checks. Measured bounds and computed styles matched Tailwind v4.3.3 at 390, 639, 640, 1024 and 1440 px in light and dark mode.

## Follow-ups
- The coordinator can record the nine upstream graph entries under D0048. Tidy removes their upgrades because this project uses no packages from them.

## Result

templ and Tailwind use the latest stable releases. Go, Datastar, DatastarUI and Impeccable were already current. The tool archives have checksum pins in `.mise/mise.lock`.

