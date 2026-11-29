ALTER TABLE replica.invoices
 ADD COLUMN status text CHECK (status <> ''),
 ADD COLUMN type text CHECK (type <> ''),
 ADD COLUMN number text,
 ADD COLUMN series text,
 ADD COLUMN access_key text,
 ADD COLUMN issue_date date,
 ADD COLUMN expected_date date,
 ADD COLUMN customer_name text,
 ADD COLUMN customer_code text,
 ADD COLUMN customer_trade_name text,
 ADD COLUMN customer_person_type text CHECK (customer_person_type <> ''),
 ADD COLUMN customer_tax_id text,
 ADD COLUMN customer_state_registration text,
 ADD COLUMN customer_rg text,
 ADD COLUMN customer_phone text,
 ADD COLUMN customer_mobile_phone text,
 ADD COLUMN customer_email text,
 ADD COLUMN customer_address text,
 ADD COLUMN customer_address_number text,
 ADD COLUMN customer_address_complement text,
 ADD COLUMN customer_address_neighborhood text,
 ADD COLUMN customer_address_municipality text,
 ADD COLUMN customer_address_postal_code text,
 ADD COLUMN customer_address_state_code text,
 ADD COLUMN customer_address_country text,
 ADD COLUMN shipping_address text,
 ADD COLUMN shipping_address_number text,
 ADD COLUMN shipping_address_complement text,
 ADD COLUMN shipping_address_neighborhood text,
 ADD COLUMN shipping_address_municipality text,
 ADD COLUMN shipping_address_postal_code text,
 ADD COLUMN shipping_address_state_code text,
 ADD COLUMN shipping_address_country text,
 ADD COLUMN shipping_address_recipient_name text,
 ADD COLUMN shipping_address_tax_id text,
 ADD COLUMN shipping_address_person_type text,
 ADD COLUMN shipping_address_phone text,
 ADD COLUMN shipping_address_state_registration text,
 ADD COLUMN amount numeric,
 ADD COLUMN product_amount numeric,
 ADD COLUMN freight_amount numeric,
 ADD COLUMN seller_name text,
 ADD COLUMN tracking_code text,
 ADD COLUMN tracking_url text,
 ADD COLUMN freight_payer text,
 ADD COLUMN volume_count bigint,
 ADD COLUMN gross_weight numeric,
 ADD COLUMN net_weight numeric,
 ADD COLUMN ecommerce_name text,
 ADD COLUMN ecommerce_order_number text,
 ADD COLUMN sales_channel_order_number text,
 ADD COLUMN sales_channel text,
 ADD COLUMN origin_id text,
 ADD COLUMN origin_type text CHECK (origin_type <> ''),
 ADD COLUMN purpose text CHECK (purpose <> ''),
 ADD COLUMN tax_regime text CHECK (tax_regime <> ''),
 ADD COLUMN included_at timestamptz,
 ADD COLUMN icms_base numeric,
 ADD COLUMN icms_amount numeric,
 ADD COLUMN icms_st_base numeric,
 ADD COLUMN icms_st_amount numeric,
 ADD COLUMN service_amount numeric,
 ADD COLUMN insurance_amount numeric,
 ADD COLUMN other_amount numeric,
 ADD COLUMN ipi_amount numeric,
 ADD COLUMN issqn_amount numeric,
 ADD COLUMN discount_amount numeric,
 ADD COLUMN billed_amount numeric,
 ADD COLUMN notes text,
 ADD COLUMN payment_terms text,
 ADD COLUMN invoice_amount_with_taxes numeric,
 ADD COLUMN deferred_base_amount numeric,
 ADD COLUMN destination_icms_share_percentage numeric,
 ADD COLUMN destination_icms_fcp_total_amount numeric,
 ADD COLUMN returned_ipi_amount numeric,
 ADD COLUMN credit_invoice_type text,
 ADD COLUMN debit_invoice_type text,
 ADD COLUMN ibs_cbs_base_total_amount numeric,
 ADD COLUMN state_ibs_total_amount numeric,
 ADD COLUMN cbs_total_amount numeric,
 ADD COLUMN carrier_name text,
 ADD COLUMN carrier_tax_id text,
 ADD COLUMN carrier_state_registration text,
 ADD COLUMN carrier_address text,
 ADD COLUMN carrier_municipality text,
 ADD COLUMN carrier_state_code text,
 ADD COLUMN contact_id bigint REFERENCES replica.contacts(id),
 ADD COLUMN seller_id bigint REFERENCES replica.sellers(id),
 ADD COLUMN shipping_method_id bigint REFERENCES replica.shipping_methods(id),
 ADD COLUMN freight_method_id bigint REFERENCES replica.freight_methods(id),
 ADD COLUMN intermediary_id bigint REFERENCES replica.intermediaries(id),
 ADD COLUMN transaction_type_id bigint REFERENCES replica.transaction_types(id),
 ADD COLUMN payment_type_id bigint REFERENCES replica.payment_types(id),
 ADD COLUMN payment_method_id bigint REFERENCES replica.payment_methods(id),
 ADD COLUMN ecommerce_channel_id bigint REFERENCES replica.ecommerce_channels(id),
 ADD COLUMN list_item jsonb,
 ADD COLUMN list_revision bigint,
 ADD COLUMN list_position bigint,
 ADD COLUMN scan_revision bigint,
 ADD COLUMN missed_scans smallint NOT NULL DEFAULT 0,
 ADD COLUMN detail jsonb,
 ADD COLUMN detail_pending boolean NOT NULL DEFAULT false,
 ADD COLUMN detail_checked_at timestamptz,
 ADD COLUMN markers jsonb,
 ADD COLUMN markers_revision bigint;
GRANT SELECT (status, type, number, series, access_key,
 issue_date, expected_date, customer_name, customer_code, customer_trade_name,
 customer_person_type, customer_tax_id, customer_state_registration, customer_rg, customer_phone,
 customer_mobile_phone, customer_email, customer_address, customer_address_number, customer_address_complement,
 customer_address_neighborhood, customer_address_municipality, customer_address_postal_code, customer_address_state_code, customer_address_country,
 shipping_address, shipping_address_number, shipping_address_complement, shipping_address_neighborhood, shipping_address_municipality,
 shipping_address_postal_code, shipping_address_state_code, shipping_address_country, shipping_address_recipient_name, shipping_address_tax_id,
 shipping_address_person_type, shipping_address_phone, shipping_address_state_registration, amount, product_amount,
 freight_amount, seller_name, tracking_code, tracking_url, freight_payer,
 volume_count, gross_weight, net_weight, ecommerce_name, ecommerce_order_number,
 sales_channel_order_number, sales_channel, origin_id, origin_type, purpose,
 tax_regime, included_at, icms_base, icms_amount, icms_st_base,
 icms_st_amount, service_amount, insurance_amount, other_amount, ipi_amount,
 issqn_amount, discount_amount, billed_amount, notes, payment_terms,
 invoice_amount_with_taxes, deferred_base_amount, destination_icms_share_percentage, destination_icms_fcp_total_amount, returned_ipi_amount,
 credit_invoice_type, debit_invoice_type, ibs_cbs_base_total_amount, state_ibs_total_amount, cbs_total_amount,
 carrier_name, carrier_tax_id, carrier_state_registration,
 carrier_address, carrier_municipality, carrier_state_code, contact_id, seller_id,
 shipping_method_id, freight_method_id, intermediary_id, transaction_type_id, payment_type_id,
 payment_method_id, ecommerce_channel_id, list_revision, list_position, scan_revision,
 missed_scans, detail_pending, detail_checked_at, markers, markers_revision) ON replica.invoices TO gateway_replica_reader;
CREATE INDEX ON replica.invoices (account_id, list_position);
CREATE INDEX ON replica.invoices (account_id) WHERE detail_pending AND deleted_at IS NULL;
CREATE INDEX ON replica.invoices (account_id, contact_id);
SELECT replica.protect_reference('replica.invoices', 'contact_id');
CREATE INDEX ON replica.invoices (account_id, seller_id);
SELECT replica.protect_reference('replica.invoices', 'seller_id');
CREATE INDEX ON replica.invoices (account_id, shipping_method_id);
SELECT replica.protect_reference('replica.invoices', 'shipping_method_id');
CREATE INDEX ON replica.invoices (account_id, freight_method_id);
SELECT replica.protect_reference('replica.invoices', 'freight_method_id');
CREATE INDEX ON replica.invoices (account_id, intermediary_id);
SELECT replica.protect_reference('replica.invoices', 'intermediary_id');
CREATE INDEX ON replica.invoices (account_id, transaction_type_id);
SELECT replica.protect_reference('replica.invoices', 'transaction_type_id');
CREATE INDEX ON replica.invoices (account_id, payment_type_id);
SELECT replica.protect_reference('replica.invoices', 'payment_type_id');
CREATE INDEX ON replica.invoices (account_id, payment_method_id);
SELECT replica.protect_reference('replica.invoices', 'payment_method_id');
CREATE INDEX ON replica.invoices (account_id, ecommerce_channel_id);
SELECT replica.protect_reference('replica.invoices', 'ecommerce_channel_id');

CREATE TABLE replica.invoices_scan (
 account_id uuid PRIMARY KEY REFERENCES accounts(id),
 revision bigint NOT NULL,
 ready boolean NOT NULL DEFAULT false
);
SELECT replica.protect_table('replica.invoices_scan');

CREATE TABLE replica.invoice_items (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint CHECK (olist_id > 0),
 invoice_id bigint NOT NULL REFERENCES replica.invoices(id),
 product_id bigint REFERENCES replica.products(id),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 detail_loaded boolean NOT NULL DEFAULT false,
 missed_scans smallint NOT NULL DEFAULT 0,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id),
 code text,
 ncm text,
 description text,
 unit text,
 quantity numeric,
 unit_price numeric,
 total_amount numeric,
 freight_amount numeric,
 total_amount_with_taxes numeric,
 cfop text,
 transaction_type text,
 origin text,
 gtin text,
 packaging_gtin text,
 type text CHECK (type <> ''),
 purchase_order_number text,
 purchase_order_item_number bigint,
 net_weight numeric,
 gross_weight numeric,
 additional_info text,
 note text,
 pis_tax_amount numeric,
 icms_tax_amount numeric,
 cofins_tax_amount numeric,
 simple_tax_amount numeric,
 ipi_tax_amount numeric,
 ibs_cbs_tax_status_code text,
 ibs_cbs_tax_class_code text,
 cbs_tax_amount numeric,
 state_ibs_tax_amount numeric
);
CREATE UNIQUE INDEX ON replica.invoice_items (invoice_id, ordinal) WHERE olist_id IS NULL;
CREATE INDEX ON replica.invoice_items (account_id, invoice_id);
CREATE INDEX ON replica.invoice_items (account_id, product_id);
SELECT replica.protect_table('replica.invoice_items');
SELECT replica.protect_reference('replica.invoice_items', 'invoice_id');
SELECT replica.protect_reference('replica.invoice_items', 'product_id');

DO $$
DECLARE child text;
BEGIN
 FOREACH child IN ARRAY ARRAY['invoice_installments', 'invoice_integrated_payments'] LOOP
  EXECUTE format('CREATE TABLE replica.%I (
   id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
   account_id uuid NOT NULL REFERENCES accounts(id),
   invoice_id bigint NOT NULL REFERENCES replica.invoices(id),
   ordinal integer NOT NULL CHECK (ordinal >= 0),
   amount numeric,
   raw jsonb NOT NULL,
   synced_at timestamptz NOT NULL DEFAULT now(),
   deleted_at timestamptz,
   missed_scans smallint NOT NULL DEFAULT 0,
   revision bigint NOT NULL,
   UNIQUE (invoice_id, ordinal)
  )', child);
 END LOOP;
END $$;
ALTER TABLE replica.invoice_installments
 ADD COLUMN days bigint,
 ADD COLUMN date date,
 ADD COLUMN notes text,
 ADD COLUMN payment_type_id bigint REFERENCES replica.payment_types(id),
 ADD COLUMN payment_method_id bigint REFERENCES replica.payment_methods(id);
CREATE INDEX ON replica.invoice_installments (account_id, payment_type_id);
CREATE INDEX ON replica.invoice_installments (account_id, payment_method_id);
SELECT replica.protect_reference('replica.invoice_installments', 'payment_type_id');
SELECT replica.protect_reference('replica.invoice_installments', 'payment_method_id');

ALTER TABLE replica.invoice_integrated_payments
 ADD COLUMN payment_type bigint,
 ADD COLUMN intermediary_cnpj text,
 ADD COLUMN authorization_code text,
 ADD COLUMN card_brand_code bigint;

DO $$
DECLARE child text;
BEGIN
 FOREACH child IN ARRAY ARRAY['invoice_installments', 'invoice_integrated_payments'] LOOP
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, invoice_id)', child);
  PERFORM replica.protect_table(format('replica.%I', child)::regclass);
  PERFORM replica.protect_reference(format('replica.%I', child)::regclass, 'invoice_id');
 END LOOP;
END $$;

CREATE FUNCTION replica.tombstone_invoice_children() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE child text;
BEGIN
 FOREACH child IN ARRAY ARRAY['invoice_items', 'invoice_installments', 'invoice_integrated_payments'] LOOP
  EXECUTE format('UPDATE replica.%I SET deleted_at=$3, revision=GREATEST(revision,$4), missed_scans=2
   WHERE account_id=$1 AND invoice_id=$2 AND deleted_at IS NULL', child)
   USING NEW.account_id, NEW.id, NEW.deleted_at, NEW.revision;
 END LOOP;
 RETURN NULL;
END;
$$;
REVOKE EXECUTE ON FUNCTION replica.tombstone_invoice_children() FROM PUBLIC;
CREATE TRIGGER tombstone_invoice_children AFTER UPDATE OF deleted_at ON replica.invoices
 FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
 EXECUTE FUNCTION replica.tombstone_invoice_children();
