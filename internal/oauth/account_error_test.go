package oauth

import (
	"errors"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

func TestAccountErrorPreservesCause(t *testing.T) {
	for _, test := range []struct {
		cause  error
		target error
	}{
		{ErrNotAuthorized, accounts.ErrNotAuthorized},
		{ErrReauthorizationRequired, accounts.ErrNotAuthorized},
		{ErrRefreshUnavailable, accounts.ErrTemporary},
	} {
		err := accountError(test.cause)
		if !errors.Is(err, test.cause) || !errors.Is(err, test.target) {
			t.Errorf("accountError(%v) = %v", test.cause, err)
		}
	}
}
