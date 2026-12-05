package replica

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

var (
	cashEntries        = Resource{Name: "cash_entries", Label: "Cash entries", Cadence: cadenceDocuments}
	bankStatements     = Resource{Name: "bank_statements", Label: "Bank statements", Cadence: cadenceDocuments}
	statementMovements = Resource{Name: "bank_statement_movements"}
	cashAttachments    = Resource{Name: "cash_entry_attachments"}
)

const movementScope = schemaProperties + "MovimentacaoExtratoBancarioResponseModel/properties/"

var (
	cashEntryType = cashEntryTypeCodes.field(typedField{
		column: "type", detailPath: "tipo", customEnum: true,
		enum:     schemaProperties + "ObterLancamentoCaixaResponseModel/properties/tipo",
		listEnum: schemaProperties + "ListagemLancamentosCaixaResponseModel/properties/tipo",
	})
	movementType   = cashEntryTypeCodes.field(typedField{column: "type", detailPath: "tipo", enum: movementScope + "tipo", customEnum: true})
	movementStatus = bankMovementStatusCodes.field(typedField{column: "status", detailPath: "situacao", customEnum: true})
)

var (
	financeAccount       = payloadRelation{ResourceRelation{"financial_account_id", financialAccounts}, "conta", true}
	financeContact       = payloadRelation{ResourceRelation{"contact_id", Contacts}, "contato", true}
	financeCategory      = payloadRelation{ResourceRelation{"revenue_expense_category_id", revenueExpenseCategories}, "categoria", false}
	movementCashEntry    = payloadRelation{ResourceRelation{"cash_entry_id", cashEntries}, "lancamentoCaixa", false}
	financeHistoryFields = []typedField{
		{column: "history", detailPath: "historico"},
		{column: "date", cast: "date", detailPath: "data"},
		{column: "amount", cast: "numeric", detailPath: "valor", money: true},
	}
)

func groupMResources() []ResourceSpec {
	return []ResourceSpec{
		financeResource(cashEntries, "ListarLancamentosCaixaAction", "ObterLancamentoCaixaAction",
			append(slices.Clone(financeHistoryFields),
				typedField{column: "accrual_date", cast: "date", detailPath: "dataCompetencia"}),
			[]payloadRelation{financeAccount, financeContact, financeCategory}, cashEntryType, storeCashEntryChildren),
		financeResource(bankStatements, "ListarExtratosBancariosAction", "ObterExtratoBancarioAction", []typedField{
			{column: "file", detailPath: "arquivo"},
			{column: "date", cast: "date", detailPath: "data"},
			{column: "entry_count", cast: "numeric", detailPath: "totalLancamentos", listOnly: true},
			{column: "reconciled_entry_count", cast: "numeric", detailPath: "totalLancamentosConciliados", listOnly: true},
		}, []payloadRelation{financeAccount}, typedField{}, storeStatementMovements),
		{Resource: statementMovements, Parent: bankStatements, typedFields: append(slices.Clone(financeHistoryFields), movementType, movementStatus),
			Relations: []ResourceRelation{{"bank_statement_id", bankStatements}, financeCategory.ResourceRelation, financeContact.ResourceRelation, movementCashEntry.ResourceRelation}},
		{Resource: cashAttachments, Parent: cashEntries, Relations: []ResourceRelation{{"cash_entry_id", cashEntries}}, typedFields: []typedField{
			{column: "olist_id", cast: "bigint", detailPath: "id"},
			{column: "url", detailPath: "url"},
			{column: "external", cast: "boolean", detailPath: "externo"},
		}},
	}
}

type financeChildren func(context.Context, Tx, string, int64, int64, fields) error

func financeResource(r Resource, list, detail string, typed []typedField, refs []payloadRelation, entryType typedField, children financeChildren) ResourceSpec {
	relations := make([]ResourceRelation, 0, len(refs))
	listRefs := make([]payloadRelation, 0, len(refs))
	for _, ref := range refs {
		relations = append(relations, ref.ResourceRelation)
		if ref.list {
			listRefs = append(listRefs, ref)
		}
	}
	if entryType.enum != "" {
		typed = append(typed, entryType)
	}
	return ResourceSpec{
		Resource: r, Reference: true, ListOperation: list, typedFields: typed, Relations: relations, listReferencePaths: payloadListReferencePaths(listRefs...), DecodePage: decodeReferencePage,
		StorePage: func(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
			return r.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID,
				func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
					return storeFinanceFields(ctx, tx, r, account, id, revision, body, listRefs, entryType, nil)
				})
		},
		Detail: DetailPolicy{
			Operation: detail, PendingPredicate: detailPending, PendingDate: recordDate, MissingFields: ",detail_loaded=false",
			Store: func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
				normalized, err := storeParentObservation(ctx, tx, account, r.Name, revision, body)
				if err != nil {
					return err
				}
				return storeFinanceFields(ctx, tx, r, account, id, revision, normalized, refs, entryType, children)
			},
		},
	}
}

func storeFinanceFields(ctx context.Context, tx Tx, r Resource, account string, id, revision int64, body []byte, refs []payloadRelation, entryType typedField, children financeChildren) error {
	guard, assignments := "list_revision=$3 AND list_item=$4", r.typedProjection(false, "p", "list_item").observedAssignments
	if children != nil {
		guard, assignments = "revision=$3 AND detail=$4", ""
	}
	var parentID int64
	var storedRevision int64
	var unchecked bool
	err := tx.QueryRow(ctx, `SELECT id,revision,detail_checked_at IS NULL FROM `+r.Table()+`
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL AND `+guard, account, id, revision, body).Scan(&parentID, &storedRevision, &unchecked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var item fields
	if err := json.Unmarshal(body, &item); err != nil {
		return err
	}
	// A newer embedded identity does not carry the fields of a standalone list.
	if unchecked || storedRevision <= revision {
		if err := storePayloadLinks(ctx, tx, r, account, parentID, revision, item, refs); err != nil {
			return err
		}
		if entryType.enum != "" && item[entryType.detailPath] != nil {
			code, err := entryType.codeValue(item)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` SET `+entryType.column+`=$2 WHERE id=$1`, parentID, code); err != nil {
				return err
			}
		}
	}
	if children != nil {
		return children(ctx, tx, account, parentID, revision, item)
	}
	projectionRevision := revision
	if unchecked {
		projectionRevision = max(revision, storedRevision)
	}
	_, err = tx.Exec(ctx, `UPDATE `+r.Table()+` p SET detail_pending=(p.detail_pending OR p.detail_checked_at IS NULL)`+assignments+`
 FROM (SELECT $5::jsonb r) item WHERE p.id=$1 AND p.account_id=$2 AND p.olist_id=$3`, parentID, account, id, projectionRevision, body)
	return err
}

func storePayloadLinks(ctx context.Context, tx Tx, r Resource, account string, id, revision int64, item fields, refs []payloadRelation) error {
	for _, ref := range refs {
		if payload := item[ref.path]; payload != nil {
			link, err := referenceOf(ref.Column, ref.Target.Name, payload)
			if err != nil {
				return err
			}
			key, err := link.store(ctx, tx, account, revision)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` SET `+ref.Column+`=$2 WHERE id=$1`, id, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func storeStatementMovements(ctx context.Context, tx Tx, account string, parentID, revision int64, item fields) error {
	children, err := item.collection("movimentacoes")
	if err != nil || !children.Present() {
		return err
	}
	if err := validateListIDs(children.Rows(), referenceListID); err != nil {
		return err
	}
	projection := statementMovements.typedProjection(true, "m", "raw")
	statement := `INSERT INTO ` + statementMovements.Table() + ` AS m
 (account_id,bank_statement_id,olist_id,revision,raw,type,status` + projection.columns + `)
 SELECT $1,$2,$3,$4,r,$6,$7` + projection.values + ` FROM (SELECT $5::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET bank_statement_id=excluded.bank_statement_id,
 revision=excluded.revision,raw=excluded.raw,type=excluded.type,status=excluded.status,
 synced_at=excluded.synced_at,deleted_at=NULL` + projection.assignments + `
 WHERE replica.observation_is_current(m.revision,excluded.revision,NULL,NULL) RETURNING id`
	for _, body := range children.Rows() {
		var movement fields
		if err := json.Unmarshal(body, &movement); err != nil {
			return err
		}
		kind, err := movementType.codeValue(movement)
		if err != nil {
			return err
		}
		status, err := movementStatus.codeValue(movement)
		if err != nil {
			return err
		}
		var id int64
		err = tx.QueryRow(ctx, statement, account, parentID, movement.id("id"), revision, body, kind, status).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := storePayloadLinks(ctx, tx, statementMovements, account, id, revision, movement, []payloadRelation{financeCategory, financeContact, movementCashEntry}); err != nil {
			return err
		}
	}
	return tombstoneFinanceChildren(ctx, tx, statementMovements, "bank_statement_id", account, parentID, revision)
}

func storeCashEntryChildren(ctx context.Context, tx Tx, account string, parentID, revision int64, item fields) error {
	if _, observed, err := ownedRows(item["marcadores"], false); err != nil {
		return err
	} else if observed {
		if err := cashEntries.storeMarkerArray(ctx, tx, account, item.id("id"), revision, item["marcadores"], "", authoritativeObservation); err != nil {
			return err
		}
	}
	return storeCashAttachments(ctx, tx, account, parentID, revision, item)
}

func storeCashAttachments(ctx context.Context, tx Tx, account string, parentID, revision int64, item fields) error {
	children, err := item.collection("anexos")
	if err != nil || !children.Present() {
		return err
	}
	projection := cashAttachments.typedProjection(true, "a", "raw")
	statement := `INSERT INTO ` + cashAttachments.Table() + ` AS a (account_id,cash_entry_id,ordinal,revision,raw` + projection.columns + `)
 SELECT $1,$2,$3,$4,r` + projection.values + ` FROM (SELECT $5::jsonb r) item
 ON CONFLICT (cash_entry_id,ordinal) DO UPDATE SET revision=excluded.revision,raw=excluded.raw,
 synced_at=excluded.synced_at,deleted_at=NULL,olist_id=excluded.olist_id,url=excluded.url,external=excluded.external
 WHERE replica.observation_is_current(a.revision,excluded.revision,NULL,NULL)`
	for ordinal, body := range children.Rows() {
		var attachment fields
		if json.Unmarshal(body, &attachment) != nil || attachment == nil {
			return telemetry.NewCause("invalid cash attachment")
		}
		if _, err := tx.Exec(ctx, statement, account, parentID, ordinal, revision, body); err != nil {
			return err
		}
	}
	return tombstoneFinanceChildren(ctx, tx, cashAttachments, "cash_entry_id", account, parentID, revision)
}

func tombstoneFinanceChildren(ctx context.Context, tx Tx, child Resource, parentColumn, account string, parentID, revision int64) error {
	// A parent detail supplies a complete child snapshot. A missing field does not.
	_, err := tx.Exec(ctx, `UPDATE `+child.Table()+` SET deleted_at=statement_timestamp(),revision=$3
 WHERE account_id=$1 AND `+parentColumn+`=$2 AND revision<$3 AND deleted_at IS NULL`, account, parentID, revision)
	return err
}
