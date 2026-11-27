# Testing

How the project is tested, and the gate every change must pass.

## Commands

Each task is a POSIX script in `scripts/` with `#MISE` annotations. Run it directly (`scripts/gate`) or with mise (`mise run gate`). Tools are pinned in `.mise/config.toml`.

| purpose | command |
| --- | --- |
| generate dashboard templates and CSS | `mise run generate` |
| generate or check the label catalog | `mise run labels` |
| format (writes files) | `mise run fmt` |
| lint (`go vet`, warnings are errors) | `mise run lint` |
| unit tests (`-race`) | `mise run test` |
| behavior / integration tests (needs `GATEWAY_TEST_DSN`) | `mise run integration` |
| build | `mise run build` |
| gate | `mise run gate` |
| board of issues | `mise run board` |

Every script sets a timeout for the Go tools (`go test -timeout`). Run a manual step that can hang with `timeout` as well.

## Layers

1. **Unit tests**: `*_test.go` next to the code. Use fakes for Olist and the clock. No network, no database.
2. **Behavior and integration tests**: `tests/integration`, behind the build tag `integration`. They run the whole Gateway in one process against a fake Olist server and a fake identity provider (`httptest`), and against PostgreSQL. `GATEWAY_TEST_DSN` is a `postgres://` URL of a user that can create databases: each test creates its own database and drops it. Without the variable, the tests skip and the script says so. Every test also searches the whole log for the fake credentials, query values and response data. `scripts/integration` also checks the format and runs `go vet` on these files. The gate also runs `go vet` with the integration tag. For a throwaway server:

    ```sh
    docker run -d --rm --name gateway-test-pg -e POSTGRES_HOST_AUTH_METHOD=trust -p 127.0.0.1:55432:5432 docker.io/library/postgres:18-alpine
    GATEWAY_TEST_DSN='postgres://postgres@127.0.0.1:55432/postgres?sslmode=disable' scripts/integration
    docker stop gateway-test-pg
    ```
3. **Stack checks**: `deeporg/` specs and configs are validated by the gate when they exist. The DeepORG behavior spike (`docs/spike.md`) is reproducible by its commands and is not part of the gate until a container runtime is available in CI.

Fixtures use fictional data only: slugs such as `empresa_01`, fake IDs, and fake tokens. Real credentials never enter the repository.

`GATEWAY_TEST_DSN` is for tests. The Gateway reads its own connection string from `GATEWAY_DATABASE_URL` or `GATEWAY_DATABASE_URL_FILE`. The test setup also sets `GATEWAY_ENCRYPTION_KEYS` or `GATEWAY_ENCRYPTION_KEYS_FILE` and `GATEWAY_PUBLIC_URL`, and creates caller credentials through `internal/admin`. The CLI test starts `gateway serve` on an empty schema to verify that startup applies the migrations.

## The gate

The gate is the one command that decides if a change may enter `dev`. It runs at merge time, in the gate workspace. Never weaken it to get green.

`scripts/gate` runs, in this order, and stops at the first failure:

1. `scripts/generate --check` checks the committed dashboard templates and CSS without writing to the workspace.
2. `scripts/labels --check` checks the committed label catalog hash, reviewed overrides file and unlabeled enums report without the raw Olist document.
3. `gofmt` reports no unformatted Go file in the module packages.
4. `go vet ./...` and `go vet -tags integration ./...`.
5. `go test -race -timeout 300s ./...`.
6. `go build` of every command under `cmd/`.

Steps added later: `compose config` validation (P2 or P1-05) and secret scanning (P2-04). Add each step to `scripts/gate` and to this list in the same change.

## Iterating

Run only what your change can break. Run the full gate once, at merge time.
