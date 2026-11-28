# 0041: Container image, Compose and CI checks

- status: done
- agent: agent-3
- branch: issue/0041-image-compose-ci
- depends-on: 0030
- touches: Containerfile (new), .dockerignore (new), compose.yaml (new), compose.backup.yaml, scripts/, .github/workflows/ (new), .gitleaks.toml (new), .mise/, TESTING.md, docs/runbooks
- docs: TESTING.md, docs/runbooks

## Goal
PLAN.md section 6: two services, `gateway` and `postgres`, on a private network, with entry only through the Cloudflare Tunnel (D0042). Today the repository has no image and no base Compose file, so the backup fragment of 0030 (`compose.backup.yaml`) has nothing to merge into, and the gate does not check Compose or scan for secrets. Split out of 0013 because none of this needs the pilot.

## Acceptance criteria
- [x] Multi-stage image for the Gateway: non-root user, pinned base images by digest, Go version from `.mise/config.toml`, healthcheck on `/healthz`.
- [x] `compose.yaml` with `gateway` and `postgres`: private network, PostgreSQL with no published port, the Gateway listeners on loopback only (the tunnel runs outside), secrets as files (D0043), healthchecks, `restart: unless-stopped`, stop grace period over 70 s. `compose.backup.yaml` merges on top of it and both validate together.
- [x] `compose config` validation and secret scanning added to `scripts/gate` and to `TESTING.md` in the same change. The secret scanner is a new tool: propose it (tool, version pin, licence) before you add it.
- [x] A CI workflow file that runs the gate and the integration tests with a PostgreSQL service, without any external credential. Do not push and do not enable anything remotely; the file is only committed.
- [x] Smoke test: the stack starts locally with fictional secrets, `/healthz` and `/readyz` answer, and it stops cleanly. Steps in the runbook.
- [x] Gate green.

## Log

- The coordinator accepted P0041-1 for D0056. Mise pins Gitleaks v8.30.1 and the release checksums. The gate scans a snapshot of current project files with full redaction. A local fixture check passed with the exact approved value and rejected a different value in the same file. The output did not include the rejected value.
- The pinned image builds with Go 1.27.4. The image build checks `.mise/config.toml` for the Go version. The Compose service sets its own healthcheck because Podman drops image healthchecks in OCI format. The Compose host ports bind to `127.0.0.1`; the Gateway listens on the private bridge inside its own network namespace. No Go changes were needed.
- `mise run compose-check` passed for the base file and for the base file with the backup fragment. `actionlint` v1.7.12 passed on the workflow. `mise run integration` passed against the PostgreSQL 18.7 image pinned for CI.
- `mise run gateway-smoke` passed with Podman. The Gateway ran as UID 10001 and reached healthy status. Both `/healthz` and `/readyz` returned HTTP 200. The dashboard login responded and PostgreSQL published no port. Both services exited with code 0. No smoke test containers, networks or volumes remained.

## Follow-ups

- The coordinator will record D0056 and the P0041-1 answer at merge. Remote CI execution and tunnel setup were outside this issue.

## Result

The Gateway image and Compose stack run with file-based secrets and a 90-second stop grace period. The API is on `127.0.0.1:8080` and the dashboard and OAuth callback are on `127.0.0.1:8787` by default. PostgreSQL joins only the private bridge and publishes no host port. The [Gateway runbook](../../../docs/runbooks/gateway-compose.md) covers local smoke testing and host setup. The gate validates both Compose forms and runs Gitleaks offline. The CI workflow runs the gate and the integration tests with a disposable PostgreSQL service.
