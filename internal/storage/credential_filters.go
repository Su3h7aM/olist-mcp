package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ErrUnreviewedFixedFilter means a scoped save would change a stored filter
// whose current value was not loaded in the editor.
var ErrUnreviewedFixedFilter = errors.New("storage: fixed filter was not reviewed")

// FixedFilterChange identifies a changed filter without recording its values.
type FixedFilterChange struct {
	Account   string `json:"account"`
	Operation string `json:"operation"`
	Parameter string `json:"parameter"`
}

// FixedFilterRevision binds the editor's copy of a filter to its scope and value.
func FixedFilterRevision(id, account, operation, parameter string, values []string) string {
	// JSON preserves the boundaries between names and between filter values.
	raw, _ := json.Marshal(append([]string{id, account, operation, parameter}, values...))
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func filtersByKey(grants []ModuleGrant) map[FixedFilterChange][]string {
	filters := make(map[FixedFilterChange][]string)
	for _, grant := range grants {
		for operation, parameters := range grant.FixedFilters {
			for name, values := range parameters {
				filters[FixedFilterChange{grant.AccountSlug, operation, name}] = values
			}
		}
	}
	return filters
}

// checkFixedFilterChanges runs after the credential lock has been acquired.
// A nil check permits an explicit replacement or removal of access.
func checkFixedFilterChanges(ctx context.Context, tx pgx.Tx, id string, matches func(string) bool, next []ModuleGrant, check func(FixedFilterChange, []string) bool, audit *AuditEvent) error {
	rows, err := tx.Query(ctx, `SELECT a.slug, f.operation_id, f.parameters
		FROM credential_module_grants g JOIN accounts a ON a.id = g.account_id
		CROSS JOIN LATERAL jsonb_each(g.fixed_filters) AS f(operation_id, parameters)
		WHERE g.credential_id = $1`, id)
	if err != nil {
		return fmt.Errorf("load stored fixed filters: %w", err)
	}
	pending := filtersByKey(next)
	var changes []FixedFilterChange
	var account, operation string
	var scanned map[string][]string
	_, err = pgx.ForEachRow(rows, []any{&account, &operation, &scanned}, func() error {
		filters := scanned
		scanned = nil
		if !matches(account) {
			return nil
		}
		for name, old := range filters {
			filter := FixedFilterChange{account, operation, name}
			values, kept := pending[filter]
			delete(pending, filter)
			if kept && slices.Equal(old, values) {
				continue
			}
			if check != nil && !check(filter, old) {
				return ErrUnreviewedFixedFilter
			}
			changes = append(changes, filter)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("check stored fixed filters: %w", err)
	}
	for filter := range pending {
		changes = append(changes, filter)
	}
	if len(changes) == 0 {
		return nil
	}
	slices.SortFunc(changes, func(a, b FixedFilterChange) int {
		if order := strings.Compare(a.Account, b.Account); order != 0 {
			return order
		}
		if order := strings.Compare(a.Operation, b.Operation); order != 0 {
			return order
		}
		return strings.Compare(a.Parameter, b.Parameter)
	})
	details, err := json.Marshal(changes)
	if err != nil {
		return fmt.Errorf("encode fixed filter changes: %w", err)
	}
	audit.fixedFiltersChanged = string(details)
	return nil
}
