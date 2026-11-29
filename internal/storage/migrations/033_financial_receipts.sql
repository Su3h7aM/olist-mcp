CREATE TABLE replica.receivable_receipts (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 receivable_id bigint NOT NULL REFERENCES replica.receivables(id),
 date date,
 type text,
 paid_amount numeric,
 fee_amount numeric,
 interest_amount numeric,
 discount_amount numeric,
 addition_amount numeric,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);
SELECT replica.protect_table('replica.receivable_receipts');
SELECT replica.protect_reference('replica.receivable_receipts', 'receivable_id');
CREATE INDEX receivable_receipts_account_id_receivable_id_idx ON replica.receivable_receipts (account_id, receivable_id);

CREATE TABLE replica.payable_receipts (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 payable_id bigint NOT NULL REFERENCES replica.payables(id),
 date date,
 type text,
 paid_amount numeric,
 fee_amount numeric,
 interest_amount numeric,
 discount_amount numeric,
 addition_amount numeric,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);
SELECT replica.protect_table('replica.payable_receipts');
SELECT replica.protect_reference('replica.payable_receipts', 'payable_id');
CREATE INDEX payable_receipts_account_id_payable_id_idx ON replica.payable_receipts (account_id, payable_id);
