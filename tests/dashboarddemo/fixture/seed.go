package fixture

import (
	"context"
	"net/netip"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/tests/demo"
)

const (
	Username = "admin"
	Password = "admin"
	// This fixture lets the demo use a short password with the normal login verifier.
	demoPasswordHash = "$argon2id$v=19$m=19456,t=2,p=1$b2xpc3QtZGVtby1sb2dpbg$Ile3Szow/zYdoJdxM5MZHgvfHpWitCqwPuUbCi1UOT8"
)

// Seed fills the database and returns the credential tokens by name.
func Seed(ctx context.Context, env *demo.Env) (map[string]string, error) {
	pool, store := env.Pool(), env.Store
	if err := store.CreateUser(ctx, Username, demoPasswordHash, storage.AuditEvent{Action: "user.create"}); err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, example := range []struct {
		slug, name string
		status     accounts.Status
		failure    accounts.Failure
		// edited saves new credentials after the authorization, so the
		// account shows them as not verified yet.
		edited bool
	}{
		{"central", "Central Warehouse", accounts.StatusActive, "", false},
		{"east", "East Depot", accounts.StatusActive, "", true},
		{"north", "North Outlet", accounts.StatusPendingAuthorization, "", false},
		{"north_annex", "North Outlet", accounts.StatusPendingAuthorization, "", false},
		{"riverside", "Riverside Store", accounts.StatusReauthorizationRequired, "", false},
		{"south", "South Outlet", accounts.StatusDisabled, "", false},
		{"valley", "Valley Distribution Centre for Marketplace Orders", accounts.StatusActive, "", false},
		{"west", "West Kiosk", accounts.StatusPendingAuthorization, accounts.FailureClient, false},
	} {
		clientID := "review-" + example.slug
		account, err := env.AddAccount(ctx, example.slug, example.name, clientID)
		if err != nil {
			return nil, err
		}
		ids[account.Slug] = account.ID
		if example.slug == "central" {
			weekdays := accounts.WeekdaySet(time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday)
			schedule := &accounts.Schedule{BaseShare: 80, Ranges: []accounts.Range{
				{Days: weekdays, Start: 8 * 60, End: 18 * 60, Percent: 25},
			}}
			if _, err := store.UpdateBudgetSchedule(ctx, account.Slug, schedule, storage.AuditEvent{Action: "account.budget"}); err != nil {
				return nil, err
			}
		}
		if example.failure != "" {
			if err := store.RecordAuthorizationFailure(ctx, account.ID, example.failure, storage.AuditEvent{}); err != nil {
				return nil, err
			}
		}
		switch example.status {
		case accounts.StatusDisabled:
			if err := store.Disable(ctx, account.Slug); err != nil {
				return nil, err
			}
		case accounts.StatusActive, accounts.StatusReauthorizationRequired:
			now := time.Now()
			accessExpiry, refreshExpiry := now.Add(4*time.Hour), now.Add(24*time.Hour)
			if example.status == accounts.StatusReauthorizationRequired {
				accessExpiry, refreshExpiry = now.Add(-time.Hour), now.Add(-time.Minute)
			}
			if err := env.Authorize(ctx, account.ID, clientID, accessExpiry, refreshExpiry); err != nil {
				return nil, err
			}
			if example.status == accounts.StatusReauthorizationRequired {
				state, err := store.TokenState(ctx, account.ID)
				if err != nil {
					return nil, err
				}
				if _, err := store.RequireReauthorization(ctx, storage.TokenRef{AccountID: account.ID, Version: state.Version}); err != nil {
					return nil, err
				}
			}
		}
		if example.edited {
			if err := store.UpdateClientCredentials(ctx, account.Slug, clientID, nil, storage.AuditEvent{}); err != nil {
				return nil, err
			}
		}
	}
	if err := seedSync(ctx, pool, ids); err != nil {
		return nil, err
	}
	user, err := store.UserByName(ctx, Username)
	if err != nil {
		return nil, err
	}
	tokens, err := seedCredentials(ctx, store, admin.Actor{ID: user.ID, ClientIP: netip.MustParseAddr("127.0.0.1")})
	if err != nil {
		return nil, err
	}
	credentials, err := store.ListCredentials(ctx)
	if err != nil {
		return nil, err
	}
	if err := seedAccessLog(ctx, store, credentials); err != nil {
		return nil, err
	}
	return tokens, seedAudit(ctx, pool, store, ids, user.ID, credentials)
}
