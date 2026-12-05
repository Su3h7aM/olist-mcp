SET LOCAL lock_timeout = '15s';

-- raw held a second copy of list_item or detail. After this migration a listed
-- table keeps each value once:
--   list_item       the list observation;
--   detail          the detail observation;
--   reference_item  what the row holds beyond its list item and detail: the
--                   embedded reference that created the row, keys that an
--                   embedded reference merged in, or a value that an earlier
--                   migration kept in raw. A new observation replaces it as it
--                   replaced raw.
-- A table that has neither list_item nor detail keeps raw as its only JSON.
-- reference_item stays internal like raw: the reader role gets no grant. The
-- deposit detail follows the deposit list item, which the reader cannot read.

-- deposits has a detail route that loads the record as a dependency.
ALTER TABLE replica.deposits ADD COLUMN detail jsonb;
UPDATE replica.deposits SET detail = raw WHERE detail_loaded;

DO $$
DECLARE
    target name;
    kept text;
    source name;
BEGIN
    FOREACH target IN ARRAY ARRAY['bank_accounts', 'bank_statements', 'brands', 'cash_entries', 'company_details',
        'contact_types', 'contacts', 'crm_actions', 'crm_annotations', 'crm_stages', 'crm_subjects', 'deposits',
        'financial_accounts', 'intermediaries', 'invoices', 'orders', 'payables', 'payment_channels', 'payment_forms',
        'picking_orders', 'price_lists', 'product_categories', 'products', 'purchase_orders', 'quote_templates',
        'quotes', 'receivables', 'revenue_expense_categories', 'sellers', 'service_orders', 'services', 'shipments',
        'shipping_methods', 'stock_items', 'tag_groups', 'tags', 'users']
    LOOP
        -- A key of raw is kept when no observation column holds the same value.
        kept := '';
        FOREACH source IN ARRAY ARRAY['list_item', 'alternate_list_item', 'detail'] LOOP
            IF EXISTS (SELECT FROM pg_attribute WHERE attrelid = format('replica.%I', target)::regclass
                AND attname = source AND NOT attisdropped) THEN
                kept := kept || format(' AND entry.value IS DISTINCT FROM row.%1$I->entry.key', source);
            END IF;
        END LOOP;
        EXECUTE format('ALTER TABLE replica.%I ADD COLUMN reference_item jsonb', target);
        -- The empty object is the placeholder of a marker or a delete, not a record.
        -- Only a row with a remaining value is written.
        EXECUTE format($sql$UPDATE replica.%1$I target SET reference_item = remaining.item
            FROM (SELECT row.id, CASE WHEN jsonb_typeof(row.raw) <> 'object' THEN row.raw ELSE
                (SELECT jsonb_object_agg(entry.key, entry.value) FROM jsonb_each(row.raw) entry WHERE true%2$s) END AS item
                FROM replica.%1$I row WHERE row.raw <> '{}'::jsonb) remaining
            WHERE target.id = remaining.id AND remaining.item IS NOT NULL$sql$, target, kept);
    END LOOP;
END $$;

-- Generated columns read the observation that raw copied: the detail, else the
-- list item, else the embedded reference.
ALTER TABLE replica.bank_accounts
    ALTER COLUMN bank_code SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{banco,codigo}'),
    ALTER COLUMN bank_description SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{banco,descricao}');
ALTER TABLE replica.company_details
    ALTER COLUMN address SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,endereco}'),
    ALTER COLUMN address_complement SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,complemento}'),
    ALTER COLUMN address_country SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,pais}'),
    ALTER COLUMN address_municipality SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,municipio}'),
    ALTER COLUMN address_neighborhood SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,bairro}'),
    ALTER COLUMN address_number SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,numero}'),
    ALTER COLUMN address_postal_code SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,cep}'),
    ALTER COLUMN address_state_code SET EXPRESSION AS (COALESCE(list_item, reference_item) #>> '{enderecoEmpresa,uf}'),
    ALTER COLUMN email SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'email'),
    ALTER COLUMN legal_name SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'razaoSocial'),
    ALTER COLUMN phone SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'fone'),
    ALTER COLUMN state_registration SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'inscricaoEstadual'),
    ALTER COLUMN tax_id SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'cpfCnpj'),
    ALTER COLUMN trade_name SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'fantasia');
ALTER TABLE replica.crm_stages
    ALTER COLUMN "order" SET EXPRESSION AS ((COALESCE(detail, list_item, reference_item) ->> 'ordem')::bigint);
ALTER TABLE replica.crm_subjects
    ALTER COLUMN archived SET EXPRESSION AS ((COALESCE(detail, list_item, reference_item) ->> 'arquivado')::boolean),
    ALTER COLUMN star SET EXPRESSION AS ((COALESCE(detail, list_item, reference_item) ->> 'estrela')::boolean);
ALTER TABLE replica.intermediaries
    ALTER COLUMN cnpj SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'cnpj'),
    ALTER COLUMN sales_channel SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'canalVenda');
ALTER TABLE replica.revenue_expense_categories
    ALTER COLUMN "group" SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'grupo');
ALTER TABLE replica.services
    ALTER COLUMN additional_description SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'descricaoComplementar'),
    ALTER COLUMN code SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'codigo'),
    ALTER COLUMN nbs SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'nbs'),
    ALTER COLUMN notes SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'observacoes'),
    ALTER COLUMN price SET EXPRESSION AS ((COALESCE(detail, list_item, reference_item) ->> 'preco')::numeric),
    ALTER COLUMN service_list_code SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'codigoListaServicos'),
    ALTER COLUMN sped_item_type SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'tipoItemSped'),
    ALTER COLUMN unit SET EXPRESSION AS (COALESCE(detail, list_item, reference_item) ->> 'unidade');
ALTER TABLE replica.users
    ALTER COLUMN communication_email SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'emailComunicacao'),
    ALTER COLUMN email SET EXPRESSION AS (COALESCE(list_item, reference_item) ->> 'email');

DO $$
DECLARE target name;
BEGIN
    FOREACH target IN ARRAY ARRAY['bank_accounts', 'bank_statements', 'brands', 'cash_entries', 'company_details',
        'contact_types', 'contacts', 'crm_actions', 'crm_annotations', 'crm_stages', 'crm_subjects', 'deposits',
        'financial_accounts', 'intermediaries', 'invoices', 'orders', 'payables', 'payment_channels', 'payment_forms',
        'picking_orders', 'price_lists', 'product_categories', 'products', 'purchase_orders', 'quote_templates',
        'quotes', 'receivables', 'revenue_expense_categories', 'sellers', 'service_orders', 'services', 'shipments',
        'shipping_methods', 'stock_items', 'tag_groups', 'tags', 'users']
    LOOP
        EXECUTE format('ALTER TABLE replica.%I DROP COLUMN raw', target);
    END LOOP;
END $$;

SELECT replica.refresh_change_triggers();
