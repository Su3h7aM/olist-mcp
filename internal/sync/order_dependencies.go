package sync

import (
	"context"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type observation struct {
	resource       string
	operation      string
	id             int64
	revision       int64
	body           []byte
	parentRevision int64
	status         int
	// bounds are the date ranges that a collection read in windows used: the
	// request that was sent and the window it covers. The store retires only
	// inside the window.
	bounds replica.WindowRange
}

func (o observation) failure(err error) error {
	return observationFailure(err, o.operation, &olist.Response{Status: o.status}, o.id, nil)
}

func (s *cycle) loadDependencies(ctx context.Context, account string, dependencies []replica.Dependency) ([]observation, error) {
	var records []observation
	for _, dep := range dependencies {
		spec, ok := replica.ResourceByName(dep.Resource)
		if !ok || spec.Detail.Operation == "" {
			continue
		}
		loaded, err := replica.ReferenceLoaded(ctx, s.pool, account, dep)
		if err != nil {
			return nil, err
		}
		if loaded {
			continue
		}
		record, err := s.reference(ctx, account, dep, spec)
		if err != nil {
			return nil, err
		}
		if record != nil {
			records = append(records, *record)
		}
	}
	return records, nil
}

func (s *cycle) reference(ctx context.Context, account string, dep replica.Dependency, spec replica.ResourceSpec) (_ *observation, failure error) {
	blocked, err := s.dependencyBlocked(ctx, account, dep.Resource, spec.Detail.Operation)
	if err != nil || blocked {
		return nil, err
	}
	var res *olist.Response
	operation := spec.Detail.Operation
	defer func() { failure = observationFailure(failure, operation, res, dep.ID, nil) }()
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	answered, err := s.readDetail(ctx, account, spec, []int64{dep.ID})
	res, operation = answered.response, answered.operation
	if err != nil {
		return nil, err
	}
	record := &observation{resource: dep.Resource, operation: operation, id: dep.ID, revision: revision, body: res.Body, status: res.Status}
	answer := classifyDependency(res.Status)
	if err := s.recordDependencyAccess(ctx, account, dep.Resource, spec.Detail.Operation, answer); err != nil {
		return nil, err
	}
	switch answer {
	case dependencyMissing, dependencyRefused:
		// An order grant from Olist can expose an embedded ref without letting the
		// Gateway open the referenced resource on its own.
		return nil, nil
	case dependencyLoaded:
		if replica.ReferenceID(res.Body) != dep.ID {
			return nil, telemetry.NewCause("reference detail identity does not match the request")
		}
		return record, nil
	default:
		return nil, errUpstreamStatus
	}
}
