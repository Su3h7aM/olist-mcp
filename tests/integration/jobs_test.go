//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/advisory"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type jobsDB struct {
	ctx      context.Context
	pool     *pgxpool.Pool
	queue    *jobs.Queue
	accounts [2]string
}

func newJobsDB(t *testing.T) *jobsDB {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	t.Cleanup(cancel)
	pool := openMigratedPool(t, ctx)
	db := &jobsDB{ctx: ctx, pool: pool, queue: jobs.NewQueue(pool)}
	for index, slug := range companies[:len(db.accounts)] {
		if err := pool.QueryRow(ctx, `INSERT INTO accounts (slug, name) VALUES ($1, $1) RETURNING id::text`, slug).Scan(&db.accounts[index]); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

const testJobKind = "test-job"

func (db *jobsDB) enqueue(t *testing.T, account int, key string) int64 {
	t.Helper()
	id, err := db.queue.Enqueue(db.ctx, jobs.Request{Kind: testJobKind, AccountID: db.accounts[account], IdempotencyKey: key})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type jobRow struct {
	state      string
	attempts   int
	checkpoint []byte
	nextRun    time.Time
	expiry     *time.Time
	lastError  string
}

func (db *jobsDB) row(t *testing.T, id int64) jobRow {
	t.Helper()
	var row jobRow
	err := db.pool.QueryRow(db.ctx, `SELECT state, attempts, checkpoint, next_run_at, lease_expires_at, last_error
		FROM jobs WHERE id=$1`, id).Scan(&row.state, &row.attempts, &row.checkpoint, &row.nextRun, &row.expiry, &row.lastError)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func awaitJobValue[Value any](t *testing.T, ctx context.Context, values <-chan Value) Value {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-ctx.Done():
		t.Fatal("timed out waiting for worker")
		return *new(Value)
	}
}

func testJobsConfig() jobs.Config {
	config := jobs.DefaultConfig()
	config.LeaseDuration = 450 * time.Millisecond
	config.PollInterval = 5 * time.Millisecond
	return config
}

type testWorker struct {
	stop   context.CancelFunc
	done   chan struct{}
	result error
}

func (db *jobsDB) start(t *testing.T, config jobs.Config, handler jobs.Handler) *testWorker {
	t.Helper()
	runner, err := jobs.NewRunner(db.queue, config, map[string]jobs.Handler{testJobKind: handler})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(db.ctx)
	worker := &testWorker{stop: stop, done: make(chan struct{})}
	go func() {
		defer close(worker.done)
		worker.result = runner.Run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		cleanup, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		awaitJobValue(t, cleanup, worker.done)
	})
	return worker
}

func (worker *testWorker) wait(t *testing.T, ctx context.Context) error {
	t.Helper()
	awaitJobValue(t, ctx, worker.done)
	return worker.result
}

func TestJobsRecoverAfterLostSession(t *testing.T) {
	db := newJobsDB(t)
	config := testJobsConfig()
	config.LeaseDuration = 900 * time.Millisecond
	id := db.enqueue(t, 0, "restart")
	type failureReport struct {
		job jobs.Job
		err error
	}
	failures := make(chan failureReport, 2)
	config.OnFailure = func(job jobs.Job, err error) { failures <- failureReport{job, err} }
	started := make(chan error, 1)
	first := db.start(t, config, func(ctx context.Context, work *jobs.Work) error {
		started <- work.Save(func(context.Context, jobs.Tx) (jobs.Progress, error) {
			return jobs.Progress{Checkpoint: json.RawMessage(`7`)}, nil
		})
		<-ctx.Done()
		return ctx.Err()
	})
	if err := awaitJobValue(t, db.ctx, started); err != nil {
		t.Fatal(err)
	}
	var terminated bool
	// The session of a lease holds the two-key advisory lock of its account.
	err := db.pool.QueryRow(db.ctx, `SELECT pg_terminate_backend(pid, 1000) FROM pg_locks
		WHERE locktype='advisory' AND granted AND objsubid=2 AND classid=$2::oid
		  AND objid=(hashtext($1)::bigint & 4294967295)::oid
		  AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`, db.accounts[0], advisory.JobAccount).Scan(&terminated)
	if err != nil || !terminated {
		t.Fatalf("terminate worker session: %v, %v", terminated, err)
	}
	if row := db.row(t, id); row.state != "running" || row.expiry == nil || string(row.checkpoint) != "7" {
		t.Fatalf("job did not retain its lease and checkpoint: %+v", row)
	}
	resumed := make(chan jobs.Job, 1)
	resumeCtx, stop := context.WithCancel(db.ctx)
	defer stop()
	runner, err := jobs.NewRunner(db.queue, config, map[string]jobs.Handler{testJobKind: func(_ context.Context, work *jobs.Work) error {
		resumed <- work.Job
		stop()
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- runner.Run(resumeCtx) }()
	if err := first.wait(t, db.ctx); err == nil {
		t.Fatal("lost session did not interrupt the worker")
	}
	reported := awaitJobValue(t, db.ctx, failures)
	if telemetry.StageOf(reported.err) == "release" {
		reported = awaitJobValue(t, db.ctx, failures)
	}
	if reported.job.ID != id || reported.job.Attempts != 0 || telemetry.StageOf(reported.err) != "heartbeat" || telemetry.CauseText(reported.err) == "" {
		t.Fatalf("lost session report: job %d, prior attempts %d, cause %s", reported.job.ID, reported.job.Attempts, telemetry.Describe(reported.err))
	}
	if job := awaitJobValue(t, db.ctx, resumed); job.ID != id || string(job.Checkpoint) != "7" || job.Attempts != 0 {
		t.Fatalf("wrong job or checkpoint after restart: %+v", job)
	}
	if err := awaitJobValue(t, db.ctx, finished); err != nil {
		t.Fatal(err)
	}
	if row := db.row(t, id); row.state != "done" {
		t.Fatalf("recovered job did not finish: %+v", row)
	}
}
