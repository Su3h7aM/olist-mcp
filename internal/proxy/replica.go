package proxy

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/readthrough"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type ReadFailure struct {
	Code       string
	RetryAfter time.Duration
}

func (h *Handler) ReadAuthorized(ctx context.Context, cred *policy.Credential, accountID, operation string, id int64, params url.Values, report *Report) (*olist.Response, *ReadFailure) {
	op, ok := catalog.ByID(operation)
	if !ok || !op.JSON || op.Method != http.MethodGet || len(op.PathParams) > 1 || (len(op.PathParams) == 1) != (id > 0) {
		return nil, &ReadFailure{Code: errInternal.code}
	}
	path := op.Path
	if id > 0 {
		path = strings.Replace(path, "{"+op.PathParams[0].Name+"}", strconv.FormatInt(id, 10), 1)
	}
	res, failure := h.readThrough(ctx, cred, accountID, operation, id, params, olist.Request{Path: path, RawQuery: params.Encode()}, true, report)
	if failure != nil {
		report.Cause = failure.cause
		return nil, &ReadFailure{Code: failure.code, RetryAfter: failure.retryAfter}
	}
	return res, nil
}

// ReplicaReader answers a fully authorized request when the replica has data.
type ReplicaReader interface {
	Read(ctx context.Context, accountID, operation string, id int64, params url.Values) ([]byte, error)
}

// ReplicaRecorder records an upstream response before the mirror tags it.
type ReplicaRecorder = readthrough.Recorder

func (h *Handler) readAccount(ctx context.Context, cred *policy.Credential, accountID string, target target, params url.Values, report *Report) (*olist.Response, *failure) {
	request := target.read
	request.RawQuery = params.Encode()
	id, replicated := replicaID(target.op.ID, request.Path)
	if !replicated || h.replicaReader == nil && h.replicaRecorder == nil {
		report.RecordRead(SourceLive)
		return h.fetch(ctx, cred, accountID, request, ratelimit.LaneLive, report)
	}
	accepts := request.Header.Values("Accept")
	useJSON := len(accepts) == 0 || len(accepts) == 1 && (accepts[0] == "application/json" || accepts[0] == "*/*")
	if useJSON && h.replicaReader != nil {
		body, err := h.replicaReader.Read(ctx, accountID, target.op.ID, id, params)
		if err != nil {
			report.Cause = err
			h.replicaReadFailed(ctx)
		} else if body != nil {
			report.RecordRead(SourceReplica)
			return &olist.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}, nil
		}
	}
	return h.readThrough(ctx, cred, accountID, target.op.ID, id, params, request, useJSON, report)
}

func (h *Handler) readThrough(ctx context.Context, cred *policy.Credential, accountID, operation string, id int64, params url.Values, request olist.Request, record bool, report *Report) (*olist.Response, *failure) {
	report.RecordRead(SourceReadThrough)
	var recorder readthrough.Recorder
	if record {
		recorder = h.replicaRecorder
	}
	res, err, recordErr := readthrough.Read(ctx, recorder, accountID, operation, id, params, func() (*olist.Response, error) {
		res, f := h.fetch(ctx, cred, accountID, request, ratelimit.LaneReadThrough, report)
		if f != nil {
			return nil, f
		}
		return res, nil
	})
	if recordErr != nil {
		report.Cause = recordErr
		h.replicaReadFailed(ctx)
	}
	f, _ := err.(*failure)
	return res, f
}

func replicaID(operation, path string) (int64, bool) {
	switch operation {
	case replica.ListOrders, replica.ListReceivables, replica.ListContacts, replica.ListProducts, replica.ListPayables:
		return 0, true
	case replica.GetOrder, replica.GetOrderMarkers, replica.GetReceivable, replica.GetReceivableMarkers, replica.GetContact, replica.GetProduct, replica.GetPayable, replica.GetPayableMarkers:
		_, id := olist.ResourceID(path)
		return id, true
	default:
		return 0, false
	}
}

// LoadReadRecord fills one proved known-ID demand through the normal recorder.
func (h *Handler) LoadReadRecord(ctx context.Context, cred *policy.Credential, accountID, operation string, id int64, maxAttempts int, report *Report) (bool, *ReadFailure) {
	report.readAttemptLimit = maxAttempts
	res, failure := h.ReadAuthorized(ctx, cred, accountID, operation, id, nil, report)
	if failure != nil {
		return false, failure
	}
	switch res.Status {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, &ReadFailure{Code: "query_unavailable"}
	}
}
