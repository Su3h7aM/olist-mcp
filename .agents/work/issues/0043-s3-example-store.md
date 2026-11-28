# 0043: Example S3 store for backup tests

- status: done
- agent: agent-3
- branch: issue/0043-s3-example
- depends-on: 0030, 0041
- touches: compose files, scripts/ (backup, restore drill), docs/runbooks, TESTING.md
- docs: docs/runbooks/postgres-backup.md, docs/runbooks/gateway-compose.md

## Goal
The project names no backup provider: each operator configures an S3-compatible store (D0054). The restore drill already starts a SeaweedFS container inside its script, but an operator has no ready example store to start with Compose and try the backup before connecting their own. Give a local example store as a Compose service, use the same definition in the drill, and prove a backup and a restore against it.

## Acceptance criteria
- [x] Check which self-hosted S3-compatible server to use for the example. The coordinator chose SeaweedFS (Apache 2.0, maintained, the drill already passes on it); confirm its latest stable release and pin it by digest (D0048). If you find a strong reason against it, write a proposal; do not change the choice yourself.
- [x] An example Compose fragment that adds the S3 store to the stack, for tests and trials only: private network, no published port, access keys from secret files, TLS with certificate verification on in pgBackRest, no telemetry. It merges with `compose.yaml` and `compose.backup.yaml`. It is clearly marked as not a production store.
- [x] One command prepares what the example needs (keys, certificate, bucket) without overwriting existing secret files, and works when you run it again.
- [x] The restore drill uses the same store definition; no second copy of the SeaweedFS settings.
- [x] A test brings up the example stack, takes a backup, restores it and checks the data, then removes everything it made. It runs locally with Podman; it is not part of the fast gate.
- [x] The runbook explains how to try the example and how to switch to the operator's own store (endpoint, region, bucket, keys, CA).
- [x] Gate green.

## Log

- 2026-11-28: Confirmed that [SeaweedFS 4.55](https://github.com/seaweedfs/seaweedfs/releases/tag/4.55) is the [latest stable release](https://api.github.com/repos/seaweedfs/seaweedfs/releases/latest) under [Apache 2.0](https://github.com/seaweedfs/seaweedfs/blob/4.55/LICENSE). [Docker Hub](https://hub.docker.com/v2/repositories/chrislusf/seaweedfs/tags/4.55) reports image index digest `sha256:7ca46aeae2f223b37e5d91593c17ab37738eec6df6ab69b48a0487f7643342b9`. The [quick start](https://github.com/seaweedfs/seaweedfs/blob/4.55/README.md) documents startup credentials and bucket creation. The [4.55 command source](https://github.com/seaweedfs/seaweedfs/blob/4.55/weed/command/mini.go) confirms the HTTPS certificate and key options and `-master.telemetry=false`.
- 2026-11-28: The Podman drill confirmed that a second setup run kept all secret files. PostgreSQL and SeaweedFS had no published ports. pgBackRest rejected the untrusted certificate and took encrypted full and differential backups with the trial certificate. The restore recovered three replica rows, the marker before the target, and one token. The emergency keyring opened the token. Restore took 14 seconds. The test took 51 seconds. As in issue 0030, pgBackRest mapped the source volume's `root` group to the restore user's group. The test left no containers, networks, volumes or temporary secret directories.
- 2026-11-28: `mise run gate` passed on the issue line based on `dev` at `30f94373ac23`. ShellCheck passed for the three changed scripts.

## Follow-ups

- Issue 0030 tracks the production provider check and production-size recovery measurements.

## Result

The [backup runbook](../../../docs/runbooks/postgres-backup.md#try-the-local-s3-example) shows how to start the private trial and how to configure a deployment provider. `scripts/backup-example-prepare` creates the trial secret files and certificate. `compose.backup-example.yaml` starts SeaweedFS and creates the bucket. `mise run postgres-restore-drill` uses this fragment for the end-to-end backup and restore test. The gate checks the merged Compose configuration. No proposal was necessary.
