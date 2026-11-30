# 0095: The integration suite has room under its time limit

- status: done
- agent: coordinator
- branch: issue/0095-integration-timeout
- depends-on: -
- touches: scripts/integration
- docs: -

## Goal

Reported by agent-3 in 0087 (2026-11-30). The integration suite takes 225 to 290 s under `-race`, and `scripts/integration` stops it at 300 s. A correct run failed with a timeout.

## Acceptance criteria

- [x] `go test -timeout` in `scripts/integration` is 600 s.

## Log

- 2026-11-30: limit raised from 300 s to 600 s. The checks do not change. Follow-up: keep the suite fast; split or parallelize tests when one run passes 450 s.

## Result

The suite has twice its current run time as its limit.
