package fixture

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	ordersync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

const (
	currentAccount = "central"
	loadingAccount = "valley"
	mixedAccount   = "east"
)

// demoSync is the sync state of one resource of one account.
type demoSync struct {
	// age is the time since the last complete sync; zero when the initial load
	// did not finish.
	age         time.Duration
	failed      bool
	unavailable bool
	// reauthorize records that Olist asked for a new authorization.
	reauthorize bool
	// records is the number of listed records in the replica.
	records int
	// stage is the stage of an initial load that runs; empty for none. total is
	// what Olist reports, loaded the records with a detail, and recent those
	// that the load saved in the last minutes.
	stage                 string
	total, loaded, recent int
}

// everyResource is the same state for each synced resource, with its own number
// of records.
func everyResource(state demoSync) map[replica.Resource]demoSync {
	states := map[replica.Resource]demoSync{}
	for i, resource := range replica.SyncedResources() {
		one := state
		one.records = []int{12480, 3215, 2104, 860, 1377}[i%5]
		states[resource] = one
	}
	return states
}

// seedSync records the sync page states. North, north_annex and west
// have no coverage because sync has never started for them.
func seedSync(ctx context.Context, pool *pgxpool.Pool, ids map[string]string) error {
	queue := jobs.NewQueue(pool)
	// The demo Gateway runs the real sync worker. A job that is not due for a
	// year keeps it from replacing the states below.
	for _, id := range ids {
		for _, resource := range replica.SyncedResources() {
			kind := ordersync.JobKind(resource)
			if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: id, IdempotencyKey: kind, NextRun: time.Now().AddDate(1, 0, 0)}); err != nil {
				return err
			}
		}
	}
	mixed := map[replica.Resource]demoSync{
		replica.Orders:                           {age: 5 * time.Hour, failed: true, records: 4210},
		replica.Receivables:                      {age: 7 * time.Minute, records: 980},
		replica.Contacts:                         {stage: ordersync.StageDetail, records: 655, total: 655, loaded: 270, recent: 55},
		replica.Products:                         {age: 9 * time.Minute, records: 312},
		replica.Payables:                         {age: 12 * time.Hour, records: 90},
		replica.SyncedResource("services"):       {unavailable: true},
		replica.SyncedResource("service_orders"): {unavailable: true},
	}
	resources := replica.SyncedResources()
	for i, resource := range resources[:min(30, len(resources))] {
		if _, seeded := mixed[resource]; !seeded {
			mixed[resource] = demoSync{age: 10 * time.Hour, failed: i%3 != 0, records: 20 + i}
		}
	}
	for slug, states := range map[string]map[replica.Resource]demoSync{
		currentAccount: everyResource(demoSync{age: 3 * time.Minute}),
		mixedAccount:   mixed,
		loadingAccount: {
			replica.Orders:      {stage: ordersync.StageList, records: 1200, total: 3400, recent: 400},
			replica.Receivables: {stage: ordersync.StageDetail, records: 860, total: 860, loaded: 540, recent: 120},
			replica.Contacts:    {age: 12 * time.Minute, records: 320},
			replica.Products:    {stage: ordersync.StageList},
		},
		"riverside": everyResource(demoSync{age: 26 * time.Hour, reauthorize: true}),
		"south":     everyResource(demoSync{age: 9 * 24 * time.Hour}),
	} {
		// A resource with a required link comes last: it adds the target rows
		// that the seed of the target did not write.
		for _, linked := range []bool{false, true} {
			for resource, state := range states {
				if _, ok := requiredLinks[resource.Name]; ok != linked {
					continue
				}
				if err := seedResource(ctx, pool, ids[slug], resource, state); err != nil {
					return fmt.Errorf("seed %s of %s: %w", resource.Name, slug, err)
				}
			}
		}
	}
	if err := seedFailures(ctx, pool, queue, ids[mixedAccount]); err != nil {
		return err
	}
	return queue.SetPaused(ctx, ids["riverside"], true)
}

// seedFailures gives one account a long detail wait, a dead list job and a
// failed detail job.
func seedFailures(ctx context.Context, pool *pgxpool.Pool, queue *jobs.Queue, account string) error {
	if _, err := pool.Exec(ctx, `UPDATE `+replica.Contacts.Table()+`
 SET detail_pending_at=statement_timestamp()-interval '3 hours' WHERE account_id=$1 AND detail_pending`, account); err != nil {
		return err
	}
	detail := ordersync.DetailJobKind(replica.Contacts)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: detail, AccountID: account, IdempotencyKey: detail, NextRun: time.Now().AddDate(1, 0, 0)}); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, `UPDATE jobs SET last_error='handler failed',
 state=CASE WHEN kind=$2 THEN 'dead' ELSE state END WHERE account_id=$1 AND kind IN ($2,$3)`,
		account, ordersync.JobKind(replica.Orders), detail)
	return err
}

// requiredLink is a NOT NULL link of the records of a demo resource.
type requiredLink struct {
	column, target string
	// shared makes every record name the first target row; without it, record n
	// names target row n.
	shared bool
}

var requiredLinks = map[string]requiredLink{
	replica.StockItems.Name: {column: "product_id", target: replica.Products.Name},
	"crm_actions":           {column: "crm_subject_id", target: "crm_subjects", shared: true},
	"crm_annotations":       {column: "crm_subject_id", target: "crm_subjects", shared: true},
}

// seedLink writes the target rows that the records of a linked resource name and
// returns the column and the value that the insert of those records adds.
func seedLink(ctx context.Context, pool *pgxpool.Pool, account, resource string, records int) (column, value string, err error) {
	link, ok := requiredLinks[resource]
	if !ok {
		return "", "", nil
	}
	target, ok := replica.ResourceByName(link.target)
	if !ok {
		return "", "", fmt.Errorf("resource %q is missing from the replica registry", link.target)
	}
	key := "n"
	if link.shared {
		key, records = "1", min(records, 1)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO `+target.Table()+` (account_id,olist_id,revision)
 SELECT $1,n,1 FROM generate_series(1,$2::int) n ON CONFLICT (account_id,olist_id) DO NOTHING`, account, records); err != nil {
		return "", "", err
	}
	return "," + link.column, ",(SELECT id FROM " + target.Table() + " t WHERE t.account_id=$1 AND t.olist_id=" + key + ")", nil
}

// seedResource writes the coverage, the records and the checkpoint of one
// resource of one account.
func seedResource(ctx context.Context, pool *pgxpool.Pool, account string, resource replica.Resource, state demoSync) error {
	var lastSync *time.Time
	var lag *time.Duration
	if state.age > 0 {
		at, took := time.Now().Add(-state.age), 40*time.Second
		lastSync, lag = &at, &took
	}
	lastError := ""
	switch {
	case state.reauthorize:
		lastError = replica.CoverageAuthorizationRequired
	case state.unavailable:
		lastError = jobs.ResourceUnavailableReason
	case state.failed:
		lastError = resource.SyncFailure()
	}
	listObserved := lastSync
	if state.stage == ordersync.StageDetail && listObserved == nil {
		at := time.Now().Add(-time.Hour)
		listObserved = &at
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,initial_load_done,lag,last_error,list_observed_at,list_revision)
 VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,CASE WHEN $6::timestamptz IS NOT NULL THEN 1 END)`,
		account, resource.Name, lastSync != nil, lag, lastError, listObserved); err != nil {
		return err
	}
	spec, ok := replica.ResourceByName(resource.Name)
	if !ok {
		return fmt.Errorf("resource %q is missing from the replica registry", resource.Name)
	}
	if spec.Singleton {
		state.records, state.loaded, state.recent = min(state.records, 1), min(state.loaded, 1), min(state.recent, 1)
	}
	// A list leaves every detail pending; the detail stage loads them.
	loaded := state.records
	if state.stage != "" {
		loaded = state.loaded
	}
	var detailColumns, detailValues string
	if spec.Reference {
		detailColumns += ",detail_loaded"
		detailValues += ",n<=loaded"
	}
	if resource.HasDetailStage() {
		detailColumns += ",detail,detail_pending,detail_checked_at"
		detailValues += ",CASE WHEN n<=loaded THEN '{}'::jsonb END,n>loaded,CASE WHEN n<=loaded THEN statement_timestamp()-interval '2 hours' END"
	}
	linkColumn, linkValue, err := seedLink(ctx, pool, account, resource.Name, state.records)
	if err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `INSERT INTO `+resource.Table()+` (account_id,olist_id,revision,list_item`+detailColumns+linkColumn+`,synced_at)
 SELECT $1,n,1,'{}'`+detailValues+linkValue+`,
 statement_timestamp()-CASE WHEN n<=$3 THEN (n%9)*interval '1 minute' ELSE interval '1 day' END
 FROM generate_series(1,$4::int) n CROSS JOIN (SELECT $2::int AS loaded) detail_state`, account, loaded, state.recent, state.records); err != nil {
		return err
	}
	// A finished load has a checkpoint between two full cycles.
	started := time.Now().Add(-time.Hour)
	checkpoint := ordersync.Checkpoint{Sweep: 1, Offset: int64(state.records), Total: int64(state.records), Started: started, LastFull: started}
	if state.stage != "" {
		checkpoint.Stage, checkpoint.Total, checkpoint.LastFull = state.stage, int64(state.total), time.Time{}
	}
	body, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `UPDATE jobs SET checkpoint=$3 WHERE account_id=$1 AND kind=$2`, account, ordersync.JobKind(resource), body)
	return err
}

// KeepCurrent keeps the healthy account current and preserves the estimates of
// the demo loads.
func KeepCurrent(ctx context.Context, pool *pgxpool.Pool) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// A failure only lets the demo states age.
			_, _ = pool.Exec(ctx, `UPDATE replica_coverage c SET list_observed_at=statement_timestamp() FROM accounts a
 WHERE a.id=c.account_id AND a.slug=$1 AND c.list_observed_at<statement_timestamp()-interval '10 minutes'`, currentAccount)
			for _, resource := range replica.SyncedResources() {
				_, _ = pool.Exec(ctx, `UPDATE `+resource.Table()+` r SET synced_at=synced_at+interval '1 minute' FROM accounts a
 WHERE a.id=r.account_id AND a.slug IN ($1,$2) AND synced_at>statement_timestamp()-interval '12 minutes'`, loadingAccount, mixedAccount)
			}
		}
	}
}
