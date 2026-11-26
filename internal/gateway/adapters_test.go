package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type fakeReader struct{ err error }

func (f fakeReader) AccountBySlug(_ context.Context, slug string) (accounts.Account, error) {
	return accounts.Account{Slug: slug}, f.err
}

func TestAccountLookup(t *testing.T) {
	other := errors.New("fake database failure")
	for name, tc := range map[string]struct {
		err      error
		notFound bool
	}{
		"found":   {},
		"unknown": {err: fmt.Errorf("read: %w", storage.ErrNotFound), notFound: true},
		"failure": {err: other},
	} {
		account, err := accountLookup{fakeReader{tc.err}}.BySlug(context.Background(), "empresa_01")
		if account.Slug != "empresa_01" || !errors.Is(err, tc.err) || errors.Is(err, proxy.ErrAccountNotFound) != tc.notFound {
			t.Errorf("%s: BySlug = %+v, %v", name, account, err)
		}
	}
}

type fakeAuthorizer struct{ err error }

func (f fakeAuthorizer) Token(context.Context, string) (string, error)  { return "fake-token", f.err }
func (f fakeAuthorizer) Rejected(context.Context, string, string) error { return f.err }
func (f fakeAuthorizer) Callback(http.ResponseWriter, *http.Request)    {}

func TestTokenSource(t *testing.T) {
	other := errors.New("fake failure")
	for name, tc := range map[string]struct {
		err           error
		notAuthorized bool
		temporary     bool
	}{
		"success":                  {},
		"not authorized":           {err: oauth.ErrNotAuthorized, notAuthorized: true},
		"reauthorization required": {err: fmt.Errorf("refresh: %w", oauth.ErrReauthorizationRequired), notAuthorized: true},
		"unavailable":              {err: oauth.ErrRefreshUnavailable, temporary: true},
		"failure":                  {err: other},
	} {
		source := tokenSource{fakeAuthorizer{tc.err}}
		_, tokenErr := source.Token(context.Background(), "id")
		rejectedErr := source.Rejected(context.Background(), "id", "fake-token")
		for _, err := range []error{tokenErr, rejectedErr} {
			if !errors.Is(err, tc.err) || errors.Is(err, proxy.ErrNotAuthorized) != tc.notAuthorized || errors.Is(err, proxy.ErrTemporary) != tc.temporary {
				t.Errorf("%s: error = %v", name, err)
			}
		}
	}
}
