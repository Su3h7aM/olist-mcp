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
| validate base, backup, and example Compose files | `mise run compose-check` |
| test the local S3 example backup and restore with Podman | `timeout 18m mise run postgres-restore-drill` |
| test the PostgreSQL 18 to 19 volume upgrade and rollback | `timeout 8m mise run postgres-upgrade-drill` |
| scan the working tree for secrets | `mise run secret-scan` |
| report pins behind the latest stable release (needs the network) | `mise run outdated` |
| gate | `mise run gate` |
| board of issues | `mise run board` |

Every script sets a timeout for the Go tools (`go test -timeout`). Run a manual step that can hang with `timeout` as well.

The `outdated` check reads every pin from the file that holds it (`.mise/config.toml`, `go.mod`, the `Containerfile`, the Compose files, the bundle README and `.refs/REFERENCES.md`) and reports the ones behind the latest stable release (D0048). It needs the network, so it is not part of the gate; the coordinator runs it at the start of each round. The version comparison and the pre-release filter are unit tests, which run offline.

## Layers

1. **Unit tests**: `*_test.go` next to the code. Use fakes for Olist and the clock. No network, no database.
2. **Behavior and integration tests**: `tests/integration`, behind the build tag `integration`. They run the whole Gateway in one process against a fake Olist server and a fake identity provider (`httptest`), and against PostgreSQL. `GATEWAY_TEST_DSN` is a `postgres://` URL of a user that can create databases. Each test creates and drops its own database. The behavior fixtures clone a database that each test process migrates once. Migration tests and the CLI startup test start with an empty database. Without the variable, the tests skip and the script says so. Every test also searches the whole log for the fake credentials, query values and response data. `scripts/integration` checks the format and runs `go vet` on these files. It divides the tests between two processes so each can use its own environment and default loggers. Both processes run with `-race` and use `GOMAXPROCS=4` unless the caller sets it. The gate also runs `go vet` with the integration tag. For a throwaway server:

    ```sh
    (
        set -eu
        . scripts/lib/postgres.sh
        find_runtime
        trap stop_postgres EXIT
        start_postgres postgres gateway-test-pg
        GATEWAY_TEST_DSN="postgres://postgres@127.0.0.1:$database_port/postgres?sslmode=disable" scripts/integration
    )
    ```

On Linux with rootless Podman, the published port can add latency to PostgreSQL replies. For a faster local run, use the host network and bind PostgreSQL to `127.0.0.1`. Choose an unused port for each test container. The example uses port `55432`.

```sh
(
    set -eu
    . scripts/lib/postgres.sh
    runtime=podman
    database_port=55432
    trap stop_postgres EXIT
    container=$(timeout 180 podman run --detach --rm --name "gateway-test-pg-$$" \
        --network host -e POSTGRES_HOST_AUTH_METHOD=trust "$(postgres_image)" \
        -h 127.0.0.1 -p "$database_port")
    timeout 40 sh -c '
        until podman exec "$1" pg_isready -q -h 127.0.0.1 -p "$2" -U postgres; do
            sleep 1
        done
    ' sh "$container" "$database_port"
    GATEWAY_TEST_DSN="postgres://postgres@127.0.0.1:$database_port/postgres?sslmode=disable" scripts/integration
)
```

Fixtures use fictional data only: slugs such as `empresa_01`, fake IDs, and fake tokens. Real credentials never enter the repository.

`GATEWAY_TEST_DSN` is for tests. The Gateway reads its own connection string from `GATEWAY_DATABASE_URL` or `GATEWAY_DATABASE_URL_FILE`. The test setup also sets `GATEWAY_ENCRYPTION_KEYS` or `GATEWAY_ENCRYPTION_KEYS_FILE` and `GATEWAY_PUBLIC_URL`, and creates caller credentials through `internal/admin`. The CLI test starts `gateway serve` on an empty schema to verify that startup applies the migrations.

## The gate

The gate is the one command that decides if a change may enter `dev`. It runs at merge time, in the gate workspace. Never weaken it to get green.

`scripts/gate` runs, in this order, and stops at the first failure:

1. `scripts/generate --check` checks the committed dashboard templates and CSS without writing to the workspace.
2. `scripts/labels --check` checks the committed label catalog hash, reviewed overrides file and unlabeled enums report without the raw Olist document.
3. `gofmt` reports no unformatted Go file in the module packages.
4. `go vet ./...` and `go vet -tags integration ./...`.
5. `scripts/test` verifies the pinned Olist OpenAPI contract against `catalog.SpecSHA256`, then runs `go test -race -timeout 300s ./...` with `OLIST_SPEC` set.
6. `go build` of every command under `cmd/`.
7. `scripts/compose-check` runs `compose config --quiet` on the base file, on the base file with the backup fragment, and on the three files with the local S3 example. It uses placeholder settings and does not start containers or read secret files. The script uses `podman compose` by default. Set `CONTAINER_ENGINE=docker` for Docker Compose.

8. The replica identifier test applies all migrations to a disposable database and checks the resulting catalog. The gate starts the pinned database image with the same container engine as `compose-check` when `GATEWAY_TEST_DSN` is unset.
9. `scripts/secret-scan` uses the pinned Gitleaks release to scan the current files in an isolated directory with full redaction. It includes new files that the version control system does not ignore. The scan needs no network after tool installation. A finding or scanner error fails the gate. Replace false-positive fixtures if possible. Each reviewed exception must match the exact path, rule and fixture pattern and must explain why the fixture needs it.

The GitHub Actions workflow runs the gate and starts a disposable PostgreSQL container for integration tests. The dashboard demo, CI and local test helper use the image pin in `compose.yaml`. For a local Gateway stack test, follow the [Gateway runbook](docs/runbooks/gateway-compose.md). The [backup and restore drill](docs/runbooks/postgres-backup.md#run-the-drill) starts the local S3 example and tests point-in-time recovery outside the gate.

## Olist contract tests

`scripts/test` and the gate require the pinned `swagger.json`. Set `OLIST_SPEC` to its path, or put it in `.refs/olist-api-v3/` in the primary checkout. Linked Jujutsu workspaces use the same reference. In CI, if neither source is available, `scripts/test` downloads the public document from the URL in `.refs/REFERENCES.md` into a temporary directory. A missing file or a SHA-256 mismatch fails the test step.

A plain `go test` skips the contract tests if `OLIST_SPEC` is unset. To run them directly, set `OLIST_SPEC` to an absolute path. The gate always runs them and fails if it cannot provide the pinned contract.

When `GATEWAY_TEST_DSN` is set, `scripts/integration` uses the same contract setup for the MCP test that runs against the sandbox fake.

## Iterating

Run only what your change can break. Run the full gate once, at merge time.
