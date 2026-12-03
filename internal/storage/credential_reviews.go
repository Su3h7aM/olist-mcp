package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/jackc/pgx/v5"
)

// A scoped save replaces the grants of the accounts that an editor shows. The
// editor sends the revision of each stored value that it loaded, so that a save
// cannot undo a change that another administrator made in the meantime.

// ErrUnreviewedAccess means a scoped save would change stored levels or a
// stored filter whose current value was not loaded in the editor.
var ErrUnreviewedAccess = errors.New("storage: the stored access was not reviewed")

// FixedFilterRevision binds the editor's copy of a filter to its scope and value.
func FixedFilterRevision(id, account, operation, parameter string, values []string) string {
	// JSON preserves the boundaries between names and between filter values.
	return revision(append([]string{id, account, operation, parameter}, values...))
}

// LevelsRevision binds the editor's copy of the levels of one account. It reads
// the grants of that account only.
func LevelsRevision(id, account string, grants []ModuleGrant) string {
	levels := make(map[string]catalog.Capability)
	for _, grant := range grants {
		if grant.AccountSlug == account {
			levels[grant.Module] = grant.Level
		}
	}
	// An object cannot have the bytes of a filter revision, which is an array.
	return revision(struct {
		Credential, Account string
		Levels              map[string]catalog.Capability
	}{id, account, levels})
}

func revision(value any) string {
	// Strings, slices and maps with string keys always marshal.
	raw, _ := json.Marshal(value)
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

// checkLevelChanges runs after the credential lock has been acquired. It
// refuses a change of the levels of an account that the editor did not load.
func checkLevelChanges(ctx context.Context, tx pgx.Tx, id string, accountSlugs []string, next []ModuleGrant, reviewed []string) error {
	rows, err := tx.Query(ctx, `SELECT a.slug, g.module, g.level
		FROM credential_module_grants g JOIN accounts a ON a.id = g.account_id
		WHERE g.credential_id = $1`, id)
	if err != nil {
		return fmt.Errorf("load stored levels: %w", err)
	}
	var stored []ModuleGrant
	var grant ModuleGrant
	if _, err := pgx.ForEachRow(rows, []any{&grant.AccountSlug, &grant.Module, &grant.Level}, func() error {
		stored = append(stored, grant)
		return nil
	}); err != nil {
		return fmt.Errorf("load stored levels: %w", err)
	}
	for _, account := range accountSlugs {
		before := LevelsRevision(id, account, stored)
		if before != LevelsRevision(id, account, next) && !slices.Contains(reviewed, before) {
			return ErrUnreviewedAccess
		}
	}
	return nil
}
