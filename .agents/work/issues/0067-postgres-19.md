# 0067: Move to PostgreSQL 19

- status: done
- agent: agent-3
- branch: issue/0067-postgres-19
- depends-on: -
- touches: compose files, Containerfile (if it names PostgreSQL), scripts (dashboard-demo, postgres-backup, postgres-restore-drill, integration hints), TESTING.md, docs/runbooks, .github workflows, internal/storage (only if a migration or a version check breaks)
- docs: TESTING.md, docs/runbooks/gateway-compose.md, docs/runbooks/postgres-backup.md, docs/status.md

## Goal

D0048: always the latest stable release. `mise run outdated` (0066) found PostgreSQL 19.0 (released 2026-11-19, tag `19.0-alpine3.24`); every pin is on 18.7. A major version changes the on-disk format, so this is an upgrade with a data path, not a tag change.

## Acceptance criteria

- [x] Every PostgreSQL image pin (Compose, CI, test instructions, demo, drill) is `19.x-alpine3.24` with its digest, read from one place where the project allows it. `mise run outdated` reports no PostgreSQL line.
- [x] The backup stack works on 19: the pgBackRest release in use supports PostgreSQL 19 (check its release notes; upgrade the pin to its latest stable release if needed). `timeout 18m mise run postgres-restore-drill` passes on 19.
- [x] All migrations apply on an empty 19 database, and `mise run gate` and `mise run integration` pass against 19.
- [x] A runbook section describes the upgrade of an existing 18 data volume to 19 (`pg_dump`/`pg_restore` or `pg_upgrade`, with the backup first and the rollback), and a test or drill script proves it on a fictional 18 volume. Choose the method and say why in the log.
- [x] Any 19 behaviour change that touches us (removed settings, changed defaults, planner changes that break the D0067 index-plan test) is fixed at the cause and named in the log, with the release-notes line.

## Notes

- Do not touch the pilot (`olist-pilot.service`) or its data volume, and do not run `update-services`. The coordinator moves the pilot after the merge, with the developer's approval, using your runbook.
- Search with XERJ (`xerj search --prefix olistmcp-src "postgres:18"`, `"18.7-alpine"`), not grep.

## Log

- The registry reports PostgreSQL `19.0-alpine3.24` at manifest digest `sha256:cac45fb483caee3668946088a1c0532db89d5285c28dbfeac889b4068296e06f`. Compose owns the pin. CI, the local test and demo helper, and both backup build stages read it from Compose. The upgrade drill keeps the pinned 18.7 image as the historical source fixture.
- `mise run outdated` reported no PostgreSQL line. The overall command exited 2 because GitHub rate-limited unrelated lookups. It also reported an unrelated Go module pin. The registry confirmed the PostgreSQL tag and digest independently.
- pgBackRest `2.59.2` release notes say “PostgreSQL 19beta4 support.” The latest stable tag `2.60.1` defines PostgreSQL 19 as its maximum supported version in `src/postgres/version.auto.h`. The PostgreSQL 19.0 PITR drill passed with `2.60.1`. It restored in 14 seconds of 45 seconds total. Image manifest `sha256:93a1e9902b17f25b99ad0d8850cefceb50bb9df54cf7e0bfa453f025c251e24a`. pgBackRest mapped an unknown `root` group to the current group during restore. Row, WAL target and keyring checks passed. Sources: [2.59.2 release notes](https://github.com/pgbackrest/pgbackrest/releases/tag/release%2F2.59.2), [2.60.1 version constants](https://github.com/pgbackrest/pgbackrest/blob/release/2.60.1/src/postgres/version.auto.h).
- Chose `pg_dumpall --globals-only` and `pg_dump`/`pg_restore` because the Gateway uses a single application database and this keeps the source volume available for rollback. The drill tested role grants, control and replica rows, identity sequence state, and rollback to the same 18 volume. The PostgreSQL 19 migration notes entry “Force standard_conforming_strings to always be on in the database server” applies to dumps made with 18 clients. The runbook and drill set that mode on both dump connections. The D0067 test passed with index scans on `pedido(account_id, contato_id)` and `pedido_item(account_id, produto_id)`. The migrations and integration suite required no storage changes. Source: [PostgreSQL 19 release notes, migration section](https://www.postgresql.org/docs/release/19.0/#RELEASE-19-MIGRATION).
- XERJ hits used after reading the files in this workspace. `olistmcp-src compose.yaml:38`, `scripts/lib/postgres.sh:22`, `scripts/dashboard-demo:7`, `scripts/backup/Containerfile:1`, `scripts/postgres-restore-drill:56`, `docs/runbooks/postgres-backup.md:8`, `TESTING.md:35` and `tests/integration/indexed_relations_test.go:19` (base `075d61f8`, index reports `a8ba469d3f35`). The index does not cover the new workspace edits. The older gate memory from issue 0048 confirmed that CI runs the gate without the shared DSN, with a separate database integration step.

## Follow-ups

- The coordinator owns the pilot upgrade after developer approval. See `docs/status.md`.

## Result

- PostgreSQL 19.0 image pin and backup image build are ready on the issue bookmark. The volume upgrade runbook and fictional rollback drill are in place.
- `mise run gate` passed, with `gate: passed`. `mise run integration` passed against 19.0 in 129.732 seconds using the same startup helper as CI. Both restore drills passed. The hosted GitHub Actions job was not run.
