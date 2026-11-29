package components

import "time"

// TimeArgs selects an absolute local time or keeps relative text supplied by
// the caller. DateOnly keeps a denial date short.
type TimeArgs struct {
	At           time.Time
	Class        string
	Relative     bool
	RelativeText string
	DateOnly     bool
}

// TimePatchEvent names the refresh after a Datastar element patch. A morph
// keeps unchanged attributes, so existing time elements need this event.
const TimePatchEvent = "times-refresh"

// RefreshTimes asks every time element to run its shared format expression.
const RefreshTimes = `document.querySelectorAll('time').forEach(time => time.dispatchEvent(new Event('` + TimePatchEvent + `')))`

// formatTime runs after Datastar inserts or patches the element. The server
// text remains a labeled UTC fallback when scripts cannot run.
const formatTime = `if (el.dataset.relative === 'true') return;
const dateStyle = 'medium';
const timeStyle = el.dataset.dateOnly === 'true' ? undefined : 'medium';
const date = new Date(el.getAttribute('datetime'));
if (!Number.isFinite(date.getTime())) return;
el.textContent = new Intl.DateTimeFormat(undefined, {dateStyle, timeStyle, hourCycle: 'h23'}).format(date)`
