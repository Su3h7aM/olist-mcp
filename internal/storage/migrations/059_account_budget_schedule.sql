-- One budget share for reads and writes, set by a weekly schedule (D0084).
-- budget_schedule is NULL for "use the default", or a JSON array of ranges:
-- {"days": [weekday numbers, Sunday is 0], "start": "HH:MM", "end": "HH:MM",
-- "percent": 1..100}. The database checks only the shape: the coverage of the
-- week (no gap, no overlap) is checked by accounts.Schedule.Validate, in
-- every write path and when the row is read.
ALTER TABLE accounts
    ADD COLUMN budget_schedule jsonb
        CHECK (jsonb_typeof(budget_schedule) = 'array' AND jsonb_array_length(budget_schedule) > 0);

-- An explicit share becomes one range for the whole week: 24 hours on each
-- day. LEAST skips a NULL side, so an explicit side wins over an inherited one.
UPDATE accounts
   SET budget_schedule = jsonb_build_array(jsonb_build_object(
        'days', jsonb_build_array(0, 1, 2, 3, 4, 5, 6),
        'start', '00:00',
        'end', '00:00',
        'percent', LEAST(budget_read_percent, budget_write_percent)))
 WHERE budget_read_percent IS NOT NULL OR budget_write_percent IS NOT NULL;

ALTER TABLE accounts
    DROP COLUMN budget_read_percent,
    DROP COLUMN budget_write_percent;
