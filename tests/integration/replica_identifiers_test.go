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
account accounts accrual action actions addition additional address allowed amount annotation
annotations archived at attachments balance bank billing birth brand brands carrier carriers cash
categories category channel channels check checked children city cnpj code communication company
complement contact contacts count country coverage cpf created credit crm current customer date
deleted delivery department deposit deposits description detail details discount document due
ecommerce email entries entry expense extension external father fee file financial fkey freight full
gateway group groups history id idx interest intermediaries intermediary invoice invoices is
isolation issue item items keep key legal limit list lists loaded logistics marital mark markers
method methods missed mobile mother movements municipality name nationality nbs neighborhood next
not notes null number observation olist order orders ordinal origin paid parent path payable
payables payer payment pending people person phone pkey position postal price product products
profession profile protect quantity raw read ready receipt receipts receivable receivables receiving
recent reconciled reference regime registration revenue revision rg sales same scan scans sector
seller sellers seq series service services sex shipping singleton site sku sped stage stages star
state statement statements status subject subjects synced table tag tags tax total trade transaction
type types unit updated url users value write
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
