package testdb

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Database owns a private database in a run.
type Database struct {
	run  *Run
	name string
}

// New creates an empty database. The caller must close it before the run.
func (run *Run) New(ctx context.Context) (*Database, error) {
	name, err := run.create(ctx, "")
	if err != nil {
		return nil, err
	}
	return &Database{run: run, name: name}, nil
}

func (db *Database) DSN() string { return db.run.dsn(db.name) }

func (db *Database) Close() error { return drop(db.run.admin, db.name) }

// Clone returns the DSN of a copy that is private to the test. The source
// database must have no open connections and must outlive the test.
func (db *Database) Clone(t *testing.T, ctx context.Context) string {
	t.Helper()
	name, err := db.run.create(ctx, db.name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(db.run.admin, name); err != nil {
			t.Error(err)
		}
	})
	return db.run.dsn(name)
}

// Create returns the DSN of an empty database that is private to the test.
func Create(t *testing.T, ctx context.Context, dsn string) string {
	t.Helper()
	run, err := Start(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := run.Close(); err != nil {
			t.Error(err)
		}
	})
	return run.Create(t, ctx)
}

// Create returns the DSN of an empty database in the worker's run.
func (run *Run) Create(t *testing.T, ctx context.Context) string {
	t.Helper()
	db, err := run.New(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db.DSN()
}

func (run *Run) create(ctx context.Context, template string) (string, error) {
	name := run.name + "_" + randomID()
	sql := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if template != "" {
		sql += " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	}
	_, err := run.admin.Exec(ctx, sql)
	return name, err
}

func drop(admin *pgxpool.Pool, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	return err
}

func (run *Run) dsn(name string) string {
	databaseURL := run.url
	databaseURL.Path = "/" + name
	databaseURL.RawPath = ""
	return databaseURL.String()
}
