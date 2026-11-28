ALTER TABLE accounts
    ADD COLUMN budget_read_percent smallint NOT NULL DEFAULT 50 CHECK (budget_read_percent BETWEEN 1 AND 100),
    ADD COLUMN budget_write_percent smallint NOT NULL DEFAULT 50 CHECK (budget_write_percent BETWEEN 1 AND 100);
