// Package proxy forwards allowlisted GET requests to Olist for one account. It
// checks each request, applies the budget of the account, retries failures that
// can pass and never gives a token to the caller.
//
// The handler refuses an Authorization header. The code that authenticates the
// caller must check the header and remove it before it calls the handler.
package proxy

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

var (
	// ErrAccountNotFound is the error of Accounts for an unknown slug.
	ErrAccountNotFound = errors.New("proxy: account not found")
	// ErrNotAuthorized is the error of TokenSource for an account that needs a
	// new authorization.
	ErrNotAuthorized = errors.New("proxy: account is not authorized")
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
	// when only a new authorization of the account can give one.
	Token(ctx context.Context, accountID string) (string, error)
	// Rejected reports that Olist answered 401 to the token. The next call to
	// Token must not return it again if a different token can be obtained.
	Rejected(ctx context.Context, accountID, token string) error
}

// Options are the dependencies and settings of the handler. All fields are
// required, except Jitter.
type Options struct {
	Accounts Accounts
	Tokens   TokenSource
	Client   *olist.Client
	Budgets  *ratelimit.Registry
	Retry    RetryPolicy
	// Timeout limits one caller request, with all its waits and attempts.
	Timeout time.Duration
	// Jitter returns a random duration from zero up to, but not including, its
	// argument, which is positive. Nil selects a uniform random value.
	Jitter func(time.Duration) time.Duration
}

type handler struct {
	routes   routeList
	accounts Accounts
	tokens   TokenSource
	client   *olist.Client
	budgets  *ratelimit.Registry
	retry    RetryPolicy
	timeout  time.Duration
	jitter   func(time.Duration) time.Duration
}

// New returns the handler of GET PathPrefix{slug}/{route}, or an error if the
// options are not valid.
func New(o Options) (http.Handler, error) {
	if o.Accounts == nil || o.Tokens == nil || o.Client == nil || o.Budgets == nil {
		return nil, errors.New("proxy: Accounts, Tokens, Client and Budgets are required")
	}
	if o.Timeout <= 0 {
		return nil, errors.New("proxy: Timeout must be positive")
	}
	if err := o.Retry.validate(); err != nil {
		return nil, err
	}
	routes, err := parseRoutes(routeData)
	if err != nil {
		return nil, err
	}
	if o.Jitter == nil {
		o.Jitter = rand.N[time.Duration]
	}
	return &handler{
		routes:   routes,
		accounts: o.Accounts,
		tokens:   o.Tokens,
		client:   o.Client,
		budgets:  o.Budgets,
		retry:    o.Retry,
		timeout:  o.Timeout,
		jitter:   o.Jitter,
	}, nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	slug, request, f := parseRequest(h.routes, r)
	if f != nil {
		f.write(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()

	account, f := h.activeAccount(ctx, slug)
	if f != nil {
		f.write(w)
		return
	}
	res, f := h.fetch(ctx, account.ID, request)
	if f != nil {
		f.write(w)
		return
	}
	forward(w, res)
}

// activeAccount resolves a slug to an account that can read from Olist.
func (h *handler) activeAccount(ctx context.Context, slug string) (accounts.Account, *failure) {
	account, err := h.accounts.BySlug(ctx, slug)
	f := errAccountLookup
	switch {
	case err == nil && account.Status == accounts.StatusActive:
		return account, nil
	case err == nil:
		f = errAccountInactive
	case errors.Is(err, ErrAccountNotFound):
		f = errNoAccount
	case ctx.Err() != nil:
		f = contextFailure(ctx)
	}
	return accounts.Account{}, &f
}

// forward writes an upstream response with its status and body unchanged.
func forward(w http.ResponseWriter, res *olist.Response) {
	header := w.Header()
	// A nil value stops net/http from the guess of a type.
	header["Content-Type"] = nil
	for _, name := range forwardedResponseHeaders {
		if values := res.Header.Values(name); len(values) > 0 {
			header[http.CanonicalHeaderKey(name)] = values
		}
	}
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(res.Status)
	// A write error means that the caller is gone. There is no one to tell.
	_, _ = w.Write(res.Body)
}
