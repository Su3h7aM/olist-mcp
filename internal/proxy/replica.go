package proxy

import (
	"context"
	"mime"
	"net/http"
	"net/url"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// ReplicaReader answers a fully authorized request when the replica has data.
type ReplicaReader interface {
	Read(ctx context.Context, accountID, operation string, id int64, params url.Values) ([]byte, error)
}

// ReplicaRecorder records an upstream response before the mirror tags it.
type ReplicaRecorder = replica.Recorder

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
	var recorder replica.Recorder
	if record {
		recorder = h.replicaRecorder
	}
	var revision int64
	var recordErr error
	if recorder != nil {
		revision, recordErr = recorder.Reserve(ctx)
	}
	res, failure := h.fetch(ctx, cred, accountID, request, ratelimit.LaneReadThrough, report)
	if failure == nil && revision > 0 && res.Status == http.StatusOK {
		media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
		if media == "application/json" {
			recordErr = recorder.Record(ctx, accountID, operation, id, revision, params, res.Body)
		}
	}
	if recordErr != nil {
		report.Cause = recordErr
		h.replicaReadFailed(ctx)
	}
	return res, failure
}

func replicaID(operation, path string) (int64, bool) {
	switch operation {
	case replica.ListOrders, replica.ListReceivables, replica.ListContacts, replica.ListProducts, replica.ListPayables,
		replica.ListPaymentForms, replica.ListReceivingForms:
		return 0, true
	case replica.GetOrder, replica.GetOrderMarkers, replica.GetReceivable, replica.GetReceivableMarkers, replica.GetContact, replica.GetProduct, replica.GetService, replica.GetPayable, replica.GetPayableMarkers,
		replica.GetPaymentForm, replica.GetReceivingForm:
		_, id := olist.ResourceID(path)
		return id, true
	default:
		return 0, false
	}
}
