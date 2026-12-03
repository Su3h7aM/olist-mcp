//go:build integration

package integration

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// cutoverMigration is the migration that replaces one row per capability with
// one level per module.
const cutoverMigration = "060_hierarchical_module_grants.sql"

func migrationDirectory() string {
	return filepath.Join("..", "..", "internal", "storage", "migrations")
}

func migrationNames(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(migrationDirectory(), "*.sql"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("migrations = %v, %v", paths, err)
	}
	for i, path := range paths {
		paths[i] = filepath.Base(path)
	}
	return paths
}

func createMigrationTable(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		t.Fatal(err)
	}
}

// applyMigration applies one migration as an earlier release did.
func applyMigration(t *testing.T, pool *pgxpool.Pool, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(migrationDirectory(), name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), string(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO schema_migrations (name) VALUES ($1)", name); err != nil {
		t.Fatal(err)
	}
}

type grantGain struct {
	credential, account string
	catalog.Scope
}

// approveGrantCutover runs the preflight, approves it and migrates twice, as an
// operator and a restart do. It returns the access that the preflight said the
// credentials gain.
func approveGrantCutover(t *testing.T, pool *pgxpool.Pool) map[grantGain]bool {
	t.Helper()
	plan, err := storage.PreflightGrantCutover(t.Context(), pool)
	if err != nil || len(plan.Blocked) != 0 || plan.Digest == "" {
		t.Fatalf("preflight = %+v, %v", plan, err)
	}
	for range 2 {
		if err := storage.Migrate(t.Context(), pool, storage.ApproveGrantCutover(plan.Digest)); err != nil {
			t.Fatal(err)
		}
	}
	gains := make(map[grantGain]bool, len(plan.Gains))
	for _, gain := range plan.Gains {
		gains[grantGain{gain.CredentialID, gain.Account, catalog.Scope{Module: gain.Module, Capability: gain.Capability}}] = true
	}
	return gains
}

// migrationLoss is one entry of the notices that the migration to module grants
// wrote and that the cutover archived.
type migrationLoss struct{ Account, Operation string }

// archivedLosses reads the migration notices that the cutover archived.
func archivedLosses(t *testing.T, pool *pgxpool.Pool, credential string) []migrationLoss {
	t.Helper()
	var losses []migrationLoss
	if err := pool.QueryRow(t.Context(), "SELECT grant_migration_loss_archive FROM credentials WHERE id = $1", credential).Scan(&losses); err != nil {
		t.Fatal(err)
	}
	return losses
}

// oldDatabase is a database of the release before the cutover, with one account
// and one credential.
type oldDatabase struct {
	t          *testing.T
	pool       *pgxpool.Pool
	credential string
}

func newOldDatabase(t *testing.T) oldDatabase {
	t.Helper()
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	pool, err := pgxpool.New(t.Context(), createDatabase(t, t.Context(), dsn))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	createMigrationTable(t, pool)
	for _, name := range migrationNames(t) {
		if name < cutoverMigration {
			applyMigration(t, pool, name)
		}
	}
	d := oldDatabase{t: t, pool: pool}
	d.exec("INSERT INTO accounts (slug, name) VALUES ('a', 'Account A')")
	if err := pool.QueryRow(t.Context(), `INSERT INTO credentials (name, token_prefix, token_hash, grant_migration_losses)
		VALUES ('fictional', 'fixture', sha256('fictional'), '[{"account":"a","operation":"ListarPedidosAction","module":"orders","capability":"read","reason":"incomplete_scope"}]')
		RETURNING id::text`).Scan(&d.credential); err != nil {
		t.Fatal(err)
	}
	d.exec("INSERT INTO credential_accounts (credential_id, account_id) SELECT $1, id FROM accounts", d.credential)
	return d
}

func (d oldDatabase) exec(query string, args ...any) {
	d.t.Helper()
	if _, err := d.pool.Exec(d.t.Context(), query, args...); err != nil {
		d.t.Fatal(err)
	}
}

func (d oldDatabase) grant(module string, capability catalog.Capability, filters string) {
	d.t.Helper()
	d.exec(`INSERT INTO credential_module_grants (credential_id, account_id, module, capability, fixed_filters)
		SELECT $1, id, $2, $3, $4::jsonb FROM accounts`, d.credential, module, capability, filters)
}

// state is everything that the cutover can change, so that a refused cutover
// can be shown to change nothing.
func (d oldDatabase) state() []string {
	d.t.Helper()
	rows, err := d.pool.Query(d.t.Context(), `
		SELECT to_jsonb(g)::text FROM credential_module_grants g
		UNION ALL SELECT to_jsonb(c)::text FROM credentials c
		UNION ALL SELECT name FROM schema_migrations
		ORDER BY 1`)
	if err != nil {
		d.t.Fatal(err)
	}
	state, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		d.t.Fatal(err)
	}
	return state
}

// refused runs a cutover that must fail and change nothing.
func (d oldDatabase) refused(approval string) error {
	d.t.Helper()
	before := d.state()
	err := storage.Migrate(d.t.Context(), d.pool, storage.ApproveGrantCutover(approval))
	if err == nil {
		d.t.Fatal("the cutover ran")
	}
	if after := d.state(); !slices.Equal(after, before) {
		d.t.Fatalf("a refused cutover changed the database:\n%v\n%v", before, after)
	}
	return err
}

func (d oldDatabase) preflight() storage.GrantCutover {
	d.t.Helper()
	before := d.state()
	plan, err := storage.PreflightGrantCutover(d.t.Context(), d.pool)
	if err != nil {
		d.t.Fatal(err)
	}
	if !slices.Equal(d.state(), before) {
		d.t.Fatal("the preflight changed the database")
	}
	return plan
}

func (d oldDatabase) grants() []storage.ModuleGrant {
	d.t.Helper()
	credential, err := storage.New(d.pool, nil).GetCredential(d.t.Context(), d.credential)
	if err != nil {
		d.t.Fatal(err)
	}
	return credential.Grants
}

const (
	oldReadFilter  = `{"ListarContasReceberAction": {"situacao": ["fictional-open"]}}`
	oldWriteFilter = `{"CriarContaReceberAction": {"origem": ["fictional-origin"]}}`
)

func TestGrantCutoverConvertsApprovedGrants(t *testing.T) {
	d := newOldDatabase(t)
	// Disjoint filters of two capabilities merge; a write alone gains read.
	d.grant("receivables", catalog.Read, oldReadFilter)
	d.grant("receivables", catalog.InsertEdit, oldWriteFilter)
	d.grant("orders", catalog.InsertEdit, "{}")

	if err := d.refused(""); !errors.Is(err, storage.ErrGrantApprovalRequired) {
		t.Fatalf("without approval = %v", err)
	}
	approved := d.preflight()
	wantGain := storage.GrantGain{GrantRef: storage.GrantRef{CredentialID: d.credential, Credential: "fictional", Account: "a", Module: "orders"}, Capability: catalog.Read}
	if !slices.Equal(approved.Gains, []storage.GrantGain{wantGain}) {
		t.Fatalf("gains = %+v", approved.Gains)
	}

	// A grant that changes after the review makes the approval stale.
	d.grant("products", catalog.Read, "{}")
	if err := d.refused(approved.Digest); !errors.Is(err, storage.ErrGrantApprovalStale) {
		t.Fatalf("stale approval = %v", err)
	}
	approveGrantCutover(t, d.pool)

	want := []storage.ModuleGrant{
		{AccountSlug: "a", Module: "orders", Level: catalog.InsertEdit},
		{AccountSlug: "a", Module: "products", Level: catalog.Read},
		{AccountSlug: "a", Module: "receivables", Level: catalog.InsertEdit, FixedFilters: map[string]map[string][]string{
			"ListarContasReceberAction": {"situacao": {"fictional-open"}},
			"CriarContaReceberAction":   {"origem": {"fictional-origin"}},
		}},
	}
	got := d.grants()
	for i := range got {
		if len(got[i].FixedFilters) == 0 {
			got[i].FixedFilters = nil
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("grants = %+v, want %+v", got, want)
	}
	if losses := archivedLosses(t, d.pool, d.credential); len(losses) != 1 || losses[0].Operation != "ListarPedidosAction" {
		t.Fatalf("archived losses = %+v", losses)
	}
	// A restart needs no approval, also with an old one still set.
	for _, approval := range []string{"", approved.Digest} {
		if err := storage.Migrate(t.Context(), d.pool, storage.ApproveGrantCutover(approval)); err != nil {
			t.Fatal(err)
		}
	}
	if plan, err := storage.PreflightGrantCutover(t.Context(), d.pool); err != nil || !plan.Applied {
		t.Fatalf("preflight after the cutover = %+v, %v", plan, err)
	}
}

func TestGrantCutoverRefusesGrantsThatOneLevelCannotKeep(t *testing.T) {
	for name, tc := range map[string]struct {
		capability catalog.Capability
		filters    string
	}{
		"competing values": {catalog.InsertEdit, `{"ListarContasReceberAction": {"situacao": ["fictional-paid"]}}`},
		"another module":   {catalog.InsertEdit, `{"ListarPedidosAction": {"situacao": ["fictional-state"]}}`},
		"above the level":  {catalog.Read, oldWriteFilter},
	} {
		t.Run(name, func(t *testing.T) {
			d := newOldDatabase(t)
			// A valid grant stays unconverted too.
			d.grant("orders", catalog.Read, "{}")
			if tc.capability == catalog.Read {
				d.grant("receivables", catalog.Read, tc.filters)
			} else {
				d.grant("receivables", catalog.Read, oldReadFilter)
				d.grant("receivables", tc.capability, tc.filters)
			}
			plan := d.preflight()
			if len(plan.Blocked) != 1 || plan.Digest != "" {
				t.Fatalf("preflight = %+v", plan)
			}
			for _, approval := range []string{"", "any"} {
				var blocked *storage.GrantBlockedError
				if err := d.refused(approval); !errors.As(err, &blocked) {
					t.Fatalf("cutover = %v", err)
				}
			}
		})
	}
}

func TestGrantCutoverRunsOnceForConcurrentStarts(t *testing.T) {
	d := newOldDatabase(t)
	d.grant("orders", catalog.Read, "{}")
	d.grant("orders", catalog.InsertEdit, "{}")
	approval := d.preflight().Digest
	var group sync.WaitGroup
	failures := make([]error, 4)
	for i := range failures {
		group.Go(func() {
			failures[i] = storage.Migrate(t.Context(), d.pool, storage.ApproveGrantCutover(approval))
		})
	}
	group.Wait()
	if err := errors.Join(failures...); err != nil {
		t.Fatal(err)
	}
	if got := d.grants(); len(got) != 1 || got[0].Level != catalog.InsertEdit {
		t.Fatalf("grants = %+v", got)
	}
}

// A database without grants, new or old, starts without an approval.
func TestGrantCutoverNeedsNoApprovalWithoutGrants(t *testing.T) {
	d := newOldDatabase(t)
	if plan := d.preflight(); plan.Rows != 0 {
		t.Fatalf("preflight = %+v", plan)
	}
	if err := storage.Migrate(t.Context(), d.pool); err != nil {
		t.Fatal(err)
	}
	if losses := archivedLosses(t, d.pool, d.credential); len(losses) != 1 {
		t.Fatalf("archived losses = %+v", losses)
	}
}
