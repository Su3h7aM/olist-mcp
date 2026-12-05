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

// seedAudit creates a second demo operator and writes ~60 administrative audit
// rows across account, credential, and user actions with spread timestamps.
func seedAudit(ctx context.Context, pool *pgxpool.Pool, store *storage.Store, accountIDs map[string]string, adminID string) error {
	if err := store.CreateUser(ctx, "operator", demoPasswordHash, storage.AuditEvent{
		ActorID:  adminID,
		Action:   "user.create",
		ClientIP: netip.MustParseAddr("127.0.0.1"),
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
	type sample struct {
		action string
		kind   string
		admin  bool
		anon   bool
	}
	samples := []sample{
		{action: "account.add", kind: "account", admin: true},
		{action: "account.rename", kind: "account"},
		{action: "account.budget", kind: "account", admin: true},
		{action: "account.credentials", kind: "account"},
		{action: "account.disable", kind: "account"},
		{action: "account.enable", kind: "account", admin: true},
		{action: "account.authorize_start", kind: "account"},
		{action: "account.authorize", kind: "account", admin: true},
		{action: "account.authorize_failed", kind: "account"},
		{action: "account.delete", kind: "removed", admin: true},
		{action: "credential.create", kind: "credential", admin: true},
		{action: "credential.permissions", kind: "credential"},
		{action: "credential.account_remove", kind: "credential"},
		{action: "credential.rate", kind: "credential", admin: true},
		{action: "credential.revoke", kind: "credential"},
		{action: "user.create", kind: "user", admin: true},
		{action: "user.reset_password", kind: "user", admin: true},
		{action: "user.login", kind: ""},
		{action: "user.login_denied", kind: "", anon: true},
		{action: "user.logout", kind: ""},
	}

	const total = 60
	now := time.Now()
	batch := &pgx.Batch{}
	for i := range total {
		s := samples[i%len(samples)]
		age := total - i
		occurredAt := now.Add(-time.Duration(age*age/2+age+1) * time.Minute)

		var actorID any
		switch {
		case s.anon:
			actorID = nil
		case s.admin:
			actorID = adminID
		default:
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
			if i%2 == 0 {
				target = operator.ID
			} else {
				target = adminID
			}
		case "removed":
			target = "00000000-0000-0000-0000-000000000099"
		}

		ip := netip.MustParseAddr("192.0.2." + strconv.Itoa(10+i%6))
		batch.Queue(
			`INSERT INTO admin_audit(occurred_at, actor_id, action, target, client_ip) VALUES($1, $2::uuid, $3, $4, $5)`,
			occurredAt, actorID, s.action, target, ip,
		)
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
