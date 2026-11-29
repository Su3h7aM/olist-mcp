CREATE TABLE replica.service_orders (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 status text,
 date date,
 expected_date timestamptz,
 amount numeric,
 service_order_number text,
 service_total numeric,
 service_order_total numeric,
 piece_count numeric,
 equipment text,
 equipment_serial_number text,
 problem_description text,
 notes text,
 quote boolean,
 quoted boolean,
 service_notes text,
 internal_notes text,
 commission_rate numeric,
 commission_amount numeric,
 form_id bigint,
 accounting_account_id bigint,
 discount numeric,
 service_location_id text,
 completed_at date,
 technician text,
 contact_id bigint REFERENCES replica.contacts(id),
 seller_id bigint REFERENCES replica.sellers(id),
 revenue_expense_category_id bigint REFERENCES replica.revenue_expense_categories(id),
 receiving_method_id bigint REFERENCES replica.receiving_methods(id),
 price_list_id bigint REFERENCES replica.price_lists(id),
 deposit_id bigint REFERENCES replica.deposits(id),
 markers jsonb,
 markers_revision bigint,
 list_item jsonb,
 list_revision bigint,
 list_position bigint,
 scan_revision bigint,
 missed_scans smallint NOT NULL DEFAULT 0,
 detail jsonb,
 detail_checked_at timestamptz,
 detail_pending boolean NOT NULL DEFAULT false,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT statement_timestamp(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.service_orders_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);

CREATE INDEX service_orders_list_position ON replica.service_orders (account_id, list_position);
CREATE INDEX service_orders_pending_detail ON replica.service_orders (account_id, date DESC NULLS LAST, olist_id DESC)
 WHERE detail_pending AND deleted_at IS NULL;
CREATE INDEX service_orders_contact_id_idx ON replica.service_orders (account_id, contact_id);
CREATE INDEX service_orders_seller_id_idx ON replica.service_orders (account_id, seller_id);
CREATE INDEX service_orders_revenue_expense_category_id_idx ON replica.service_orders (account_id, revenue_expense_category_id);
CREATE INDEX service_orders_receiving_method_id_idx ON replica.service_orders (account_id, receiving_method_id);
CREATE INDEX service_orders_price_list_id_idx ON replica.service_orders (account_id, price_list_id);
CREATE INDEX service_orders_deposit_id_idx ON replica.service_orders (account_id, deposit_id);

SELECT replica.protect_table('replica.service_orders');
SELECT replica.protect_table('replica.service_orders_scan');
SELECT replica.protect_reference('replica.service_orders', 'contact_id');
SELECT replica.protect_reference('replica.service_orders', 'seller_id');
SELECT replica.protect_reference('replica.service_orders', 'revenue_expense_category_id');
SELECT replica.protect_reference('replica.service_orders', 'receiving_method_id');
SELECT replica.protect_reference('replica.service_orders', 'price_list_id');
SELECT replica.protect_reference('replica.service_orders', 'deposit_id');
