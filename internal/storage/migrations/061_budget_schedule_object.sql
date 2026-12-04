-- Keep legacy schedules readable and permit new base-share schedules (D0089).
ALTER TABLE accounts
    DROP CONSTRAINT accounts_budget_schedule_check,
    ADD CONSTRAINT accounts_budget_schedule_check CHECK (
        CASE jsonb_typeof(budget_schedule)
            WHEN 'array' THEN jsonb_array_length(budget_schedule) > 0
            WHEN 'object' THEN
                budget_schedule ?& ARRAY['base_share', 'ranges']
                AND jsonb_typeof(budget_schedule->'base_share') = 'number'
                AND jsonb_typeof(budget_schedule->'ranges') = 'array'
            ELSE budget_schedule IS NULL
        END
    );
