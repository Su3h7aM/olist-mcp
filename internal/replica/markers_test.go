package replica

import (
	"strings"
	"testing"
)

func TestSnapshotAssignmentsReplaceEveryColumn(t *testing.T) {
	spec, _ := ResourceByName(orderIntegratedPayments.Name)
	got := snapshotAssignments(spec.typedFields, "c")
	want := ",amount=excluded.amount,payment_instrument_code=excluded.payment_instrument_code,intermediary_tax_id=excluded.intermediary_tax_id" +
		",authorization_code=excluded.authorization_code,card_brand_code=excluded.card_brand_code"
	if got != want {
		t.Fatalf("payment assignments = %s", got)
	}
	spec, _ = ResourceByName(invoiceMarkers.Name)
	got = snapshotAssignments(spec.typedFields, "c")
	if !strings.HasPrefix(got, ",description=excluded.description,color=CASE ") ||
		!strings.Contains(got, "c.deleted_at IS NULL AND c.description IS NOT DISTINCT FROM excluded.description THEN c.color END") {
		t.Fatalf("invoice marker assignments = %s", got)
	}
}

func TestObservationSourceSelectsTheDeletionRule(t *testing.T) {
	for source, want := range map[observationSource]int{authoritativeObservation: 0, listObservation: tombstoneAfterMisses} {
		if got := source.misses(); got != want {
			t.Errorf("source %d: misses %d, want %d", source, got, want)
		}
	}
	if detailSource(true) != authoritativeObservation || detailSource(false) != listObservation {
		t.Errorf("detail sources: %d, %d", detailSource(true), detailSource(false))
	}
	if (childCollection{}).source != listObservation {
		t.Error("a collection without a source must use the rule that deletes later")
	}
}
