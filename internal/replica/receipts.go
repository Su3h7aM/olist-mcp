package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

var receiptFieldNames = strings.Fields("id data idConta tipo valorPago valorTaxa valorJuro valorDesconto valorAcrescimo")

func decodeReceiptArray(body []byte) (ListPage, error) {
	return decodeResourceArray(body, 0, func(item []byte) (int64, error) {
		_, id, err := receiptFields(item)
		return id, err
	})
}

func receiptFields(body []byte) (fields, int64, error) {
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		return nil, 0, errors.New("invalid receipt identity")
	}
	for name := range f {
		if !slices.Contains(receiptFieldNames, name) {
			return nil, 0, errors.New("unknown receipt field")
		}
	}
	return f, f.id("id"), nil
}

func validateReceiptParent(f fields, parentID int64) error {
	raw, exists := f["idConta"]
	if !exists {
		return nil
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || value != strconv.FormatInt(parentID, 10) {
		return errors.New("receipt parent does not match its route")
	}
	return nil
}

func (r Resource) storeReceiptDetail(ctx context.Context, tx Tx, account string, parentID, revision int64, body []byte) error {
	return r.storeReceiptCollection(ctx, tx, account, parentID, 0, revision, body)
}

func (r Resource) storeReceiptChild(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64, body []byte) error {
	return r.storeReceiptCollection(ctx, tx, account, parentID, parentRevision, revision, body)
}

func (r Resource) storeReceiptCollection(ctx context.Context, tx Tx, account string, upstreamID, parentRevision, revision int64, body []byte) error {
	page, err := decodeReceiptArray(body)
	if err != nil {
		return err
	}
	spec, ok := ResourceByName(r.Name)
	if !ok || spec.Parent.Name == "" {
		return errors.New("receipt has no registered parent")
	}
	parentColumn := ""
	for _, relation := range spec.Relations {
		if relation.Target == spec.Parent {
			parentColumn = relation.Column
			break
		}
	}
	if parentColumn == "" {
		return errors.New("receipt has no registered parent relation")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	var parentLocalID, currentParentRevision, currentReceiptsRevision int64
	err = tx.QueryRow(ctx, `SELECT id,revision,COALESCE(receipts_revision,0) FROM `+spec.Parent.Table()+`
  WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL`, account, upstreamID).Scan(&parentLocalID, &currentParentRevision, &currentReceiptsRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("receipt parent is not replicated")
	}
	if err != nil {
		return err
	}
	fence := parentRevision
	if fence == 0 {
		fence = revision - 1
	}
	if currentParentRevision > fence || currentReceiptsRevision >= revision {
		return nil
	}

	typed := r.typedProjection(true, "c", "raw")
	statement := fmt.Sprintf(`INSERT INTO %s AS c
  (account_id,olist_id,%s,raw,revision,synced_at,missed_scans%s)
  SELECT $1,$2,$3,$4,$5,statement_timestamp(),0%s FROM (SELECT $4::jsonb r) s
  ON CONFLICT (account_id,olist_id) DO UPDATE SET
   %s=excluded.%s,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,
   deleted_at=NULL,missed_scans=0%s
  WHERE replica.observation_is_current(c.revision,excluded.revision,NULL,NULL)`,
		r.Table(), parentColumn, typed.columns, typed.values, parentColumn, parentColumn, typed.assignments)
	ids := make([]int64, 0, len(page.Items))
	for _, item := range page.Items {
		f, id, err := receiptFields(item)
		if err != nil {
			return err
		}
		if err := validateReceiptParent(f, upstreamID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, statement, account, id, parentLocalID, item, revision); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	_, err = tx.Exec(ctx, `UPDATE `+r.Table()+` SET missed_scans=missed_scans+1,
   deleted_at=CASE WHEN missed_scans>=1 THEN statement_timestamp() ELSE NULL END,
   revision=CASE WHEN missed_scans>=1 THEN $3 ELSE revision END
  WHERE account_id=$1 AND `+parentColumn+`=$2 AND deleted_at IS NULL AND revision<$3
   AND NOT (olist_id=ANY($4::bigint[]))`, account, parentLocalID, revision, ids)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE `+spec.Parent.Table()+` SET receipts_checked_at=statement_timestamp(),receipts_revision=$2 WHERE id=$1`, parentLocalID, revision)
	return err
}
