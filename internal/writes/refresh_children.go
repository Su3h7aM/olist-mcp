package writes

import (
	"context"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type refreshChild struct {
	path  string
	store func(context.Context, replica.Tx, int64, []byte) error
}

func (s *Service) refreshChildren(ctx context.Context, intent Intent, parent refreshTarget, revision int64, body []byte, result *Result) {
	for _, spec := range s.specs {
		if spec.Parent != parent.spec.Resource || spec.Detail.StoreChild == nil {
			continue
		}
		op, ok := catalog.ByID(spec.Detail.Operation)
		if !ok || len(op.PathParams) != 1 {
			continue
		}
		path := strings.Replace(op.Path, "{"+op.PathParams[0].Name+"}", strconv.FormatInt(parent.id, 10), 1)
		if path == parent.mutationPath || strings.HasPrefix(parent.mutationPath, path+"/") {
			s.refreshChild(ctx, intent, refreshChild{path, func(ctx context.Context, tx replica.Tx, childRevision int64, body []byte) error {
				return spec.Detail.StoreChild(ctx, tx, intent.AccountID, parent.id, revision, childRevision, body)
			}}, result)
		}
	}
	if parent.spec.Detail.Related == nil || parent.spec.Detail.StoreRelated == nil || !strings.HasPrefix(parent.mutationPath, parent.path+"/") {
		return
	}
	reads, err := parent.spec.Detail.Related(parent.id, body)
	if err != nil {
		result.replicaPending(err)
		return
	}
	for _, read := range reads {
		op, ok := catalog.ByID(read.Operation)
		if !ok {
			continue
		}
		path := op.Path
		for key, id := range read.PathIDs {
			path = strings.Replace(path, "{"+key+"}", strconv.FormatInt(id, 10), 1)
		}
		// A collection read covers mutations of the collection and its records.
		if path != parent.mutationPath && !strings.HasPrefix(parent.mutationPath, path+"/") && !matchesSiblingCollection(op, path, parent.mutationPath) {
			continue
		}
		s.refreshChild(ctx, intent, refreshChild{path, func(ctx context.Context, tx replica.Tx, childRevision int64, body []byte) error {
			if err := parent.spec.Detail.StoreRelated(ctx, tx, intent.AccountID, parent.id, revision, read, childRevision, body); err != nil {
				return err
			}
			return s.observeRelatedDeletion(ctx, tx, intent, op, parent.mutationPath, path, read.PathIDs, childRevision, body)
		}}, result)
	}
}

// A bulk child route has the same collection path with its last record
// placeholder omitted. Use the related routes that the parent identifies.
func matchesSiblingCollection(op catalog.Operation, detail, mutation string) bool {
	template := strings.Split(op.Path, "/")
	parts := strings.Split(detail, "/")
	if len(op.PathParams) < 2 || len(parts) != len(template) {
		return false
	}
	for i := len(template) - 2; i >= 0; i-- {
		if strings.HasPrefix(template[i], "{") {
			return strings.Join(slices.Delete(parts, i, i+1), "/") == mutation
		}
	}
	return false
}

func (s *Service) refreshChild(ctx context.Context, intent Intent, child refreshChild, result *Result) {
	revision, err := s.recorder.Reserve(ctx)
	if err != nil {
		result.replicaPending(err)
		return
	}
	response := s.fetch(ctx, intent.AccountID, olist.Request{Path: child.path}, &result.Attempts)
	if response == nil || response.Status != http.StatusOK {
		result.replicaPending(nil)
		return
	}
	media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if media != "application/json" {
		result.replicaPending(nil)
		return
	}
	result.refreshError(pgx.BeginFunc(ctx, s.log.pool, func(tx pgx.Tx) error {
		return child.store(ctx, tx, revision, response.Body)
	}))
}

// A complete related collection page can confirm a deletion immediately. Periodic
// refreshes follow the rule of the observation source in internal/replica.
func (s *Service) observeRelatedDeletion(ctx context.Context, tx executor, intent Intent, op catalog.Operation, mutation, path string, ids map[string]int64, revision int64, body []byte) error {
	mutationOp, ok := catalog.ByID(intent.OperationID)
	if !ok || mutationOp.Method != http.MethodDelete || len(op.PathParams) == 0 {
		return nil
	}
	for _, spec := range s.specs {
		if !slices.Contains(spec.ChildOperations, op.ID) {
			continue
		}
		page, err := replica.DecodeListPage(body, parentPageLimit, 0)
		if err != nil || page.Page.Total > parentPageLimit {
			return nil
		}
		target := refreshTarget{refreshRoute: refreshRoute{spec: spec}, path: path, mutationPath: mutation}
		if id := absentDeletedChild(target, page); id > 0 {
			return DeleteObservation(ctx, tx, intent.AccountID, spec, id, ids[op.PathParams[len(op.PathParams)-1].Name], revision)
		}
	}
	return nil
}
