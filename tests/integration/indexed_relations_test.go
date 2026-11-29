//go:build integration

package integration

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestIndexedRelations(t *testing.T) {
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

	const migration = "022_indexed_relations.sql"
	dir := filepath.Join("..", "..", "internal", "storage", "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= migration {
			break
		}
		sql, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", entry.Name(), err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, entry.Name()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, slug, name) VALUES ($1, 'first', 'First'), ($2, 'second', 'Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, relationFixture); err != nil {
		t.Fatal(err)
	}
	before := indexedRelationSnapshot(t, pool)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if after := indexedRelationSnapshot(t, pool); after != before {
		t.Fatalf("migration changed a heap file or fixture rows\nbefore %s\nafter  %s", before, after)
	}

	relations := replicaRelations(t, pool)
	if err := replica.CheckRelations(ctx, pool, relations); err != nil {
		t.Fatal(err)
	}
	t.Run("catalog failures", func(t *testing.T) { testRelationCheckFailures(t, pool) })
	t.Run("typed fields and plans", func(t *testing.T) { testRelationRead(t, pool) })
}

const relationFixture = `
INSERT INTO replica.contato (account_id, olist_id, nome, codigo, cpf_cnpj, detail_loaded, raw, revision)
SELECT accounts.id, n, 'Contact', 'C', '000', true,
 '{"situacao":"A","tipoPessoa":"F","email":"fixture@example.invalid","telefone":"555-0100"}', 1
FROM accounts CROSS JOIN generate_series(1, 4096) n;
INSERT INTO replica.produto (account_id, olist_id, nome, sku, detail_loaded, list_item, raw, revision)
SELECT accounts.id, n, 'Product', 'SKU', n <> 3,
 '{"precos":{"preco":3.50}}',
 CASE n WHEN 1 THEN '{"situacao":"A","precos":{"preco":123456789.0123456789},"marca":{"nome":"Brand"}}'::jsonb
        WHEN 2 THEN '{"precos":{"preco":"unknown"}}'::jsonb ELSE '{}'::jsonb END, 1
FROM accounts CROSS JOIN generate_series(1, 4096) n;
INSERT INTO replica.pedido (account_id, olist_id, contato_id, raw, revision)
SELECT account_id, olist_id, id, '{}', 1 FROM replica.contato;
INSERT INTO replica.pedido_item (account_id, pedido_id, produto_id, ordinal, raw, revision)
SELECT p.account_id, p.id, pr.id, 0, '{}', 1 FROM replica.pedido p
JOIN replica.produto pr USING (account_id, olist_id);
`

func indexedRelationSnapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var snapshot string
	err := pool.QueryRow(t.Context(), `SELECT jsonb_build_object(
 'heaps', (SELECT jsonb_object_agg(relname, pg_relation_filenode(oid)) FROM pg_class
           WHERE relnamespace = 'replica'::regnamespace AND relkind = 'r'),
 'contacts', (SELECT md5(string_agg((id, raw)::text, ',' ORDER BY id)) FROM replica.contato),
 'products', (SELECT md5(string_agg((id, raw, list_item)::text, ',' ORDER BY id)) FROM replica.produto),
 'orders', (SELECT md5(string_agg((id, contato_id, raw)::text, ',' ORDER BY id)) FROM replica.pedido),
 'items', (SELECT md5(string_agg((id, pedido_id, produto_id, raw)::text, ',' ORDER BY id)) FROM replica.pedido_item)
)::text`).Scan(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func replicaRelations(t *testing.T, pool *pgxpool.Pool) []replica.Relation {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
SELECT child.relname, a.attname, parent.relname
FROM pg_constraint fk
JOIN pg_class child ON child.oid = fk.conrelid
JOIN pg_class parent ON parent.oid = fk.confrelid
JOIN pg_attribute a ON a.attrelid = child.oid AND a.attnum = ANY(fk.conkey)
WHERE fk.contype = 'f' AND child.relnamespace = 'replica'::regnamespace AND parent.relnamespace = child.relnamespace
ORDER BY child.relname, a.attname`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var relations []replica.Relation
	for rows.Next() {
		var relation replica.Relation
		if err := rows.Scan(&relation.SourceTable, &relation.SourceColumn, &relation.TargetTable); err != nil {
			t.Fatal(err)
		}
		relation.TargetFields = map[string]string{"id": "bigint", "account_id": "uuid"}
		switch relation.TargetTable {
		case "contato":
			maps.Copy(relation.TargetFields, map[string]string{"nome": "text", "codigo": "text", "cpf_cnpj": "text", "situacao": "text", "tipo_pessoa": "text", "email": "text", "phone": "text"})
		case "produto":
			maps.Copy(relation.TargetFields, map[string]string{"nome": "text", "sku": "text", "situacao": "text", "preco": "numeric", "brand": "text"})
		case "pedido":
			relation.TargetFields["valor"] = "numeric"
		default:
			relation.TargetFields["nome"] = "text"
		}
		relations = append(relations, relation)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(relations) != 22 {
		t.Fatalf("replica foreign keys = %d, want 22", len(relations))
	}
	return relations
}

func testRelationCheckFailures(t *testing.T, pool *pgxpool.Pool) {
	ctx := t.Context()
	relation := replica.Relation{
		SourceTable: "pedido", SourceColumn: "contato_id", TargetTable: "contato",
		TargetFields: map[string]string{"phone": "text"},
	}
	for _, test := range []struct{ name, sql, want string }{
		{"foreign key", `ALTER TABLE replica.pedido DROP CONSTRAINT pedido_contato_id_fkey`, "missing enforced foreign key"},
		{"index key order", `DROP INDEX replica.pedido_account_id_contato_id_idx;
		 CREATE INDEX ON replica.pedido (contato_id, account_id)`, "missing index"},
		{"partial index", `DROP INDEX replica.pedido_account_id_contato_id_idx;
		 CREATE INDEX ON replica.pedido (account_id, contato_id) WHERE deleted_at IS NULL`, "missing index"},
		{"disabled trigger", `ALTER TABLE replica.pedido DISABLE TRIGGER same_account_contato_id`, "missing enabled same-account trigger"},
		{"trigger arguments", `CREATE OR REPLACE TRIGGER same_account_contato_id BEFORE INSERT OR UPDATE ON replica.pedido
		 FOR EACH ROW EXECUTE FUNCTION replica.check_same_account('vendedor_id', 'vendedor')`, "missing enabled same-account trigger"},
		{"target type", `ALTER TABLE replica.contato DROP COLUMN phone, ADD COLUMN phone bigint`, "missing or incorrect typed target columns [phone]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, test.sql); err != nil {
				t.Fatal(err)
			}
			if err := replica.CheckRelations(ctx, tx, []replica.Relation{relation}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("check = %v, want %q", err, test.want)
			}
		})
	}
}

func testRelationRead(t *testing.T, pool *pgxpool.Pool) {
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `ANALYZE replica.contato, replica.produto, replica.pedido, replica.pedido_item`); err != nil {
		t.Fatal(err)
	}
	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var fields string
	err = tx.QueryRow(ctx, `SELECT jsonb_build_object(
 'contact', (SELECT jsonb_build_array(nome, codigo, cpf_cnpj, situacao, tipo_pessoa, email, phone) FROM replica.contato WHERE olist_id = 1),
 'products', (SELECT jsonb_agg(jsonb_build_array(nome, sku, situacao, preco, brand) ORDER BY olist_id) FROM replica.produto WHERE olist_id <= 3)
)::text`).Scan(&fields)
	const want = `{"contact": ["Contact", "C", "000", "A", "F", "fixture@example.invalid", "555-0100"], "products": [["Product", "SKU", "A", 123456789.0123456789, "Brand"], ["Product", "SKU", null, null, null], ["Product", "SKU", null, 3.50, null]]}`
	if err != nil || fields != want {
		t.Fatalf("typed fields = %s, want %s: %v", fields, want, err)
	}

	for _, test := range []struct{ query, table, key string }{
		{`SELECT p.id FROM replica.contato c JOIN replica.pedido p
		  ON p.account_id = c.account_id AND p.contato_id = c.id WHERE c.account_id = $1 AND c.olist_id = 1`, "pedido", "contato_id"},
		{`SELECT i.id FROM replica.produto pr JOIN replica.pedido_item i
		  ON i.account_id = pr.account_id AND i.produto_id = pr.id WHERE pr.account_id = $1 AND pr.olist_id = 1`, "pedido_item", "produto_id"},
	} {
		var raw []byte
		if err := tx.QueryRow(ctx, `EXPLAIN (ANALYZE, FORMAT JSON) `+test.query, firstReplicaAccount).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var explain []struct{ Plan relationPlan }
		if err := json.Unmarshal(raw, &explain); err != nil || len(explain) != 1 {
			t.Fatalf("decode plan %s: %v", raw, err)
		}
		plan := explain[0].Plan
		if plan.ActualRows != 1 || !plan.usesRelationIndex(test.table, test.key) {
			t.Fatalf("expected one row and an index scan on %s (%s): %s", test.table, test.key, raw)
		}
		t.Logf("%s: index scan on (account_id, %s), one row", test.table, test.key)
	}
}

type relationPlan struct {
	NodeType   string  `json:"Node Type"`
	Table      string  `json:"Relation Name"`
	IndexCond  string  `json:"Index Cond"`
	ActualRows float64 `json:"Actual Rows"`
	Plans      []relationPlan
}

func (p relationPlan) usesRelationIndex(table, key string) bool {
	if p.Table == table && (p.NodeType == "Index Scan" || p.NodeType == "Index Only Scan") {
		return strings.Contains(p.IndexCond, "account_id =") && strings.Contains(p.IndexCond, key+" =")
	}
	for _, child := range p.Plans {
		if child.usesRelationIndex(table, key) {
			return true
		}
	}
	return false
}
