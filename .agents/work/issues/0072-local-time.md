# 0072: The dashboard shows every date and time in the viewer's time zone, 24-hour clock

- status: done
- agent: agent-4
- branch: issue/0072-local-time
- depends-on: -
- touches: internal/web (templates, components, tests), .agents/skills/dashboard-ui (one rule line, if the skill needs it)
- docs: -

## Goal

Developer request (2026-11-29). The database keeps every timestamp in UTC (good practice, no change). The dashboard must show each date and time in the time zone of the person who looks at the page, with the date format of their system and a 24-hour clock. A time in another zone without a label is confusing: the viewer reads the clock and takes it as local. No settings menu now.

## Acceptance criteria

- [x] One shared templ component renders every timestamp of the dashboard: `<time datetime="<RFC 3339 UTC>">`, with a Datastar expression that writes the text with `Intl.DateTimeFormat(undefined, {dateStyle, timeStyle, hourCycle: 'h23'})` (browser locale and time zone, 24 hours). Relative values ("3 minutes ago") and durations (lag) keep their form; only absolute dates and times change.
- [x] Before Datastar runs (and without JavaScript), the element shows the UTC value with an explicit `UTC` label, never an unlabeled time. The full UTC value is also in the `title` attribute.
- [x] Every place that formats a time for display in `internal/web` (`log.go`, `activity.go`, `accounts.go`, `web.go` and the others: find them with XERJ) uses the component. No `time.Format` of a display time remains in templates or handlers; a test fails if one is added (for example, the component is the only caller of the display layout).
- [x] D0060: no project-written JavaScript file and no inline script. A Datastar expression is allowed.
- [x] Tests: the rendered HTML carries the UTC `datetime`, the labeled fallback and the expression, for a page of each kind (list, detail, log). The dashboard review skill evidence (screenshot of one page in a non-UTC browser zone, for example `TZ=America/Sao_Paulo`) is in the report.

## Notes

- Read `.agents/skills/dashboard-ui/SKILL.md` before you start and `.agents/skills/dashboard-ui-review/SKILL.md` before you report.
- CSV or API output is not in scope: it stays UTC.

## Log

- XERJ found the display-time callers: `internal/web/activity.go:138`, `internal/web/accounts.go:410`, `internal/web/access.go:140`, `internal/web/log.templ:240` and `:265`, `internal/web/accounts.templ:188` and `:445`, `internal/web/credentials.templ:274`, and `internal/web/permissions.templ:446`. The UTC calendar metadata at `internal/web/components/date_time.templ:25` is not a display timestamp and stays unchanged.
- Added `components.Time`. It renders RFC 3339 UTC metadata, a full UTC title, a labeled UTC fallback, local `Intl.DateTimeFormat` text on a 24-hour clock, and unchanged relative text. Denial dates use the date-only form. API and CSV output do not change.
- Removed `logTime` and `exactTime`. Added `TestDashboardTimesUseOneComponent` to reject a new `<time>` element or display `Format` call outside the component. The only allowed `time.DateOnly` format is the calendar metadata of `DateTimeInput`.
- The first browser review found a Datastar 1.0.5 morph trap: unchanged `data-init` attributes do not run again on existing live rows. The body now dispatches `times-refresh` after each `datastar-patch-elements` event. Each time element runs the same format expression. Reference: <https://data-star.dev/reference/attributes#attribute-evaluation-order>. No project JavaScript file or inline script was added.
- Focused checks passed: `mise exec -- go test -race -timeout 180s ./internal/web ./internal/web/components`.
- Dashboard review passed in `pt-BR` and `America/Sao_Paulo`: 50 local access-log rows, request detail, filter patch, live patch, labeled UTC without JavaScript, seven widths, Light/Dark/System, and no console error. Evidence is in `.agents/scratch/0072/review.md` and `.agents/scratch/0072/report.json`.
- XERJ reference hit used for the existing patch path: `datastar-go/datastar/elements.go:94` (commit `60dc10ebdaad3207d71e4bd8c1f158e65bb4acb0`, MIT). The morph behavior was then measured in the dashboard and checked against the official Datastar attribute reference.
- No proposal is needed. The change uses the accepted D0059 and D0060 design.
- Final checks passed after the rebase on `dev` commit `bf95e621`: `mise run gate` and `GATEWAY_TEST_DSN=postgres://postgres@127.0.0.1:55476/postgres?sslmode=disable mise run integration`. Podman kept a stale port forward on 55472, although a host bind probe also refused that port, so the issue-owned container used free port 55476. `TestJobsShutdownReleasesLease` timed out once, passed alone, and then passed in the full rerun. The container was removed after the test.

## Follow-ups

- The dashboard review measured two existing control-height exceptions: desktop theme buttons are 34 px from 640 px, and permission checkboxes are 20 px. They are outside issue 0072.

## Result

Implemented one `components.Time` element for every dashboard timestamp. Absolute values use the viewer's locale and time zone on a 24-hour clock. The server text is labeled UTC, and the `title` holds the full UTC value. Relative values, durations, API output and CSV output keep their form. Datastar patches refresh existing rows as well as new rows.

No operator action is required. The dashboard has no time-zone setting. Unit tests, the full gate, integration tests and the non-UTC browser review passed. Evidence is in `.agents/scratch/0072/review.md`. The review found only the two pre-existing control-height exceptions listed under Follow-ups.
