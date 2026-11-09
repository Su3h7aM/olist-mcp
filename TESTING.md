# Testing

How the project is tested, and the gate every change must pass.

## Commands

Each task is a POSIX script in `scripts/` with `#MISE` annotations. Run it directly (`scripts/gate`) or with mise (`mise run gate`). Tools are pinned in `.mise/config.toml`.

| purpose | command |
| --- | --- |
| format (writes files) | `mise run fmt` |
| lint (`go vet`, warnings are errors) | `mise run lint` |
| unit tests (`-race`) | `mise run test` |
| behavior / integration tests | `mise run integration` (added with P1-05) |
| build | `mise run build` |
| gate | `mise run gate` |
| board of issues | `mise run board` |

Every script sets a timeout for the Go tools (`go test -timeout`). Run a manual step that can hang with `timeout` as well.

## Layers

1. **Unit tests**: `*_test.go` next to the code. Use fakes for Olist and the clock. No network, no database.
2. **Behavior and integration tests**: `tests/integration`, behind the build tag `integration`. They run the Gateway against a fake Olist server (`httptest`) and, when `GATEWAY_TEST_DSN` is set, against PostgreSQL. Without the variable, they skip and say so.
3. **Stack checks**: `deeporg/` specs and configs are validated by the gate when they exist. The DeepORG behavior spike (`docs/spike.md`) is reproducible by its commands and is not part of the gate until a container runtime is available in CI.

Fixtures use fictional data only: slugs such as `empresa_01`, fake IDs, and fake tokens. Real credentials never enter the repository.

## The gate

The gate is the one command that decides if a change may enter `dev`. It runs at merge time, in the gate workspace. Never weaken it to get green.

`scripts/gate` runs, in this order, and stops at the first failure:

1. `gofmt` reports no unformatted Go file in the module packages.
2. `go vet ./...`.
3. `go test -race -timeout 300s ./...`.
4. `go build` of every command under `cmd/`.

Steps added later: `compose config` validation (P2 or P1-05) and secret scanning (P2-04). Add each step to `scripts/gate` and to this list in the same change.

## Iterating

Run only what your change can break. Run the full gate once, at merge time.
