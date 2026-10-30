package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SaveOnDemand writes one live detail fetch to the replica after the agent
// already has its answer. Resource is the public name (products, customers,
// orders) and the payload is routed to the matching detail writer, so the
// stored row carries detail_state = 'detail' exactly as a sync would write
// it. It rejects an empty account, an unknown resource, an unusable remote
// id, and a payload whose id field does not equal remoteID, writing nothing
// in those cases. Account isolation follows the writers: every write names
// the account.
func SaveOnDemand(ctx context.Context, database *sql.DB, account, resource, remoteID string, payload json.RawMessage, now time.Time) error {
	if database == nil {
		return fmt.Errorf("replicaingest: nil database")
	}
	if account == "" {
		return fmt.Errorf("replicaingest: account id required")
	}
	want, err := canonicalOnDemandID(remoteID)
	if err != nil {
		return fmt.Errorf("replicaingest: invalid remote id %q", remoteID)
	}
	switch resource {
	case "produtos", "contatos", "pedidos":
	default:
		return fmt.Errorf("replicaingest: unknown resource %q", resource)
	}
	got, err := onDemandPayloadID(payload)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("replicaingest: payload id %s does not match remote id %s", got, want)
	}
	switch resource {
	case "produtos":
		_, err = WriteProductDetail(ctx, database, account, payload, now)
	case "contatos":
		_, err = WriteContactDetail(ctx, database, account, payload, now)
	case "pedidos":
		_, err = WriteOrderDetail(ctx, database, account, payload, now)
	}
	if err != nil {
		return err
	}
	return nil
}

// canonicalOnDemandID renders a remote id in its canonical form: a positive
// integer with no surrounding space, so a numeric payload id and its string
// form compare equal.
func canonicalOnDemandID(id string) (string, error) {
	numeric, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
	if err != nil || numeric <= 0 {
		return "", fmt.Errorf("replicaingest: invalid id %q", id)
	}
	return strconv.FormatInt(numeric, 10), nil
}

// onDemandPayloadID extracts the integer "id" from an Olist detail object in
// canonical form. A missing id, a non-integer id, and unreadable JSON are
// all errors: saving a row under the wrong key would corrupt the replica.
func onDemandPayloadID(payload json.RawMessage) (string, error) {
	var value struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(payload, &value); err != nil || len(value.ID) == 0 {
		return "", fmt.Errorf("replicaingest: payload without a usable id")
	}
	trimmed := strings.TrimSpace(string(value.ID))
	if strings.HasPrefix(trimmed, `"`) {
		var text string
		if err := json.Unmarshal(value.ID, &text); err != nil {
			return "", fmt.Errorf("replicaingest: payload without a usable id")
		}
		trimmed = text
	}
	return canonicalOnDemandID(trimmed)
}
