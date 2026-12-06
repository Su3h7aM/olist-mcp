package fixture

import (
	"context"
	"net/netip"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// seedAudit creates a second demo operator and writes 60 administrative audit
// rows across account, credential, and user actions with spread timestamps.
func seedAudit(ctx context.Context, pool *pgxpool.Pool, store *storage.Store, accountIDs map[string]string, adminID string) error {
	if err := store.CreateUser(ctx, "operator", demoPasswordHash, storage.AuditEvent{
		ActorID: adminID, Action: "user.create", ClientIP: netip.MustParseAddr("127.0.0.1"),
	}); err != nil {
		return err
	}
	operator, err := store.UserByName(ctx, "operator")
	if err != nil {
		return err
	}
	credentials, err := store.ListCredentials(ctx)
	if err != nil {
		return err
	}
	accountSlugs := []string{"central", "east", "north", "riverside", "south", "valley", "west"}
	// actor is "admin", "operator" or "" for a request without a user; kind
	// names the target.
	samples := []struct{ action, kind, actor string }{
		{"account.add", "account", "admin"}, {"account.rename", "account", "operator"}, {"account.budget", "account", "admin"},
		{"account.credentials", "account", "operator"}, {"account.disable", "account", "operator"}, {"account.enable", "account", "admin"},
		{"account.authorize_start", "account", "operator"}, {"account.authorize", "account", "admin"},
		{"account.authorize_failed", "account", "operator"}, {"account.delete", "removed", "admin"},
		{"credential.create", "credential", "admin"}, {"credential.permissions", "credential", "operator"},
		{"credential.account_remove", "credential", "operator"}, {"credential.rate", "credential", "admin"},
		{"credential.revoke", "credential", "operator"}, {"user.create", "user", "admin"}, {"user.reset_password", "user", "admin"},
		{"user.login", "", "operator"}, {"user.login_denied", "", ""}, {"user.logout", "", "operator"},
	}
	const total = 60
	now := time.Now()
	batch := &pgx.Batch{}
	for i := range total {
		s := samples[i%len(samples)]
		age := total - i
		var actorID any
		switch s.actor {
		case "admin":
			actorID = adminID
		case "operator":
			actorID = operator.ID
		}
		var target string
		switch s.kind {
		case "account":
			target = accountIDs[accountSlugs[i%len(accountSlugs)]]
		case "credential":
			if len(credentials) > 0 {
				target = credentials[i%len(credentials)].ID
			}
		case "user":
			target = []string{operator.ID, adminID}[i%2]
		case "removed":
			target = "00000000-0000-0000-0000-000000000099"
		}
		batch.Queue(`INSERT INTO admin_audit(occurred_at, actor_id, action, target, client_ip) VALUES($1, $2::uuid, $3, $4, $5)`,
			now.Add(-time.Duration(age*age/2+age+1)*time.Minute), actorID, s.action, target, netip.MustParseAddr("192.0.2."+strconv.Itoa(10+i%6)))
	}
	results := pool.SendBatch(ctx, batch)
	defer results.Close()
	for range total {
		if _, err := results.Exec(); err != nil {
			return err
		}
	}
	return nil
}
