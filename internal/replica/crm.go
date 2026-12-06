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
	crmActions        = Resource{Name: "crm_actions", Label: "CRM actions", Cadence: cadenceWalk}
	crmAnnotations    = Resource{Name: "crm_annotations", Label: "CRM annotations", Cadence: cadenceWalk}
	crmAnnotationUser = payloadRelation{ResourceRelation{"user_id", users}, "usuario", true}

	crmActionTypedFields = []typedField{
		{column: "description", detailPath: "descricao"},
		{column: "action_completed", cast: "boolean", detailPath: "acaoConcluida"},
		crmActionDateTypeCodes.textField(typedField{column: "date_type", detailPath: "tipoData", enum: crmActionDetailType, listEnum: crmActionListType}),
	}
	crmAnnotationTypedFields = []typedField{
		{column: "annotation", detailPath: "anotacao"},
	}
)

// The two responses document the same action with a different property set: the
// detail adds the contact and the subject, which the route already names. The
// decoder checks the identity only, so a property that the contract does not
// list stays in the stored JSON (0109 rule 1).

const (
	crmActionListType   = schemaProperties + "ListagemCrmAssuntoAcoesResponseModel/properties/tipoData"
	crmActionDetailType = schemaProperties + "ObterActionModelResponse/properties/tipoData"
)

// parityGroupO returns the registry entries of parity group O. The markers are a
// column of the group C CRM subject, so this group sets that route on the
// subject entry instead of adding a row of its own.
func crmSpecs() []ResourceSpec {
	attachMarkers(crmSubjects.Name, ListCRMMarkers, storeCRMSubjectMarkers)
	return []ResourceSpec{
		{
			Resource: crmActions, Parent: crmSubjects, typedFields: crmActionTypedFields,
			ListOperation: ListCRMActions, DecodePage: pageDecoder(crmActionFields), StoreParentPage: storeCRMActionPage,
			Detail: DetailPolicy{Operation: GetCRMAction, PendingPredicate: detailPending, PendingDate: createdAt,
				Store: storeCRMActionDetail},
			Relations: []ResourceRelation{
				{"crm_subject_id", crmSubjects}, {"contact_id", Contacts},
				{"user_id", users}, {"responsible_user_id", users},
			},
		},
		{
			Resource: crmAnnotations, Parent: crmSubjects, typedFields: crmAnnotationTypedFields,
			ListOperation: ListCRMAnnotations, DecodePage: pageDecoder(crmAnnotationFields), StoreParentPage: storeCRMAnnotationPage,
			Relations: []ResourceRelation{{"crm_subject_id", crmSubjects}, crmAnnotationUser.ResourceRelation},
		},
	}
}

// attachMarkers adds a marker route to a registry entry that another group
// registered.
func attachMarkers(name, operation string, store func(context.Context, Tx, string, int64, int64, []byte) error) {
	for i := range registry {
		if registry[i].Name == name {
			registry[i].MarkerOperation, registry[i].StoreMarkers = operation, store
		}
	}
}

// crmActionFields reads one CRM action and its identity.
func crmActionFields(body []byte) (fields, int64, error) {
	return decodeIdentified(body, telemetry.NewCause("invalid CRM action identity"))
}

// crmAnnotationFields reads one CRM annotation and its identity.
func crmAnnotationFields(body []byte) (fields, int64, error) {
	return decodeIdentified(body, telemetry.NewCause("invalid CRM annotation identity"))
}

func storeCRMActionPage(ctx context.Context, tx Tx, account string, parentID, revision int64, page ListPage, complete bool) error {
	return crmActions.storeChildPage(ctx, tx, account, parentID, 0, revision, page, complete, childCollection{
		listed:  true,
		pending: true,
		identify: func(body []byte) (fields, int64, error) {
			return crmActionFields(body)
		},
		observe: storeCRMActionFields,
	})
}

func storeCRMAnnotationPage(ctx context.Context, tx Tx, account string, parentID, revision int64, page ListPage, complete bool) error {
	return crmAnnotations.storeChildPage(ctx, tx, account, parentID, 0, revision, page, complete, childCollection{
		listed: true,
		identify: func(body []byte) (fields, int64, error) {
			return crmAnnotationFields(body)
		},
		observe: storeCRMAnnotationFields,
	})
}

// storeCRMActionFields stores what the typed projection cannot: the timestamps
// whose format the contract does not fix and the users the action names. The
// date type is a typed enum column.
func storeCRMActionFields(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	created, err := crmTime(item["dataCriacao"])
	if err != nil {
		return err
	}
	date, err := crmTime(item["data"])
	if err != nil {
		return err
	}
	completed, err := crmTime(item["dataConcluida"])
	if err != nil {
		return err
	}
	relations := []payloadRelation{
		{ResourceRelation{"user_id", users}, "idUsuario", true},
		{ResourceRelation{"responsible_user_id", users}, "idUsuarioResponsavel", true},
	}
	if err := storePayloadLinks(ctx, tx, crmActions, account, id, revision, item, relations); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE replica.crm_actions SET created_at=$2,occurred_at=$3,completed_at=$4 WHERE id=$1`,
		id, created, date, completed)
	return err
}

// storeCRMAnnotationFields stores the annotation timestamp, whose format the
// contract does not fix.
func storeCRMAnnotationFields(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	date, err := crmTime(item["data"])
	if err != nil {
		return err
	}
	if err := storePayloadLinks(ctx, tx, crmAnnotations, account, id, revision, item, []payloadRelation{crmAnnotationUser}); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE replica.crm_annotations SET occurred_at=$2 WHERE id=$1`, id, date)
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
	contactRef, err := olistReference(item["idContato"])
	if err != nil {
		return err
	}
	contact, err := StoreReference(ctx, tx, account, Contacts.Name, revision, contactRef, false)
	if err != nil {
		return err
	}
	// An absent contact keeps the stored one; a present 0 clears it.
	contactAssignment := "contact_id=COALESCE($3,c.contact_id)"
	if contactRef.Present() {
		contactAssignment = "contact_id=$3"
	}
	if err := storeCRMActionFields(ctx, tx, account, rowID, revision, item); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE replica.crm_actions AS c SET detail=$2,detail_pending=false,
 detail_checked_at=statement_timestamp(),revision=$5,`+contactAssignment+
		updateAssignments(crmActionTypedFields, "c")+`
 FROM (SELECT $4::jsonb r) item WHERE c.id=$1`, rowID, body, contact, body, revision)
	return err
}

func storeCRMSubjectMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return crmSubjects.storeMarkers(ctx, tx, account, id, revision, body,
		" AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)")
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

var (
	crmSubjectContact = payloadRelation{ResourceRelation{"contact_id", Contacts}, "cliente", true}
	crmSubjectStage   = payloadRelation{ResourceRelation{"crm_stage_id", crmStages}, "estagio", true}
)

func storeCRMSubjectPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return crmSubjects.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, storeCRMSubjectListFields)
}

func storeCRMSubjectListFields(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var item fields
	if err := json.Unmarshal(body, &item); err != nil {
		return err
	}
	next := item.nested("proximaAcao")
	date, err := crmDate(next["data"])
	if err != nil {
		return err
	}
	kind, err := crmNextActionType.codeValue(item)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE replica.crm_subjects SET next_action_type=$4,next_action_date=$5
 WHERE account_id=$1 AND olist_id=$2 AND list_revision=$3`, account, id, revision, kind, date); err != nil {
		return err
	}
	return storeCRMSubjectFields(ctx, tx, account, id, revision, body)
}

func storeCRMSubjectDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	normalized, err := storeParentObservation(ctx, tx, account, crmSubjects.Name, revision, body)
	if err != nil {
		return err
	}
	return storeCRMSubjectFields(ctx, tx, account, id, revision, normalized)
}

// storeCRMSubjectFields applies a list or a detail observation that the row
// holds: a loaded detail keeps precedence over a later list.
func storeCRMSubjectFields(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var current bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.crm_subjects
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND COALESCE(detail,list_item)=$4)`, account, id, revision, body).Scan(&current)
	if err != nil || !current {
		return err
	}
	var item fields
	if err := json.Unmarshal(body, &item); err != nil {
		return err
	}
	date, err := crmDate(item["data"])
	if err != nil {
		return err
	}
	updated, err := crmSubjectUpdatedAt(item)
	if err != nil {
		return err
	}
	contactRef, err := olistReference(item[crmSubjectContact.path])
	if err != nil {
		return err
	}
	contact, err := StoreReference(ctx, tx, account, crmSubjectContact.Target.Name, revision, contactRef, false)
	if err != nil {
		return err
	}
	stageRef, err := olistReference(item[crmSubjectStage.path])
	if err != nil {
		return err
	}
	stage, err := StoreReference(ctx, tx, account, crmSubjectStage.Target.Name, revision, stageRef, false)
	if err != nil {
		return err
	}
	// An absent key keeps the stored contact or stage; a present 0 clears it.
	_, err = tx.Exec(ctx, `UPDATE replica.crm_subjects SET
 `+crmSubjectContact.Column+`=CASE WHEN $7 THEN $3 ELSE `+crmSubjectContact.Column+` END,
 `+crmSubjectStage.Column+`=CASE WHEN $8 THEN $4 ELSE `+crmSubjectStage.Column+` END,
 date=$5, olist_updated_at=GREATEST(olist_updated_at,$6)
 WHERE account_id=$1 AND olist_id=$2`, account, id, contact, stage, date, updated,
		contactRef.Present(), stageRef.Present())
	return err
}
