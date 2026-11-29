//go:build integration

package integration

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestCredentialGrantsMigrationDoesNotWidenAccess(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, createDatabase(t, ctx, dsn))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		t.Fatal(err)
	}
	apply := func(name string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "internal", "storage", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(data)); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1)", name); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"001_initial.sql", "002_account_identity.sql", "003_credentials_access_log.sql", "004_dashboard.sql"} {
		apply(name)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO accounts (slug, name) VALUES ('a', 'Account A'), ('b', 'Account B')"); err != nil {
		t.Fatal(err)
	}
	create := func(name, accounts string) string {
		t.Helper()
		hash := policy.HashToken("fixture-" + name)
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO credentials (name, token_prefix, token_hash)
			VALUES ($1, 'fixture', $2) RETURNING id::text`, name, hash[:]).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for _, account := range accounts {
			if _, err := pool.Exec(ctx, "INSERT INTO credential_accounts (credential_id, account_id) SELECT $1, id FROM accounts WHERE slug = $2", id, string(account)); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	const list = "ListarContasReceberAction"
	const detail = "ObterNotaFiscalAction"
	const filtered = `{"situacao":["atrasadas"],"marcadores":["one","two"]}`
	for name, accounts := range map[string]string{"early-assigned": "ab", "unassigned": ""} {
		id := create(name, accounts)
		if _, err := pool.Exec(ctx, "INSERT INTO admin_audit (action, target) VALUES ('credential.create', $1)", id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO credential_operations (credential_id, operation_id, method, fixed_filters)
			VALUES ($1, $2, 'GET', $3)`, id, list, filtered); err != nil {
			t.Fatal(err)
		}
	}
	apply("005_credential_operation_accounts.sql")

	// Compare every post-migration authorization with its effective legacy
	// authorization on that account. Use the full catalog as well as grants
	// with missing members or an invalid method or filter.
	type legacyGrant struct {
		method  string
		filters map[string][]string
	}
	type fixture struct {
		id       string
		legacy   map[string]map[string]legacyGrant
		complete bool
	}
	fixtures := map[string]fixture{}
	seed := func(f fixture, account string, op catalog.Operation, method, filters string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO credential_operations (credential_id, account_id, operation_id, method, fixed_filters)
			VALUES ($1, (SELECT id FROM accounts WHERE slug = $2), $3, $4, $5)`, f.id, account, op.ID, method, filters); err != nil {
			t.Fatal(err)
		}
		var parsed map[string][]string
		if err := json.Unmarshal([]byte(filters), &parsed); err == nil && account != "" {
			f.legacy[account][op.ID] = legacyGrant{method, parsed}
		}
	}
	for _, name := range []string{"complete", "partial", "wrong-method", "invalid-filter-shape", "document-only", "bad-invoice-filter"} {
		f := fixture{id: create(name, "ab"), complete: name == "complete", legacy: map[string]map[string]legacyGrant{"a": {}, "b": {}}}
		fixtures[name] = f
		for _, op := range catalog.Operations() {
			method, filters := op.Method, "{}"
			if op.ID == list {
				filters = filtered
			}
			if name == "document-only" {
				if op.ID == catalog.InvoiceDocument {
					seed(f, "a", op, method, `{"format":["pdf"]}`)
				}
				continue
			}
			if op.ID == catalog.InvoiceDocument {
				// The route was granted through the invoice detail and ignored
				// any stale direct grant. Seed the direct grant on b only.
				seed(f, "b", op, method, `{"format":["pdf"]}`)
				continue
			}
			if name == "partial" && op.ID == "ObterMarcadoresContaReceberAction" {
				continue
			}
			if name == "wrong-method" && op.ID == list {
				method = "POST"
			}
			if name == "bad-invoice-filter" && op.ID == detail {
				filters = `{"gone":["x"]}`
			}
			seed(f, "a", op, method, filters)
			if name == "complete" {
				// Preserve a different filter on the same operation on b.
				if op.ID == list {
					filters = `{"situacao":["pago"]}`
				}
				seed(f, "b", op, method, filters)
			}
		}
		if name == "invalid-filter-shape" {
			op, _ := catalog.ByID(list)
			seed(f, "", op, "GET", `{"situacao":42}`)
		}
	}

	for range 2 {
		if err := storage.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	store := storage.New(pool, nil)
	for name, f := range fixtures {
		t.Run(name, func(t *testing.T) {
			stored, err := store.GetCredential(ctx, f.id)
			if err != nil {
				t.Fatal(err)
			}
			credential := &policy.Credential{ID: f.id, Accounts: map[string]map[catalog.Scope]policy.Grant{"a": {}, "b": {}}}
			for _, grant := range stored.Grants {
				credential.Accounts[grant.AccountSlug][grant.Scope] = grant.FixedFilters
			}
			for account, old := range f.legacy {
				for _, op := range catalog.Operations() {
					oldID := op.ID
					if op.ID == catalog.InvoiceDocument {
						oldID = detail
					}
					legacy, found := old[oldID]
					legacyAllowed := name != "invalid-filter-shape" && found && legacy.method == op.Method && policy.ValidateParameters(op, legacy.filters) == nil
					if op.ID == catalog.InvoiceDocument && len(legacy.filters) > 0 {
						legacyAllowed = false
					}
					decision, err := policy.Authorize(credential, policy.Request{OperationID: op.ID, Accounts: []string{account}})
					if err == nil && (!legacyAllowed || !maps.EqualFunc(decision[0].FixedFilters, legacy.filters, slices.Equal)) {
						t.Errorf("%s on %s widened access or changed filters: %v", op.ID, account, decision)
					}
					if err != nil && (f.complete || legacyAllowed && !slices.ContainsFunc(stored.MigrationLosses, func(loss storage.GrantMigrationLoss) bool {
						return loss.Account == account && loss.Operation == op.ID
					})) {
						t.Errorf("%s on %s lost access without a report: %v", op.ID, account, err)
					}
				}
			}
			if f.complete && len(stored.MigrationLosses) != 0 {
				t.Fatalf("complete grants lost access: %+v", stored.MigrationLosses)
			}
		})
	}
	for name, accounts := range map[string][]string{"early-assigned": {"a", "b"}, "unassigned": {""}} {
		stored, err := store.CredentialByTokenHash(ctx, policy.HashToken("fixture-"+name))
		if err != nil || len(stored.Grants) != 0 {
			t.Fatalf("%s acquired a grant: %+v %v", name, stored.Grants, err)
		}
		details, err := store.GetCredential(ctx, stored.ID)
		if err != nil || len(details.MigrationLosses) != len(accounts) {
			t.Fatalf("%s migration report = %v %v", name, details.MigrationLosses, err)
		}
		for i, account := range accounts {
			if loss := details.MigrationLosses[i]; loss.Account != account || loss.Operation != list {
				t.Errorf("%s lost grant = %+v", name, loss)
			}
		}
	}
	var oldAuditRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE action = 'credential.create' AND fixed_filters_changed IS NULL`).Scan(&oldAuditRows); err != nil || oldAuditRows != 2 {
		t.Fatalf("old audit rows = %d, want 2: %v", oldAuditRows, err)
	}
	var oldTable bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('credential_operations') IS NOT NULL`).Scan(&oldTable); err != nil || oldTable {
		t.Fatalf("legacy grant table still present: %v %v", oldTable, err)
	}
}
