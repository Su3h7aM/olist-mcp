package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// RunDimension performs one full reference-list refresh. Scheduling belongs to the runtime.
func (engine *Engine) RunDimension(ctx context.Context, endpoint Endpoint) error {
	if endpoint.Mode != ModeDimension {
		return fmt.Errorf("replicasync: endpoint %s is not a dimension", endpoint.Name)
	}
	return engine.RunEndpoint(ctx, endpoint)
}

func (engine *Engine) dimensionKnown(ctx context.Context, endpoint Endpoint, item json.RawMessage) (bool, error) {
	switch endpoint.Name {
	case "deposits", "services", "crm_stages", "categories":
	default:
		return false, fmt.Errorf("replicasync: unsupported dimension detail %s", endpoint.Name)
	}
	id, ok := engineDetailID(item, endpoint.Detail.IDField)
	if !ok {
		return false, nil
	}
	var existing int
	err := engine.engineDB.QueryRowContext(ctx, "SELECT 1 FROM "+endpoint.Name+" WHERE account_id=? AND id=? AND detail_state='detail' AND is_stub=0", engine.engineAccount, id).Scan(&existing)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (engine *Engine) newCategories(ctx context.Context, endpoint Endpoint, body json.RawMessage) ([]json.RawMessage, error) {
	var result []json.RawMessage
	var walk func(json.RawMessage) error
	walk = func(raw json.RawMessage) error {
		var array []json.RawMessage
		if json.Unmarshal(raw, &array) == nil {
			for _, item := range array {
				if err := walk(item); err != nil {
					return err
				}
			}
			return nil
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return err
		}
		if _, ok := obj[endpoint.Detail.IDField]; ok {
			known, err := engine.dimensionKnown(ctx, endpoint, raw)
			if err != nil {
				return err
			}
			if !known {
				result = append(result, raw)
			}
		}
		for _, key := range []string{"filhas", "itens"} {
			if child, ok := obj[key]; ok {
				if err := walk(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	err := walk(body)
	return result, err
}
