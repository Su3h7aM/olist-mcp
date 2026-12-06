package replica

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Parity group O holds the CRM detail of docs/replica-parity.md section 4: the
// actions and the annotations of a CRM subject, and the markers of the subject
// itself. Both list routes name the subject, so each resource sweeps the
// subjects the replica holds instead of reading one account-wide list.
const (
	ListCRMActions     = "ListarCrmAssuntoAcoesAction"
	GetCRMAction       = "ObterCrmAssuntoAcaoAction"
	ListCRMAnnotations = "ListarCrmAssuntoAnotacoesAction"
	ListCRMMarkers     = "ListarCrmAssuntoMarcadoresAction"
)

var (
	crmActions     = Resource{Name: "crm_actions", Label: "CRM actions", Cadence: cadenceWalk}
	crmAnnotations = Resource{Name: "crm_annotations", Label: "CRM annotations", Cadence: cadenceWalk}
)

// The two responses document the same action with a different property set: the
// detail adds the contact and the subject, which the route already names. The
// decoder checks the identity only, so a property that the contract does not
// list stays in the stored JSON (0109 rule 1).

const (
	crmActionListType   = schemaProperties + "ListagemCrmAssuntoAcoesResponseModel/properties/tipoData"
	crmActionDetailType = schemaProperties + "ObterActionModelResponse/properties/tipoData"

	causeCRMDate      = "invalid CRM date"
	causeCRMTimestamp = "invalid CRM timestamp"
)

var (
	crmActionFields     = identifier(telemetry.NewCause("invalid CRM action identity"))
	crmAnnotationFields = identifier(telemetry.NewCause("invalid CRM annotation identity"))
)

func crmActionTypedFields() []typedField {
	dateType := crmActionDateTypeCodes.column("date_type", "tipoData", crmActionDetailType)
	dateType.listEnum = crmActionListType
	return columns(text("description:descricao"), booleans("action_completed:acaoConcluida"), one(dateType))
}

func crmTables() []*Table {
	subject := rel("crm_subject_id", crmSubjects)
	return []*Table{
		{
			Resource: crmActions, Parent: crmSubjects, typedFields: crmActionTypedFields(),
			ListOperation: ListCRMActions, DecodePage: pageDecoder(crmActionFields), StoreParentPage: storeCRMActionPage,
			Detail: DetailPolicy{Operation: GetCRMAction, PendingPredicate: detailPending, PendingDate: createdAt,
				Store: storeCRMActionDetail},
			Relations: []ResourceRelation{
				subject, detailRef("contact_id", Contacts, "idContato"),
				ref("user_id", users, "idUsuario"), ref("responsible_user_id", users, "idUsuarioResponsavel"),
			},
		},
		{
			Resource: crmAnnotations, Parent: crmSubjects, typedFields: text("annotation:anotacao"),
			ListOperation: ListCRMAnnotations, DecodePage: pageDecoder(crmAnnotationFields), StoreParentPage: storeCRMAnnotationPage,
			Relations: []ResourceRelation{subject, ref("user_id", users, "usuario")},
		},
	}
}

func storeCRMActionPage(ctx context.Context, tx Tx, account string, parentID, revision int64, page ListPage, complete bool) error {
	return crmActions.storeChildPage(ctx, tx, account, parentID, 0, revision, page, complete, childCollection{
		listed: true, pending: true, identify: crmActionFields,
		observe: func(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
			return storeCRMActionFields(ctx, tx, record{account: account, row: id, revision: revision, item: item})
		},
	})
}

// The annotation timestamp has a format that the contract does not fix.
func storeCRMAnnotationPage(ctx context.Context, tx Tx, account string, parentID, revision int64, page ListPage, complete bool) error {
	return crmAnnotations.storeChildPage(ctx, tx, account, parentID, 0, revision, page, complete, childCollection{
		listed: true, identify: crmAnnotationFields,
		observe: func(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
			date, err := crmTime(item["data"])
			if err != nil {
				return err
			}
			if err := crmAnnotations.table().link(ctx, tx, record{account: account, row: id, revision: revision, item: item}); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE replica.crm_annotations SET occurred_at=$2 WHERE id=$1`, id, date)
			return err
		},
	})
}

// storeCRMActionFields stores what the typed projection cannot: the timestamps
// whose format the contract does not fix and the records the action names.
func storeCRMActionFields(ctx context.Context, tx Tx, r record) error {
	var times [3]*time.Time
	for i, key := range []string{"dataCriacao", "data", "dataConcluida"} {
		var err error
		if times[i], err = crmTime(r.item[key]); err != nil {
			return err
		}
	}
	if err := crmActions.table().link(ctx, tx, r); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE replica.crm_actions SET created_at=$2,occurred_at=$3,completed_at=$4 WHERE id=$1`,
		r.row, times[0], times[1], times[2])
	return err
}

// storeCRMActionDetail stores the action detail, which is the only response that
// names the contact of the action. The listed row keeps its list item, so
// a later collection can still see that the summary did not change.
func storeCRMActionDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := crmActionFields(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid CRM action detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	var rowID int64
	// A newer collection or detail owns the row: this detail writes no field and
	// no link, and a pending row stays in the queue. The account lock holds the
	// answer until the update below.
	err = tx.QueryRow(ctx, `SELECT id FROM replica.crm_actions
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL
 AND replica.observation_is_current(revision,$3,NULL,NULL)`, account, upstreamID, revision).Scan(&rowID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := storeCRMActionFields(ctx, tx, record{account: account, row: rowID, revision: revision, item: item, detail: true}); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE replica.crm_actions AS c SET detail=$2,detail_pending=false,
 detail_checked_at=statement_timestamp(),revision=$3`+updateAssignments(crmActionTypedFields(), "c")+`
 FROM (SELECT $2::jsonb r) item WHERE c.id=$1`, rowID, body, revision)
	return err
}

func crmDate(raw json.RawMessage) (*time.Time, error) {
	var value string
	if raw != nil && json.Unmarshal(raw, &value) != nil {
		return nil, telemetry.NewCause(causeCRMDate)
	}
	if crmUnset(value) {
		return nil, nil
	}
	if date, err := time.Parse(time.DateOnly, value); err == nil {
		return &date, nil
	}
	instant, err := time.ParseInLocation(time.DateTime, value, brasilia)
	if err != nil {
		return nil, telemetry.WrapCause(causeCRMDate, err)
	}
	year, month, day := instant.Date()
	date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return &date, nil
}

func crmSubjectUpdatedAt(item fields) (*time.Time, error) {
	return crmTime(item["dataAtualizacao"])
}

// crmUnset reports the value that Olist writes when a date or an instant is not
// set: the zero date, which PostgreSQL cannot hold.
func crmUnset(value string) bool {
	return value == "" || strings.HasPrefix(value, "0000-00")
}

// crmTime reads a CRM date or instant. The contract gives the examples
// "2024-01-01" and "2024-01-01 00:00:00" and fixes no format or zone, so a value
// without an offset is Brasília time.
func crmTime(raw json.RawMessage) (*time.Time, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return nil, telemetry.NewCause(causeCRMTimestamp)
	}
	if crmUnset(value) {
		return nil, nil
	}
	if instant, err := time.Parse(time.RFC3339, value); err == nil {
		return &instant, nil
	}
	for _, layout := range []string{time.DateTime, time.DateOnly} {
		if instant, err := time.ParseInLocation(layout, value, brasilia); err == nil {
			return &instant, nil
		}
	}
	return nil, telemetry.NewCause(causeCRMTimestamp)
}

// storeCRMSubjectList applies one list item. The next action belongs to the list
// alone; a loaded detail keeps precedence for the rest.
func storeCRMSubjectList(ctx context.Context, tx Tx, r record) error {
	next := r.item.nested("proximaAcao")
	date, err := crmDate(next["data"])
	if err != nil {
		return err
	}
	kind, err := crmNextActionType().codeValue(r.item)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE replica.crm_subjects SET next_action_type=$4,next_action_date=$5
 WHERE account_id=$1 AND olist_id=$2 AND list_revision=$3`, r.account, r.id, r.revision, kind, date); err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `SELECT id FROM replica.crm_subjects
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND COALESCE(detail,list_item)=$4`, r.account, r.id, r.revision, r.body).Scan(&r.row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := crmSubjects.table().link(ctx, tx, r); err != nil {
		return err
	}
	return storeCRMSubjectDates(ctx, tx, r)
}

func storeCRMSubjectDates(ctx context.Context, tx Tx, r record) error {
	date, err := crmDate(r.item["data"])
	if err != nil {
		return err
	}
	updated, err := crmSubjectUpdatedAt(r.item)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE replica.crm_subjects SET date=$2, olist_updated_at=GREATEST(olist_updated_at,$3) WHERE id=$1`,
		r.row, date, updated)
	return err
}
