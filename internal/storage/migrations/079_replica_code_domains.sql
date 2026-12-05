SET LOCAL lock_timeout = '15s';

CREATE FUNCTION pg_temp.code_by_slug(lookup regclass) RETURNS jsonb
LANGUAGE plpgsql STABLE SET search_path = pg_catalog, pg_temp AS $$
DECLARE mapping jsonb;
BEGIN
    EXECUTE format('SELECT jsonb_object_agg(slug, code::text) FROM %s', lookup) INTO mapping;
    RETURN mapping;
END $$;

-- Use the validated foreign keys to find every status stored as a slug. Keep
-- the original column so its grants and indexes follow the new type.
DO $$
DECLARE status record;
BEGIN
    FOR status IN
        SELECT fk.conrelid::regclass AS source, fk.confrelid::regclass AS lookup,
               child.relname AS source_name, parent.relname AS lookup_name, child_column.attname AS column_name, fk.conname
          FROM pg_constraint fk
          JOIN pg_class child ON child.oid = fk.conrelid
          JOIN pg_class parent ON parent.oid = fk.confrelid
          JOIN pg_attribute child_column ON child_column.attrelid = fk.conrelid AND child_column.attnum = fk.conkey[1]
          JOIN pg_attribute parent_column ON parent_column.attrelid = fk.confrelid AND parent_column.attnum = fk.confkey[1]
         WHERE fk.contype = 'f' AND parent.relnamespace = 'replica'::regnamespace
           AND right(parent.relname, 13) = '_status_codes' AND parent_column.attname = 'slug'
         ORDER BY fk.conrelid, child_column.attnum
    LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS track_value_change ON %s', status.source);
        EXECUTE format('DROP TRIGGER %I ON %s', 'record_code_' || status.column_name, status.source);
        EXECUTE format('ALTER TABLE %s DROP CONSTRAINT %I, DROP CONSTRAINT IF EXISTS %I',
                       status.source, status.conname, status.source_name || '_' || status.column_name || '_check');
        EXECUTE format('ALTER TABLE %s ALTER COLUMN %I TYPE bigint USING (%L::jsonb ->> %I)::bigint',
                       status.source, status.column_name, pg_temp.code_by_slug(status.lookup), status.column_name);
        PERFORM replica.reference_code(status.source, status.column_name, status.lookup_name, 'code');
    END LOOP;
END $$;

-- The seed is a snapshot of replica.CodeLookups. The seed test compares every
-- row with the reviewed Go vocabulary. These tables hold no account data.
CREATE TEMP TABLE lookup_seed (lookup name, code text, slug text, label_pt_br text) ON COMMIT DROP;
INSERT INTO lookup_seed VALUES
    ('person_type_codes', 'E', 'foreign', 'Estrangeiro'),
    ('person_type_codes', 'F', 'individual', 'Fisica'),
    ('person_type_codes', 'J', 'legal_entity', 'Juridica'),
    ('person_type_codes', 'X', 'foreign_in_brazil', 'Estrangeiro No Brasil'),
    ('crm_status_codes', 'C', 'customer', 'Cliente'),
    ('crm_status_codes', 'I', 'inactive', 'Inativo'),
    ('crm_status_codes', 'L', 'lead', 'Lead'),
    ('crm_status_codes', 'P', 'prospect', 'Prospect'),
    ('tax_regime_codes', '1', 'simples_nacional', 'Simples Nacional'),
    ('tax_regime_codes', '2', 'simples_nacional_excess_revenue', 'Simples Nacional Excesso Receita'),
    ('tax_regime_codes', '3', 'normal_tax_regime', 'Regime Normal'),
    ('tax_regime_codes', '4', 'mei', 'Mei'),
    ('marital_status_codes', '1', 'married', 'Casado'),
    ('marital_status_codes', '2', 'single', 'Solteiro'),
    ('marital_status_codes', '3', 'widowed', 'Viuvo'),
    ('marital_status_codes', '4', 'separated', 'Separado'),
    ('marital_status_codes', '5', 'divorced', 'Desquitado'),
    ('sex_codes', 'feminino', 'female', 'Feminino'),
    ('sex_codes', 'masculino', 'male', 'Masculino'),
    ('contact_profile_codes', '0', 'other', 'Outro'),
    ('contact_profile_codes', '1', 'customer', 'Cliente'),
    ('contact_profile_codes', '2', 'supplier', 'Fornecedor'),
    ('contact_profile_codes', '3', 'seller', 'Vendedor'),
    ('contact_profile_codes', '4', 'carrier', 'Transportador'),
    ('contact_profile_codes', '5', 'employee', 'Funcionario'),
    ('product_type_codes', 'F', 'manufactured', 'Fabricado'),
    ('product_type_codes', 'K', 'kit', 'Kit'),
    ('product_type_codes', 'M', 'raw_material', 'Materia Prima'),
    ('product_type_codes', 'P', 'product', 'Produto'),
    ('product_type_codes', 'S', 'simple', 'Simples'),
    ('product_type_codes', 'V', 'with_variations', 'Com Variacoes'),
    ('item_type_codes', 'P', 'product', 'Produto'),
    ('item_type_codes', 'S', 'service', 'Servico'),
    ('financial_document_status_codes', 'aberto', 'open', 'Aberto'),
    ('financial_document_status_codes', 'atrasadas', 'overdue', 'Atrasadas'),
    ('financial_document_status_codes', 'cancelada', 'cancelled', 'Cancelada'),
    ('financial_document_status_codes', 'emissao', 'issuance', 'Emissao'),
    ('financial_document_status_codes', 'pago', 'paid', 'Pago'),
    ('financial_document_status_codes', 'parcial', 'partially_paid', 'Parcial'),
    ('financial_document_status_codes', 'prevista', 'expected', 'Prevista'),
    ('financial_account_status_codes', 'A', 'active', 'Ativa'),
    ('financial_account_status_codes', 'I', 'inactive', 'Inativa'),
    ('cash_entry_type_codes', 'C', 'incoming', 'Entrada'),
    ('cash_entry_type_codes', 'D', 'outgoing', 'Saida'),
    ('cash_entry_type_codes', 'S', 'balance', 'Saldo'),
    ('bank_movement_status_codes', '0', 'pending', 'Pendente'),
    ('bank_movement_status_codes', '1', 'ignored', 'Ignorado'),
    ('bank_movement_status_codes', '2', 'added_to_cash', 'Adicionado Ao Caixa'),
    ('bank_movement_status_codes', '3', 'linked_to_duplicate', 'Vinculado A Duplicata'),
    ('form_status_codes', '1', 'enabled', 'Habilitada'),
    ('form_status_codes', '2', 'disabled', 'Desabilitada'),
    ('payment_channel_type_codes', 'banco', 'bank', 'Banco'),
    ('payment_channel_type_codes', 'gateway', 'gateway', 'Gateway'),
    ('payment_channel_status_codes', '1', 'enabled', 'Habilitado'),
    ('payment_channel_status_codes', '2', 'disabled', 'Desabilitado'),
    ('payment_channel_bank_codes', '001', 'bank_of_brazil', 'Banco Brasil'),
    ('payment_channel_bank_codes', '004', 'bank_of_nordeste', 'Banco Nordeste'),
    ('payment_channel_bank_codes', '033', 'santander', 'Santander'),
    ('payment_channel_bank_codes', '041', 'banrisul', 'Banrisul'),
    ('payment_channel_bank_codes', '077', 'bank_of_inter', 'Banco Inter'),
    ('payment_channel_bank_codes', '091', 'unicred', 'Unicred'),
    ('payment_channel_bank_codes', '104', 'caixa_sicob', 'Caixa Sicob'),
    ('payment_channel_bank_codes', '104_SIGCB', 'caixa_sigcb', 'Caixa Sigcb'),
    ('payment_channel_bank_codes', '136', 'unicred_brazil', 'Unicred Brasil'),
    ('payment_channel_bank_codes', '197', 'stone', 'Stone'),
    ('payment_channel_bank_codes', '237', 'bradesco', 'Bradesco'),
    ('payment_channel_bank_codes', '341', 'itau', 'Itau'),
    ('payment_channel_bank_codes', '399', 'hsbc', 'Hsbc'),
    ('payment_channel_bank_codes', '422', 'safra_bank', 'Banco Safra'),
    ('payment_channel_bank_codes', '509', 'olist_bank', 'Olist Bank'),
    ('payment_channel_bank_codes', '509_GUEST', 'olist_bank_guest', 'Olist Bank Convidado'),
    ('payment_channel_bank_codes', '748', 'sicredi', 'Sicredi'),
    ('payment_channel_bank_codes', '756', 'sicoob', 'Sicoob'),
    ('payment_channel_bank_codes', 'OUTRO', 'other', 'Outro'),
    ('payment_channel_gateway_codes', '1', 'pagarme', 'Pagarme'),
    ('payment_channel_gateway_codes', '10', 'smarttef_safrapay', 'Smarttef Safrapay'),
    ('payment_channel_gateway_codes', '11', 'smarttef_pagbank', 'Smarttef Pagbank'),
    ('payment_channel_gateway_codes', '12', 'smarttef_vero', 'Smarttef Vero'),
    ('payment_channel_gateway_codes', '13', 'smarttef_bin', 'Smarttef Bin'),
    ('payment_channel_gateway_codes', '14', 'smarttef_sicredi', 'Smarttef Sicredi'),
    ('payment_channel_gateway_codes', '15', 'smarttef_caixa', 'Smarttef Caixa'),
    ('payment_channel_gateway_codes', '16', 'smarttef_sipag', 'Smarttef Sipag'),
    ('payment_channel_gateway_codes', '17', 'smarttef_picpay', 'Smarttef Picpay'),
    ('payment_channel_gateway_codes', '18', 'smarttef_redeflex', 'Smarttef Redeflex'),
    ('payment_channel_gateway_codes', '2', 'moip', 'Moip'),
    ('payment_channel_gateway_codes', '3', 'paypal', 'Paypal'),
    ('payment_channel_gateway_codes', '4', 'olistpay', 'Olistpay'),
    ('payment_channel_gateway_codes', '5', 'pagarme_v2', 'Pagarme V2'),
    ('payment_channel_gateway_codes', '6', 'stonepos', 'Stonepos'),
    ('payment_channel_gateway_codes', '7', 'smarttef_cielo', 'Smarttef Cielo'),
    ('payment_channel_gateway_codes', '8', 'smarttef_rede', 'Smarttef Rede'),
    ('payment_channel_gateway_codes', '9', 'smarttef_getnet', 'Smarttef Getnet'),
    ('payment_channel_gateway_codes', '99', 'other', 'Outro'),
    ('order_origin_codes', '0', 'sales_order', 'Pedido Venda'),
    ('order_origin_codes', '1', 'point_of_sale', 'Pdv'),
    ('invoice_type_codes', 'E', 'incoming', 'Entrada'),
    ('invoice_type_codes', 'S', 'outgoing', 'Saida'),
    ('invoice_purpose_codes', '1', 'nfe_normal', 'Nfe Normal'),
    ('invoice_purpose_codes', '10', 'nfe_normal_advance_payment', 'Nfe Normal Pag Antecipado'),
    ('invoice_purpose_codes', '2', 'nfe_complementary', 'Nfe Complementar'),
    ('invoice_purpose_codes', '3', 'nfe_adjustment', 'Nfe Ajuste'),
    ('invoice_purpose_codes', '4', 'return_shipment', 'Devolucao Retorno'),
    ('invoice_purpose_codes', '5', 'credit', 'Credito'),
    ('invoice_purpose_codes', '6', 'debit', 'Debito'),
    ('invoice_purpose_codes', '7', 'nfe_referenced_receipt', 'Nfe Cupom Referenciado'),
    ('invoice_purpose_codes', '8', 'return_shipment_without_invoice', 'Devolucao Retorno Sem Nfe'),
    ('invoice_purpose_codes', '9', 'nfe_referenced_access_key', 'Nfe Chave Acesso Referenciada'),
    ('invoice_origin_type_codes', 'cobranca', 'collection', 'Cobranca'),
    ('invoice_origin_type_codes', 'devolucao', 'return', 'Devolucao'),
    ('invoice_origin_type_codes', 'notafiscal', 'invoice', 'Nota Fiscal'),
    ('invoice_origin_type_codes', 'ordemservico', 'service_order', 'Ordem Servico'),
    ('invoice_origin_type_codes', 'pedido_compra', 'purchase_order', 'Pedido Compra'),
    ('invoice_origin_type_codes', 'venda', 'sale', 'Venda'),
    ('quote_status_codes', 'Aguardando', 'waiting', 'Aguardando'),
    ('quote_status_codes', 'Aprovado', 'approved', 'Aprovado'),
    ('quote_status_codes', 'Concluído', 'completed', 'Concluido'),
    ('quote_status_codes', 'Em aberto', 'open', 'Aberto'),
    ('quote_status_codes', 'Modelo', 'model', 'Modelo'),
    ('quote_status_codes', 'Não aprovado', 'not_approved', 'Nao Aprovado'),
    ('quote_status_codes', 'Pendente', 'pending', 'Pendente'),
    ('quote_status_codes', 'Rascunho', 'draft', 'Rascunho'),
    ('freight_payer_codes', '3', 'own_sender', 'Proprio Remetente'),
    ('freight_payer_codes', '4', 'own_recipient', 'Proprio Destinatario'),
    ('freight_payer_codes', 'D', 'recipient', 'Destinatario'),
    ('freight_payer_codes', 'R', 'sender', 'Remetente'),
    ('freight_payer_codes', 'S', 'no_transport', 'Sem Transporte'),
    ('freight_payer_codes', 'T', 'third_party', 'Terceiros'),
    ('shipping_method_type_codes', '0', 'no_shipping', 'Sem Frete'),
    ('shipping_method_type_codes', '1', 'correios', 'Correios'),
    ('shipping_method_type_codes', '10', 'gateway', 'Gateway'),
    ('shipping_method_type_codes', '11', 'magalu_delivery', 'Magalu Entregas'),
    ('shipping_method_type_codes', '12', 'shopee_shipping', 'Shopee Envios'),
    ('shipping_method_type_codes', '13', 'ns_delivery', 'Ns Entregas'),
    ('shipping_method_type_codes', '14', 'viavarejo_envvias', 'Viavarejo Envvias'),
    ('shipping_method_type_codes', '15', 'madeira_shipping', 'Madeira Envios'),
    ('shipping_method_type_codes', '16', 'ali_shipping', 'Ali Envios'),
    ('shipping_method_type_codes', '17', 'loggi', 'Loggi'),
    ('shipping_method_type_codes', '18', 'conecta_la_labels', 'Conecta La Etiquetas'),
    ('shipping_method_type_codes', '19', 'amazon_dba', 'Amazon Dba'),
    ('shipping_method_type_codes', '2', 'carrier', 'Transportadora'),
    ('shipping_method_type_codes', '20', 'magalu_fulfillment', 'Magalu Fulfillment'),
    ('shipping_method_type_codes', '21', 'ns_magalu_delivery', 'Ns Magalu Entregas'),
    ('shipping_method_type_codes', '22', 'shein_shipping', 'Shein Envios'),
    ('shipping_method_type_codes', '23', 'mandae', 'Mandae'),
    ('shipping_method_type_codes', '24', 'olist_shipping', 'Olist Envios'),
    ('shipping_method_type_codes', '25', 'kwai_shipping', 'Kwai Envios'),
    ('shipping_method_type_codes', '26', 'beleza_shipping', 'Beleza Envios'),
    ('shipping_method_type_codes', '27', 'tiktok_shipping', 'Tiktok Envios'),
    ('shipping_method_type_codes', '28', 'hub_shipping', 'Hub Envios'),
    ('shipping_method_type_codes', '29', 'test_method', 'Forma Teste'),
    ('shipping_method_type_codes', '3', 'mercado_shipping', 'Mercado Envios'),
    ('shipping_method_type_codes', '30', 'posta_ja', 'Posta Ja'),
    ('shipping_method_type_codes', '31', 'temu_shipping', 'Temu Envios'),
    ('shipping_method_type_codes', '32', 'nuvem_shipping', 'Nuvem Envio'),
    ('shipping_method_type_codes', '33', 'kabum_magalu_delivery', 'Kabum Magalu Entregas'),
    ('shipping_method_type_codes', '34', 'enviali', 'Enviali'),
    ('shipping_method_type_codes', '35', 'smart_connect', 'Smart Connect'),
    ('shipping_method_type_codes', '36', 'zumpost', 'Zumpost'),
    ('shipping_method_type_codes', '4', 'b2w_delivery', 'B2w Entrega'),
    ('shipping_method_type_codes', '5', 'correios_ff', 'Correios Ff'),
    ('shipping_method_type_codes', '6', 'custom', 'Customizado'),
    ('shipping_method_type_codes', '7', 'jadlog', 'Jadlog'),
    ('shipping_method_type_codes', '8', 'totalexpress', 'Totalexpress'),
    ('shipping_method_type_codes', '9', 'olist', 'Olist'),
    ('freight_delivery_type_codes', '0', 'not_defined', 'Nao Definida'),
    ('freight_delivery_type_codes', '1', 'normal', 'Normal'),
    ('freight_delivery_type_codes', '2', 'express', 'Expressa'),
    ('freight_delivery_type_codes', '3', 'scheduled', 'Agendada'),
    ('freight_delivery_type_codes', '4', 'economy', 'Economica'),
    ('freight_delivery_type_codes', '5', 'super_express', 'Super Expressa'),
    ('freight_delivery_type_codes', '6', 'pickup', 'Retirada'),
    ('packaging_type_codes', '0', 'not_defined', 'Nao Definido'),
    ('packaging_type_codes', '1', 'envelope', 'Envelope'),
    ('packaging_type_codes', '2', 'box', 'Caixa'),
    ('packaging_type_codes', '3', 'cylinder', 'Cilindro'),
    ('stock_movement_type_codes', 'B', 'balance', 'balanço'),
    ('stock_movement_type_codes', 'E', 'incoming', 'entrada'),
    ('stock_movement_type_codes', 'S', 'outgoing', 'saída'),
    ('user_type_codes', '', 'standard_user', 'Usuário padrão'),
    ('user_type_codes', 'contador', 'accountant', 'Contador'),
    ('user_type_codes', 'vendedor', 'seller', 'Vendedor'),
    ('crm_action_date_type_codes', 'D', 'date', 'Data'),
    ('crm_action_date_type_codes', 'E', 'wait', 'Esperar'),
    ('crm_action_date_type_codes', 'N', 'undated', 'Sem Data'),
    ('crm_action_date_type_codes', 'Q', 'as_soon_as_possible', 'Quanto Antes');

DO $$
DECLARE
    lookup_name name;
    code_type text;
BEGIN
    FOR lookup_name IN SELECT DISTINCT lookup FROM lookup_seed ORDER BY lookup LOOP
        code_type := CASE WHEN lookup_name IN ('tax_regime_codes', 'marital_status_codes',
            'payment_channel_gateway_codes', 'order_origin_codes', 'invoice_purpose_codes', 'packaging_type_codes')
            THEN 'bigint' ELSE 'text' END;
        EXECUTE format('CREATE TABLE replica.%I (code %s PRIMARY KEY, slug text NOT NULL UNIQUE, label_pt_br text NOT NULL)',
                       lookup_name, code_type);
        EXECUTE format('ALTER TABLE replica.%I ENABLE ROW LEVEL SECURITY', lookup_name);
        EXECUTE format('CREATE POLICY global_read ON replica.%I FOR SELECT TO gateway_replica_reader USING (true)', lookup_name);
        EXECUTE format('GRANT SELECT ON replica.%I TO gateway_replica_reader', lookup_name);
        EXECUTE format('INSERT INTO replica.%I SELECT code::%s, slug, label_pt_br FROM lookup_seed WHERE lookup = $1',
                       lookup_name, code_type) USING lookup_name;
    END LOOP;
END $$;

ALTER TABLE replica.sellers ADD COLUMN status text;
GRANT SELECT (status) ON replica.sellers TO gateway_replica_reader;
UPDATE replica.sellers SET status = NULLIF(COALESCE(list_item->>'situacao', raw->>'situacao'), '');

-- The old raw type also holds unknown codes that had no slug. Keep it in the
-- code column and remove the duplicate. Existing typed origin links stay put.
UPDATE replica.invoices i SET origin_type = COALESCE(NULLIF(i.origin_type_raw, ''),
    codes.code, i.origin_type)
FROM (SELECT i.id, codes.code FROM replica.invoices i
      LEFT JOIN replica.invoice_origin_type_codes codes ON codes.slug = i.origin_type) codes
WHERE i.id = codes.id AND i.origin_type IS DISTINCT FROM COALESCE(NULLIF(i.origin_type_raw, ''), codes.code, i.origin_type);

DO $$
DECLARE
    domain record;
    lookup regclass;
    code_type text;
    keep_observed text;
BEGIN
    FOR domain IN SELECT * FROM (VALUES
        ('contacts', 'person_type', 'person_type_codes', false),
        ('contacts', 'crm_status', 'crm_status_codes', false),
        ('contacts', 'tax_regime', 'tax_regime_codes', false),
        ('contacts', 'marital_status', 'marital_status_codes', false),
        ('contacts', 'sex', 'sex_codes', false),
        ('crm_subjects', 'customer_person_type', 'person_type_codes', true),
        ('crm_subjects', 'customer_crm_status', 'crm_status_codes', true),
        ('invoices', 'customer_person_type', 'person_type_codes', true),
        ('contact_types', 'contact_profile', 'contact_profile_codes', false),
        ('products', 'type', 'product_type_codes', false),
        ('invoice_items', 'type', 'item_type_codes', true),
        ('sellers', 'status', 'contact_status_codes', false),
        ('payables', 'status', 'financial_document_status_codes', false),
        ('receivables', 'status', 'financial_document_status_codes', false),
        ('financial_accounts', 'status', 'financial_account_status_codes', true),
        ('cash_entries', 'type', 'cash_entry_type_codes', true),
        ('bank_statement_movements', 'type', 'cash_entry_type_codes', true),
        ('bank_statement_movements', 'status', 'bank_movement_status_codes', true),
        ('payment_forms', 'status', 'form_status_codes', false),
        ('payment_channels', 'type', 'payment_channel_type_codes', false),
        ('payment_channels', 'status', 'payment_channel_status_codes', false),
        ('payment_channels', 'bank_code', 'payment_channel_bank_codes', false),
        ('payment_channels', 'gateway_code', 'payment_channel_gateway_codes', false),
        ('orders', 'origin', 'order_origin_codes', false),
        ('orders', 'freight_payer', 'freight_payer_codes', false),
        ('invoices', 'type', 'invoice_type_codes', true),
        ('invoices', 'purpose', 'invoice_purpose_codes', true),
        ('invoices', 'tax_regime', 'tax_regime_codes', true),
        ('invoices', 'origin_type', 'invoice_origin_type_codes', false),
        ('invoices', 'freight_payer', 'freight_payer_codes', false),
        ('quotes', 'status', 'quote_status_codes', true),
        ('quote_templates', 'status', 'quote_status_codes', true),
        ('purchase_orders', 'freight_payer', 'freight_payer_codes', true),
        ('shipping_methods', 'type', 'shipping_method_type_codes', false),
        ('shipping_methods', 'status', 'form_status_codes', false),
        ('freight_methods', 'delivery_type', 'freight_delivery_type_codes', false),
        ('shipment_packages', 'packaging_type', 'packaging_type_codes', true),
        ('stock_movement_logs', 'type', 'stock_movement_type_codes', true),
        ('users', 'type', 'user_type_codes', true),
        ('company_details', 'tax_regime', 'tax_regime_codes', true),
        ('crm_actions', 'date_type', 'crm_action_date_type_codes', true),
        ('crm_subjects', 'next_action_type', 'crm_action_date_type_codes', true)
    ) AS domains(table_name, column_name, lookup_name, stores_slug)
    LOOP
        lookup := format('replica.%I', domain.lookup_name)::regclass;
        IF domain.stores_slug THEN
            SELECT format_type(atttypid, atttypmod) INTO STRICT code_type
              FROM pg_attribute WHERE attrelid = lookup AND attname = 'code';
            IF code_type = 'text' THEN
                -- A quote can carry a status word that is also a reviewed slug.
                -- The most recent payload distinguishes that word from the slug.
                keep_observed := CASE WHEN domain.lookup_name = 'quote_status_codes' THEN $sql$
                    AND source.status IS DISTINCT FROM COALESCE(
                        CASE WHEN source.list_revision = source.revision THEN source.list_item->>'situacao' END,
                        source.raw->>'situacao', source.list_item->>'situacao')$sql$ ELSE '' END;
                EXECUTE format('UPDATE replica.%I AS source SET %I = codes.code FROM %s AS codes '
                               'WHERE codes.slug = source.%I AND codes.code IS DISTINCT FROM source.%I %s',
                               domain.table_name, domain.column_name, lookup, domain.column_name,
                               domain.column_name, keep_observed);
            ELSE
                EXECUTE format('DROP TRIGGER IF EXISTS track_value_change ON replica.%I', domain.table_name);
                EXECUTE format('ALTER TABLE replica.%I DROP CONSTRAINT IF EXISTS %I',
                               domain.table_name, domain.table_name || '_' || domain.column_name || '_check');
                EXECUTE format('ALTER TABLE replica.%I ALTER COLUMN %I TYPE %s USING '
                               '(COALESCE(%L::jsonb ->> %I, NULLIF(%I, '''')))::%s',
                               domain.table_name, domain.column_name, code_type,
                               pg_temp.code_by_slug(lookup), domain.column_name, domain.column_name, code_type);
            END IF;
        END IF;
        PERFORM replica.reference_code(format('replica.%I', domain.table_name)::regclass,
                                       domain.column_name, domain.lookup_name, 'code');
    END LOOP;
END $$;

ALTER TABLE replica.invoices DROP COLUMN origin_type_raw;
DROP FUNCTION pg_temp.code_by_slug(regclass);

SELECT replica.refresh_change_triggers();
