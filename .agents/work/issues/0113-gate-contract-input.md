# 0113: The gate runs every contract test against the pinned contract

- status: done
- agent: agent-3
- branch: issue/0113-gate-contract-input
- depends-on: 0100
- touches: scripts/ (test, gate, a shared helper if needed), .github/workflows (CI), internal/replica/list_references_test.go, internal/olistfake/server_test.go, other tests that skip without the contract, TESTING.md
- docs: TESTING.md

## Goal

The 0100 re-check found that the registry guard `TestListReferencePathsMatchContract` (internal/replica/list_references_test.go:63-68) and `internal/olistfake/server_test.go:16` skip when `OLIST_SPEC` is unset and `../../.refs/olist-api-v3/swagger.json` is absent. `.refs/` exists only in the primary checkout, the gate runs in `.workspaces/gate`, and CI uses a fresh tree. So the gate and CI never run these tests. A wrong list-reference declaration (the defect that 0100 fixed) can come back with a green gate.

## Coordinator decision (recorded as D0076 at merge)

- The gate and CI run every contract test against the pinned contract: `.refs/olist-api-v3/swagger.json`, SHA-256 `catalog.SpecSHA256` (see `.refs/REFERENCES.md`).
- `scripts/test` finds the contract in this order: `OLIST_SPEC` if set; else the `.refs/olist-api-v3/swagger.json` of the primary checkout (find the primary checkout from the jj repository that the workspace shares; do not hard-code a path); else (CI only) download it from the URL in `.refs/REFERENCES.md` into an ignored or temporary path. It checks the SHA-256 against `catalog.SpecSHA256` (one source for the hash, no second copy), exports `OLIST_SPEC`, and fails with a clear message if the contract is absent or the hash differs.
- Tests that need the contract read `OLIST_SPEC` through one shared test helper (no duplicated lookup in each test). A contract test never skips silently in the gate: when the gate runs it, a missing contract is a failure.
- The contract is never committed (no licence file).
- Scripts stay POSIX `sh`, `set -eu`, mise annotations, runnable directly (AGENTS.md).

## Acceptance criteria

- [x] `mise run gate` in `.workspaces/gate` (or your workspace) runs `TestListReferencePathsMatchContract` and the olistfake contract test, not skipped (show `go test -v` output in the log).
- [x] With a wrong contract file (hash differs), the gate fails with a clear message.
- [x] CI workflow gets the contract the same way (download plus hash check); you cannot run CI, so check the script path by running it with the primary-checkout lookup disabled.
- [x] `TESTING.md` names the requirement and `OLIST_SPEC`.
- [ ] Optional, only if registry data allows it without a new mechanism: the guard also catches the opposite defect (a list store writes a reference key that the registry does not declare as list-written; example `storeCRMActionFields` in registry_o.go:167-168). If it needs a design change, list it under Follow-ups.
- [x] `mise run gate` green.

## Log

- `internal/testsupport/contract.go` is outside `touches:`. The coordinator approved this path so both test packages can use one helper without a dependency on each other.
- Review identified duplicate contract lookup in `olistmcp-src scripts/lib/sandbox.sh:77 (dab4b408)`. The gate and sandbox now use one resolver and hash check, and the resolver reports the verified path.

- XERJ located the two contract fixtures in `olistmcp-src internal/olistfake/server_test.go:19 (24687330)` and `olistmcp-src internal/replica/list_references_test.go:62 (dab4b408)`. The sandbox test cases use the fixture through `olistmcp-src internal/olistfake/contract_test.go:14 (24687330)`.
- `GOFLAGS=-v mise run gate` passed in `agent-3` on the 0100 base. The relevant Go output was:

  ```text
  --- PASS: TestPinnedContract (0.50s)
  --- PASS: TestMutationSamplesFitPinnedContract (0.58s)
  --- PASS: TestFictionalDocumentFields (0.51s)
  --- PASS: TestFakeContractHTTP (0.48s)
  --- PASS: TestListReferencePathsMatchContract (0.10s)
  gate: passed
  ```

- `OLIST_SPEC=.agents/scratch/0113/wrong.json mise run gate` failed at `gate: test` with `SHA-256 ... does not match catalog.SpecSHA256`. A checkout with no `.jj` directory or local contract also failed with instructions to set `OLIST_SPEC` when `CI=false`.
- In a local copy with no `.jj` directory or local contract, `CI=true scripts/test -v -count=1 -run '^Test(FakeContractHTTP|FictionalDocumentFields|ListReferencePathsMatchContract)$'` downloaded the document and passed all three tests. The exit trap removed the download. GitHub Actions execution is unverified.

## Follow-ups

- Detect a list store that writes a reference absent from `listReferencePaths`. Registry data cannot describe relations built inside an opaque store callback. For example, `olistmcp-src internal/replica/registry_o.go:154 (dab4b408)` puts two relations inside `storeCRMActionFields`. A reverse check needs a way to expose or observe those writes.

## Result

`scripts/test` checks the contract pin before Go runs, then exports `OLIST_SPEC` for both test packages. The gate and CI use the same script. `TESTING.md` documents the input and lookup order. The review revision was rebased onto `dev` at `e7ad3cac`. The full gate and the local CI download check passed again. The sandbox resolver accepted the pinned contract and rejected a wrong hash without starting the sandbox. An empty catalog pin produced the dedicated `cannot read SpecSHA256` diagnostic.

`mise run integration` passed under the shared lock with a disposable PostgreSQL container (`ok github.com/Su3h7aM/olist-mcp/tests/integration 369.169s`). The integration run removed its container on exit.
