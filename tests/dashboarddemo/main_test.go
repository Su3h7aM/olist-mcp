package main

import (
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/tests/dashboarddemo/fixture"
)

func TestProductionUserCreationRejectsDemoPassword(t *testing.T) {
	// Password policy must reject this input before calling the store.
	users := admin.NewUsers(new(storage.Store))
	err := users.Create(t.Context(), fixture.Username, []byte(fixture.Password))
	if got := admin.UserError(err); got != "password must contain at least 15 characters and at most 1024 bytes" {
		t.Fatalf("user creation returned %v, want the password policy error", err)
	}
}
