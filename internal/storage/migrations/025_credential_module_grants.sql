CREATE TABLE credential_module_grants (
    credential_id uuid NOT NULL,
    account_id uuid NOT NULL,
    module text NOT NULL CHECK (module <> ''),
    capability text NOT NULL CHECK (capability IN ('read', 'insert_edit', 'delete')),
    fixed_filters jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(fixed_filters) = 'object'),
    PRIMARY KEY (credential_id, account_id, module, capability),
    FOREIGN KEY (credential_id, account_id)
        REFERENCES credential_accounts(credential_id, account_id) ON DELETE CASCADE
);

ALTER TABLE credentials ADD COLUMN grant_migration_losses jsonb
    CHECK (jsonb_typeof(grant_migration_losses) = 'array');

-- Freeze the catalog for this cutover. Migration results must be repeatable
-- even after a later release changes the current contract.
CREATE TEMP TABLE legacy_scope_members (
    operation_id text PRIMARY KEY,
    method text NOT NULL,
    module text NOT NULL,
    capability text NOT NULL
) ON COMMIT DROP;
INSERT INTO legacy_scope_members VALUES
    ('AdicionarAnexosProdutoAction', 'POST', 'products', 'insert_edit'),
    ('AdicionarOrigensAgrupamentoAction', 'POST', 'shipping', 'insert_edit'),
    ('AlterarExpedicaoAgrupamentoAction', 'PUT', 'shipping', 'insert_edit'),
    ('AlterarSituacaoSeparacaoAction', 'PUT', 'picking', 'insert_edit'),
    ('ArquivarCrmAssuntoAction', 'PUT', 'crm', 'insert_edit'),
    ('AtualizarAnexosProdutoAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarCategoriaAction', 'PUT', 'categories', 'insert_edit'),
    ('AtualizarContaPagarAction', 'PUT', 'payables', 'insert_edit'),
    ('AtualizarContaReceberAction', 'PUT', 'receivables', 'insert_edit'),
    ('AtualizarContatoAction', 'PUT', 'contacts', 'insert_edit'),
    ('AtualizarContatoContatoAction', 'PUT', 'contacts', 'insert_edit'),
    ('AtualizarContatoStatusCrmAction', 'PUT', 'contacts', 'insert_edit'),
    ('AtualizarCrmAssuntoAcaoAction', 'PUT', 'crm', 'insert_edit'),
    ('AtualizarCrmAssuntoAction', 'PUT', 'crm', 'insert_edit'),
    ('AtualizarCrmAssuntoAnotacaoAction', 'PUT', 'crm', 'insert_edit'),
    ('AtualizarCrmAssuntoEstrelaAction', 'PUT', 'crm', 'insert_edit'),
    ('AtualizarCrmEstagioAction', 'PUT', 'crm', 'insert_edit'),
    ('AtualizarInfoRastreamentoNotaFiscalAction', 'PUT', 'invoices', 'insert_edit'),
    ('AtualizarInfoRastreamentoPedidoAction', 'PUT', 'orders', 'insert_edit'),
    ('AtualizarItensPedidoAction', 'PUT', 'orders', 'insert_edit'),
    ('AtualizarLancamentoCaixaAction', 'PUT', 'cash', 'insert_edit'),
    ('AtualizarListaDePrecosAction', 'PUT', 'price_lists', 'insert_edit'),
    ('AtualizarMarcaAction', 'PUT', 'brands', 'insert_edit'),
    ('AtualizarMarcadoresAssuntoAction', 'PUT', 'crm', 'insert_edit'),
    ('AtualizarMarcadoresContaPagarAction', 'PUT', 'payables', 'insert_edit'),
    ('AtualizarMarcadoresContaReceberAction', 'PUT', 'receivables', 'insert_edit'),
    ('AtualizarMarcadoresNotaFiscalAction', 'PUT', 'invoices', 'insert_edit'),
    ('AtualizarMarcadoresOrdemCompraAction', 'PUT', 'purchase_orders', 'insert_edit'),
    ('AtualizarMarcadoresOrdemServicoAction', 'PUT', 'service_orders', 'insert_edit'),
    ('AtualizarMarcadoresPedidoAction', 'PUT', 'orders', 'insert_edit'),
    ('AtualizarOrcamentoAction', 'PUT', 'quotes', 'insert_edit'),
    ('AtualizarOrdemCompraAction', 'PUT', 'purchase_orders', 'insert_edit'),
    ('AtualizarOrdemServicoAction', 'PUT', 'service_orders', 'insert_edit'),
    ('AtualizarPedidoAction', 'PUT', 'orders', 'insert_edit'),
    ('AtualizarPrecoProdutoAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarPrecoVariacaoAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarProdutoAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarProdutoCustoAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarProdutoEstoqueAction', 'POST', 'stock', 'insert_edit'),
    ('AtualizarProdutoFabricadoAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarProdutoKitAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarProdutoVariacaoAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarProdutoVariacaoCustoAction', 'PUT', 'products', 'insert_edit'),
    ('AtualizarServicoAction', 'PUT', 'services', 'insert_edit'),
    ('AtualizarSituacaoOrcamentoAction', 'PUT', 'quotes', 'insert_edit'),
    ('AtualizarSituacaoOrdemCompraAction', 'PUT', 'purchase_orders', 'insert_edit'),
    ('AtualizarSituacaoOrdemServicoAction', 'PUT', 'service_orders', 'insert_edit'),
    ('AtualizarSituacaoPedidoAction', 'PUT', 'orders', 'insert_edit'),
    ('AtualizarTagsProdutoAction', 'PUT', 'products', 'insert_edit'),
    ('AutorizarNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('BaixarContaPagarAction', 'POST', 'payables', 'insert_edit'),
    ('BaixarContaReceberAction', 'POST', 'receivables', 'insert_edit'),
    ('CancelarNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('CancelarXmlNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('ConcluirAgrupamentoAction', 'POST', 'shipping', 'insert_edit'),
    ('CriarAgrupamentoAction', 'POST', 'shipping', 'insert_edit'),
    ('CriarCategoriaAction', 'POST', 'categories', 'insert_edit'),
    ('CriarContaPagarAction', 'POST', 'payables', 'insert_edit'),
    ('CriarContaReceberAction', 'POST', 'receivables', 'insert_edit'),
    ('CriarContatoAction', 'POST', 'contacts', 'insert_edit'),
    ('CriarContatoContatoAction', 'POST', 'contacts', 'insert_edit'),
    ('CriarCrmAssuntoAcaoAction', 'POST', 'crm', 'insert_edit'),
    ('CriarCrmAssuntoAction', 'POST', 'crm', 'insert_edit'),
    ('CriarCrmAssuntoAnotacaoAction', 'POST', 'crm', 'insert_edit'),
    ('CriarCrmEstagioAction', 'POST', 'crm', 'insert_edit'),
    ('CriarLancamentoCaixaAction', 'POST', 'cash', 'insert_edit'),
    ('CriarListaDePrecosAction', 'POST', 'price_lists', 'insert_edit'),
    ('CriarMarcaAction', 'POST', 'brands', 'insert_edit'),
    ('CriarMarcadoresAssuntoAction', 'POST', 'crm', 'insert_edit'),
    ('CriarMarcadoresContaPagarAction', 'POST', 'payables', 'insert_edit'),
    ('CriarMarcadoresContaReceberAction', 'POST', 'receivables', 'insert_edit'),
    ('CriarMarcadoresNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('CriarMarcadoresOrcamentoAction', 'POST', 'quotes', 'insert_edit'),
    ('CriarMarcadoresOrdemCompraAction', 'POST', 'purchase_orders', 'insert_edit'),
    ('CriarMarcadoresOrdemServicoAction', 'POST', 'service_orders', 'insert_edit'),
    ('CriarMarcadoresPedidoAction', 'POST', 'orders', 'insert_edit'),
    ('CriarOrcamentoAction', 'POST', 'quotes', 'insert_edit'),
    ('CriarOrdemCompraAction', 'POST', 'purchase_orders', 'insert_edit'),
    ('CriarOrdemServicoAction', 'POST', 'service_orders', 'insert_edit'),
    ('CriarPedidoAction', 'POST', 'orders', 'insert_edit'),
    ('CriarProdutoAction', 'POST', 'products', 'insert_edit'),
    ('CriarProdutoVariacaoAction', 'POST', 'products', 'insert_edit'),
    ('CriarServicoAction', 'POST', 'services', 'insert_edit'),
    ('CriarTagsAction', 'POST', 'products', 'insert_edit'),
    ('CriarTagsProdutoAction', 'POST', 'products', 'insert_edit'),
    ('DeletarAnexoProdutoAction', 'DELETE', 'products', 'delete'),
    ('DeletarCrmAssuntoAcaoAction', 'DELETE', 'crm', 'delete'),
    ('DeletarCrmAssuntoAction', 'DELETE', 'crm', 'delete'),
    ('DeletarCrmAssuntoAnotacaoAction', 'DELETE', 'crm', 'delete'),
    ('DeletarCrmEstagioAction', 'DELETE', 'crm', 'delete'),
    ('DeletarProdutoVariacaoAction', 'DELETE', 'products', 'delete'),
    ('DesfazerIgnorarMovimentacaoExtratoBancarioAction', 'POST', 'bank_statements', 'insert_edit'),
    ('EstornarContaPagarAction', 'POST', 'payables', 'insert_edit'),
    ('EstornarContaReceberAction', 'POST', 'receivables', 'insert_edit'),
    ('EstornarContasNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('EstornarContasPedidoAction', 'POST', 'orders', 'insert_edit'),
    ('EstornarEstoqueNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('EstornarEstoquePedidoAction', 'POST', 'orders', 'insert_edit'),
    ('EstornarLancamentoMovimentacaoExtratoBancarioAction', 'POST', 'bank_statements', 'insert_edit'),
    ('ExcluirCategoriaAction', 'DELETE', 'categories', 'delete'),
    ('ExcluirContatoContatoAction', 'DELETE', 'contacts', 'delete'),
    ('ExcluirExtratoBancarioAction', 'DELETE', 'bank_statements', 'delete'),
    ('ExcluirLancamentoCaixaAction', 'DELETE', 'cash', 'delete'),
    ('ExcluirMarcadoresContaPagarAction', 'DELETE', 'payables', 'delete'),
    ('ExcluirMarcadoresContaReceberAction', 'DELETE', 'receivables', 'delete'),
    ('ExcluirMarcadoresNotaFiscalAction', 'DELETE', 'invoices', 'delete'),
    ('ExcluirMarcadoresOrcamentoAction', 'DELETE', 'quotes', 'delete'),
    ('ExcluirMarcadoresOrdemCompraAction', 'DELETE', 'purchase_orders', 'delete'),
    ('ExcluirMarcadoresOrdemServicoAction', 'DELETE', 'service_orders', 'delete'),
    ('ExcluirMarcadoresPedidoAction', 'DELETE', 'orders', 'delete'),
    ('ExcluirOrcamentoAction', 'DELETE', 'quotes', 'delete'),
    ('ExcluirProdutoAction', 'DELETE', 'products', 'delete'),
    ('ExcluirProdutoCustoAction', 'DELETE', 'products', 'delete'),
    ('ExcluirProdutoListaDePrecosAction', 'DELETE', 'price_lists', 'delete'),
    ('ExcluirProdutoVariacaoCustoAction', 'DELETE', 'products', 'delete'),
    ('ExcluirServicoAction', 'DELETE', 'services', 'delete'),
    ('ExcluirTagsProdutoAction', 'DELETE', 'products', 'delete'),
    ('GerarNotaFiscalOrdemServicoAction', 'POST', 'service_orders', 'insert_edit'),
    ('GerarNotaFiscalPedidoAction', 'POST', 'orders', 'insert_edit'),
    ('GerarOrdemProducaoPedidoAction', 'POST', 'orders', 'insert_edit'),
    ('GerarVendaDoOrcamentoAction', 'POST', 'quotes', 'insert_edit'),
    ('IgnorarMovimentacaoExtratoBancarioAction', 'POST', 'bank_statements', 'insert_edit'),
    ('IncluirCustosProdutosAction', 'POST', 'products', 'insert_edit'),
    ('IncluirExtratoBancarioAction', 'POST', 'bank_statements', 'insert_edit'),
    ('IncluirLancamentoMovimentacaoExtratoBancarioAction', 'POST', 'bank_statements', 'insert_edit'),
    ('IncluirProdutoCustoAction', 'POST', 'products', 'insert_edit'),
    ('IncluirProdutoVariacaoCustoAction', 'POST', 'products', 'insert_edit'),
    ('IncluirVariacoesCustoEmLoteAction', 'POST', 'products', 'insert_edit'),
    ('IncluirXmlNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('IncluirXmlNotaFiscalConsumidorAction', 'POST', 'invoices', 'insert_edit'),
    ('IncluirXmlNotaFiscalFornecedorAction', 'POST', 'invoices', 'insert_edit'),
    ('LancarContasNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('LancarContasOrdemCompraAction', 'POST', 'purchase_orders', 'insert_edit'),
    ('LancarContasOrdemServicoAction', 'POST', 'service_orders', 'insert_edit'),
    ('LancarContasPedidoAction', 'POST', 'orders', 'insert_edit'),
    ('LancarEstoqueNotaFiscalAction', 'POST', 'invoices', 'insert_edit'),
    ('LancarEstoqueOrdemCompraAction', 'POST', 'purchase_orders', 'insert_edit'),
    ('LancarEstoqueOrdemServicoAction', 'POST', 'service_orders', 'insert_edit'),
    ('LancarEstoquePedidoAction', 'POST', 'orders', 'insert_edit'),
    ('ListaCustosProdutoAction', 'GET', 'products', 'read'),
    ('ListarAgrupamentosAction', 'GET', 'shipping', 'read'),
    ('ListarArvoreCategoriasAction', 'GET', 'categories', 'read'),
    ('ListarCategoriasReceitaDespesaAction', 'GET', 'cash', 'read'),
    ('ListarContasBancariasAction', 'GET', 'bank_statements', 'read'),
    ('ListarContasFinanceirasAction', 'GET', 'cash', 'read'),
    ('ListarContasPagarAction', 'GET', 'payables', 'read'),
    ('ListarContasReceberAction', 'GET', 'receivables', 'read'),
    ('ListarContatosAction', 'GET', 'contacts', 'read'),
    ('ListarContatosContatoAction', 'GET', 'contacts', 'read'),
    ('ListarCrmAssuntoAcoesAction', 'GET', 'crm', 'read'),
    ('ListarCrmAssuntoAnotacoesAction', 'GET', 'crm', 'read'),
    ('ListarCrmAssuntoMarcadoresAction', 'GET', 'crm', 'read'),
    ('ListarCrmAssuntosAction', 'GET', 'crm', 'read'),
    ('ListarCrmEstagiosAction', 'GET', 'crm', 'read'),
    ('ListarDepositosAction', 'GET', 'deposits', 'read'),
    ('ListarEstoqueAction', 'GET', 'stock', 'read'),
    ('ListarExtratosBancariosAction', 'GET', 'bank_statements', 'read'),
    ('ListarFormasEnvioAction', 'GET', 'shipping_methods', 'read'),
    ('ListarFormasPagamentoAction', 'GET', 'payment_methods', 'read'),
    ('ListarFormasRecebimentoAction', 'GET', 'receiving_methods', 'read'),
    ('ListarGruposTagsAction', 'GET', 'products', 'read'),
    ('ListarIntermediadoresAction', 'GET', 'intermediaries', 'read'),
    ('ListarLancamentosCaixaAction', 'GET', 'cash', 'read'),
    ('ListarListasDePrecosAction', 'GET', 'price_lists', 'read'),
    ('ListarLogsAlteracaoProdutoAction', 'GET', 'products', 'read'),
    ('ListarLogsMovimentacaoEstoqueAction', 'GET', 'stock', 'read'),
    ('ListarMarcadoresOrcamentoAction', 'GET', 'quotes', 'read'),
    ('ListarMarcasAction', 'GET', 'brands', 'read'),
    ('ListarMeiosRecebimentoAction', 'GET', 'receiving_methods', 'read'),
    ('ListarModelosOrcamentoAction', 'GET', 'quotes', 'read'),
    ('ListarNotasFiscaisAction', 'GET', 'invoices', 'read'),
    ('ListarOrcamentosAction', 'GET', 'quotes', 'read'),
    ('ListarOrdemServicoAction', 'GET', 'service_orders', 'read'),
    ('ListarOrdensCompraAction', 'GET', 'purchase_orders', 'read'),
    ('ListarPedidosAction', 'GET', 'orders', 'read'),
    ('ListarProdutoVariacaoCustosAction', 'GET', 'products', 'read'),
    ('ListarProdutosAction', 'GET', 'products', 'read'),
    ('ListarSeparacaoAction', 'GET', 'picking', 'read'),
    ('ListarServicosAction', 'GET', 'services', 'read'),
    ('ListarTagsAction', 'GET', 'products', 'read'),
    ('ListarTiposDeContatosAction', 'GET', 'contacts', 'read'),
    ('ListarUsuariosAction', 'GET', 'users', 'read'),
    ('ListarVendedoresAction', 'GET', 'users', 'read'),
    ('ObterAgrupamentoAction', 'GET', 'shipping', 'read'),
    ('ObterAnexosProdutoAction', 'GET', 'products', 'read'),
    ('ObterCategoriaAction', 'GET', 'categories', 'read'),
    ('ObterComprovanteNotaFiscalAction', 'GET', 'invoices', 'read'),
    ('ObterContaPagarAction', 'GET', 'payables', 'read'),
    ('ObterContaReceberAction', 'GET', 'receivables', 'read'),
    ('ObterContatoAction', 'GET', 'contacts', 'read'),
    ('ObterContatoContatoAction', 'GET', 'contacts', 'read'),
    ('ObterCrmAssuntoAcaoAction', 'GET', 'crm', 'read'),
    ('ObterCrmAssuntoAction', 'GET', 'crm', 'read'),
    ('ObterCrmEstagioAction', 'GET', 'crm', 'read'),
    ('ObterDepositoAction', 'GET', 'deposits', 'read'),
    ('ObterEtiquetasAgrupamentoAction', 'GET', 'shipping', 'read'),
    ('ObterEtiquetasExpedicaoAgrupamentoAction', 'GET', 'shipping', 'read'),
    ('ObterExtratoBancarioAction', 'GET', 'bank_statements', 'read'),
    ('ObterFormaEnvioAction', 'GET', 'shipping_methods', 'read'),
    ('ObterFormaPagamentoAction', 'GET', 'payment_methods', 'read'),
    ('ObterFormaRecebimentoAction', 'GET', 'receiving_methods', 'read'),
    ('ObterInfoContaAction', 'GET', 'account_information', 'read'),
    ('ObterIntermediadorAction', 'GET', 'intermediaries', 'read'),
    ('ObterItemNotaFiscalAction', 'GET', 'invoices', 'read'),
    ('ObterLancamentoCaixaAction', 'GET', 'cash', 'read'),
    ('ObterLinkNotaFiscalAction', 'GET', 'invoices', 'read'),
    ('ObterListaDePrecosAction', 'GET', 'price_lists', 'read'),
    ('ObterMarcadoresContaPagarAction', 'GET', 'payables', 'read'),
    ('ObterMarcadoresContaReceberAction', 'GET', 'receivables', 'read'),
    ('ObterMarcadoresNotaFiscalAction', 'GET', 'invoices', 'read'),
    ('ObterMarcadoresOrdemCompraAction', 'GET', 'purchase_orders', 'read'),
    ('ObterMarcadoresOrdemServicoAction', 'GET', 'service_orders', 'read'),
    ('ObterMarcadoresPedidoAction', 'GET', 'orders', 'read'),
    ('ObterNotaFiscalAction', 'GET', 'invoices', 'read'),
    ('ObterOrcamentoAction', 'GET', 'quotes', 'read'),
    ('ObterOrdemCompraAction', 'GET', 'purchase_orders', 'read'),
    ('ObterOrdemServicoAction', 'GET', 'service_orders', 'read'),
    ('ObterPedidoAction', 'GET', 'orders', 'read'),
    ('ObterProdutoAction', 'GET', 'products', 'read'),
    ('ObterProdutoEstoqueAction', 'GET', 'stock', 'read'),
    ('ObterProdutoFabricadoAction', 'GET', 'products', 'read'),
    ('ObterProdutoKitAction', 'GET', 'products', 'read'),
    ('ObterRecebimentosContaPagarAction', 'GET', 'payables', 'read'),
    ('ObterRecebimentosContaReceberAction', 'GET', 'receivables', 'read'),
    ('ObterSeparacaoAction', 'GET', 'picking', 'read'),
    ('ObterServicoAction', 'GET', 'services', 'read'),
    ('ObterTagsProdutoAction', 'GET', 'products', 'read'),
    ('ObterXmlNotaFiscalAction', 'GET', 'invoices', 'read'),
    ('OneStepShippingAction', 'POST', 'shipping', 'insert_edit'),
    ('RemoverMarcadoresAssuntoAction', 'DELETE', 'crm', 'delete'),
    ('TransformarServicoEmProdutoAction', 'POST', 'services', 'insert_edit'),
    ('VincularContaMovimentacaoExtratoBancarioAction', 'POST', 'bank_statements', 'insert_edit');

LOCK TABLE credential_operations IN ACCESS EXCLUSIVE MODE;

-- A legacy filter with this shape prevented the credential from loading,
-- even when it belonged to a different scope or had no account assigned.
CREATE TEMP TABLE invalid_legacy_credentials ON COMMIT DROP AS
SELECT DISTINCT op.credential_id
FROM credential_operations op, LATERAL jsonb_each(op.fixed_filters) AS f(name, value)
WHERE jsonb_typeof(f.value) NOT IN ('array', 'null')
   OR EXISTS (
       SELECT 1 FROM jsonb_array_elements(
           CASE WHEN jsonb_typeof(f.value) = 'array' THEN f.value ELSE '[]'::jsonb END
       ) AS item(value)
       WHERE jsonb_typeof(item.value) NOT IN ('string', 'null')
   );

-- The legacy mirror checked the invoice detail grant for the document. It
-- ignored any stored document grant or filter. The detail has no parameters.
CREATE TEMP TABLE legacy_effective_grants ON COMMIT DROP AS
SELECT credential_id, account_id, operation_id, method, fixed_filters
FROM credential_operations
WHERE operation_id <> 'ObterComprovanteNotaFiscalAction'
UNION ALL
SELECT credential_id, account_id, 'ObterComprovanteNotaFiscalAction', method, '{}'::jsonb
FROM credential_operations
WHERE operation_id = 'ObterNotaFiscalAction' AND method = 'GET' AND fixed_filters = '{}'::jsonb;

INSERT INTO credential_module_grants (credential_id, account_id, module, capability, fixed_filters)
SELECT old.credential_id, old.account_id, member.module, member.capability,
       COALESCE(jsonb_object_agg(old.operation_id, old.fixed_filters)
           FILTER (WHERE old.fixed_filters <> '{}'::jsonb), '{}'::jsonb)
FROM legacy_effective_grants old
JOIN legacy_scope_members member USING (operation_id, method)
WHERE old.account_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM invalid_legacy_credentials bad WHERE bad.credential_id = old.credential_id)
GROUP BY old.credential_id, old.account_id, member.module, member.capability
HAVING count(*) = (SELECT count(*) FROM legacy_scope_members needed
                   WHERE needed.module = member.module AND needed.capability = member.capability);

-- Keep the losses visible to operators after the old permission table goes
-- away. Keep parameter values only in the grants that still use them.
WITH losses AS (
    SELECT old.credential_id, COALESCE(a.slug, '') AS account,
           old.operation_id AS operation, COALESCE(member.module, '') AS module,
           COALESCE(member.capability, '') AS capability,
           CASE
               WHEN old.account_id IS NULL THEN 'unassigned'
               WHEN member.operation_id IS NULL THEN 'unknown_operation'
               WHEN old.method <> member.method THEN 'invalid_method'
               WHEN bad.credential_id IS NOT NULL THEN 'invalid_filters'
               ELSE 'incomplete_scope'
           END AS reason
    FROM legacy_effective_grants old
    LEFT JOIN accounts a ON a.id = old.account_id
    LEFT JOIN legacy_scope_members member USING (operation_id)
    LEFT JOIN invalid_legacy_credentials bad ON bad.credential_id = old.credential_id
    LEFT JOIN credential_module_grants grant_row
        ON grant_row.credential_id = old.credential_id AND grant_row.account_id = old.account_id
        AND grant_row.module = member.module AND grant_row.capability = member.capability
    WHERE grant_row.credential_id IS NULL
), report AS (
    SELECT credential_id, jsonb_agg(to_jsonb(losses) - 'credential_id' ORDER BY account, operation) AS entries
    FROM losses GROUP BY credential_id
)
UPDATE credentials c SET grant_migration_losses = report.entries FROM report WHERE c.id = report.credential_id;

DROP TABLE credential_operations;
