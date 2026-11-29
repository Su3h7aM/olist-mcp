# 0066: One command reports every pin that is behind the latest stable release

- status: done
- agent: agent-1
- branch: issue/0066-outdated-check
- depends-on: -
- touches: scripts (new `outdated` task), TESTING.md (commands table), docs/status.md, internal/tooling/outdated
- docs: TESTING.md

## Goal

D0048 requires the latest stable release of every dependency, and the developer repeated it on 2026-11-29 (Go, every module, Datastar, PostgreSQL). Today nothing tells us when a pin falls behind: the coordinator checked by hand on 2026-11-29 and found everything current (Go 1.27.4, PostgreSQL 18.7-alpine3.24, Datastar v1.0.5, templ v0.3.1118, gitleaks 8.30.1, tailwindcss 4.3.5, direct Go modules current). Make that check one command, so the coordinator runs it at the start of each round and turns a finding into an upgrade.

## Acceptance criteria

- [x] `mise run outdated` (POSIX `sh`, `scripts/outdated`, `#MISE` annotations, works when run directly) prints one line per pin that is behind, with the current and the latest stable version, and exits non-zero when one or more is behind. It exits zero and says so when all are current.
- [x] It covers: the Go toolchain (`.mise/config.toml`, `go.mod` `go` line, the `Containerfile` builder image), every module required in `go.mod` (`go list -m -u`), every tool in `.mise/config.toml`, every container image in the Containerfile and the Compose files (tag and digest), the vendored Datastar bundle (`internal/web/assets/README.md`), and the pinned references in `.refs/REFERENCES.md` where a release exists.
- [x] Pre-releases (beta, rc) never count as latest (the coordinator first thought PostgreSQL 19 was RC; 19.0 was released on 2026-11-19, and the check found it).
- [x] Each version is read from the file that pins it; no version is repeated in the script.
- [x] The command needs the network, so it is not part of the gate. A network failure is a clear error, never "all current".
- [x] TESTING.md lists the command. The version comparison and the pre-release filter have a test that runs offline.

## Notes

- Use public, unauthenticated endpoints only (Go proxy, go.dev/dl JSON, registry tag lists, GitHub releases). Send no project data.
- Do not upgrade anything in this issue. If the command finds a pin behind, list it in the Result; the coordinator opens the upgrade.

## Log

- Shape: `scripts/outdated` is the POSIX task with the `#MISE` annotation. The check itself is `internal/tooling/outdated` (`package main`, standard library only), following `internal/catalog/cataloggen` and the `scripts/labels` pattern. Reason: the check must parse four JSON endpoints, read six file kinds and compare versions. In `sh` that needs `jq`, a tool that nothing pins, and it still needs semver and pre-release logic. The script builds the check into a temporary directory instead of using `go run`, because `go run` prints "exit status 1" for the normal outcome of a pin that is behind.
- Every version comes from the file: `.mise/config.toml` (`[tools]`), `go.mod` (the `go` directive and both `require` blocks), `Containerfile` (`FROM`), `compose*.yaml` (`image:`), `internal/web/assets/README.md` (bundle line) and `.refs/REFERENCES.md` (rows that state a tag on a GitHub project). The code and the script hold no version. No version is compared with one from another source.
- Release identity: a pin compares only with a release of the same prefix, the same suffix and at least as many numeric groups, at the precision of the pin. That keeps `3.24.4` away from the Alpine date tag `20260805`, keeps `18.7-alpine3.24` away from the alias `19-alpine3.24`, lets the `go 1.27` directive ignore patch releases, and keeps `skill-v4.11.1` apart from the `cli-v…` and `engine-v…` lines of the same project. A trailing `v` in a prefix is not significant, so the mise pin `0.3.1118` matches the release tag `v0.3.1118`.
- Pre-releases: the Go index and GitHub flag them, and the tag suffix (`-rc`, `-beta`, …) is a third filter for Docker Hub, which has no flag.
- Images compare the tag first and then the manifest-list digest of that same tag, so a tag that is rebuilt under the same name is caught. I checked that path with a wrong digest: the report named it, and I restored the file.
- No silent gap: a missing file, an unreadable pin, an image with no version tag, an image outside Docker Hub, a tag on a project that is not GitHub, a module `go list` does not report, and a failed request are all errors (exit 2). "All current" is never printed then. I hit the GitHub limit of 60 unauthenticated requests per hour during the work: the report said so and exited 2, so that path is checked live.
- Findings of the real run (no upgrade made, as asked):
  - `go.mod:26` `github.com/segmentio/asm` v1.1.3 → v1.2.1.
  - `compose.yaml:38` postgres `18.7-alpine3.24` → `19.0-alpine3.24`. PostgreSQL 19.0 is a stable release: postgresql.org lists 19 as the current major (19.0 released 2026-11-19) and the Hub tag exists. The RC tag `19rc2` is filtered out, as the issue requires.
  - `.refs/REFERENCES.md:17` Impeccable `skill-v4.11.1` → `skill-v4.12.0`.
  - `.refs/REFERENCES.md:19` deeporg `v3.28.0` → `v3.28.1`.
  - Skip: `mcp-dir/olist-mcp` `v0.1.0` states a tag, but the repository publishes no release and no tag, so there is nothing to compare.
- XERJ: `xerj_memory_recall` for this area returned two budget and ratelimit traps, which do not apply here. `xerj search --prefix olistmcp-agents "outdated check pins latest release"` found `.agents/work/issues/0021-upgrade-dependencies.md:14`: the first upgrade round did this check by hand and left the same list of files, so this command automates it. `go list -m -u all` also lists modules of the upstream graph that this module does not require; issue 0021 shows `go mod tidy` removes them, so the check reads only the modules of `go.mod`.

## Follow-ups

- `.mise/mise.lock` repeats the tool versions with checksums. The check reads `config.toml` and relies on mise to keep the lock in step; if a stale lock must be caught, a later issue can compare the two files.
- Reference rows pinned by commit alone (Solar icons, DatastarUI, DataCore) and the OpenAPI document SHA-256 state no release, so the check does not compare them. A commit-level check needs the commit of the latest tag.
- GitHub allows 60 unauthenticated requests per hour from one address; one run uses about eight. A token is only needed if that limit becomes a problem.
- The postgres 18 → 19 upgrade is a major version: it needs a dump and restore or a logical replication plan, not a tag change. The coordinator decides when.

## Result

`mise run outdated` is the D0048 check. `scripts/outdated` (POSIX, `#MISE`) builds `internal/tooling/outdated` and runs it at the repository root. It reads every pin from the file that holds it, asks Go and GitHub and Docker Hub for the latest stable release, prints one line per pin that is behind with current → latest and `file:line`, prints one line per pin without a release to compare, then a summary. Exit codes: 0 all current, 1 at least one pin behind, 2 the check could not finish (with the reason on stderr).

Usage: `mise run outdated`. It needs the network and is not part of the gate; TESTING.md lists it and `docs/status.md` records it. Unit tests (`internal/tooling/outdated/*_test.go`) run offline in the gate: version parsing and ordering, the release-shape rule, the pre-release filter, newest selection, every file parser, the four JSON parsers, and the report and exit codes.

Known gaps: `.mise/mise.lock` is not read (mise keeps it in step with `config.toml`); reference rows without a tag are not compared; only Docker Hub images are supported, and another registry is reported as an error.
