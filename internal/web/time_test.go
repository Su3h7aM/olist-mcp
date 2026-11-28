package web

import (
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestRelativeExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		at   time.Duration
		want string
	}{{6 * time.Hour, "expires in 6 h"}, {-2 * time.Hour, "expired 2 h ago"}, {72 * time.Hour, "expires in 3 d"}, {-10 * time.Second, "expired just now"}, {30 * time.Minute, "expires in 30 min"}} {
		if got := relativeExpiry(now.Add(c.at), now); got != c.want {
			t.Errorf("%v: got %q, want %q", c.at, got, c.want)
		}
	}
}

func TestSwitcherOrderAndDefault(t *testing.T) {
	account := func(slug, name string, status accounts.Status) storage.AccountSummary {
		return storage.AccountSummary{Account: accounts.Account{Slug: slug, Name: name, Status: status}}
	}
	list := []storage.AccountSummary{
		account("z", "beta", accounts.StatusActive),
		account("b", "Alpha", accounts.StatusDisabled),
		account("a", "alpha", accounts.StatusReauthorizationRequired),
	}
	var order []string
	for _, a := range sortedAccounts(list) {
		order = append(order, a.Slug)
	}
	if strings.Join(order, ",") != "a,b,z" {
		t.Fatalf("switcher order = %v", order)
	}
	if shared := sharedNames(list, accountName); !shared["alpha"] || shared["beta"] {
		t.Fatalf("shared names = %v", shared)
	}
	if defaultAccount(list).Slug != "a" {
		t.Fatal("the account that needs action is not the default")
	}
	if defaultAccount(list[:2]).Slug != "z" {
		t.Fatal("the first active account is not the default without accounts that need action")
	}
}
