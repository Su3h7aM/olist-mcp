package proxy

import (
	"context"
	"mime"
	"net/http"
	"net/url"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

const (
	invoiceDocumentOperation = "ObterComprovanteNotaFiscalAction"
	invoiceDetailOperation   = "ObterNotaFiscalAction"
)

func mirrorRead(op catalog.Operation) bool {
	return op.Method == http.MethodGet && (op.JSON || op.ID == invoiceDocumentOperation)
}

func (t target) authorize(cred *policy.Credential) ([]policy.Selection, error) {
	request := policy.Request{OperationID: t.op.ID, Accounts: t.accounts, Parameters: t.parameters}
	if t.op.ID != invoiceDocumentOperation {
		return policy.Authorize(cred, request)
	}
	if err := policy.ValidateParameters(t.op, t.parameters); err != nil {
		return nil, policy.InvalidParams
	}
	// The current policy stores operation grants. Use the parent invoice
	// detail grant until the policy stores module grants.
	request.OperationID, request.Parameters = invoiceDetailOperation, nil
	return policy.Authorize(cred, request)
}

func (h *Handler) readDocument(ctx context.Context, cred *policy.Credential, accountID string, request olist.Request, query url.Values, report *Report) (*olist.Response, *failure) {
	request.RawQuery = query.Encode()
	report.RecordRead(SourceLive)
	res, f := h.fetch(ctx, cred, accountID, request, ratelimit.LaneLive, report)
	if f != nil {
		// Only validated document bodies can go through this route.
		f.upstream = nil
		return nil, f
	}
	if res.Status >= http.StatusBadRequest {
		f := errBadResponse
		f.status = res.Status
		return nil, f.because(nil)
	}
	types := res.Header.Values("Content-Type")
	if res.Status != http.StatusOK || len(types) != 1 || res.Header.Get("Content-Range") != "" || res.Header.Get("Content-Encoding") != "" {
		return nil, errBadResponse.because(nil)
	}
	mediaType, _, err := mime.ParseMediaType(types[0])
	if err != nil {
		return nil, errBadResponse.because(nil)
	}
	switch mediaType {
	case "application/pdf", "text/html", "image/png":
		return res, nil
	default:
		return nil, errBadResponse.because(nil)
	}
}
