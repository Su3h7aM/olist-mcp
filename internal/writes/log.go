// Package writes records write intents and outcomes in the Gateway control database.
package writes

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// Key scopes a client request ID to the credential and the selected account.
// RequestID holds its digest because the raw value is supplied by the caller.
type Key struct {
	CredentialID, AccountID string
	RequestID               [sha256.Size]byte
}

// Intent identifies the request without storing its query or body.
type Intent struct {
	Key
	Fingerprint       [sha256.Size]byte
	OperationID, Path string
}

// Entry describes an intent that already occupies a key. A nil Response means
// the outcome is uncertain, which includes requests still in flight.
type Entry struct {
	Fingerprint [sha256.Size]byte
	Response    *olist.Response
}

type Log struct{ pool *pgxpool.Pool }

func NewLog(pool *pgxpool.Pool) *Log { return &Log{pool: pool} }

// Claim persists the intent before the caller may send to Olist. Only the
// caller that inserted the row can send. Losing a claim never frees the key.
func (l *Log) Claim(ctx context.Context, i Intent) (bool, error) {
	tag, err := l.pool.Exec(ctx, `INSERT INTO write_log (credential_id, account_id, request_key, fingerprint, operation_id, path)
 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (credential_id, account_id, request_key) DO NOTHING`,
		i.CredentialID, i.AccountID, i.RequestID[:], i.Fingerprint[:], i.OperationID, i.Path)
	return tag.RowsAffected() == 1, err
}

func (l *Log) releaseUnsent(ctx context.Context, k Key) error {
	_, err := l.pool.Exec(ctx, `DELETE FROM write_log
 WHERE credential_id=$1 AND account_id=$2 AND request_key=$3 AND finished_at IS NULL`,
		k.CredentialID, k.AccountID, k.RequestID[:])
	return err
}

func (l *Log) Find(ctx context.Context, k Key) (*Entry, error) {
	var entry Entry
	var fingerprint, headers, body []byte
	var status *int
	err := l.pool.QueryRow(ctx, `SELECT fingerprint, upstream_status, response_headers, response_body FROM write_log
 WHERE credential_id=$1 AND account_id=$2 AND request_key=$3`,
		k.CredentialID, k.AccountID, k.RequestID[:]).Scan(&fingerprint, &status, &headers, &body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	copy(entry.Fingerprint[:], fingerprint)
	if headers != nil {
		var header http.Header
		if err := json.Unmarshal(headers, &header); err != nil {
			return nil, err
		}
		entry.Response = &olist.Response{Status: *status, Header: header, Body: body}
	}
	return &entry, nil
}

// Finish records the result once. Pass a nil response for an uncertain write,
// and retain the status for audit if Olist sent one.
func (l *Log) Finish(ctx context.Context, k Key, status int, response *olist.Response) error {
	return finish(ctx, l.pool, k, status, response)
}

// CompleteOrder commits the result and the order's observation fence together.
// Replays of a committed result can then rely on the replica's freshness checks.
func (l *Log) CompleteOrder(ctx context.Context, k Key, response *olist.Response, orderID int64) (int64, error) {
	return l.completeObserved(ctx, k, response, orderID, nil)
}

func (l *Log) completeObserved(ctx context.Context, k Key, response *olist.Response, orderID int64, targets []refreshTarget) (int64, error) {
	var revision int64
	err := pgx.BeginFunc(ctx, l.pool, func(tx pgx.Tx) error {
		var err error
		revision, err = replica.ReserveRevision(ctx, tx)
		if err != nil {
			return err
		}
		if err := finish(ctx, tx, k, response.Status, response); err != nil {
			return err
		}
		if orderID > 0 {
			if err := replica.ConfirmOrderWrite(ctx, tx, k.AccountID, orderID, revision); err != nil {
				return err
			}
		}
		for _, target := range targets {
			if target.detail && target.id > 0 && target.op.ID != replica.GetOrder {
				if err := target.spec.ConfirmListWrite(ctx, tx, k.AccountID, target.id, revision); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return revision, err
}

type executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func finish(ctx context.Context, db executor, k Key, status int, response *olist.Response) error {
	var upstreamStatus *int
	if status >= 200 && status <= 599 {
		upstreamStatus = &status
	}
	var header, body []byte
	if response != nil {
		var err error
		if header, err = json.Marshal(response.Header); err != nil {
			return err
		}
		body = response.Body
		if body == nil {
			body = []byte{}
		}
	}
	tag, err := db.Exec(ctx, `UPDATE write_log SET finished_at=clock_timestamp(), upstream_status=$4, response_headers=$5, response_body=$6
 WHERE credential_id=$1 AND account_id=$2 AND request_key=$3 AND finished_at IS NULL`,
		k.CredentialID, k.AccountID, k.RequestID[:], upstreamStatus, header, body)
	if err == nil && tag.RowsAffected() != 1 {
		return errors.New("writes: intent is missing or already finished")
	}
	return err
}

// RecordLookup stores only the status from an uncertain write's read-back.
// Reading the target can help an operator but does not prove the write ran.
func (l *Log) RecordLookup(ctx context.Context, k Key, status int) error {
	_, err := l.pool.Exec(ctx, `UPDATE write_log SET lookup_status=$4
 WHERE credential_id=$1 AND account_id=$2 AND request_key=$3 AND finished_at IS NOT NULL AND response_body IS NULL`,
		k.CredentialID, k.AccountID, k.RequestID[:], status)
	return err
}

// DeleteObservation stores a confirmed delete. The tombstone carries the
// revision of the observation, so a list page that started before the delete
// cannot insert or revive the deleted record, even when the replica holds no row
// for it yet. A child cannot exist without its parent, so it only updates. An
// observation older than the stored row never deletes it, so a re-created
// record survives a delayed read-back of an earlier delete.
func DeleteObservation(ctx context.Context, db executor, account string, spec replica.ResourceSpec, id, parentID, revision int64) error {
	if spec.Parent.Name != "" {
		column, ok := spec.ParentColumn()
		if !ok || parentID <= 0 {
			return errors.New("writes: missing parent identity for child deletion")
		}
		_, err := db.Exec(ctx, `UPDATE `+spec.Table()+` SET deleted_at=statement_timestamp(),revision=$3
 WHERE account_id=$1 AND olist_id=$2 AND revision<=$3 AND deleted_at IS NULL
 AND `+column+` IN (SELECT id FROM `+spec.Parent.Table()+` WHERE account_id=$1 AND olist_id=$4)`,
			account, id, revision, parentID)
		return err
	}
	// A product delete can name a service, and a service delete can name an
	// ordinary product. Neither adds a service: only the services list does.
	if spec.Resource == replica.Products || spec.Resource == replica.Services {
		if _, err := db.Exec(ctx, `UPDATE `+replica.Services.Table()+` SET deleted_at=statement_timestamp(),revision=$3
 WHERE account_id=$1 AND olist_id=$2 AND revision<=$3`, account, id, revision); err != nil || spec.Resource == replica.Services {
			return err
		}
	}
	unless := ""
	if spec.Resource == replica.Products {
		unless = " WHERE NOT EXISTS (SELECT FROM " + replica.Services.Table() + " WHERE account_id=$1 AND olist_id=$2)"
	}
	// A table that keeps its record in raw needs a value; the tombstone has no record.
	rawColumn, rawValue := "", ""
	if spec.StoresRaw() {
		rawColumn, rawValue = "raw,", "'{}'::jsonb,"
	}
	_, err := db.Exec(ctx, `INSERT INTO `+spec.Table()+` AS r0 (account_id,olist_id,`+rawColumn+`revision,deleted_at)
 SELECT $1::uuid,$2::bigint,`+rawValue+`$3::bigint,statement_timestamp()`+unless+`
 ON CONFLICT (account_id,olist_id) DO UPDATE
 SET deleted_at=statement_timestamp(),revision=excluded.revision
 WHERE r0.revision IS NULL OR r0.revision <= excluded.revision`, account, id, revision)
	return err
}

const parentPageLimit = 100

func (l *Log) recordParentPage(ctx context.Context, account string, target refreshTarget, revision int64, body []byte, deleting bool) error {
	spec := target.spec
	page, err := spec.DecodePage(body, parentPageLimit, 0)
	if err != nil {
		return err
	}
	complete := !page.TotalUnknown && page.Page.Total <= parentPageLimit
	return pgx.BeginFunc(ctx, l.pool, func(tx pgx.Tx) error {
		if err := spec.StoreParentPage(ctx, tx, account, target.id, revision, page, complete); err != nil {
			return err
		}
		if deleting && complete {
			if id := absentDeletedChild(target, page); id > 0 {
				return DeleteObservation(ctx, tx, account, spec, id, target.id, revision)
			}
		}
		return nil
	})
}

// A confirmed DELETE and a complete parent page can prove deletion in one
// observation. Periodic scans still require two missing observations.
func absentDeletedChild(target refreshTarget, page replica.ListPage) int64 {
	child, ok := strings.CutPrefix(target.mutationPath, target.path+"/")
	if !ok || target.spec.Parent.Name == "" {
		return 0
	}
	id, err := strconv.ParseInt(child, 10, 64)
	if err != nil || id <= 0 || slices.ContainsFunc(page.Items, func(item json.RawMessage) bool { return readID(item, "id") == id }) {
		return 0
	}
	return id
}
