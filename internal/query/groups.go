package query

import (
	"bytes"
	"encoding/json"
	"slices"
)

const maxGroupLimit = 75

var groupPeriods = []string{"day", "week", "month"}

type readGroup struct {
	Field  string `json:"field"`
	Period string `json:"period,omitempty"`
}

func (g *readGroup) UnmarshalJSON(raw []byte) error {
	if len(raw) != 0 && raw[0] == '"' {
		return json.Unmarshal(raw, &g.Field)
	}
	type bucket readGroup
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*bucket)(g)); err != nil {
		return err
	}
	if g.Period == "" {
		return invalidArgument("", "group_by", "Select a period for the group field.", groupPeriods)
	}
	return nil
}

func (p readPlan) grouped() bool { return p.Count || len(p.Sum) != 0 }

func (p *readPlan) bindGroupOrder(order readOrder) error {
	count := order.Metric == "count" && order.Field == "" && p.Count
	sum := order.Metric == "sum" && slices.ContainsFunc(p.Sum, func(f fieldDescriptor) bool { return f.name == order.Field })
	if !count && !sum {
		return invalidArgument(p.Root.Entity.name, "order_by[0]", "Select count or a field in sum.", nil)
	}
	if order.Direction != "desc" {
		return invalidArgument(p.Root.Entity.name, "order_by[0].direction", "Select desc for a metric.", nil)
	}
	p.MetricSort = &order
	return nil
}
