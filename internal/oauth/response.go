package oauth

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"golang.org/x/oauth2"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// storedTokens converts a token response to the pair that the store keeps. The
// lifetimes start at obtained, a time before the request, so that a stored
// expiry is never late.
func storedTokens(token *oauth2.Token, obtained time.Time) (storage.Tokens, error) {
	access, err := lifetime(token, "expires_in")
	if err != nil {
		return storage.Tokens{}, err
	}
	if token.AccessToken == "" || token.RefreshToken == "" || access == 0 {
		return storage.Tokens{}, errors.New("incomplete token response")
	}
	refresh, err := lifetime(token, "refresh_expires_in")
	if err != nil {
		return storage.Tokens{}, err
	}
	stored := storage.Tokens{
		Access:       token.AccessToken,
		Refresh:      token.RefreshToken,
		AccessExpiry: obtained.Add(access),
		ObtainedAt:   obtained,
	}
	// Keycloak sends zero for a refresh token without an expiry.
	if refresh > 0 {
		expiry := obtained.Add(refresh)
		stored.RefreshExpiry = &expiry
	}
	return stored, nil
}

// lifetime reads a number of seconds from a token response. An absent field
// gives zero.
func lifetime(token *oauth2.Token, field string) (time.Duration, error) {
	value := token.Extra(field)
	if value == nil || value == "" {
		return 0, nil
	}
	// A JSON number arrives as a float, which can print with an exponent.
	seconds, err := strconv.ParseFloat(fmt.Sprint(value), 64)
	if err != nil || seconds != math.Trunc(seconds) || seconds < 0 || seconds > float64(math.MaxInt64/int64(time.Second)) {
		return 0, fmt.Errorf("invalid %s in token response", field)
	}
	return time.Duration(seconds) * time.Second, nil
}
