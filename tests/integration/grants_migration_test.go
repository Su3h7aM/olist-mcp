//go:build integration

package integration

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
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
	createMigrationTable(t, pool)
	apply := func(name string) {
		t.Helper()
		applyMigration(t, pool, name)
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

	// Start with the grants that the previous release would have stored.
	for _, name := range migrationNames(t) {
		if name > "005_credential_operation_accounts.sql" && name <= "025_credential_module_grants.sql" {
			apply(name)
		}
	}
	// The reassignment must not give an insert-only credential a delete route
	// or remove a restriction from a route that it could not use.
	insertOnly := create("insert-only", "ab")
	for _, op := range catalog.Operations() {
		scope := op.Scope()
		if op.Method != "DELETE" || scope.Capability != catalog.InsertEdit {
			continue
		}
		if _, err := pool.Exec(ctx, `INSERT INTO credential_module_grants (credential_id, account_id, module, capability, fixed_filters)
			SELECT $1::uuid, id, $2, 'insert_edit', '{}'::jsonb FROM accounts WHERE slug IN ('a', 'b')
			UNION ALL
			SELECT $1::uuid, id, $2, 'delete', jsonb_build_object($3::text, '{"gone":["x"]}'::jsonb) FROM accounts WHERE slug = 'b'`, insertOnly, scope.Module, op.ID); err != nil {
			t.Fatal(err)
		}
	}

	type storedGrant struct {
		credential, account string
		catalog.Scope
	}
	snapshot := func() map[storedGrant]string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT credential_id::text, account_id::text, module, capability, fixed_filters::text
			FROM credential_module_grants`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		result := map[storedGrant]string{}
		for rows.Next() {
			var key storedGrant
			var filters string
			if err := rows.Scan(&key.credential, &key.account, &key.Module, &key.Capability, &filters); err != nil {
				t.Fatal(err)
			}
			result[key] = filters
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return result
	}
	wantGrants := snapshot()
	before := len(wantGrants)
	maps.DeleteFunc(wantGrants, func(key storedGrant, _ string) bool { return !key.Scope.Supported() || key.credential == insertOnly })
	if len(wantGrants) == 0 || len(wantGrants) == before {
		t.Fatal("fixture needs supported and unsupported grants")
	}

	// The migrations stop before the cutover to module levels, which waits for
	// an approval.
	if err := storage.Migrate(ctx, pool); !errors.Is(err, storage.ErrGrantApprovalRequired) {
		t.Fatalf("migration without approval = %v", err)
	}
	if got := snapshot(); !maps.Equal(got, wantGrants) {
		t.Error("module capability cleanup must only remove unsupported grants and preserve all other rows and filters")
	}
	gains := approveGrantCutover(t, pool)
	store := storage.New(pool, nil)
	for name, f := range fixtures {
		t.Run(name, func(t *testing.T) {
			stored, err := store.GetCredential(ctx, f.id)
			if err != nil {
				t.Fatal(err)
			}
			losses := archivedLosses(t, pool, f.id)
			credential := &policy.Credential{ID: f.id, Accounts: map[string]map[string]policy.ModuleGrant{"a": {}, "b": {}}}
			for _, grant := range stored.Grants {
				credential.Accounts[grant.AccountSlug][grant.Module] = policy.ModuleGrant{Level: grant.Level, Filters: grant.FixedFilters}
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
					// The cutover widens access only as its preflight said: a gained
					// capability has no stored filter, also when an earlier release
					// held and then dropped a filtered grant of it.
					approved := gains[grantGain{f.id, account, op.Scope()}]
					if err == nil && !approved && (!legacyAllowed || !maps.EqualFunc(decision[0].FixedFilters, legacy.filters, slices.Equal)) {
						t.Errorf("%s on %s widened access or changed filters: %v", op.ID, account, decision)
					}
					if err != nil && (f.complete || legacyAllowed && !slices.ContainsFunc(losses, func(loss migrationLoss) bool {
						return loss.Account == account && loss.Operation == op.ID
					})) {
						t.Errorf("%s on %s lost access without a report: %v", op.ID, account, err)
					}
				}
			}
			if f.complete && len(losses) != 0 {
				t.Fatalf("complete grants lost access: %+v", losses)
			}
		})
	}
	for name, accounts := range map[string][]string{"early-assigned": {"a", "b"}, "unassigned": {""}} {
		stored, err := store.CredentialByTokenHash(ctx, policy.HashToken("fixture-"+name))
		if err != nil || len(stored.Grants) != 0 {
			t.Fatalf("%s acquired a grant: %+v %v", name, stored.Grants, err)
		}
		losses := archivedLosses(t, pool, stored.ID)
		if len(losses) != len(accounts) {
			t.Fatalf("%s migration report = %v", name, losses)
		}
		for i, account := range accounts {
			if loss := losses[i]; loss.Account != account || loss.Operation != list {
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
