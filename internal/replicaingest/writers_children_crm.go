package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// WriteCRMActionChildDetail writes the action detail and its contact reference atomically.
func WriteCRMActionChildDetail(ctx context.Context, db *sql.DB, account string, caseID, actionID int64, raw json.RawMessage, now time.Time) (Result, error) {
	var result Result
	if account == "" || caseID <= 0 || actionID <= 0 {
		return result, fmt.Errorf("replicaingest: invalid CRM action identity")
	}
	object, err := asObject(raw)
	if err != nil {
		return result, err
	}
	if value, present := object["idAssunto"]; present && !isNull(value) {
		id, ok := optInt(object, &result, "", "idAssunto")
		if !ok || *id != caseID {
			return result, fmt.Errorf("replicaingest: CRM action case mismatch")
		}
	}
	delete(object, "idAssunto")
	var contact *int64
	if value, present := object["idContato"]; present && !isNull(value) {
		var ok bool
		contact, ok = optID(object, &result, "", "idContato")
		if !ok || *contact <= 0 {
			return result, fmt.Errorf("replicaingest: invalid CRM contact id")
		}
	}
	delete(object, "idContato")
	encoded, err := json.Marshal(object)
	if err != nil {
		return result, err
	}
	mapping, result, err := crmMapChild(encoded, "action")
	if err != nil {
		return result, err
	}
	if mapping.id != actionID {
		return result, fmt.Errorf("replicaingest: CRM action id mismatch")
	}
	if contact != nil {
		mapping.stubs = append(mapping.stubs, Stub{Table: "contacts", ID: *contact})
	}
	mapping.values["contact_id"] = contact
	mapping.values["detail_state"] = "detail"
	mapping.values["detail_synced_at"] = nowText(now)
	tx, err := beginTx(ctx, db)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = ensureStubs(ctx, tx, account, mapping.stubs, nowText(now)); err != nil {
		return result, err
	}
	if err = crmUpsert(ctx, tx, "crm_actions", map[string]any{"account_id": account, "case_id": caseID, "action_id": actionID}, mapping.values); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
