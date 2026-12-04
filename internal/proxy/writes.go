package proxy

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

const idempotencyHeader = "Idempotency-Key"

func (h *Handler) write(ctx context.Context, r *http.Request, cred *policy.Credential, target target, selection policy.Selection, report *Report) (*olist.Response, *failure) {
	account, failure := h.writeAccount(ctx, selection, report)
	if failure != nil {
		return nil, failure
	}
	keys := r.Header.Values(idempotencyHeader)
	if len(keys) != 1 || !writes.ValidKey(keys[0]) {
		return nil, errWriteKey.because(nil)
	}
	body, failure := writeBody(r, target.read.Header, target.op)
	if failure != nil {
		return nil, failure
	}
	return h.executeWrite(ctx, cred, account, selection, writes.Request{
		Operation: target.op, Target: target.read, Key: keys[0], Body: body,
	}, report)
}

func (h *Handler) writeAccount(ctx context.Context, selection policy.Selection, report *Report) (accounts.Account, *failure) {
	account, failure := h.activeAccount(ctx, selection.Account)
	report.Account = account.Slug
	report.FixedFilters = selection.FixedFilters
	if account.Status == accounts.StatusReauthorizationRequired {
		failure = nil
	}
	return account, failure
}

func (h *Handler) executeWrite(ctx context.Context, cred *policy.Credential, account accounts.Account, selection policy.Selection, request writes.Request, report *Report) (*olist.Response, *failure) {
	if len(request.Body) != 0 && request.Operation.WriteMedia == "" {
		return nil, errUnexpectedWriteBody.because(nil)
	}
	if len(request.Body) > writes.MaxBodyBytes {
		return nil, errWriteBodySize.because(nil)
	}
	for _, p := range request.Operation.Query {
		if p.Required && len(selection.Parameters[p.Name]) == 0 {
			return nil, errQuery.because(nil)
		}
	}
	result := h.writer.Execute(ctx, cred, account, selection, request)
	report.Attempts += result.Attempts
	report.Code, report.Cause = result.Warning, result.Cause
	switch result.Problem {
	case "":
		return result.Response, nil
	case writes.Conflict:
		return nil, errWriteConflict.because(result.Cause)
	case writes.Uncertain:
		return nil, errWriteUncertain.because(result.Cause)
	case writes.Inactive:
		return nil, errAccountInactive.because(result.Cause)
	case writes.Token:
		return nil, tokenFailure(ctx, result.Cause)
	case writes.Budget:
		failure, _ := h.classify(ctx, nil, false, result.Cause)
		return nil, failure
	default:
		return nil, errInternal.because(result.Cause)
	}
}

func (h *Handler) fetchForWrite(ctx context.Context, accountID string, request olist.Request, attempts *int) *olist.Response {
	var report Report
	response, failure := h.fetch(ctx, nil, accountID, request, ratelimit.LaneReadThrough, &report)
	*attempts += report.Attempts
	if failure != nil {
		return nil
	}
	return response
}

func writeBody(r *http.Request, header http.Header, op catalog.Operation) ([]byte, *failure) {
	if r.ContentLength > writes.MaxBodyBytes {
		return nil, errWriteBodySize.because(nil)
	}
	if r.Header.Get("Content-Encoding") != "" {
		return nil, errWriteMedia.because(nil)
	}
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, writes.MaxBodyBytes+1))
	if err != nil {
		return nil, errWriteBody.because(err)
	}
	if len(body) > writes.MaxBodyBytes {
		return nil, errWriteBodySize.because(nil)
	}
	if len(body) == 0 {
		return nil, nil
	}
	if op.WriteMedia == "" {
		return nil, errUnexpectedWriteBody.because(nil)
	}
	contentTypes := r.Header.Values("Content-Type")
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if len(contentTypes) != 1 || err != nil || media != op.WriteMedia ||
		media == "multipart/form-data" && params["boundary"] == "" {
		return nil, errWriteMedia.because(nil)
	}
	if media == "application/json" && !json.Valid(body) {
		return nil, errWriteBody.because(nil)
	}
	header.Set("Content-Type", contentTypes[0])
	return body, nil
}
