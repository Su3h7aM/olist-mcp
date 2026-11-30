package replica

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
	// One request per CRM subject per cycle, so a longer interval than the
	// account-wide lists.
	crmActions     = Resource{Name: "crm_actions", Label: "CRM actions", Interval: time.Hour}
	crmAnnotations = Resource{Name: "crm_annotations", Label: "CRM annotations", Interval: time.Hour}

	crmActionTypedFields = []typedField{
		{column: "description", detailPath: "descricao"},
		{column: "action_completed", cast: "boolean", detailPath: "acaoConcluida"},
		enumSlug(typedField{column: "date_type", detailPath: "tipoData", enum: crmActionDetailType, listEnum: crmActionListType}),
	}
	crmAnnotationTypedFields = []typedField{
		{column: "annotation", detailPath: "anotacao"},
	}
)

// The two responses document the same action with a different property set: the
// detail adds the contact and the subject, which the route already names.
var (
	crmActionListFieldNames   = strings.Fields("id descricao dataCriacao tipoData data idUsuario idUsuarioResponsavel acaoConcluida dataConcluida")
	crmActionDetailFieldNames = strings.Fields("id idContato idAssunto dataCriacao tipoData data idUsuario idUsuarioResponsavel descricao acaoConcluida dataConcluida")
	crmAnnotationFieldNames   = strings.Fields("id data anotacao usuario")
)

const (
	crmActionListType   = schemaProperties + "ListagemCrmAssuntoAcoesResponseModel/properties/tipoData"
	crmActionDetailType = schemaProperties + "ObterActionModelResponse/properties/tipoData"
)

// parityGroupO returns the registry entries of parity group O. The markers are a
// column of the group C CRM subject, so this group sets that route on the
// subject entry instead of adding a row of its own.
func parityGroupO() []ResourceSpec {
	attachMarkers(crmSubjects.Name, ListCRMMarkers, storeCRMSubjectMarkers)
	return []ResourceSpec{
		{
			Resource: crmActions, Parent: crmSubjects, typedFields: crmActionTypedFields,
			ListOperation: ListCRMActions, DecodePage: decodeCRMActionPage, StoreParentPage: storeCRMActionPage,
			Detail: DetailPolicy{Operation: GetCRMAction, PendingPredicate: detailPending, PendingDate: createdAt,
				Store: storeCRMActionDetail},
			Relations: []ResourceRelation{
				{"crm_subject_id", crmSubjects}, {"contact_id", Contacts},
				{"user_id", users}, {"responsible_user_id", users},
			},
		},
		{
			Resource: crmAnnotations, Parent: crmSubjects, typedFields: crmAnnotationTypedFields,
			ListOperation: ListCRMAnnotations, DecodePage: decodeCRMAnnotationPage, StoreParentPage: storeCRMAnnotationPage,
			Relations: []ResourceRelation{{"crm_subject_id", crmSubjects}},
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

func crmActionFields(body []byte, allowed []string) (fields, int64, error) {
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid CRM action identity")
	}
	for name := range f {
		if !slices.Contains(allowed, name) {
			return nil, 0, telemetry.NewCause("unknown CRM action field")
		}
	}
	return f, f.id("id"), nil
}

func crmAnnotationFields(body []byte, allowed []string) (fields, int64, error) {
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid CRM annotation identity")
	}
	for name := range f {
		if !slices.Contains(allowed, name) {
			return nil, 0, telemetry.NewCause("unknown CRM annotation field")
		}
	}
	return f, f.id("id"), nil
}

func decodeCRMActionPage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := crmActionFields(item, crmActionListFieldNames)
		return id, err
	})
}

func decodeCRMAnnotationPage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := crmAnnotationFields(item, crmAnnotationFieldNames)
		return id, err
	})
}

func storeCRMActionPage(ctx context.Context, tx Tx, account string, parentID, revision int64, page ListPage, complete bool) error {
	return crmActions.storeChildPage(ctx, tx, account, parentID, 0, revision, page, complete, childCollection{
		listed:  true,
		pending: true,
		identify: func(body []byte) (fields, int64, error) {
			return crmActionFields(body, crmActionListFieldNames)
		},
		observe: storeCRMActionFields,
	})
}

func storeCRMAnnotationPage(ctx context.Context, tx Tx, account string, parentID, revision int64, page ListPage, complete bool) error {
	return crmAnnotations.storeChildPage(ctx, tx, account, parentID, 0, revision, page, complete, childCollection{
		listed: true,
		identify: func(body []byte) (fields, int64, error) {
			return crmAnnotationFields(body, crmAnnotationFieldNames)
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
	_, err = tx.Exec(ctx, `UPDATE replica.crm_actions SET created_at=$2,date=$3,completed_at=$4 WHERE id=$1`,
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
	_, err = tx.Exec(ctx, `UPDATE replica.crm_annotations SET date=$2 WHERE id=$1`, id, date)
	return err
}

// storeCRMActionDetail stores the action detail, which is the only response that
// names the contact of the action. The listed row keeps the list item in raw, so
// a later collection can still see that the summary did not change.
func storeCRMActionDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := crmActionFields(body, crmActionDetailFieldNames)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid CRM action detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	var rowID int64
	err = tx.QueryRow(ctx, `SELECT id FROM replica.crm_actions
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL`, account, upstreamID).Scan(&rowID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	contact, err := StoreReference(ctx, tx, account, Contacts.Name, revision, numberedReference(item["idContato"]), false)
	if err != nil {
		return err
	}
	if err := storeCRMActionFields(ctx, tx, account, rowID, revision, item); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE replica.crm_actions AS c SET detail=$2,detail_pending=false,
 detail_checked_at=statement_timestamp(),contact_id=COALESCE($3,c.contact_id)`+
		updateAssignments(crmActionTypedFields, "c")+`
 FROM (SELECT $4::jsonb r) item WHERE c.id=$1`, rowID, body, contact, body)
	return err
}

// crmMarkerKeys are the properties of the documented marker item of a CRM
// subject: a description and an optional colour.
var crmMarkerKeys = []string{"descricao", "cor"}

func storeCRMSubjectMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return crmSubjects.storeMarkers(ctx, tx, account, id, revision, body,
		" AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)", crmMarkerKeys)
}
