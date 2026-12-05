package replica

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
	"github.com/jackc/pgx/v5"
)

var sellerContact = payloadRelation{ResourceRelation{"contact_id", Contacts}, "contato", true}

func storeSellerPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return sellers.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID,
		func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
			var localID int64
			err := tx.QueryRow(ctx, `SELECT id FROM replica.sellers WHERE account_id=$1 AND olist_id=$2 AND list_revision=$3 AND list_item=$4 AND revision <= $3 AND deleted_at IS NULL`, account, id, revision, body).Scan(&localID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			var item fields
			if json.Unmarshal(body, &item) != nil {
				return telemetry.NewCause("invalid seller")
			}
			return storePayloadLinks(ctx, tx, sellers, account, localID, revision, item, []payloadRelation{sellerContact})
		})
}

func storeContactTypes(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, list bool) error {
	var item fields
	if json.Unmarshal(body, &item) != nil {
		return telemetry.NewCause("invalid contact")
	}
	rows, observed, err := ownedRows(item["tipos"], false)
	if err != nil || !observed {
		return err
	}
	refs, _, err := uniqueReferences(rows)
	if err != nil {
		return err
	}
	guard := "revision=$3 AND detail=$4"
	if list {
		guard = "list_revision=$3 AND list_item=$4"
	}
	spec, ok := ResourceByName(contactTypeMemberships.Name)
	if !ok {
		return telemetry.NewCause("contact type memberships are not registered")
	}
	_, keep, err := resolveChildParent(ctx, tx, spec, account, id, revision, revision, "contact_types")
	if err != nil || !keep {
		return err
	}
	var localID int64
	err = tx.QueryRow(ctx, `UPDATE replica.contacts SET contact_types_revision=$3,contact_types_checked_at=statement_timestamp() WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL AND `+guard+` RETURNING id`, account, id, revision, body).Scan(&localID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	targets := make([]int64, 0, len(refs))
	for _, ref := range refs {
		target, err := StoreReference(ctx, tx, account, contactTypes.Name, revision, ref, false)
		if err != nil {
			return err
		}
		targets = append(targets, *target)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM replica.contact_type_memberships WHERE account_id=$1 AND contact_id=$2 AND NOT (contact_type_id = ANY($3))`, account, localID, targets); err != nil {
		return err
	}
	for _, target := range targets {
		if _, err = tx.Exec(ctx, `INSERT INTO replica.contact_type_memberships (account_id,contact_id,contact_type_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, account, localID, target); err != nil {
			return err
		}
	}
	return nil
}
