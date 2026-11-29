CREATE TABLE replica.cash_entries (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 name text,
 history text,
 date date,
 accrual_date date,
 value numeric,
 type text,
 financial_account_id bigint REFERENCES replica.financial_accounts(id),
 contact_id bigint REFERENCES replica.contacts(id),
 revenue_expense_category_id bigint REFERENCES replica.revenue_expense_categories(id),
 markers jsonb,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.bank_statements (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 name text,
 file text,
 date date,
 entry_count numeric,
 reconciled_entry_count numeric,
 financial_account_id bigint REFERENCES replica.financial_accounts(id),
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.bank_statement_movements (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 bank_statement_id bigint NOT NULL REFERENCES replica.bank_statements(id),
 date date,
 history text,
 value numeric,
 type text,
 status text,
 contact_id bigint REFERENCES replica.contacts(id),
 revenue_expense_category_id bigint REFERENCES replica.revenue_expense_categories(id),
 cash_entry_id bigint REFERENCES replica.cash_entries(id),
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.cash_entry_attachments (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 cash_entry_id bigint NOT NULL REFERENCES replica.cash_entries(id),
 ordinal bigint NOT NULL CHECK (ordinal >= 0),
 olist_id bigint,
 url text,
 external boolean,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (cash_entry_id, ordinal)
);

DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY['cash_entries', 'bank_statements'] LOOP
  EXECUTE format('ALTER TABLE replica.%I ADD COLUMN list_item jsonb, ADD COLUMN list_revision bigint,
   ADD COLUMN list_position bigint, ADD COLUMN scan_revision bigint, ADD COLUMN missed_scans smallint NOT NULL DEFAULT 0,
   ADD COLUMN detail jsonb, ADD COLUMN detail_pending boolean NOT NULL DEFAULT false,
   ADD COLUMN detail_loaded boolean NOT NULL DEFAULT false, ADD COLUMN detail_checked_at timestamptz', resource);
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, list_position)', resource);
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, list_revision DESC NULLS LAST, olist_id DESC)
   WHERE detail_pending AND deleted_at IS NULL', resource);
  EXECUTE format('CREATE TABLE replica.%I (
   account_id uuid PRIMARY KEY REFERENCES accounts(id),
   revision bigint NOT NULL,
   ready boolean NOT NULL DEFAULT false
  )', resource || '_scan');
  PERFORM replica.protect_table(format('replica.%I', resource || '_scan')::regclass);
 END LOOP;
END $$;

CREATE INDEX ON replica.cash_entries (account_id, financial_account_id);
CREATE INDEX ON replica.cash_entries (account_id, contact_id);
CREATE INDEX ON replica.cash_entries (account_id, revenue_expense_category_id);
CREATE INDEX ON replica.bank_statements (account_id, financial_account_id);
CREATE INDEX ON replica.bank_statement_movements (account_id, bank_statement_id);
CREATE INDEX ON replica.bank_statement_movements (account_id, contact_id);
CREATE INDEX statement_movements_category_idx ON replica.bank_statement_movements (account_id, revenue_expense_category_id);
CREATE INDEX ON replica.bank_statement_movements (account_id, cash_entry_id);
CREATE INDEX ON replica.cash_entry_attachments (account_id, cash_entry_id);

SELECT replica.protect_table('replica.cash_entries');
SELECT replica.protect_table('replica.bank_statements');
SELECT replica.protect_table('replica.bank_statement_movements');
SELECT replica.protect_table('replica.cash_entry_attachments');

SELECT replica.protect_reference('replica.cash_entries', 'financial_account_id');
SELECT replica.protect_reference('replica.cash_entries', 'contact_id');
SELECT replica.protect_reference('replica.cash_entries', 'revenue_expense_category_id');
SELECT replica.protect_reference('replica.bank_statements', 'financial_account_id');
SELECT replica.protect_reference('replica.bank_statement_movements', 'bank_statement_id');
SELECT replica.protect_reference('replica.bank_statement_movements', 'contact_id');
SELECT replica.protect_reference('replica.bank_statement_movements', 'revenue_expense_category_id');
SELECT replica.protect_reference('replica.bank_statement_movements', 'cash_entry_id');
SELECT replica.protect_reference('replica.cash_entry_attachments', 'cash_entry_id');

-- A parent that misses two complete list sweeps also loses its embedded rows.
CREATE FUNCTION replica.mark_children_deleted() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 EXECUTE format('UPDATE replica.%I SET deleted_at=$1,revision=$2
  WHERE account_id=$3 AND %I=$4 AND deleted_at IS NULL AND revision<$2', TG_ARGV[0], TG_ARGV[1])
 USING NEW.deleted_at, NEW.revision, NEW.account_id, NEW.id;
 RETURN NULL;
END $$;

CREATE TRIGGER mark_movements_deleted AFTER UPDATE OF deleted_at ON replica.bank_statements
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('bank_statement_movements', 'bank_statement_id');

CREATE TRIGGER mark_attachments_deleted AFTER UPDATE OF deleted_at ON replica.cash_entries
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('cash_entry_attachments', 'cash_entry_id');
