package proxy

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"slices"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

var errDocumentNotFound = failure{status: http.StatusNotFound, code: "not_found", message: "the document does not exist"}

// ReadDocument fetches a catalog document through the same policy and live
// request path as the HTTP mirror.
func (h *Handler) ReadDocument(ctx context.Context, cred *policy.Credential, path, account string, query url.Values) (*olist.Response, Report, string) {
	var report Report
	if accounts.ValidateSlug(account) == nil {
		report.RequestedAccount = account
	}
	op, _ := catalog.Find(http.MethodGet, path)
	document, ok := op.Document()
	if !ok {
		report.Status, report.Code = errDocumentNotFound.status, errDocumentNotFound.code
		return nil, report, errDocumentNotFound.message
	}
	report.OperationID = op.ID
	res, f := h.serveDocument(ctx, cred, target{
		op: op, accounts: []string{account}, parameters: query, read: olist.Request{Path: path},
	}, document, &report)
	if f != nil {
		report.Status, report.Code, report.Cause = f.status, f.code, f.cause
		return nil, report, f.message
	}
	report.Status = res.Status
	return res, report, ""
}

func (h *Handler) serveDocument(ctx context.Context, cred *policy.Credential, target target, document catalog.Document, report *Report) (*olist.Response, *failure) {
	selections, err := policy.Authorize(cred, policy.Request{
		OperationID: target.op.ID, Accounts: target.accounts, Parameters: target.parameters,
	})
	if err == policy.DeniedOperation || err == policy.UnknownAccount {
		return nil, errRouteNotAllowed.because(nil)
	}
	if err != nil {
		return nil, policyFailure(err)
	}
	selection := selections[0]
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	account, f := h.activeAccount(ctx, selection.Account)
	report.Account = account.Slug
	if f != nil {
		return nil, f
	}
	report.FixedFilters = selection.FixedFilters
	request := target.read
	request.RawQuery = url.Values(selection.Parameters).Encode()
	report.RecordRead(SourceLive)
	res, f := h.fetch(ctx, cred, account.ID, request, ratelimit.LaneLive, report)
	if f != nil {
		f.upstream = nil
		return nil, f
	}
	if res.Status == http.StatusNotFound {
		return nil, errDocumentNotFound.because(nil)
	}
	if res.Status >= http.StatusBadRequest {
		f := errBadResponse
		f.status = res.Status
		return nil, f.because(nil)
	}
	if !validDocument(res, document) {
		return nil, errBadResponse.because(nil)
	}
	return res, nil
}

func validDocument(res *olist.Response, document catalog.Document) bool {
	types := res.Header.Values("Content-Type")
	if res.Status != http.StatusOK || len(types) != 1 || res.Header.Get("Content-Range") != "" || res.Header.Get("Content-Encoding") != "" || len(res.Body) == 0 {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(types[0])
	if err != nil {
		return false
	}
	if document.Binary() {
		return mediaType == "application/pdf" || mediaType == "text/html" || mediaType == "image/png"
	}
	if mediaType != "application/json" {
		return false
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(res.Body, &object) != nil || object == nil {
		return false
	}
	found := false
	for _, field := range document.JSONFields {
		raw := object[field.Name]
		if field.Optional && (len(raw) == 0 || string(raw) == "null") {
			continue
		}
		if field.Array {
			var values []*string
			if json.Unmarshal(raw, &values) != nil || values == nil || slices.Contains(values, nil) {
				return false
			}
		} else {
			var value *string
			if json.Unmarshal(raw, &value) != nil || value == nil {
				return false
			}
		}
		found = true
	}
	return found
}
