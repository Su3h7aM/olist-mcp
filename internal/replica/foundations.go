package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

const schemaProperties = "#/components/schemas/"

func observationEnum(raw json.RawMessage, scope string) (*string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var code string
	if err := json.Unmarshal(raw, &code); err != nil {
		var number int64
		if err := json.Unmarshal(raw, &number); err != nil {
			return nil, fmt.Errorf("invalid enum for %s", scope)
		}
		code = string(raw)
	}
	slug, ok := vocabulary.English(vocabulary.Enum, scope, code)
	if !ok {
		return nil, fmt.Errorf("unmapped enum for %s", scope)
	}
	return &slug, nil
}

func (field typedField) enumValue(item fields, detail bool) (*string, error) {
	path, scope := field.detailPath, field.enum
	if !detail && field.listEnum != "" {
		scope = field.listEnum
	}
	for {
		key, rest, nested := strings.Cut(path, ",")
		if !nested {
			return observationEnum(item[key], scope)
		}
		item = item.nested(key)
		path = rest
	}
}

func (r Resource) enumObservation(field typedField) referenceObservation {
	return func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
		var item fields
		if err := json.Unmarshal(body, &item); err != nil {
			return err
		}
		value, err := field.enumValue(item, true)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE `+r.Table()+` SET `+field.column+`=$5
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND raw=$4`, account, id, revision, body, value)
		return err
	}
}

var (
	storeFinancialStatus  = financialAccounts.enumObservation(financialStatus)
	storeUserType         = users.enumObservation(userType)
	storeCompanyTaxRegime = companyDetails.enumObservation(companyTaxRegime)
	storeServiceStatus    = services.enumObservation(serviceStatus)
)

func (r Resource) storeFinancialAccounts(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return r.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, storeFinancialStatus)
}

func (r Resource) storeUsers(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return r.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, storeUserType)
}

func storeServicePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return services.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, storeServiceStatus)
}

func storeServiceDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	if err := services.StoreReferenceDetail(ctx, tx, account, id, revision, body); err != nil {
		return err
	}
	return storeServiceStatus(ctx, tx, account, id, revision, body)
}

func crmDate(raw json.RawMessage) (*time.Time, error) {
	var value string
	if raw != nil && json.Unmarshal(raw, &value) != nil {
		return nil, errors.New("invalid CRM date")
	}
	if crmUnset(value) {
		return nil, nil
	}
	date, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return nil, errors.New("invalid CRM date")
	}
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
		return nil, errors.New("invalid CRM timestamp")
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
	return nil, errors.New("invalid CRM timestamp")
}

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
	kind, err := crmNextActionType.enumValue(item, false)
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
	if err := crmSubjects.StoreReferenceDetail(ctx, tx, account, id, revision, body); err != nil {
		return err
	}
	return storeCRMSubjectFields(ctx, tx, account, id, revision, body)
}

func storeCRMSubjectFields(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var current bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.crm_subjects
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND raw=$4)`, account, id, revision, body).Scan(&current)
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
	status, err := crmCustomerStatus.enumValue(item, true)
	if err != nil {
		return err
	}
	person, err := crmCustomerPersonType.enumValue(item, true)
	if err != nil {
		return err
	}
	contact, err := StoreReference(ctx, tx, account, Contacts.Name, revision, item["cliente"], false)
	if err != nil {
		return err
	}
	stage, err := StoreReference(ctx, tx, account, crmStages.Name, revision, item["estagio"], false)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE replica.crm_subjects SET contact_id=$3,crm_stage_id=$4,date=$5,
 olist_updated_at=GREATEST(olist_updated_at,$6), customer_crm_status=$7,customer_person_type=$8
 WHERE account_id=$1 AND olist_id=$2`, account, id, contact, stage, date, updated, status, person)
	return err
}
