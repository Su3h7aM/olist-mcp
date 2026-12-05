//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func (db *jobsDB) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := db.pool.Exec(db.ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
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

func (db *jobsDB) waitRow(t *testing.T, id int64, matches func(jobRow) bool) jobRow {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		row := db.row(t, id)
		if matches(row) {
			return row
		}
		select {
		case <-db.ctx.Done():
			t.Fatalf("job %d stayed in state %q after %d failures", id, row.state, row.attempts)
		case <-ticker.C:
		}
	}
}

func (db *jobsDB) waitState(t *testing.T, id int64, state string) jobRow {
	t.Helper()
	return db.waitRow(t, id, func(row jobRow) bool { return row.state == state })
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

// shutdownMargin covers scheduling delay after the drain and release budgets end.
const shutdownMargin = 2 * time.Second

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

func TestJobsEnqueueIsIdempotent(t *testing.T) {
	db := newJobsDB(t)
	type reply struct {
		id  int64
		err error
	}
	request := jobs.Request{Kind: testJobKind, AccountID: db.accounts[0], IdempotencyKey: "same", Payload: json.RawMessage(`"original"`), NextRun: time.Now().Add(time.Hour).Truncate(time.Microsecond)}
	responses := make(chan reply, 8)
	for range cap(responses) {
		go func() {
			id, err := db.queue.Enqueue(db.ctx, request)
			responses <- reply{id, err}
		}()
	}
	var firstID int64
	for range cap(responses) {
		response := awaitJobValue(t, db.ctx, responses)
		if response.err != nil || response.id == 0 || (firstID != 0 && response.id != firstID) {
			t.Fatalf("duplicate enqueue returned id %d, error %v, previous id %d", response.id, response.err, firstID)
		}
		firstID = response.id
	}
	if id := db.enqueue(t, 0, "same"); id != firstID {
		t.Fatalf("duplicate enqueue returned id %d, want %d", id, firstID)
	}
	var payload string
	if err := db.pool.QueryRow(db.ctx, `SELECT payload::text FROM jobs WHERE id=$1`, firstID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if row := db.row(t, firstID); !row.nextRun.Equal(request.NextRun) || payload != string(request.Payload) {
		t.Fatal("duplicate enqueue changed payload or schedule")
	}
	if id := db.enqueue(t, 1, "same"); id == firstID {
		t.Fatal("different accounts shared an idempotency key")
	}
	request.Kind = "other-kind"
	if id, err := db.queue.Enqueue(db.ctx, request); err != nil || id == firstID {
		t.Fatalf("different kinds shared an idempotency key: id %d, error %v", id, err)
	}
}

func TestJobsLeaseHeartbeatAndExclusiveExecution(t *testing.T) {
	db := newJobsDB(t)
	config := testJobsConfig()
	// A heartbeat that a loaded host delays for one period cancels the handler.
	config.LeaseDuration = 3 * time.Second
	failures := make(chan error, 8)
	config.OnFailure = func(_ jobs.Job, err error) {
		select {
		case failures <- err:
		default:
		}
	}
	id := db.enqueue(t, 0, "held")
	started := make(chan struct{}, 1)
	finish := make(chan struct{}, 1)
	defer func() { close(finish) }()
	first := db.start(t, config, func(ctx context.Context, work *jobs.Work) error {
		started <- struct{}{}
		select {
		case <-finish:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	awaitJobValue(t, db.ctx, started)
	initial := db.waitState(t, id, "running")
	db.waitRow(t, id, func(row jobRow) bool { return row.expiry != nil && row.expiry.After(*initial.expiry) })
	// The older job of the held account waits. The job of the other account runs.
	sibling := db.enqueue(t, 0, "sibling")
	other := db.enqueue(t, 1, "other")
	seen := make(chan int64, 2)
	second := db.start(t, config, func(_ context.Context, work *jobs.Work) error {
		seen <- work.ID
		return nil
	})
	if got := awaitJobValue(t, db.ctx, seen); got != other {
		t.Fatalf("other worker ran job %d, want %d", got, other)
	}
	db.waitState(t, other, "done")
	select {
	case got := <-seen:
		t.Fatalf("second worker ran job %d while its account had a lease", got)
	case <-time.After(20 * config.PollInterval):
	}
	if row := db.row(t, sibling); row.state != "pending" {
		t.Fatalf("job of the held account changed: %+v", row)
	}
	second.stop()
	if err := second.wait(t, db.ctx); err != nil {
		t.Fatal(err)
	}
	first.stop()
	select {
	case <-first.done:
		reported := "none"
		select {
		case err := <-failures:
			reported = telemetry.Describe(err)
		default:
		}
		t.Fatalf("shutdown did not wait for the handler: worker error %v, first report %s", first.result, reported)
	case <-time.After(config.PollInterval):
	}
	finish <- struct{}{}
	if err := first.wait(t, db.ctx); err != nil {
		t.Fatal(err)
	}
	db.waitState(t, id, "done")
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
		started <- work.Save(jobs.Progress{Checkpoint: json.RawMessage(`7`)}, nil)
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
	db.start(t, config, func(_ context.Context, work *jobs.Work) error {
		resumed <- work.Job
		return nil
	})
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
	db.waitState(t, id, "done")
}

func TestJobsCheckpointRollbackAndRetryLimit(t *testing.T) {
	db := newJobsDB(t)
	db.exec(t, `CREATE TABLE job_test_data (value integer PRIMARY KEY)`)
	id := db.enqueue(t, 0, "checkpoint")
	dead := db.enqueue(t, 0, "dead")
	config := testJobsConfig()
	config.RetryBase = 2 * time.Second
	config.RetryMax = config.RetryBase
	config.MaxAttempts = 2
	privateErr := errors.New("fictional private handler detail")
	checks := make(chan error, 4)
	worker := db.start(t, config, func(_ context.Context, work *jobs.Work) error {
		if work.ID == dead {
			return privateErr
		}
		if work.Attempts == 0 {
			err := work.Save(jobs.Progress{Checkpoint: json.RawMessage(`1`)}, func(ctx context.Context, tx jobs.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO job_test_data (value) VALUES (1)`); err != nil {
					return err
				}
				return privateErr
			})
			if !errors.Is(err, privateErr) {
				checks <- fmt.Errorf("wrong callback error: %v", err)
			}
			return err
		}
		if len(work.Checkpoint) != 0 {
			checks <- errors.New("rollback left a checkpoint")
		}
		err := work.Save(jobs.Progress{Checkpoint: json.RawMessage(`2`), Done: true}, func(ctx context.Context, tx jobs.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO job_test_data (value) VALUES (1)`)
			return err
		})
		checks <- err
		return err
	})
	failed := func(row jobRow) bool { return row.state == "pending" && row.attempts == 1 }
	for _, job := range []int64{id, dead} {
		row := db.waitRow(t, job, failed)
		if row.expiry != nil || row.lastError != "handler failed" || !row.nextRun.After(time.Now().Add(time.Second)) {
			t.Fatalf("wrong retry result: %+v", row)
		}
	}
	var count int
	if err := db.pool.QueryRow(db.ctx, `SELECT count(*) FROM job_test_data`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rollback left data: count %d, error %v", count, err)
	}
	db.exec(t, `UPDATE jobs SET next_run_at=clock_timestamp() WHERE id=ANY($1)`, []int64{id, dead})
	if err := awaitJobValue(t, db.ctx, checks); err != nil {
		t.Fatal(err)
	}
	if row := db.waitState(t, id, "done"); string(row.checkpoint) != "2" || row.attempts != 1 {
		t.Fatalf("wrong committed job: %+v", row)
	}
	if row := db.waitState(t, dead, "dead"); row.attempts != 2 || row.lastError != "handler failed" || row.expiry != nil {
		t.Fatalf("wrong dead job: %+v", row)
	}
	if err := db.pool.QueryRow(db.ctx, `SELECT count(*) FROM job_test_data WHERE value=1`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("committed checkpoint has no data: count %d, error %v", count, err)
	}
	if duplicate := db.enqueue(t, 0, "checkpoint"); duplicate != id {
		t.Fatal("completed job lost its idempotency key")
	}
	worker.stop()
	if err := worker.wait(t, db.ctx); err != nil {
		t.Fatal(err)
	}
}

func TestJobsPauseAndResumeAccount(t *testing.T) {
	db := newJobsDB(t)
	first := db.enqueue(t, 0, "first")
	second := db.enqueue(t, 0, "second")
	other := db.enqueue(t, 1, "other")
	seen := make(chan int64, 6)
	shouldPause := true
	worker := db.start(t, testJobsConfig(), func(_ context.Context, work *jobs.Work) error {
		seen <- work.ID
		if work.ID == first && shouldPause {
			shouldPause = false
			return jobs.ErrPauseAccount
		}
		return nil
	})
	for _, want := range []int64{first, other} {
		if got := awaitJobValue(t, db.ctx, seen); got != want {
			t.Fatalf("leased job %d, want %d", got, want)
		}
	}
	for _, id := range []int64{first, second} {
		if row := db.row(t, id); row.state != "pending" || row.attempts != 0 || row.expiry != nil {
			t.Fatalf("paused job %d changed: %+v", id, row)
		}
	}
	if err := db.queue.SetPaused(db.ctx, db.accounts[0], false); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{first, second, other} {
		db.waitState(t, id, "done")
	}
	worker.stop()
	if err := worker.wait(t, db.ctx); err != nil {
		t.Fatal(err)
	}
}

func TestJobsShutdownReleasesLease(t *testing.T) {
	db := newJobsDB(t)
	id := db.enqueue(t, 0, "shutdown")
	started := make(chan struct{}, 1)
	finish := make(chan struct{}, 1)
	defer close(finish)
	config := testJobsConfig()
	config.StopTimeout = 240 * time.Millisecond
	reports := make(chan error, 3)
	config.OnFailure = func(job jobs.Job, err error) {
		if job.ID == id {
			reports <- err
		}
	}
	worker := db.start(t, config, func(ctx context.Context, _ *jobs.Work) error {
		started <- struct{}{}
		<-ctx.Done()
		<-finish
		return ctx.Err()
	})
	awaitJobValue(t, db.ctx, started)
	worker.stop()
	// The return is synchronized on the worker result, bounded by the drain
	// and release budgets. The suite backstop still bounds a hung shutdown.
	shutdown, cancel := context.WithTimeout(db.ctx, config.StopTimeout+jobs.ReleaseTimeout+shutdownMargin)
	defer cancel()
	if err := worker.wait(t, shutdown); err != jobs.ErrStopTimeout {
		t.Fatalf("shutdown returned %v, want stop timeout", err)
	}
	select {
	case err := <-reports:
		if telemetry.StageOf(err) != "stop" || !errors.Is(err, jobs.ErrStopTimeout) {
			t.Fatalf("shutdown failure report: %s", telemetry.Describe(err))
		}
	default:
		t.Fatal("shutdown did not report the stop timeout")
	}
	if row := db.row(t, id); row.state != "pending" || row.attempts != 0 || row.expiry != nil {
		t.Fatalf("shutdown did not release the lease: %+v", row)
	}
	sibling := db.enqueue(t, 0, "sibling")
	other := db.enqueue(t, 1, "other")
	next := db.start(t, config, func(context.Context, *jobs.Work) error { return nil })
	db.waitState(t, other, "done")
	if row := db.row(t, sibling); row.state != "pending" {
		t.Fatalf("another worker leased the account before the old handler returned: %+v", row)
	}
	if row := db.row(t, id); row.state != "pending" {
		t.Fatalf("another worker leased the job before the old handler returned: %+v", row)
	}
	finish <- struct{}{}
	db.waitState(t, id, "done")
	db.waitState(t, sibling, "done")
	next.stop()
	if err := next.wait(t, db.ctx); err != nil {
		t.Fatal(err)
	}
}

func TestJobsShutdownRollsBackActiveCheckpoint(t *testing.T) {
	db := newJobsDB(t)
	poolConfig := db.pool.Config()
	poolConfig.MaxConns = 1
	workerPool, err := pgxpool.NewWithConfig(db.ctx, poolConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(workerPool.Close)
	db.queue = jobs.NewQueue(workerPool)
	db.exec(t, `CREATE TABLE job_test_data (value integer PRIMARY KEY)`)
	id := db.enqueue(t, 0, "active-checkpoint")
	started := make(chan struct{}, 1)
	ended := make(chan struct{})
	config := testJobsConfig()
	config.LeaseDuration = 30 * time.Second
	config.StopTimeout = 400 * time.Millisecond
	worker := db.start(t, config, func(_ context.Context, work *jobs.Work) error {
		defer close(ended)
		return work.Save(jobs.Progress{Checkpoint: json.RawMessage(`1`)}, func(ctx context.Context, tx jobs.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO job_test_data (value) VALUES (1)`); err != nil {
				return err
			}
			started <- struct{}{}
			_, err := tx.Exec(ctx, `SELECT pg_sleep(10)`)
			if err != nil {
				// Hold the only connection past the drain budget. A release
				// that shares the drain deadline misses it every run.
				time.Sleep(300 * time.Millisecond)
			}
			return err
		})
	})
	awaitJobValue(t, db.ctx, started)
	worker.stop()
	// The return is synchronized on the worker result, bounded by the drain
	// and release budgets. The suite backstop still bounds a hung shutdown.
	shutdown, cancel := context.WithTimeout(db.ctx, config.StopTimeout+jobs.ReleaseTimeout+shutdownMargin)
	defer cancel()
	if err := worker.wait(t, shutdown); err != jobs.ErrStopTimeout {
		t.Fatalf("shutdown returned %v, want only the stop timeout", err)
	}
	// The handler may still hold its transaction when Run returns. Read the
	// row and the data only after the handler ends.
	awaitJobValue(t, db.ctx, ended)
	if row := db.row(t, id); row.state != "pending" || row.attempts != 0 || row.expiry != nil || len(row.checkpoint) != 0 {
		t.Fatalf("shutdown left a lease or checkpoint: %+v", row)
	}
	var count int
	if err := db.pool.QueryRow(db.ctx, `SELECT count(*) FROM job_test_data`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("shutdown left data: count %d, error %v", count, err)
	}
}

func TestJobsDeferredRunKeepsAttempts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		wait   time.Duration
		reason string
	}{
		{"unknown end", jobs.ErrDeferred, 15 * time.Second, "account budget wait"},
		{"known block", &jobs.Deferral{Block: time.Hour}, time.Hour, "Olist limit block"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newJobsDB(t)
			id := db.enqueue(t, 0, "deferred")
			db.exec(t, `UPDATE jobs SET attempts=4,last_error='earlier failure' WHERE id=$1`, id)
			config := testJobsConfig()
			reports := make(chan error, 1)
			config.OnFailure = func(_ jobs.Job, err error) { reports <- err }
			reasons := make(chan string, 1)
			config.OnDeferred = func(_ jobs.Job, deferral *jobs.Deferral) { reasons <- deferral.Reason() }
			earliest := time.Now().Add(tc.wait - 10*time.Second)
			worker := db.start(t, config, func(context.Context, *jobs.Work) error {
				return fmt.Errorf("fictional budget wait: %w", tc.err)
			})
			row := db.waitRow(t, id, func(row jobRow) bool { return row.state == "pending" && row.nextRun.After(earliest) })
			if got := awaitJobValue(t, db.ctx, reasons); got != tc.reason {
				t.Errorf("deferral reason %q, want %q", got, tc.reason)
			}
			worker.stop()
			if err := worker.wait(t, db.ctx); err != nil {
				t.Fatal(err)
			}
			if row.attempts != 4 || row.lastError != "earlier failure" || row.expiry != nil || row.nextRun.After(time.Now().Add(tc.wait+30*time.Second)) {
				t.Fatalf("deferred job counted a failure or does not run again in time: %+v", row)
			}
			select {
			case err := <-reports:
				t.Fatalf("deferral reported as a failure: %s", telemetry.Describe(err))
			default:
			}
		})
	}
}

func TestJobsDetailKindProgressesWhileListsStayDue(t *testing.T) {
	db := newJobsDB(t)
	const detail = "test-a-details"
	const leases = 12
	ran := make(chan string, leases)
	handlers := make(map[string]jobs.Handler)
	// Each job runs again at once, as a list with more pages does.
	for _, kind := range []string{"test-a", "test-b", "test-c", detail} {
		handlers[kind] = func(ctx context.Context, work *jobs.Work) error {
			select {
			case ran <- work.Kind:
			case <-ctx.Done():
				return ctx.Err()
			}
			return work.Save(jobs.Progress{NextRun: time.Now()}, nil)
		}
		if _, err := db.queue.Enqueue(db.ctx, jobs.Request{Kind: kind, AccountID: db.accounts[0], IdempotencyKey: kind}); err != nil {
			t.Fatal(err)
		}
	}
	runner, err := jobs.NewRunner(db.queue, testJobsConfig(), handlers)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(db.ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	counts := make(map[string]int)
	for range leases {
		counts[awaitJobValue(t, db.ctx, ran)]++
	}
	stop()
	// Free a handler that waits to report a lease after the last one counted.
	for {
		select {
		case <-ran:
			continue
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-db.ctx.Done():
			t.Fatal("worker did not stop")
		}
		break
	}
	if counts[detail] < 2 {
		t.Fatalf("detail job did not progress: %v", counts)
	}
}
