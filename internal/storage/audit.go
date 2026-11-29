package storage

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
)

type AuditEvent struct {
	ActorID             string
	Action              string
	Target              string
	ClientIP            netip.Addr
	fixedFiltersChanged string
}

func (s *Store) Audit(ctx context.Context, event AuditEvent) error {
	return writeAudit(ctx, s.pool, event)
}

func writeAudit(ctx context.Context, db rowQuerier, event AuditEvent) error {
	var id int64
	return db.QueryRow(ctx, `INSERT INTO admin_audit(actor_id,action,target,client_ip,fixed_filters_changed)
 VALUES(NULLIF($1,'')::uuid,$2,$3,$4,NULLIF($5,'')::jsonb) RETURNING id`, event.ActorID, event.Action, event.Target, event.ClientIP, event.fixedFiltersChanged).Scan(&id)
}

func (s *Store) audited(ctx context.Context, event AuditEvent, change func(pgx.Tx, *AuditEvent) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := change(tx, &event); err != nil {
			return err
		}
		return writeAudit(ctx, tx, event)
	})
}

// AuditEntry is one recorded administrative action, with the current names of
// its actor and target.
type AuditEntry struct {
	ID         int64
	OccurredAt time.Time
	// Actor is the username; empty for an action without a signed-in user.
	Actor  string
	Action string
	// Target is the ID of the object, or empty. TargetKind is "account",
	// "credential" or "user", and empty when the object no longer exists.
	// TargetRef names an account or credential in a dashboard address.
	Target, TargetKind, TargetName, TargetRef string
	ClientIP                                  string
}

// ListAudit returns administrative actions, newest first. With beforeID it
// returns the actions older than that one.
func (s *Store) ListAudit(ctx context.Context, beforeID int64, limit int) ([]AuditEntry, error) {
	rows, err := s.pool.Query(ctx, `SELECT l.id, l.occurred_at, COALESCE(actor.username, ''), l.action, l.target,
		CASE WHEN a.id IS NOT NULL THEN 'account' WHEN c.id IS NOT NULL THEN 'credential' WHEN u.id IS NOT NULL THEN 'user' ELSE '' END,
		COALESCE(a.name, c.name, u.username, ''), COALESCE(a.slug, c.id::text, ''), COALESCE(host(l.client_ip), '')
		FROM admin_audit l
		LEFT JOIN dashboard_users actor ON actor.id = l.actor_id
		LEFT JOIN accounts a ON a.id::text = l.target
		LEFT JOIN credentials c ON c.id::text = l.target
		LEFT JOIN dashboard_users u ON u.id::text = l.target
		WHERE $1 = 0 OR l.id < $1
		ORDER BY l.id DESC LIMIT $2`, beforeID, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit: %w", err)
	}
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[AuditEntry])
	if err != nil {
		return nil, fmt.Errorf("list audit: %w", err)
	}
	return entries, nil
}
