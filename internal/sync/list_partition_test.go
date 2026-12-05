package sync

import (
	"net/url"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestListParametersReadsBothRoutes(t *testing.T) {
	spec, ok := replica.ResourceByName(replica.PaymentForms.Name)
	if !ok {
		t.Fatal("no payment form resource")
	}
	s := &cycle{spec: spec}
	state := Checkpoint{Sweep: 1, Partition: listPartition{Active: true}}
	page := replica.ListPage{}
	page.Page.Limit, page.Page.Total = PageSize, 0

	first, err := s.listParameters(state, url.Values{})
	if err != nil || first.operation != replica.ListReceivingForms || first.route != replica.PrimaryRoute || first.parts != 2 {
		t.Fatalf("first request %+v: %v", first, err)
	}
	if state.advanceList(&page, first.offset, first.parts, false) {
		t.Fatal("the sweep ended after one route")
	}
	second, err := s.listParameters(state, url.Values{})
	if err != nil || second.operation != replica.ListPaymentForms || second.route != replica.AlternateRoute || second.offset != 0 {
		t.Fatalf("second request %+v: %v", second, err)
	}
	if !state.advanceList(&page, second.offset, second.parts, false) {
		t.Fatal("the sweep did not end after both routes")
	}

	state = Checkpoint{Sweep: 1, Offset: 100, Partition: listPartition{Active: true}}
	state.refusePrimaryRoute()
	next, err := s.listParameters(state, url.Values{})
	if err != nil || next.route != replica.AlternateRoute || next.offset != 0 ||
		!slices.Equal(state.Partition.refusedRoutes(), []replica.ListRoute{replica.PrimaryRoute}) {
		t.Fatalf("request after a refusal %+v, refused %v: %v", next, state.Partition.refusedRoutes(), err)
	}
}
