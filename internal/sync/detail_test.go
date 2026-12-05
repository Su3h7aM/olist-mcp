package sync

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestPendingDetailQueryRefreshDueRule(t *testing.T) {
	spec, _ := replica.ResourceByName(replica.Orders.Name)
	spec.Cadence.DetailRound = 9 * time.Hour
	query, args := PendingDetailQuery(spec, "account", true)
	for _, clause := range []string{
		"NOT detail_pending AND list_item IS NOT NULL",
		"missed_scans=0 AND deleted_at IS NULL",
		"AND f.resource=$2 AND f.olist_id=detail_row.olist_id AND f.retry_at>statement_timestamp()",
		"ORDER BY detail_checked_at ASC NULLS FIRST,olist_id DESC LIMIT 1",
		"detail_checked_at IS NULL OR detail_checked_at < statement_timestamp()-$3::interval",
	} {
		if !strings.Contains(query, clause) {
			t.Errorf("rolling selector has no %q", clause)
		}
	}
	if want := []any{"account", spec.Name, spec.Cadence.DetailRound}; !slices.Equal(args, want) {
		t.Errorf("rolling arguments = %v, want %v", args, want)
	}
}

func TestDetailWakeQueryLooksForPendingRowsOnlyWithADetailStore(t *testing.T) {
	spec, _ := replica.ResourceByName(replica.Orders.Name)
	pending := "AND " + spec.Detail.PendingPredicate + " AND missed_scans=0"
	if query, _ := detailWakeQuery(spec, "account"); !strings.Contains(query, pending) {
		t.Errorf("wake query has no pending selection:\n%s", query)
	}
	spec.Detail.Store = nil
	if query, args := detailWakeQuery(spec, "account"); strings.Contains(query, spec.Table()) || len(args) != 3 {
		t.Errorf("wake query without a detail store reads rows: %v\n%s", args, query)
	}
}
