package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

const (
	idempotencyHeader = "Idempotency-Key"
	maxWriteBody      = 2 << 20
)

func (h *Handler) write(ctx context.Context, r *http.Request, cred *policy.Credential, target target, selection policy.Selection, report *Report) (*olist.Response, *failure) {
	account, accountFailure := h.activeAccount(ctx, selection.Account)
	report.Account = account.Slug
	report.FixedFilters = selection.FixedFilters
	if accountFailure != nil && account.Status != accounts.StatusReauthorizationRequired {
		return nil, accountFailure
	}

	keys := r.Header.Values(idempotencyHeader)
	if len(keys) != 1 || !validWriteKey(keys[0]) {
		return nil, errWriteKey.because(nil)
	}
	request := target.read
	request.RawQuery = url.Values(selection.Parameters).Encode()
	body, f := writeBody(r, request.Header)
	if f != nil {
		return nil, f
	}
	// The request has already passed policy. The fingerprint uses the effective
	// query, including any fixed parameters, and the exact body bytes.
	fingerprint, err := json.Marshal(struct {
		Method, Path, Query string
		Header              http.Header
		Body                [sha256.Size]byte
	}{target.op.Method, request.Path, request.RawQuery, request.Header, sha256.Sum256(body)})
	if err != nil {
		return nil, errInternal.because(err)
	}
	intent := writes.Intent{
		Key:         writes.Key{CredentialID: cred.ID, AccountID: account.ID, RequestID: sha256.Sum256([]byte(keys[0]))},
		Fingerprint: sha256.Sum256(fingerprint), OperationID: target.op.ID, Path: request.Path,
	}
	entry, err := h.writeLog.Find(ctx, intent.Key)
	if err != nil {
		return nil, errInternal.because(err)
	}
	if entry != nil {
		return replayWrite(entry, intent)
	}
	if accountFailure != nil {
		return nil, accountFailure
	}

	request.Token, f = h.token(ctx, account.ID)
	if f != nil {
		return nil, f
	}
	if err := h.credLimits.Wait(ctx, cred.ID, account.ID, cred.RatePerMinute); err != nil {
		f, _ := h.classify(ctx, nil, false, err)
		return nil, f
	}
	budget := h.budgets.For(account.ID)
	release, err := budget.Acquire(ctx, ratelimit.LaneWrite)
	if err != nil {
		f, _ := h.classify(ctx, nil, false, err)
		return nil, f
	}
	defer release()
	claimed, err := h.writeLog.Claim(ctx, intent)
	if err != nil {
		return nil, errInternal.because(err)
	}
	if !claimed {
		entry, err := h.writeLog.Find(ctx, intent.Key)
		if err != nil {
			return nil, errInternal.because(err)
		}
		return replayWrite(entry, intent)
	}

	report.Attempts++
	res, err := h.client.Write(ctx, target.op.Method, request, body)
	status := 0
	if res != nil {
		status = res.Status
		budget.Observe(ratelimit.LaneWrite, status, res.Header)
	}
	release()
	return h.finishWrite(ctx, intent, request.Token, status, res, err, report)
}

func (h *Handler) finishWrite(ctx context.Context, intent writes.Intent, token string, status int, res *olist.Response, sendErr error, report *Report) (*olist.Response, *failure) {
	// A timeout or disconnect must not cancel the result update. The durable
	// intent also protects the key if the process stops or the database fails.
	dbCtx := context.WithoutCancel(ctx)
	persistCtx, cancel := context.WithTimeout(dbCtx, 2*time.Second)
	defer cancel()
	if sendErr != nil || status >= http.StatusInternalServerError || status < http.StatusOK || status >= http.StatusMultipleChoices && status < http.StatusBadRequest || echoes(res, token) {
		err := h.writeLog.Finish(persistCtx, intent.Key, status, nil)
		if err == nil {
			h.lookupUncertainWrite(ctx, intent, report)
			err = sendErr
		}
		return nil, errWriteUncertain.because(err)
	}
	header := make(http.Header)
	for _, name := range forwardedResponseHeaders {
		if values := res.Header.Values(name); len(values) != 0 {
			header[http.CanonicalHeaderKey(name)] = values
		}
	}
	res.Header = header
	var orderID, revision int64
	if status < http.StatusMultipleChoices && h.replicaRecorder != nil {
		orderID = writtenOrderID(intent.Path, intent.OperationID, res.Body)
	}
	if orderID > 0 {
		var err error
		revision, err = h.writeLog.CompleteOrder(persistCtx, intent.Key, res, orderID)
		if err == nil {
			h.refreshWrittenOrder(ctx, intent.AccountID, orderID, revision, report)
			return res, nil
		}
		reportWriteReplicaFailure(report, err)
		fallbackCtx, stop := context.WithTimeout(dbCtx, 2*time.Second)
		defer stop()
		persistCtx = fallbackCtx
	}
	// Keep the Olist result if the replica fence could not be committed.
	if err := h.writeLog.Finish(persistCtx, intent.Key, status, res); err != nil {
		report.Code, report.Cause = "write_log_failed", err
	}
	if orderID > 0 {
		h.refreshWrittenOrder(ctx, intent.AccountID, orderID, revision, report)
	}
	return res, nil
}

func replayWrite(entry *writes.Entry, intent writes.Intent) (*olist.Response, *failure) {
	if entry != nil && entry.Fingerprint != intent.Fingerprint {
		return nil, errWriteConflict.because(nil)
	}
	if entry == nil || entry.Response == nil {
		return nil, errWriteUncertain.because(nil)
	}
	return entry.Response, nil
}

func validWriteKey(key string) bool {
	return len(key) > 0 && len(key) <= 128 && !strings.ContainsFunc(key, func(r rune) bool {
		return !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || r == '-' || r == '.' || r == '_')
	})
}

func writeBody(r *http.Request, header http.Header) ([]byte, *failure) {
	if r.ContentLength > maxWriteBody {
		return nil, errWriteBodySize.because(nil)
	}
	if r.Header.Get("Content-Encoding") != "" {
		return nil, errWriteMedia.because(nil)
	}
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWriteBody+1))
	if err != nil {
		return nil, errWriteBody.because(err)
	}
	if len(body) > maxWriteBody {
		return nil, errWriteBodySize.because(nil)
	}
	if len(body) == 0 {
		return nil, nil
	}
	contentTypes := r.Header.Values("Content-Type")
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if len(contentTypes) != 1 || media != "application/json" {
		return nil, errWriteMedia.because(nil)
	}
	if !json.Valid(body) {
		return nil, errWriteBody.because(nil)
	}
	header.Set("Content-Type", contentTypes[0])
	return body, nil
}
