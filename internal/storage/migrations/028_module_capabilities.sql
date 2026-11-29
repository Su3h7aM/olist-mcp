-- Freeze the reviewed Olist application permissions for this cutover.
WITH reassigned(module, operation_id) AS (VALUES
    ('payables', 'ExcluirMarcadoresContaPagarAction'),
    ('receivables', 'ExcluirMarcadoresContaReceberAction'),
    ('price_lists', 'ExcluirProdutoListaDePrecosAction'),
    ('purchase_orders', 'ExcluirMarcadoresOrdemCompraAction'),
    ('service_orders', 'ExcluirMarcadoresOrdemServicoAction')
)
DELETE FROM credential_module_grants AS grant_row
WHERE NOT EXISTS (
    SELECT 1
    FROM (VALUES
        ('account_information', ARRAY['read']),
        ('ads', ARRAY['read', 'insert_edit']),
        ('bank_statements', ARRAY['read', 'insert_edit', 'delete']),
        ('brands', ARRAY['read', 'insert_edit']),
        ('cash', ARRAY['read', 'insert_edit', 'delete']),
        ('categories', ARRAY['read', 'insert_edit', 'delete']),
        ('contacts', ARRAY['read', 'insert_edit', 'delete']),
        ('crm', ARRAY['read', 'insert_edit', 'delete']),
        ('deposits', ARRAY['read']),
        ('intermediaries', ARRAY['read']),
        ('invoices', ARRAY['read', 'insert_edit', 'delete']),
        ('orders', ARRAY['read', 'insert_edit', 'delete']),
        ('payables', ARRAY['read', 'insert_edit']),
        ('payment_methods', ARRAY['read']),
        ('picking', ARRAY['read', 'insert_edit']),
        ('price_lists', ARRAY['read', 'insert_edit']),
        ('products', ARRAY['read', 'insert_edit', 'delete']),
        ('purchase_orders', ARRAY['read', 'insert_edit']),
        ('quotes', ARRAY['read', 'insert_edit', 'delete']),
        ('receivables', ARRAY['read', 'insert_edit']),
        ('receiving_methods', ARRAY['read']),
        ('service_orders', ARRAY['read', 'insert_edit']),
        ('services', ARRAY['read', 'insert_edit', 'delete']),
        ('shipping', ARRAY['read', 'insert_edit', 'delete']),
        ('shipping_methods', ARRAY['read']),
        ('stock', ARRAY['read', 'insert_edit']),
        ('triggers', ARRAY['read']),
        ('users', ARRAY['read'])
    ) AS allowed(module, capabilities)
    WHERE allowed.module = grant_row.module
      AND grant_row.capability = ANY (allowed.capabilities)
)
-- An insert/edit grant now covers a route that used to require delete.
-- Keep it only where the same credential already had unrestricted access to that route.
OR (grant_row.capability = 'insert_edit' AND EXISTS (
    SELECT 1 FROM reassigned
    WHERE reassigned.module = grant_row.module
      AND NOT EXISTS (
          SELECT 1 FROM credential_module_grants AS old_delete
          WHERE old_delete.credential_id = grant_row.credential_id
            AND old_delete.account_id = grant_row.account_id
            AND old_delete.module = grant_row.module
            AND old_delete.capability = 'delete'
            AND COALESCE(old_delete.fixed_filters -> reassigned.operation_id, '{}'::jsonb) = '{}'::jsonb
      )
));
