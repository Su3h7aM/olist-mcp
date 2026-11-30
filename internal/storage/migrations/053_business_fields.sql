-- ISO calendar dates can enter through either order response or the legacy column.
CREATE FUNCTION replica.order_date(value text) RETURNS date
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
 SELECT CASE WHEN value COLLATE "C" ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'
             AND pg_input_is_valid(value, 'date') THEN value::date END
$$;

CREATE TABLE order_date_migration_counts (
 account_id uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
 invalid_count bigint NOT NULL CHECK (invalid_count > 0)
);

LOCK TABLE replica.orders IN ACCESS EXCLUSIVE MODE;
INSERT INTO order_date_migration_counts (account_id, invalid_count)
 SELECT account_id, count(*) FROM replica.orders
 WHERE created_at IS NOT NULL AND replica.order_date(created_at) IS NULL
 GROUP BY account_id;

ALTER TABLE replica.orders ALTER COLUMN created_at TYPE date USING replica.order_date(created_at);

CREATE FUNCTION replica.canonical_tax_id(value text, required_length integer DEFAULT NULL) RETURNS text
LANGUAGE plpgsql IMMUTABLE PARALLEL SAFE AS $$
DECLARE
 digits text;
 digit_count integer;
 check_position integer;
 digit_position integer;
 weight integer;
 remainder integer;
BEGIN
 IF value IS NULL OR value COLLATE "C" ~ '[^0-9./[:space:]-]' THEN RETURN NULL; END IF;
 digits := regexp_replace(value, '[^0-9]', '', 'g');
 digit_count := length(digits);
 IF digit_count NOT IN (11,14) OR (required_length IS NOT NULL AND digit_count <> required_length)
    OR digits ~ '^([0-9])\1+$' THEN RETURN NULL; END IF;

 FOR check_position IN digit_count - 1 .. digit_count LOOP
  remainder := 0;
  FOR digit_position IN 1 .. check_position - 1 LOOP
   weight := CASE WHEN digit_count = 11 THEN check_position + 1 - digit_position
                  ELSE 2 + (check_position - digit_position - 1) % 8 END;
   remainder := remainder + substr(digits, digit_position, 1)::integer * weight;
  END LOOP;
  remainder := remainder % 11;
  IF substr(digits, check_position, 1)::integer <> (CASE WHEN remainder < 2 THEN 0 ELSE 11 - remainder END) THEN
   RETURN NULL;
  END IF;
 END LOOP;
 RETURN digits;
END
$$;

ALTER TABLE replica.contacts RENAME COLUMN tax_id TO tax_id_display;
ALTER TABLE replica.contacts ADD COLUMN tax_id text
 GENERATED ALWAYS AS (replica.canonical_tax_id(tax_id_display)) STORED;
-- Only the seller list has the contact document. An order names the seller without it.
ALTER TABLE replica.sellers ADD COLUMN cpf text
 GENERATED ALWAYS AS (replica.canonical_tax_id(list_item #>> '{contato,cpfCnpj}', 11)) STORED;
GRANT SELECT (tax_id) ON replica.contacts TO gateway_replica_reader;
GRANT SELECT (cpf) ON replica.sellers TO gateway_replica_reader;

CREATE FUNCTION replica.sku_key(value text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
 SELECT CASE WHEN value ~ '[^[:space:]]' THEN value END
$$;

UPDATE replica.products SET sku = NULL WHERE sku IS NOT NULL AND replica.sku_key(sku) IS NULL;
UPDATE replica.stock_items SET sku = replica.sku_key(sku), code = replica.sku_key(code)
 WHERE (sku IS NOT NULL AND replica.sku_key(sku) IS NULL)
    OR (code IS NOT NULL AND replica.sku_key(code) IS NULL);

-- The pending-detail indexes have their own predicate and descending ID tie-breaker.
CREATE INDEX ON replica.orders (account_id, created_at DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.receivables (account_id, issue_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.receivables (account_id, due_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.payables (account_id, issue_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.payables (account_id, due_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.invoices (account_id, issue_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.invoices (account_id, expected_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.cash_entries (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.cash_entries (account_id, accrual_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.bank_statements (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.quotes (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.quotes (account_id, next_contact_at DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.purchase_orders (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.purchase_orders (account_id, expected_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.service_orders (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.service_orders (account_id, expected_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.service_orders (account_id, completed_at DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.contacts (account_id, created_at DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.shipments (account_id, date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.picking_orders (account_id, issue_date DESC NULLS LAST, olist_id);
CREATE INDEX ON replica.picking_orders (account_id, order_date DESC NULLS LAST, olist_id);

-- Migration 039 already indexes orders.order_number, orders.status and contacts.code.
CREATE INDEX ON replica.receivables (account_id, status);
CREATE INDEX ON replica.receivables (account_id, document_number);
CREATE INDEX ON replica.payables (account_id, status);
CREATE INDEX ON replica.payables (account_id, document_number);
CREATE INDEX ON replica.invoices (account_id, status);
CREATE INDEX ON replica.invoices (account_id, type);
CREATE INDEX ON replica.cash_entries (account_id, type);
CREATE INDEX ON replica.quotes (account_id, status);
CREATE INDEX ON replica.quotes (account_id, quote_number);
CREATE INDEX ON replica.purchase_orders (account_id, status);
CREATE INDEX ON replica.purchase_orders (account_id, number);
CREATE INDEX ON replica.service_orders (account_id, status);
CREATE INDEX ON replica.service_orders (account_id, service_order_number);
CREATE INDEX ON replica.contacts (account_id, status);
CREATE INDEX ON replica.contacts (account_id, tax_id);
CREATE INDEX ON replica.products (account_id, status);
CREATE INDEX ON replica.products (account_id, sku);
CREATE INDEX ON replica.stock_items (account_id, sku);
CREATE INDEX ON replica.stock_items (account_id, code);
CREATE INDEX ON replica.picking_orders (account_id, status);
CREATE INDEX ON replica.sellers (account_id, cpf);
