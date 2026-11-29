package components

import (
	"fmt"
	"strings"
)

type calendarExpressions struct {
	key string
}

func (calendar calendarExpressions) expression(expression string) string {
	return strings.ReplaceAll(expression, "$picker", "$"+calendar.key)
}

func (calendar calendarExpressions) signals() string {
	return fmt.Sprintf("{%s: {month: '', day: '', cursor: ''}}", calendar.key)
}

const openCalendar = `if (evt.newState !== 'open') return;
	const [date, time] = document.getElementById(el.dataset.field).value.split(/[T ]/, 2);
	const start = new Date(date + 'T00:00:00Z');
	const day = Number.isFinite(start.getTime()) ? start.toISOString().slice(0, 10) : el.dataset.today;
	$picker.day = $picker.cursor = day;
	$picker.month = day.slice(0, 7);
	el.querySelector('[data-picker-time]').value = time || '00:00'`

const drawCalendar = `if (!$picker.month) return;
	const first = new Date($picker.month + '-01T00:00:00Z');
	const monthName = new Intl.DateTimeFormat('en', {month: 'long', year: 'numeric', timeZone: 'UTC'});
	const dayName = new Intl.DateTimeFormat('en', {dateStyle: 'full', timeZone: 'UTC'});
	el.querySelector('[data-calendar-month]').textContent = monthName.format(first);
	const date = new Date(first);
	date.setUTCDate(1 - first.getUTCDay());
	for (const button of el.querySelectorAll('[data-day]')) {
		const iso = date.toISOString().split('T')[0];
		button.dataset.day = iso;
		button.textContent = date.getUTCDate();
		button.setAttribute('aria-label', dayName.format(date));
		button.setAttribute('aria-pressed', iso === $picker.day);
		button.tabIndex = iso === $picker.cursor ? 0 : -1;
		button.disabled = iso.length !== 10;
		button.toggleAttribute('data-outside', date.getUTCMonth() !== first.getUTCMonth());
		date.setUTCDate(date.getUTCDate() + 1);
	}`

const stepCalendarMonth = `const date = new Date($picker.month + '-01T00:00:00Z');
	date.setUTCMonth(date.getUTCMonth() + Number(el.value));
	const iso = date.toISOString().split('T')[0];
	if (iso.length !== 10) return;
	$picker.month = iso.slice(0, 7);
	$picker.cursor = iso`

const chooseCalendarDay = `const button = evt.target.closest('[data-day]');
	if (button) $picker.day = $picker.cursor = button.dataset.day`

const moveCalendarFocus = `const button = evt.target.closest('[data-day]');
	if (!button || evt.altKey || evt.ctrlKey || evt.metaKey) return;
	const date = new Date(button.dataset.day + 'T00:00:00Z');
	const offset = {ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7, Home: -date.getUTCDay(), End: 6 - date.getUTCDay()}[evt.key];
	if (offset === undefined) return;
	evt.preventDefault();
	date.setUTCDate(date.getUTCDate() + offset);
	const iso = date.toISOString().split('T')[0];
	if (iso.length !== 10) return;
	$picker.month = iso.slice(0, 7);
	$picker.cursor = iso;
	requestAnimationFrame(() => el.querySelector('[data-day][tabindex="0"]')?.focus())`

const commitCalendar = `const panel = el.closest('[popover]');
	const field = document.getElementById(panel.dataset.field);
	field.value = $picker.day + ' ' + panel.querySelector('[data-picker-time]').value;
	panel.hidePopover();
	field.dispatchEvent(new Event('date-chosen'))`
