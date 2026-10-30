package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// WriteContactPersons upserts one page; other pages are not removed.
func WriteContactPersons(ctx context.Context, db *sql.DB, account string, contactID int64, items []json.RawMessage, now time.Time) (Result, error) {
	if account == "" || contactID <= 0 {
		return Result{}, fmt.Errorf("replicaingest: account and contact id required")
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	if err = ensureStubs(ctx, tx, account, []Stub{{Table: "contacts", ID: contactID}}, nowText(now)); err != nil {
		return Result{}, err
	}
	for _, raw := range items {
		var p struct {
			ID       *int64  `json:"id"`
			Nome     *string `json:"nome"`
			Telefone *string `json:"telefone"`
			Ramal    *string `json:"ramal"`
			Email    *string `json:"email"`
			Setor    *string `json:"setor"`
		}
		if err = json.Unmarshal(raw, &p); err != nil {
			return Result{}, err
		}
		if p.ID == nil || *p.ID <= 0 {
			return Result{}, fmt.Errorf("replicaingest: contact person id required")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO contact_persons(account_id,contact_id,person_id,nome,telefone,ramal,email,setor,list_seen_at) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(account_id,contact_id,person_id) DO UPDATE SET nome=excluded.nome,telefone=excluded.telefone,ramal=excluded.ramal,email=excluded.email,setor=excluded.setor,list_seen_at=excluded.list_seen_at`, account, contactID, p.ID, p.Nome, p.Telefone, p.Ramal, p.Email, p.Setor, nowText(now))
		if err != nil {
			return Result{}, err
		}
	}
	return Result{}, tx.Commit()
}
