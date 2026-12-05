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
access account accounting accounts accrual action actions addition additional address allowed alternate alternative
amount annotation annotations archived at attachments attributes authorization availability available average balance
bank br base billed billing birth brand brands canonical card carrier carriers cash categories category cbs cfop change
channel channels check checked checkout children city class clear cnpj code codes cofins collection collections color
commercial commission communication company complement completed completion condition conditions contact contacts control
cost costs count country coverage cpf created credit crm cst current customer date days debit declared
deferred deleted delivery department deposit deposits description destination detail details diameter discount
disregard display document due ecommerce email entries entry equipment exception exceptions expected expense extension
external extras father fcp fee fence file financial fkey form forms freight full gateway general global grid gross group groups
gtin has height history ibs icms id identification idx included info installments instrument insurance integrated invalidate
interest intermediaries intermediary internal introduction invoice invoices ipi is isolation issqn issue issued item
items keep key kit label legal length limit line linked list listed lists loaded location logistics logs made manufacturing
marital mark marker markers markup maximum membership memberships method methods minimum missed mobile model mother move movement movements
municipality name birthplace nbs ncm neighborhood net next not note notes null number object observation occurred
olist order orders ordinal origin other package packages packaging paid parent parts path payable payables payer
payment payments pending people percentage person phone picking piece pis pkey position postal preparation present
pt previous price problem product products profession profile promotional protect purchase purpose quantity quote
quoted quotes rate raw read ready receipt receipts receivable receivables receiving recent recipient record
reconciled recoverable reference refresh regime registration reserved responsible returned revenue revision rg route rows sale
sales same scan scans sector seller sellers separated seq serial series service services sex share shipment
shipments shipping signature simple singleton site sku slug sort source sped st stage stages star state statement
statements status stock subject subjects subtotal supplier suppliers synced table tag tags tax taxes technician template
templates term terms time to tombstone total track tracking trade transaction trigger triggers type types unit updated url user users
value variant variants volume volumes weight width window with write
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
