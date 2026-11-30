// Package proxy serves the Olist mirror. It checks each request, applies the
// account budget and keeps Olist tokens inside the Gateway.
//
// The handler refuses an Authorization header. The code that authenticates the
// caller must check the header and remove it before it calls the handler.
package proxy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

var (
	// ErrAccountNotFound is the error of Accounts for an unknown slug.
	ErrAccountNotFound = errors.New("proxy: account not found")
	// ErrNotAuthorized is the error of TokenSource for an account that needs a
	// new authorization.
	ErrNotAuthorized = errors.New("proxy: account is not authorized")
	// ErrTemporary is the error of TokenSource when the provider cannot give a
	// token now and a later request can work (D0039).
	ErrTemporary = errors.New("proxy: no token can be obtained now")
)

// Accounts finds the registered accounts.
type Accounts interface {
	// BySlug returns the account with the slug, in any status. The error
	// matches ErrAccountNotFound when no account has the slug.
	BySlug(ctx context.Context, slug string) (accounts.Account, error)
}

// TokenSource gives the access tokens of the accounts (D0037).
type TokenSource interface {
	// Token returns a valid access token. The error matches ErrNotAuthorized
	// when only a new authorization of the account can give one, and
	// ErrTemporary when the provider fails for the moment.
	Token(ctx context.Context, accountID string) (string, error)
	// Rejected reports that Olist answered 401 to the token. The next call to
	// Token must not return it again if a different token can be obtained.
	Rejected(ctx context.Context, accountID, token string) error
}

// Options contains the dependencies and settings of the handler.
type Options struct {
	Accounts         Accounts
	Tokens           TokenSource
	Client           *olist.Client
	Budgets          *ratelimit.Registry
	CredentialLimits *ratelimit.CredentialLimiter
	ReplicaReader    ReplicaReader
	ReplicaRecorder  ReplicaRecorder
	// ReplicaReadFailed reports a replica read error before the live fallback.
	ReplicaReadFailed func(context.Context)
	WriteLog          *writes.Log
	Retry             RetryPolicy
	// Timeout limits one caller request, with all its waits and attempts.
	Timeout time.Duration
	// Jitter returns a random duration from zero up to, but not including, its
	// argument, which is positive. Nil selects a uniform random value.
	Jitter func(time.Duration) time.Duration
	// Now returns the current time, to read a Retry-After date. Nil selects
	// the system clock.
	Now func() time.Time
	// Report receives the result of each request, after the answer. The context
	// is the one of the caller request. Nil reports nothing.
	Report func(context.Context, Report)
}

// Handler serves the mirror and shares its upstream reads with background sync.
type Handler struct {
	accounts          Accounts
	tokens            TokenSource
	client            *olist.Client
	budgets           *ratelimit.Registry
	credLimits        *ratelimit.CredentialLimiter
	replicaReader     ReplicaReader
	replicaRecorder   ReplicaRecorder
	replicaReadFailed func(context.Context)
	writer            *writes.Service
	retry             RetryPolicy
	timeout           time.Duration
	jitter            func(time.Duration) time.Duration
	now               func() time.Time
	report            func(context.Context, Report)
}

// New returns the handler of PathPrefix{route}, or an error if the
// options are not valid.
func New(o Options) (*Handler, error) {
	if o.Accounts == nil || o.Tokens == nil || o.Client == nil || o.Budgets == nil {
		return nil, errors.New("proxy: Accounts, Tokens, Client and Budgets are required")
	}
	if o.Timeout <= 0 {
		return nil, errors.New("proxy: Timeout must be positive")
	}
	if err := o.Retry.Validate(); err != nil {
		return nil, fmt.Errorf("proxy: Retry: %w", err)
	}
	if o.CredentialLimits == nil {
		o.CredentialLimits = ratelimit.NewCredentialLimiter(nil)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.ReplicaReadFailed == nil {
		o.ReplicaReadFailed = func(context.Context) {}
	}
	if o.Report == nil {
		o.Report = func(context.Context, Report) {}
	}
	h := &Handler{
		accounts:          o.Accounts,
		tokens:            o.Tokens,
		client:            o.Client,
		budgets:           o.Budgets,
		credLimits:        o.CredentialLimits,
		replicaReader:     o.ReplicaReader,
		replicaRecorder:   o.ReplicaRecorder,
		replicaReadFailed: o.ReplicaReadFailed,
		retry:             o.Retry,
		timeout:           o.Timeout,
		jitter:            o.Jitter,
		now:               o.Now,
		report:            o.Report,
	}
	if o.WriteLog != nil {
		h.writer = writes.NewService(o.WriteLog, o.Tokens.Token, o.Client, o.Budgets, o.CredentialLimits, h.fetchForWrite, o.ReplicaRecorder)
	}
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var report Report
	if res, f := h.serve(r, &report); f != nil {
		report.Status, report.Code, report.Cause = f.status, f.code, f.cause
		if r.Method == http.MethodGet && f.upstream != nil {
			report.Status = f.upstream.Status
			forward(w, f.upstream)
		} else {
			if f.status == http.StatusMethodNotAllowed {
				rest, _ := strings.CutPrefix(r.URL.EscapedPath(), PathPrefix)
				w.Header().Set("Allow", h.allowedMethods("/"+rest))
			}
			f.write(w)
		}
	} else {
		report.Status = res.Status
		if document, live := catalog.DocumentByOperation(report.OperationID); live {
			w.Header().Set("Cache-Control", "no-store")
			if document.Binary() {
				w.Header().Set("Content-Security-Policy", "sandbox")
			}
		}
		forward(w, res)
	}
	h.report(r.Context(), report)
}

func (h *Handler) allowedMethods(path string) string {
	var methods []string
	for _, method := range [...]string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		op, ok := catalog.Find(method, path)
		if ok && (op.MirrorRead() || h.writer != nil && op.MirrorWrite()) {
			methods = append(methods, method)
		}
	}
	return strings.Join(methods, ", ")
}

func (h *Handler) serve(r *http.Request, report *Report) (*olist.Response, *failure) {
	cred, ok := CredentialFromContext(r.Context())
	if !ok {
		return nil, errUnauthorized.because(nil)
	}
	target, f := parseRequest(r)
	report.Route = target.op.Path
	report.OperationID = target.op.ID
	var requested []string
	for _, slug := range target.accounts {
		if accounts.ValidateSlug(slug) == nil {
			requested = append(requested, slug)
		}
	}
	report.RequestedAccount = strings.Join(requested, ",")
	if f != nil {
		return nil, f
	}
	if document, ok := target.op.Document(); ok {
		res, failure := h.serveDocument(r.Context(), cred, target, document, report)
		if failure == nil && !document.Binary() {
			return tagDetail(res, report.Account)
		}
		return res, failure
	}
	isWrite := target.op.Method != http.MethodGet
	selections, err := policy.Authorize(cred, policy.Request{OperationID: target.op.ID, Accounts: target.accounts, Parameters: target.parameters})
	if isWrite && (h.writer == nil || !target.op.MirrorWrite()) && (err == nil || errors.Is(err, policy.DeniedOperation)) {
		return nil, errMethodNotAllowed.because(nil)
	}
	if err != nil {
		return nil, policyFailure(err)
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()

	if isWrite {
		return h.write(ctx, r, cred, target, selections[0], report)
	}
	accountIDs := make([]string, 0, len(selections))
	resolved := make([]string, 0, len(selections))
	for _, selection := range selections {
		account, failure := h.activeAccount(ctx, selection.Account)
		if account.Slug != "" {
			resolved = append(resolved, account.Slug)
		}
		if failure != nil {
			report.Account = strings.Join(resolved, ",")
			return nil, failure
		}
		accountIDs = append(accountIDs, account.ID)
	}
	report.Account = strings.Join(resolved, ",")
	if len(selections) > 1 {
		return h.merge(ctx, cred, target, accountIDs, selections, report)
	}
	selection := selections[0]
	if len(selection.FixedFilters) != 0 {
		report.FixedFilters = selection.FixedFilters
	}
	res, f := h.readAccount(ctx, cred, accountIDs[0], target, url.Values(selection.Parameters), report)
	if f != nil || res.Status != http.StatusOK {
		return res, f
	}
	if target.op.ID == replica.ListCategoryTree {
		return tagCategoryTree(res, selection.Account)
	}
	if target.op.List {
		return tagList(res, selection.Account)
	}
	return tagDetail(res, selection.Account)
}

func policyFailure(err error) *failure {
	switch err {
	case policy.Unauthenticated:
		return errUnauthorized.because(nil)
	case policy.UnknownAccount:
		return errNoAccount.because(nil)
	case policy.AccountCount:
		return errAccountCount.because(nil)
	case policy.DeniedOperation:
		return errOperationDenied.because(nil)
	case policy.InvalidParams:
		return errQuery.because(nil)
	case policy.FixedOverride:
		return errFilterOverride.because(nil)
	}
	return errInternal.because(err)
}

// activeAccount resolves a slug to an account that can read from Olist. It also
// returns an account that exists but cannot read.
func (h *Handler) activeAccount(ctx context.Context, slug string) (accounts.Account, *failure) {
	account, err := h.accounts.BySlug(ctx, slug)
	switch {
	case err == nil && account.Status == accounts.StatusActive:
		return account, nil
	case err == nil:
		return account, errAccountInactive.because(nil)
	case errors.Is(err, ErrAccountNotFound):
		return accounts.Account{}, errNoAccount.because(nil)
	case ctx.Err() != nil:
		return accounts.Account{}, contextFailure(ctx).because(err)
	}
	return accounts.Account{}, errAccountLookup.because(err)
}

// forward writes an upstream response with its status and body unchanged.
func forward(w http.ResponseWriter, res *olist.Response) {
	header := w.Header()
	// A nil value stops net/http from the guess of a type.
	header["Content-Type"] = nil
	res.CopyPublicHeaders(header)
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(res.Status)
	// A write error means that the caller is gone. There is no one to tell.
	_, _ = w.Write(res.Body)
}
