package oauth

import (
	"errors"
	"net/url"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/Su3h7aM/olist-mcp/internal/retry"
)

func TestStoredTokens(t *testing.T) {
	obtained := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	token := func(extra map[string]any) *oauth2.Token {
		base := &oauth2.Token{
			AccessToken:  "access",
			RefreshToken: "refresh",
		}
		return base.WithExtra(extra)
	}
	// Large JSON numbers print with an exponent.
	got, err := storedTokens(token(map[string]any{"expires_in": float64(14400), "refresh_expires_in": float64(31536000)}), obtained)
	if err != nil || !got.AccessExpiry.Equal(obtained.Add(4*time.Hour)) || got.RefreshExpiry == nil || !got.RefreshExpiry.Equal(obtained.Add(365*24*time.Hour)) {
		t.Fatalf("storedTokens = %+v, %v", got, err)
	}
	form := token(nil).WithExtra(url.Values{"expires_in": {"60"}})
	if got, err := storedTokens(form, obtained); err != nil || got.RefreshExpiry != nil {
		t.Errorf("form response: %+v, %v", got, err)
	}
	for name, extra := range map[string]map[string]any{
		"no lifetime":      {},
		"zero lifetime":    {"expires_in": float64(0)},
		"negative":         {"expires_in": float64(-1)},
		"fraction":         {"expires_in": 1.5},
		"overflow":         {"expires_in": 1e19},
		"text":             {"expires_in": "soon"},
		"not a number":     {"expires_in": "NaN"},
		"bad refresh time": {"expires_in": float64(60), "refresh_expires_in": float64(-1)},
	} {
		if _, err := storedTokens(token(extra), obtained); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	incomplete := &oauth2.Token{
		AccessToken: "access",
	}
	if _, err := storedTokens(incomplete.WithExtra(map[string]any{"expires_in": float64(60)}), obtained); err == nil {
		t.Error("missing refresh token accepted")
	}
}

func TestClassifyTransportFailure(t *testing.T) {
	got := classifyRefresh(errors.New("private-detail"))
	if !got.transient || got.rejected || got.reason != "no usable response from the token endpoint" {
		t.Errorf("classifyRefresh = %+v", got)
	}
}

func TestRefreshConfigValidate(t *testing.T) {
	valid := RefreshConfig{
		Interval: time.Minute,
		Retry: retry.Policy{
			Attempts:  1,
			BaseDelay: time.Second,
			MaxDelay:  time.Second,
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*RefreshConfig){
		"negative access margin":   func(c *RefreshConfig) { c.AccessMargin = -1 },
		"negative deadline margin": func(c *RefreshConfig) { c.DeadlineMargin = -1 },
		"no interval":              func(c *RefreshConfig) { c.Interval = 0 },
		"no attempts":              func(c *RefreshConfig) { c.Retry.Attempts = 0 },
	} {
		config := valid
		change(&config)
		if err := config.Validate(); err == nil {
			t.Errorf("%s: Validate accepted the settings", name)
		}
	}
}
