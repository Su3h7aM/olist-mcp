ALTER TABLE accounts
    ALTER COLUMN budget_read_percent DROP DEFAULT,
    ALTER COLUMN budget_read_percent DROP NOT NULL,
    ALTER COLUMN budget_write_percent DROP DEFAULT,
    ALTER COLUMN budget_write_percent DROP NOT NULL;
