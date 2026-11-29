UPDATE public.replica_coverage coverage
SET resource = names.current
FROM (VALUES
 ('pedido', 'orders'),
 ('conta_receber', 'receivables'),
 ('conta_pagar', 'payables'),
 ('contato', 'contacts'),
 ('produto', 'products'),
 ('transportador', 'carriers'),
 ('seller', 'sellers'),
 ('deposit', 'deposits'),
 ('forma_envio', 'shipping_methods'),
 ('forma_frete', 'freight_methods'),
 ('lista_preco', 'price_lists'),
 ('natureza_operacao', 'transaction_types'),
 ('intermediador', 'intermediaries'),
 ('forma_recebimento', 'receiving_methods'),
 ('forma_pagamento', 'payment_types'),
 ('meio_pagamento', 'payment_methods'),
 ('categoria_receita_despesa', 'revenue_expense_categories'),
 ('nota_fiscal', 'invoices')
) AS names(previous, current)
WHERE coverage.resource = names.previous;

DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY['orders', 'receivables', 'contacts', 'products', 'payables'] LOOP
  EXECUTE format('ALTER TABLE replica.%I ADD COLUMN IF NOT EXISTS detail_checked_at timestamptz', resource);
  EXECUTE format('GRANT SELECT (detail_checked_at) ON replica.%I TO gateway_replica_reader', resource);
 END LOOP;
END $$;

-- Keep the previous typed values when an older payload lacks a field.
DO $$
DECLARE field record;
BEGIN
 FOR field IN SELECT * FROM (VALUES
  ('contacts','status','text','{situacao}'),
  ('contacts','person_type','text','{tipoPessoa}'),
  ('contacts','email','text','{email}'),
  ('contacts','phone','text','{telefone}'),
  ('products','status','text','{situacao}'),
  ('products','type','text','{tipo}'),
  ('products','price','numeric','{precos,preco}'),
  ('products','brand','text','{marca,nome}')
 ) AS fields(table_name, column_name, data_type, path)
 LOOP
  EXECUTE format('ALTER TABLE replica.%I RENAME COLUMN %I TO previous_value', field.table_name, field.column_name);
  EXECUTE format('ALTER TABLE replica.%I ADD COLUMN %I %s', field.table_name, field.column_name, field.data_type);
  EXECUTE format('UPDATE replica.%I SET %I = COALESCE(previous_value, (list_item#>>%L)::%s)',
   field.table_name, field.column_name, field.path, field.data_type);
  EXECUTE format('ALTER TABLE replica.%I DROP COLUMN previous_value', field.table_name);
  EXECUTE format('GRANT SELECT (%I) ON replica.%I TO gateway_replica_reader', field.column_name, field.table_name);
 END LOOP;
END $$;

-- Older workers stored the oldest payable detail check in lag.
UPDATE public.replica_coverage
SET lag = GREATEST(last_sync - list_observed_at, interval '0')
WHERE resource = 'payables' AND last_sync IS NOT NULL AND list_observed_at IS NOT NULL;

-- Older known-ID loads stored the order body without its typed fields.
UPDATE replica.orders SET detail_pending = true
WHERE list_item IS NULL AND detail IS NOT NULL AND order_number IS NULL AND deleted_at IS NULL;
