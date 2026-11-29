//go:build integration

package integration

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Review new words with the migration. Format alone also accepts names such
// as conta_receber. The list includes Gateway and database abbreviations.
var replicaWords = strings.Fields(`
account allowed amount at balance bank brand brands carrier carriers categories category channel
channels check checked code contact contacts coverage created current customer date deleted delivery
deposit deposits description detail details document due ecommerce email expense external fkey
freight full gateway group groups id idx intermediaries intermediary invoice invoices is isolation
issue item items keep key list lists loaded logistics markers method methods missed name not null
number observation olist order orders ordinal origin paid parent path payables payer payment pending
person phone pkey position price product products profile protect quantity raw read ready
receivables receiving reference revenue revision sales same scan scans seller sellers seq series
shipping sku status synced table tag tags tax
total transaction type types unit updated value write
accounts action actions additional address annotation annotations archived channel cnpj
communication company complement count country crm department description details extension
accrual attachments cash children entries entry external file history mark movements reconciled statement statements url
financial group legal limit mobile municipality nbs neighborhood next notes postal recent
regime registration rg sales service services singleton sped stage stages star state subject subjects trade users
`)

var replicaIdentifier = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

func TestReplicaIdentifiers(t *testing.T) {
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
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `
SELECT 'table', table_name FROM information_schema.tables WHERE table_schema = 'replica'
UNION ALL SELECT 'column of ' || table_name, column_name FROM information_schema.columns WHERE table_schema = 'replica'
UNION ALL SELECT 'index of ' || tablename, indexname FROM pg_indexes WHERE schemaname = 'replica'
UNION ALL SELECT 'constraint', conname FROM pg_constraint WHERE connamespace = 'replica'::regnamespace
UNION ALL SELECT 'sequence', sequencename FROM pg_sequences WHERE schemaname = 'replica'
UNION ALL SELECT 'routine', routine_name FROM information_schema.routines WHERE routine_schema = 'replica'
UNION ALL SELECT 'trigger', tgname FROM pg_trigger JOIN pg_class ON pg_class.oid = tgrelid
 WHERE relnamespace = 'replica'::regnamespace AND NOT tgisinternal
UNION ALL SELECT 'policy of ' || tablename, policyname FROM pg_policies WHERE schemaname = 'replica'
ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var kind, name string
		if err := rows.Scan(&kind, &name); err != nil {
			t.Fatal(err)
		}
		count++
		if !replicaIdentifier.MatchString(name) {
			t.Errorf("replica %s %q must be ASCII snake_case", kind, name)
			continue
		}
		for word := range strings.SplitSeq(name, "_") {
			if !slices.Contains(replicaWords, word) {
				t.Errorf("replica %s %q has an unreviewed word %q", kind, name, word)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no replica identifiers found")
	}
}
