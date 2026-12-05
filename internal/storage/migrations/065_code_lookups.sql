-- Global lookup tables for the fixed upstream code domains. They hold no account
-- data. The seed repeats the reviewed Go vocabulary, and the integration tests
-- compare both. A vocabulary change needs a new migration that upserts by code;
-- the slug references follow it with ON UPDATE CASCADE.
DO $$
DECLARE lookup name;
BEGIN
 FOREACH lookup IN ARRAY ARRAY[
  'order_status_codes',
  'invoice_status_codes',
  'purchase_order_status_codes',
  'service_order_status_codes',
  'picking_status_codes',
  'picking_checkout_status_codes']
 LOOP
  EXECUTE format('CREATE TABLE replica.%I (code bigint PRIMARY KEY, slug text NOT NULL UNIQUE, label_pt_br text NOT NULL)', lookup);
  EXECUTE format('ALTER TABLE replica.%I ENABLE ROW LEVEL SECURITY', lookup);
  EXECUTE format('CREATE POLICY global_read ON replica.%I FOR SELECT TO gateway_replica_reader USING (true)', lookup);
  EXECUTE format('GRANT SELECT ON replica.%I TO gateway_replica_reader', lookup);
 END LOOP;
END $$;

INSERT INTO replica.order_status_codes (code, slug, label_pt_br) VALUES
 (0, 'open', 'Aberta'),
 (1, 'invoiced', 'Faturada'),
 (2, 'cancelled', 'Cancelada'),
 (3, 'approved', 'Aprovada'),
 (4, 'preparing_shipment', 'Preparando Envio'),
 (5, 'sent', 'Enviada'),
 (6, 'delivered', 'Entregue'),
 (7, 'ready_to_ship', 'Pronto Envio'),
 (8, 'incomplete_data', 'Dados Incompletos'),
 (9, 'not_delivered', 'Nao Entregue'),
 (10, 'in_return', 'Em Devolucao');

INSERT INTO replica.invoice_status_codes (code, slug, label_pt_br) VALUES
 (1, 'pending', 'Pendente'),
 (2, 'issued', 'Emitida'),
 (3, 'cancelled', 'Cancelada'),
 (4, 'sent_awaiting_receipt', 'Enviada Aguardando Recibo'),
 (5, 'rejected', 'Rejeitada'),
 (6, 'authorized', 'Autorizada'),
 (7, 'issued_with_danfe', 'Emitida Danfe'),
 (8, 'registered', 'Registrada'),
 (9, 'sent_awaiting_protocol', 'Enviada Aguardando Protocolo'),
 (10, 'denied', 'Denegada');

INSERT INTO replica.purchase_order_status_codes (code, slug, label_pt_br) VALUES
 (0, 'open', 'Em Aberto'),
 (1, 'fulfilled', 'Atendido'),
 (2, 'cancelled', 'Cancelado'),
 (3, 'in_progress', 'Em Andamento');

INSERT INTO replica.service_order_status_codes (code, slug, label_pt_br) VALUES
 (0, 'open', 'Em Aberto'),
 (1, 'quoted', 'Orcada'),
 (2, 'service_completed', 'Serv Concluido'),
 (3, 'completed', 'Finalizada'),
 (4, 'not_approved', 'Nao Aprovada'),
 (5, 'approved', 'Aprovada'),
 (6, 'in_progress', 'Em Andamento'),
 (7, 'cancelled', 'Cancelada');

INSERT INTO replica.picking_status_codes (code, slug, label_pt_br) VALUES
 (1, 'awaiting_picking', 'Sit Aguardando Separacao'),
 (2, 'picked', 'Sit Separada'),
 (3, 'packed', 'Sit Embalada'),
 (4, 'in_picking', 'Sit Em Separacao');

INSERT INTO replica.picking_checkout_status_codes (code, slug, label_pt_br) VALUES
 (1, 'checkout_available', 'Sit Checkout Disponivel'),
 (2, 'checkout_blocked', 'Sit Checkout Bloqueado');

-- Olist can send a code that the seed does not hold. A trigger records it, because
-- a trigger covers every writer in the same transaction, before the row refers to
-- the code, so ingestion does not fail. The column holds the code, or the slug
-- 'unknown_<code>'.
CREATE FUNCTION replica.record_code() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
DECLARE observed text;
BEGIN
 EXECUTE format('SELECT ($1).%I::text', TG_ARGV[0]) INTO observed USING NEW;
 IF TG_ARGV[2] = 'slug' THEN
  observed := substring(observed FROM '^unknown_(0|-?[1-9][0-9]{0,17})$');
 END IF;
 IF observed IS NOT NULL THEN
  EXECUTE format('INSERT INTO replica.%I (code, slug, label_pt_br) VALUES ($1::bigint, ''unknown_'' || $1, $1) ON CONFLICT (code) DO NOTHING', TG_ARGV[1])
  USING observed;
 END IF;
 RETURN NEW;
END $$;

-- Links a status column to the code or the slug of its lookup table.
CREATE FUNCTION replica.reference_code(target regclass, column_name name, lookup name, key_name name) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE condition text;
BEGIN
 EXECUTE format('ALTER TABLE %s ADD FOREIGN KEY (%I) REFERENCES replica.%I (%I) ON UPDATE CASCADE',
  target, column_name, lookup, key_name);
 condition := format(CASE key_name WHEN 'slug' THEN 'starts_with(NEW.%I, ''unknown_'')' ELSE 'NEW.%I IS NOT NULL' END, column_name);
 EXECUTE format('CREATE TRIGGER %I BEFORE INSERT OR UPDATE OF %I ON %s FOR EACH ROW WHEN (%s) EXECUTE FUNCTION replica.record_code(%L, %L, %L)',
  'record_code_' || column_name, column_name, target, condition, column_name, lookup, key_name);
END $$;

REVOKE EXECUTE ON FUNCTION replica.record_code(), replica.reference_code(regclass, name, name, name) FROM PUBLIC;

-- Stored order codes were never limited to the seed. The slug columns held only
-- reviewed slugs or NULL.
INSERT INTO replica.order_status_codes (code, slug, label_pt_br)
SELECT DISTINCT status, 'unknown_' || status, status::text FROM replica.orders WHERE status IS NOT NULL
ON CONFLICT (code) DO NOTHING;

SELECT replica.reference_code('replica.orders', 'status', 'order_status_codes', 'code');
SELECT replica.reference_code('replica.picking_orders', 'order_status', 'order_status_codes', 'slug');
SELECT replica.reference_code('replica.shipment_packages', 'sale_status', 'order_status_codes', 'slug');
SELECT replica.reference_code('replica.invoices', 'status', 'invoice_status_codes', 'slug');
SELECT replica.reference_code('replica.picking_orders', 'invoice_status', 'invoice_status_codes', 'slug');
SELECT replica.reference_code('replica.shipment_packages', 'invoice_status', 'invoice_status_codes', 'slug');
SELECT replica.reference_code('replica.purchase_orders', 'status', 'purchase_order_status_codes', 'slug');
SELECT replica.reference_code('replica.service_orders', 'status', 'service_order_status_codes', 'slug');
SELECT replica.reference_code('replica.picking_orders', 'status', 'picking_status_codes', 'slug');
SELECT replica.reference_code('replica.picking_orders', 'checkout_status', 'picking_checkout_status_codes', 'slug');
