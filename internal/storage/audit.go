package storage

import (
	"context"
	"net/netip"

	"github.com/jackc/pgx/v5"
)

type AuditEvent struct {
	ActorID  string
	Action   string
	Target   string
	ClientIP netip.Addr
}

func (s *Store) Audit(ctx context.Context, event AuditEvent) error {
	return writeAudit(ctx, s.pool, event)
}

func writeAudit(ctx context.Context, db rowQuerier, event AuditEvent) error {
	var id int64
	return db.QueryRow(ctx, `INSERT INTO admin_audit(actor_id,action,target,client_ip)
 VALUES(NULLIF($1,'')::uuid,$2,$3,$4) RETURNING id`, event.ActorID, event.Action, event.Target, event.ClientIP).Scan(&id)
}

func (s *Store) audited(ctx context.Context, event AuditEvent, change func(pgx.Tx, *AuditEvent) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := change(tx, &event); err != nil {
			return err
		}
		return writeAudit(ctx, tx, event)
	})
}
