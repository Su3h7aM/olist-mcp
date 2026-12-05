package replica

import "testing"

func TestPendingDetailOrder(t *testing.T) {
	for _, tc := range []struct{ resource, date string }{
		{Orders.Name, "order_date"},
		{Receivables.Name, "issue_date"},
		{Payables.Name, "issue_date"},
		{Contacts.Name, "olist_updated_at"},
		{Products.Name, "olist_updated_at"},
		{invoices.Name, "issue_date"},
		{cashEntries.Name, "date"},
		{bankStatements.Name, "date"},
		{ServiceOrders.Name, "date"},
		{crmActions.Name, "created_at"},
		{PickingOrders.Name, "created_at"},
		{ProductCategories.Name, ""},
	} {
		spec, ok := ResourceByName(tc.resource)
		if !ok || spec.Detail.Store == nil {
			t.Fatalf("missing detail policy for %s", tc.resource)
		}
		want := "olist_id DESC"
		if tc.date != "" {
			want = tc.date + " DESC NULLS LAST," + want
		}
		if got := spec.Detail.DetailOrder(false); got != want {
			t.Errorf("%s pending order = %q, want %q", tc.resource, got, want)
		}
	}
}

func TestRollingDetailOrderIsOldestCheckFirst(t *testing.T) {
	const want = "detail_checked_at ASC NULLS FIRST,olist_id DESC"
	for _, spec := range Registry() {
		if !spec.RefreshesDetails() {
			continue
		}
		if got := spec.Detail.DetailOrder(true); got != want {
			t.Errorf("%s rolling order = %q, want %q", spec.Name, got, want)
		}
	}
}
