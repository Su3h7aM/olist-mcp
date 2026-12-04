package components

import "fmt"

// TimePicker sets up TimeInput. Label names the field in the popover and its
// button. AllowDayEnd adds 24:00, the end of a day, for an end time.
type TimePicker struct {
	Label       string
	AllowDayEnd bool
}

// dayEndHour is the hour of 24:00. It takes no minutes.
const dayEndHour = "24"

// clockHours are the hours of a day on a 24-hour clock, and clockMinutes the
// minutes the picker offers. Any other minute is typed in the field.
var (
	clockHours   = clockValues(24, 1)
	clockMinutes = clockValues(12, 5)
)

func clockValues(count, step int) []string {
	values := make([]string, count)
	for i := range values {
		values[i] = fmt.Sprintf("%02d", i*step)
	}
	return values
}

const clockFields = "hour: '', minute: ''"

// openClock reads the field when the popover opens. A value that is not a
// time of the picker selects nothing.
const openClock = `if (evt.newState !== 'open') return;
	const [hour, minute] = document.getElementById(el.dataset.field).value.trim().split(':');
	const known = /^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(hour + ':' + minute) || (el.dataset.dayEnd === 'true' && hour === '24' && minute === '00');
	$picker.hour = known ? hour : '';
	$picker.minute = known ? minute : ''`

const drawClock = `const hour = $picker.hour, minute = $picker.minute;
	for (const button of el.querySelectorAll('[data-hour]')) button.setAttribute('aria-pressed', button.dataset.hour === hour);
	for (const button of el.querySelectorAll('[data-minute]')) {
		button.disabled = hour === '24';
		button.setAttribute('aria-pressed', hour !== '24' && button.dataset.minute === minute);
	}`

// writeClock copies the selection into the field and sends input, so the
// form sees a change as if the operator typed it.
const writeClock = `const field = document.getElementById(el.closest('[popover]').dataset.field);
	field.value = $picker.hour + ':' + $picker.minute;
	field.dispatchEvent(new Event('input', {bubbles: true}))`

// chooseClockHour keeps the popover open for the minute. 24:00 takes no minutes.
const chooseClockHour = `const button = evt.target.closest('[data-hour]');
	if (!button) return;
	$picker.hour = button.dataset.hour;
	if ($picker.hour === '24' || !$picker.minute) $picker.minute = '00';
	` + writeClock

// chooseClockMinute ends the choice and closes the popover, which returns the
// focus to its button.
const chooseClockMinute = `const button = evt.target.closest('[data-minute]');
	if (!button || button.disabled) return;
	$picker.minute = button.dataset.minute;
	if (!$picker.hour) $picker.hour = '00';
	` + writeClock + `;
	el.closest('[popover]').hidePopover()`
