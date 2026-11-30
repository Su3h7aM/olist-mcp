package query

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type dateSpan struct{ Start, End time.Time }

type windowQuery struct {
	field string
	spans []dateSpan
}

// Derive one list-backed axis from the validated caller and fixed predicates.
// A finite empty intersection still proves that the account has no matches.
func (p readPlan) windowQuery(spec replica.ResourceSpec, account string) *windowQuery {
	filters := append(slices.Clone(p.Root.Where), p.Root.Fixed[account]...)
axis:
	for _, axis := range spec.WindowMappings() {
		if _, _, ok := spec.WindowMapping(axis.DateField); !ok {
			continue
		}
		var lower, upper *time.Time
		var points []time.Time
		for _, filter := range filters {
			if filter.Field.target != nil || filter.Field.column != axis.DateField || filter.Field.kind != date || filter.Field.observed&detailObservation != 0 {
				continue
			}
			day := filter.Values[0].(time.Time)
			switch filter.Operator {
			case "gte":
				if lower == nil || day.After(*lower) {
					lower = &day
				}
			case "lte":
				if upper == nil || day.Before(*upper) {
					upper = &day
				}
			case "eq", "in":
				if points == nil {
					points = make([]time.Time, 0, len(filter.Values))
					for _, value := range filter.Values {
						points = append(points, value.(time.Time))
					}
				} else {
					points = slices.DeleteFunc(points, func(day time.Time) bool { return !slices.Contains(filter.Values, any(day)) })
				}
			}
		}
		query := &windowQuery{field: axis.DateField}
		if points != nil {
			slices.SortFunc(points, time.Time.Compare)
			for _, day := range slices.Compact(points) {
				if lower != nil && day.Before(*lower) || upper != nil && day.After(*upper) {
					continue
				}
				if day.Year() < 1 {
					continue axis
				}
				query.spans = append(query.spans, dateSpan{day, day.AddDate(0, 0, 1)})
			}
			return query
		}
		if lower != nil && upper != nil && lower.Year() >= 1 {
			if !upper.Before(*lower) {
				query.spans = []dateSpan{{*lower, upper.AddDate(0, 0, 1)}}
			}
			return query
		}
	}
	return nil
}

type windowGeneration struct {
	dateSpan
	Revision int64
}

type windowProof struct {
	Field string
	Units []windowGeneration
}

type windowObservation struct {
	generation *int64
	observed   *time.Time
	split      bool
}

func (r *TypedReader) proveWindows(ctx context.Context, tx pgx.Tx, account string, spec replica.ResourceSpec, query *windowQuery, now time.Time) (*windowProof, []replica.Window, error) {
	proof := &windowProof{Field: query.field}
	if len(query.spans) == 0 {
		return proof, nil, nil
	}
	starts, ends := make([]time.Time, 0, len(query.spans)), make([]time.Time, 0, len(query.spans))
	for _, span := range query.spans {
		starts, ends = append(starts, span.Start), append(ends, span.End)
	}
	rows, err := tx.Query(ctx, `SELECT * FROM replica.read_window_coverage($1,$2,$3,$4,$5)`, account, spec.Name, query.field, starts, ends)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	observations := make(map[dateSpan]windowObservation)
	for rows.Next() {
		var dates dateSpan
		var observation windowObservation
		if err := rows.Scan(&dates.Start, &dates.End, &observation.generation, &observation.observed, &observation.split); err != nil {
			return nil, nil, err
		}
		observations[dates] = observation
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	var missing []replica.Window
	seen := make(map[dateSpan]bool)
	check := func(unit dateSpan) {
		if seen[unit] {
			return
		}
		seen[unit] = true
		observation := observations[unit]
		if _, fresh := spec.Freshness(now, observation.generation != nil, observation.observed, nil); fresh {
			proof.Units = append(proof.Units, windowGeneration{unit, *observation.generation})
		} else {
			missing = append(missing, replica.Window{DateField: query.field, Start: unit.Start, End: unit.End})
		}
	}
	for _, span := range query.spans {
		month := time.Date(span.Start.Year(), span.Start.Month(), 1, 0, 0, 0, 0, time.UTC)
		for month.Before(span.End) {
			next := month.AddDate(0, 1, 0)
			unit := dateSpan{month, next}
			if observations[unit].split {
				for day := laterDate(month, span.Start); day.Before(next) && day.Before(span.End); day = day.AddDate(0, 0, 1) {
					check(dateSpan{day, day.AddDate(0, 0, 1)})
					if len(missing) == replica.MaxWindowDemand {
						return nil, missing, nil
					}
				}
			} else {
				check(unit)
				if len(missing) == replica.MaxWindowDemand {
					return nil, missing, nil
				}
			}
			month = next
		}
	}
	return proof, missing, nil
}

func laterDate(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

type windowMemberScope struct {
	Account string `json:"account"`
	Field   string `json:"field"`
	Start   string `json:"start_day"`
	End     string `json:"end_day"`
}

func (p windowProof) membership(account string) []windowMemberScope {
	scopes := make([]windowMemberScope, 0, len(p.Units))
	for _, unit := range p.Units {
		scopes = append(scopes, windowMemberScope{account, p.Field, unit.Start.Format(time.DateOnly), unit.End.Format(time.DateOnly)})
	}
	return scopes
}

func (b *sqlRead) windowMembership(alias, resource string, scopes []windowMemberScope) string {
	return `EXISTS (SELECT FROM jsonb_to_recordset(` + b.arg(scopes, "jsonb") + `)
 AS w(account uuid,field text,start_day date,end_day date)
 JOIN public.replica_window_members m ON (m.account_id,m.date_field,m.window_start,m.window_end)=(w.account,w.field,w.start_day,w.end_day)
 WHERE m.resource=` + b.arg(resource, "text") + ` AND m.misses=0 AND m.account_id=` + alias + `.account_id AND m.olist_id=` + alias + `.olist_id)`
}
