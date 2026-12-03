package storage

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The grant cutover replaces one row per capability with one level per module
// (D0086). A higher level includes the lower ones, so the cutover can give a
// credential access that it did not have. An operator reads that effect in a
// preflight and approves it with the digest of exactly that effect.

const grantCutoverMigration = "060_hierarchical_module_grants.sql"

const (
	// GrantSnapshotVariable is the environment variable that holds the digest
	// of the grant changes that the operator approved.
	GrantSnapshotVariable = "GATEWAY_GRANT_SNAPSHOT"
	// GrantPreflightCommand prints the grant changes and their digest.
	GrantPreflightCommand = "mise run grant-preflight (in a container: gateway grant-preflight)"
)

var (
	// ErrGrantApprovalRequired means the database holds grants in the old
	// format and nobody approved their conversion.
	ErrGrantApprovalRequired = errors.New("storage: module grants in the old format need approval: run " + GrantPreflightCommand + ", review the changes and set " + GrantSnapshotVariable + " to the digest")
	// ErrGrantApprovalStale means the approved digest does not describe the
	// grants and the catalog as they are now.
	ErrGrantApprovalStale = errors.New("storage: " + GrantSnapshotVariable + " does not match the current grants and catalog: nothing changed; run " + GrantPreflightCommand + " again")
)

// GrantRef names the grants of one credential on one module of one account.
type GrantRef struct {
	CredentialID, Credential, Account, Module string
}

func (r GrantRef) String() string {
	return fmt.Sprintf("credential %q (%s), account %q, module %q", r.Credential, r.CredentialID, r.Account, r.Module)
}

// GrantGain is a capability that a credential gets and did not hold.
type GrantGain struct {
	GrantRef
	Capability catalog.Capability
}

// GrantCap is a capability that the module does not offer. To is empty when the
// module offers no level at all.
type GrantCap struct {
	GrantRef
	From, To catalog.Capability
}

// GrantFilter names the fixed filter that a grant keeps. It never holds values.
type GrantFilter struct {
	GrantRef
	Operation  string
	Parameters []string
}

// GrantProblem is stored access that one level cannot represent. Operation is
// empty when the problem is not in one fixed filter.
type GrantProblem struct {
	GrantRef
	Operation, Reason string
}

func (p GrantProblem) String() string {
	if p.Operation == "" {
		return p.GrantRef.String() + ": " + p.Reason
	}
	return fmt.Sprintf("%s, operation %q: %s", p.GrantRef, p.Operation, p.Reason)
}

// GrantCutover is what the cutover does to the stored grants.
type GrantCutover struct {
	// Applied means the database already uses one level per module.
	Applied bool
	// Rows counts the grant rows in the old format.
	Rows     int
	Accounts []string
	Gains    []GrantGain
	Caps     []GrantCap
	Filters  []GrantFilter
	// Blocked stops the cutover. The operator corrects these grants first.
	Blocked []GrantProblem
	// Digest approves exactly this cutover. It is empty while grants block it.
	Digest string
}

// GrantBlockedError refuses a cutover that cannot keep the meaning of every
// stored grant.
type GrantBlockedError struct{ Problems []GrantProblem }

func (e *GrantBlockedError) Error() string {
	lines := make([]string, len(e.Problems))
	for i, problem := range e.Problems {
		lines[i] = problem.String()
	}
	return "storage: the grant cutover cannot keep these grants, nothing changed: " + strings.Join(lines, "; ")
}

// capabilityGrant is one row of the old format.
type capabilityGrant struct {
	CredentialID string             `json:"credential"`
	AccountID    string             `json:"account"`
	Module       string             `json:"module"`
	Capability   catalog.Capability `json:"capability"`
	// Filters is the stored JSON object, by operation ID.
	Filters string `json:"filters"`

	credential, account string
}

// levelGrant is one row of the new format.
type levelGrant struct {
	CredentialID string                         `json:"credential"`
	AccountID    string                         `json:"account"`
	Module       string                         `json:"module"`
	Level        catalog.Capability             `json:"level"`
	Filters      map[string]map[string][]string `json:"filters"`
}

// moduleInputs is what the cutover reads of the catalog for one module.
type moduleInputs struct {
	Offered    []catalog.Capability            `json:"offered"`
	Operations map[string][]catalog.Capability `json:"operations"`
}

func catalogInputs() map[string]moduleInputs {
	inputs := make(map[string]moduleInputs)
	for _, module := range catalog.Modules() {
		inputs[module] = moduleInputs{Offered: catalog.OfferedLevels(module), Operations: map[string][]catalog.Capability{}}
	}
	for _, op := range catalog.Operations() {
		if scope := op.Scope(); scope.Module != "" {
			inputs[scope.Module].Operations[op.ID] = []catalog.Capability{scope.Capability}
		}
	}
	return inputs
}

// planGrantCutover turns the old rows into one level for each credential,
// account and module. The result does not depend on the order of the rows.
func planGrantCutover(rows []capabilityGrant, inputs map[string]moduleInputs) (GrantCutover, []levelGrant) {
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b capabilityGrant) int {
		return cmp.Or(strings.Compare(a.CredentialID, b.CredentialID), strings.Compare(a.AccountID, b.AccountID),
			strings.Compare(a.Module, b.Module), strings.Compare(string(a.Capability), string(b.Capability)))
	})
	plan := GrantCutover{Rows: len(rows)}
	var output []levelGrant
	sameGrant := func(a, b capabilityGrant) bool {
		return a.CredentialID == b.CredentialID && a.AccountID == b.AccountID && a.Module == b.Module
	}
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && sameGrant(rows[start], rows[end]) {
			end++
		}
		if grant := plan.convert(rows[start:end]); grant.Level != "" {
			output = append(output, grant)
		}
		plan.Accounts = append(plan.Accounts, rows[start].account)
		start = end
	}
	slices.Sort(plan.Accounts)
	plan.Accounts = slices.Compact(plan.Accounts)
	if len(plan.Blocked) == 0 {
		plan.Digest = cutoverDigest(rows, output, inputs)
	}
	return plan, output
}

// convert adds the effect of the rows of one grant to the plan and returns its
// new row. A row without a level means the grant disappears.
func (plan *GrantCutover) convert(rows []capabilityGrant) levelGrant {
	first := rows[0]
	ref := GrantRef{CredentialID: first.CredentialID, Credential: first.credential, Account: first.account, Module: first.Module}
	block := func(operation, reason string) {
		plan.Blocked = append(plan.Blocked, GrantProblem{ref, operation, reason})
	}
	var highest catalog.Capability
	held := make(map[catalog.Capability]bool, len(rows))
	filters := map[string]map[string][]string{}
	for _, row := range rows {
		held[row.Capability] = true
		if row.Capability.Includes(highest) || highest == "" {
			highest = row.Capability
		}
		var stored map[string]map[string][]string
		if err := json.Unmarshal([]byte(row.Filters), &stored); err != nil {
			block("", "the fixed filters have an invalid shape")
			continue
		}
		for _, operation := range slices.Sorted(maps.Keys(stored)) {
			parameters := stored[operation]
			if len(parameters) == 0 {
				continue
			}
			if other, ok := filters[operation]; ok && !maps.EqualFunc(other, parameters, slices.Equal) {
				block(operation, "two capabilities hold different values for this fixed filter")
				continue
			}
			filters[operation] = parameters
		}
	}
	level := catalog.CapLevel(ref.Module, highest)
	if level != highest {
		plan.Caps = append(plan.Caps, GrantCap{ref, highest, level})
	}
	for _, operation := range slices.Sorted(maps.Keys(filters)) {
		op, known := catalog.ByID(operation)
		switch scope := op.Scope(); {
		case !known:
			block(operation, "the catalog does not have the route of this fixed filter")
		case scope.Module != ref.Module:
			block(operation, "the fixed filter belongs to another module")
		case !level.Includes(scope.Capability):
			block(operation, "the fixed filter needs a level that the module grant does not reach")
		default:
			plan.Filters = append(plan.Filters, GrantFilter{ref, operation, slices.Sorted(maps.Keys(filters[operation]))})
		}
	}
	for _, capability := range catalog.OfferedLevels(ref.Module) {
		if level.Includes(capability) && !held[capability] {
			plan.Gains = append(plan.Gains, GrantGain{ref, capability})
		}
	}
	return levelGrant{CredentialID: first.CredentialID, AccountID: first.AccountID, Module: first.Module, Level: level, Filters: filters}
}

// cutoverDigest binds an approval to the migration, to the rows before and
// after it and to the catalog that produced the second from the first.
func cutoverDigest(source []capabilityGrant, output []levelGrant, inputs map[string]moduleInputs) string {
	// Strings, slices and maps with string keys always marshal.
	raw, _ := json.Marshal(struct {
		Migration string                  `json:"migration"`
		Source    []capabilityGrant       `json:"source"`
		Output    []levelGrant            `json:"output"`
		Catalog   map[string]moduleInputs `json:"catalog"`
	}{grantCutoverMigration, source, output, inputs})
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}

func readCapabilityGrants(ctx context.Context, tx pgx.Tx) ([]capabilityGrant, error) {
	rows, err := tx.Query(ctx, `SELECT g.credential_id::text, c.name, g.account_id::text, a.slug, g.module, g.capability, g.fixed_filters::text
		FROM credential_module_grants g
		JOIN credentials c ON c.id = g.credential_id
		JOIN accounts a ON a.id = g.account_id`)
	if err != nil {
		return nil, fmt.Errorf("read grants: %w", err)
	}
	var result []capabilityGrant
	var row capabilityGrant
	if _, err := pgx.ForEachRow(rows, []any{&row.CredentialID, &row.credential, &row.AccountID, &row.account, &row.Module, &row.Capability, &row.Filters}, func() error {
		result = append(result, row)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read grants: %w", err)
	}
	return result, nil
}

// applyGrantCutover converts the grants inside the transaction of the cutover
// migration. It holds the old table locked from the read that it verifies to
// the commit. schema is the SQL of the migration.
func applyGrantCutover(ctx context.Context, tx pgx.Tx, schema, approval string) error {
	if _, err := tx.Exec(ctx, "LOCK TABLE credential_module_grants IN ACCESS EXCLUSIVE MODE"); err != nil {
		return fmt.Errorf("lock grants: %w", err)
	}
	rows, err := readCapabilityGrants(ctx, tx)
	if err != nil {
		return err
	}
	plan, output := planGrantCutover(rows, catalogInputs())
	switch {
	case len(plan.Blocked) > 0:
		return &GrantBlockedError{plan.Blocked}
	case approval == "" && plan.Rows > 0:
		return ErrGrantApprovalRequired
	case approval != "" && approval != plan.Digest:
		return ErrGrantApprovalStale
	}
	if _, err := tx.Exec(ctx, schema); err != nil {
		return err
	}
	for _, grant := range output {
		if _, err := tx.Exec(ctx,
			"INSERT INTO credential_module_grants (credential_id, account_id, module, level, fixed_filters) VALUES ($1, $2, $3, $4, $5)",
			grant.CredentialID, grant.AccountID, grant.Module, grant.Level, grant.Filters,
		); err != nil {
			return fmt.Errorf("convert grant of credential %s, module %q: %w", grant.CredentialID, grant.Module, err)
		}
	}
	return nil
}

// PreflightGrantCutover reports what the cutover would do to the grants of the
// database. It changes nothing and works while a Gateway runs.
func PreflightGrantCutover(ctx context.Context, pool *pgxpool.Pool) (GrantCutover, error) {
	var plan GrantCutover
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var migrated, grants, operations bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL,
			to_regclass('credential_module_grants') IS NOT NULL, to_regclass('credential_operations') IS NOT NULL`).Scan(&migrated, &grants, &operations); err != nil {
			return fmt.Errorf("inspect database: %w", err)
		}
		if migrated {
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)", grantCutoverMigration).Scan(&plan.Applied); err != nil {
				return fmt.Errorf("check migration %s: %w", grantCutoverMigration, err)
			}
		}
		if plan.Applied {
			return nil
		}
		if !grants && operations {
			return errors.New("storage: this database is older than module grants: start the new Gateway once, which stops at the grant cutover, then run the preflight again")
		}
		var rows []capabilityGrant
		if grants {
			var err error
			if rows, err = readCapabilityGrants(ctx, tx); err != nil {
				return err
			}
		}
		plan, _ = planGrantCutover(rows, catalogInputs())
		return nil
	})
	if err != nil {
		return GrantCutover{}, fmt.Errorf("grant preflight: %w", err)
	}
	return plan, nil
}
