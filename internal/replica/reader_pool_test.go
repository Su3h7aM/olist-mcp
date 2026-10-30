package replica

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReaderPoolRejectsWrites(t *testing.T) {
	ctx := context.Background()
	pair := openAt(t, ctx, t.TempDir()+"/replica.db")
	errs := make(chan error, ReaderMaxOpenConns)
	var wg sync.WaitGroup
	for i := 0; i < ReaderMaxOpenConns; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := pair.Reader.ExecContext(ctx, "INSERT INTO accounts (id) VALUES (?)", "reader-write")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err == nil {
			t.Fatal("reader pool accepted a write")
		}
		if !strings.Contains(strings.ToLower(err.Error()), "readonly") {
			t.Fatalf("reader write error %q, want readonly", err)
		}
	}
}

func TestReaderSeesCommittedStateDuringWriterTransaction(t *testing.T) {
	ctx := context.Background()
	pair := openAt(t, ctx, t.TempDir()+"/replica.db")
	if _, err := pair.Writer.ExecContext(ctx, "INSERT INTO accounts (id) VALUES ('acc-a')"); err != nil {
		t.Fatal(err)
	}
	if _, err := pair.Writer.ExecContext(ctx, "INSERT INTO products (account_id, id, descricao) VALUES ('acc-a', 1, 'committed')"); err != nil {
		t.Fatal(err)
	}
	tx, err := pair.Writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.ExecContext(ctx, "INSERT INTO products (account_id, id, descricao) VALUES ('acc-a', 2, 'pending')"); err != nil {
		t.Fatal(err)
	}

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var descricao string
	if err := pair.Reader.QueryRowContext(readCtx, "SELECT descricao FROM products WHERE account_id = 'acc-a' AND id = 1").Scan(&descricao); err != nil {
		t.Fatal(err)
	}
	if descricao != "committed" {
		t.Fatalf("descricao = %q, want committed", descricao)
	}
	var n int
	if err := pair.Reader.QueryRowContext(readCtx, "SELECT COUNT(*) FROM products WHERE account_id = 'acc-a'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("reader saw %d products, want the committed row only", n)
	}
}
