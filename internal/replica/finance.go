package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListReceivables        = "ListarContasReceberAction"
	GetReceivable          = "ObterContaReceberAction"
	GetReceivableMarkers   = "ObterMarcadoresContaReceberAction"
	ListPayables           = "ListarContasPagarAction"
	GetPayable             = "ObterContaPagarAction"
	GetPayableMarkers      = "ObterMarcadoresContaPagarAction"
	receivableUpdateLayout = "2006-01-02 15:04:05"
)

// Receivables covers the receivable list and details.
var Receivables = Resource{Name: "receivables", Label: "Receivables", Cadence: cadenceChanges}

// Payables covers the payable list and details.
var Payables = Resource{Name: "payables", Label: "Payables", Cadence: cadenceOpen}

var financialFields = identifier(telemetry.NewCause("invalid financial account identity"))

// billDependencies loads the contact and the payment form that a bill detail names
// as records. The category is left to its own sync.
func billDependencies(contactKey, formKey string) func([]byte) ([]Dependency, error) {
	return func(body []byte) ([]Dependency, error) {
		f, _, err := financialFields(body)
		if err != nil {
			return nil, err
		}
		deps := make([]Dependency, 0, 2)
		if id := ReferenceID(f[contactKey]); id > 0 {
			deps = append(deps, Dependency{Resource: Contacts.Name, ID: id})
		}
		if id := ReferenceID(f[formKey]); formKey != "" && id > 0 {
			deps = append(deps, Dependency{Resource: PaymentForms.Name, ID: id})
		}
		return deps, nil
	}
}
func receivableUpdatedAt(f fields) (*time.Time, error) {
	var value string
	if raw := f["dataAtualizacao"]; raw != nil && json.Unmarshal(raw, &value) != nil {
		return nil, telemetry.NewCause("invalid receivable update timestamp")
	}
	if value == "" {
		return nil, nil
	}
	updated, err := time.ParseInLocation(receivableUpdateLayout, value, brasilia)
	if err != nil {
		return nil, telemetry.NewCause("invalid receivable update timestamp")
	}
	return &updated, nil
}

// billTable declares one side of the Olist bills.
func billTable(r Resource, list, detail, markers, statusSchema, contactKey string, fields []typedField, extra ...ResourceRelation) *Table {
	return &Table{
		Resource: r,
		typedFields: columns(
			one(financialDocumentStatusCodes.column("status", "situacao", schemaEnum(statusSchema, "situacao"))),
			dates("issue_date:data due_date:dataVencimento"),
			text("document_number:numeroDocumento document_series:serieDocumento"),
			numeric("amount:valor balance_amount:saldo"),
			detailOnly(numeric("paid_amount:valorPago")),
			fields,
		),
		Relations: append([]ResourceRelation{
			ref("contact_id", Contacts, "cliente").at(contactKey),
			detailRef("revenue_expense_category_id", revenueExpenseCategories, "categoria"),
		}, extra...),
		ListOperation: list, MarkerOperation: markers, StoreMarkers: r.markerRoute(markersAfterList),
		Detail: DetailPolicy{Operation: detail, PendingPredicate: detailPending, PendingDate: issueDate,
			MissingFields: ",markers_present=CASE WHEN markers_revision>$4 THEN markers_present ELSE false END"},
		doc: &document{identify: financialFields, badDetail: telemetry.NewCause("invalid financial account detail"),
			updated: receivableUpdatedAt, staleMarkers: true, merge: true},
	}
}

func receivableTable() *Table {
	t := billTable(Receivables, ListReceivables, GetReceivable, GetReceivableMarkers, "ObterContaReceberResponseModel", "cliente",
		text("bank_number:numeroBanco"), detailRef("payment_form_id", PaymentForms, "formaRecebimento"))
	t.UpdateFilter, t.UpdateLayout = updateFilter, time.DateTime
	t.Detail.Dependencies, t.Detail.Children = billDependencies("cliente", "formaRecebimento"), []string{ReceivableReceipts.Name}
	return t
}

func payableTable() *Table {
	form := paymentFormCodes.apply(typedField{column: "payment_form_code", detailPath: "formaPagamento", detailOnly: true,
		transform: func(value string) string { return "replica.payable_form_code(" + value + ")" }})
	t := billTable(Payables, ListPayables, GetPayable, GetPayableMarkers, "ObterContaPagarModelResponse", "contato", one(form))
	t.Detail.Dependencies, t.Detail.Children = billDependencies("contato", ""), []string{PayableReceipts.Name}
	t.Detail.RefreshClearsMarkers = true
	return t
}

// decodeReceiptCollection reads the receipts of one bill and reports whether the
// response proves that it holds the whole collection. Only an array proves it,
// empty or not: a null collection is no observation. A response that carries
// pagination and does not prove it (a non-zero offset, or no total, or a total
// that disagrees with the records) is a page of a collection that this reader
// cannot complete, so its rows are stored but never reconciled: two pages would
// otherwise tombstone valid receipts.
func decodeReceiptCollection(body []byte) (page ListPage, whole bool, err error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		// A null route body is no observation: it stores and reconciles nothing.
		return page, false, nil
	}
	if trimmed[0] == '[' {
		rows, err := collectionOf(trimmed, nil)
		if err != nil {
			return page, false, telemetry.NewCause("invalid receipt collection")
		}
		page.Items, page.Page.Total = rows.Rows(), int64(len(rows.Rows()))
		return page, true, validateListIDs(rows.Rows(), receiptID)
	}
	var shape map[string]json.RawMessage
	if json.Unmarshal(body, &shape) != nil || shape == nil {
		return page, false, telemetry.NewCause("invalid receipt collection")
	}
	rows, err := collectionOf(shape["itens"], shape["paginacao"])
	if err != nil {
		return page, false, telemetry.NewCause("invalid receipt collection items")
	}
	if !rows.Present() {
		// A null or absent collection is not an empty one: it proves nothing.
		return page, false, nil
	}
	page.Items, page.Page.Total = rows.Rows(), int64(len(rows.Rows()))
	return page, rows.Whole(), validateListIDs(rows.Rows(), receiptID)
}

func receiptID(body []byte) (int64, error) {
	_, id, err := receiptFields(body)
	return id, err
}

// receiptFields reads one receipt. It checks the identity, not the key set: raw
// keeps a key that the contract does not list (0109 rule 1).
func receiptFields(body []byte) (fields, int64, error) {
	return decodeIdentified(body, telemetry.NewCause("invalid receipt identity"))
}

func validateReceiptParent(f fields, parentID int64) error {
	raw, exists := f["idConta"]
	if !exists {
		return nil
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || value != strconv.FormatInt(parentID, 10) {
		return telemetry.NewCause("receipt parent does not match its route")
	}
	return nil
}

func (r Resource) storeReceiptDetail(ctx context.Context, tx Tx, account string, parentID, revision int64, body []byte) error {
	return r.storeReceiptCollection(ctx, tx, account, parentID, 0, revision, body)
}

func (r Resource) storeReceiptCollection(ctx context.Context, tx Tx, account string, upstreamID, parentRevision, revision int64, body []byte) error {
	page, whole, err := decodeReceiptCollection(body)
	if err != nil {
		return err
	}
	return r.storeChildPage(ctx, tx, account, upstreamID, parentRevision, revision, page, whole, childCollection{
		detail:      true,
		source:      authoritativeObservation,
		parentCheck: "receipts",
		identify: func(item []byte) (fields, int64, error) {
			f, id, err := receiptFields(item)
			if err != nil {
				return nil, 0, err
			}
			return f, id, validateReceiptParent(f, upstreamID)
		},
	})
}

const (
	GetReceivableReceipts = "ObterRecebimentosContaReceberAction"
	GetPayableReceipts    = "ObterRecebimentosContaPagarAction"
)

var (
	ReceivableReceipts = Resource{Name: "receivable_receipts", Label: "Receivable receipts"}
	PayableReceipts    = Resource{Name: "payable_receipts", Label: "Payable receipts"}
)

func receiptTables() []*Table {
	fields := columns(dates("date:data"), text("type:tipo"), numeric("paid_amount:valorPago fee_amount:valorTaxa"+
		" interest_amount:valorJuro discount_amount:valorDesconto addition_amount:valorAcrescimo"))
	table := func(r, parent Resource, operation, column string) *Table {
		return &Table{Resource: r, Parent: parent, typedFields: fields, Relations: []ResourceRelation{rel(column, parent)},
			Detail: DetailPolicy{Operation: operation, Store: r.storeReceiptDetail, StoreChild: r.storeReceiptCollection, EmptyOnNoContent: true}}
	}
	return []*Table{
		table(ReceivableReceipts, Receivables, GetReceivableReceipts, "receivable_id"),
		table(PayableReceipts, Payables, GetPayableReceipts, "payable_id"),
	}
}

var (
	cashEntries        = Resource{Name: "cash_entries", Label: "Cash entries", Cadence: cadenceDocuments}
	bankStatements     = Resource{Name: "bank_statements", Label: "Bank statements", Cadence: cadenceDocuments}
	statementMovements = Resource{Name: "bank_statement_movements"}
	cashAttachments    = Resource{Name: "cash_entry_attachments"}
)

const movementScope = schemaProperties + "MovimentacaoExtratoBancarioResponseModel/properties/"

var (
	movementType   = cashEntryTypeCodes.column("type", "tipo", movementScope+"tipo").written(customAlways)
	movementStatus = bankMovementStatusCodes.column("status", "situacao").written(customAlways)
)

// financeTable declares a cash resource: a reference resource whose links follow
// a list item until a detail was checked.
func financeTable(r Resource, list, detail string, fields []typedField, links []ResourceRelation, hook Hook) *Table {
	t := &Table{Resource: r, Reference: true, ListOperation: list, typedFields: fields, Relations: links,
		held: holdUnchecked, Detail: referenceDetail(detail), hook: hook}
	t.Detail.PendingDate, t.Detail.Store = recordDate, t.storeStage
	return t
}

func cashTables() []*Table {
	account := ref("financial_account_id", financialAccounts, "conta")
	contact := ref("contact_id", Contacts, "contato")
	history := columns(text("history:historico"), dates("date:data"), numeric("amount:valor"))
	entryType := cashEntryTypeCodes.column("type", "tipo", schemaEnum("ObterLancamentoCaixaResponseModel", "tipo")).written(customPresent)
	entryType.listEnum = schemaEnum("ListagemLancamentosCaixaResponseModel", "tipo")
	entries := financeTable(cashEntries, "ListarLancamentosCaixaAction", "ObterLancamentoCaixaAction",
		columns(history, dates("accrual_date:dataCompetencia"), one(entryType)),
		[]ResourceRelation{account, contact, detailRef("revenue_expense_category_id", revenueExpenseCategories, "categoria")}, storeCashEntry)
	// A parent detail supplies a complete child snapshot. A missing field does not.
	entries.Collections = []Collection{{Child: cashAttachments, path: "anexos", IDIsData: true}}
	counts := numeric("entry_count:totalLancamentos reconciled_entry_count:totalLancamentosConciliados")
	for i := range counts {
		counts[i].listOnly = true
	}
	statements := financeTable(bankStatements, "ListarExtratosBancariosAction", "ObterExtratoBancarioAction",
		columns(text("file:arquivo"), dates("date:data"), counts), []ResourceRelation{account}, storeStatement)
	statements.Collections = []Collection{{Child: statementMovements, path: "movimentacoes", prepare: validMovements,
		keyed: &childCollection{detail: true, noMisses: true, identify: identifyChild, observe: storeMovementLinks}}}
	return []*Table{
		entries,
		statements,
		{Resource: statementMovements, Parent: bankStatements, typedFields: columns(history, []typedField{movementType, movementStatus}),
			Relations: []ResourceRelation{rel("bank_statement_id", bankStatements),
				detailRef("revenue_expense_category_id", revenueExpenseCategories, "categoria"),
				detailRef("contact_id", Contacts, "contato"), detailRef("cash_entry_id", cashEntries, "lancamentoCaixa")}},
		{Resource: cashAttachments, Key: KeyPosition, Parent: cashEntries, rows: snapshotRows | unscopedKey | noMisses,
			invalid:     telemetry.NewCause("invalid cash attachment"),
			Relations:   []ResourceRelation{rel("cash_entry_id", cashEntries)},
			typedFields: columns(integers("olist_id:id"), text("url"), booleans("external:externo"))},
	}
}

// storeListed writes the list columns of a cash resource onto its row.
func (r Resource) storeListed(ctx context.Context, tx Tx, o record) error {
	revision := o.revision
	if o.unchecked {
		revision = max(o.revision, o.stored)
	}
	_, err := tx.Exec(ctx, `UPDATE `+r.Table()+` p SET detail_pending=(p.detail_pending OR p.detail_checked_at IS NULL)`+
		projectFields(r.table().typedFields, false, "p", "list_item").observedAssignments+`
 FROM (SELECT $5::jsonb r) item WHERE p.id=$1 AND p.account_id=$2 AND p.olist_id=$3`, o.row, o.account, o.id, revision, o.body)
	return err
}

func storeCashEntry(ctx context.Context, tx Tx, r record) error {
	if !r.detail {
		return cashEntries.storeListed(ctx, tx, r)
	}
	markers := r.item["marcadores"]
	if _, observed, err := ownedRows(markers, false); err != nil || !observed {
		return err
	}
	return cashEntries.storeMarkerArray(ctx, tx, r.account, r.id, r.revision, markers, "", authoritativeObservation)
}

func storeStatement(ctx context.Context, tx Tx, r record) error {
	if r.detail {
		return nil
	}
	return bankStatements.storeListed(ctx, tx, r)
}

// validMovements refuses a movement list with a bad or repeated identity or code.
func validMovements(rows []json.RawMessage) ([]json.RawMessage, error) {
	if err := validateListIDs(rows, referenceListID); err != nil {
		return nil, err
	}
	for _, body := range rows {
		var movement fields
		if err := json.Unmarshal(body, &movement); err != nil {
			return nil, err
		}
		for _, field := range []typedField{movementType, movementStatus} {
			if _, err := field.codeValue(movement); err != nil {
				return nil, err
			}
		}
	}
	return rows, nil
}

func storeMovementLinks(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	body, err := json.Marshal(item)
	if err != nil {
		return err
	}
	return statementMovements.table().link(ctx, tx, record{account: account, row: id, revision: revision, body: body, item: item, detail: true})
}
