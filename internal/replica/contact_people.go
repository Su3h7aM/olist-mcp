package replica

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// observedContactPeople returns the people of a contact detail and whether the response
// observed them. The field is nullable and can be absent, which leaves the
// stored people as they are.
func observedContactPeople(f fields) ([]json.RawMessage, bool, error) {
	data, present := f["contatos"]
	if !present || string(data) == "null" {
		return nil, false, nil
	}
	people, err := collectionOf(data, nil)
	if err != nil {
		return nil, false, err
	}
	for _, person := range people.Rows() {
		var row fields
		if json.Unmarshal(person, &row) != nil || row == nil {
			return nil, false, telemetry.NewCause("invalid contact person")
		}
		if _, err := contactPersonID(row); err != nil {
			return nil, false, err
		}
	}
	return people.Rows(), true, nil
}

// contactPersonID reads the documented, nullable identity of a person.
func contactPersonID(person fields) (int64, error) {
	data, present := person["id"]
	if !present || string(data) == "null" {
		return 0, nil
	}
	var id int64
	if json.Unmarshal(data, &id) != nil || id <= 0 {
		return 0, telemetry.NewCause("invalid contact person identity")
	}
	return id, nil
}

// StoreContactDetail saves a contact detail with the people it embeds. The
// people are replaced only when this observation won the contact row.
func StoreContactDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	var f fields
	if json.Unmarshal(body, &f) != nil || upstreamID <= 0 || f.id("id") != upstreamID {
		return telemetry.NewCause("invalid contact detail")
	}
	people, observed, err := observedContactPeople(f)
	if err != nil {
		return err
	}
	if _, err := StoreRecord(ctx, tx, account, Contacts.Name, revision, body, true); err != nil {
		return err
	}
	references := make([]reference, 0, 2)
	for _, pair := range []struct {
		column, resource string
		raw              []byte
	}{
		{"seller_id", sellers.Name, f["vendedor"]},
		{"price_list_id", priceLists.Name, f["listaPreco"]},
	} {
		ref, err := referenceOf(pair.column, pair.resource, pair.raw)
		if err != nil {
			return err
		}
		references = append(references, ref)
	}
	refs, err := storeReferences(ctx, tx, account, references, revision)
	if err != nil {
		return err
	}
	// An absent key keeps the stored seller or price list; a present 0 clears it.
	assignments := make([]string, 0, len(references))
	args := []any{account, upstreamID, revision}
	for _, ref := range references {
		if !ref.value.Present() {
			continue
		}
		args = append(args, refs[ref.column])
		assignments = append(assignments, ref.column+"=$"+strconv.Itoa(len(args)))
	}
	if len(assignments) == 0 {
		assignments = append(assignments, "seller_id=seller_id")
	}
	var contactID int64
	err = tx.QueryRow(ctx, `UPDATE replica.contacts SET `+strings.Join(assignments, ",")+`
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND deleted_at IS NULL RETURNING id`,
		args...).Scan(&contactID)
	if errors.Is(err, pgx.ErrNoRows) {
		// A newer observation holds the row; its people are its own.
		return nil
	}
	if err != nil {
		return err
	}
	if err := storeContactTypes(ctx, tx, account, upstreamID, revision, body, false); err != nil {
		return err
	}
	if !observed {
		return nil
	}
	return storeContactPeople(ctx, tx, account, contactID, revision, people)
}

// storeContactPeople replaces the people of one contact inside the transaction
// that stores their parent.
func storeContactPeople(ctx context.Context, tx Tx, account string, contactID, revision int64, people []json.RawMessage) error {
	spec, ok := ResourceByName(contactPeople.Name)
	if !ok {
		return telemetry.NewCause("contact people are not registered")
	}
	table, typed := spec.Table(), projectInsert(spec.typedFields)
	if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE contact_id=$1", contactID); err != nil {
		return err
	}
	for ordinal, person := range people {
		if _, err := tx.Exec(ctx, `INSERT INTO `+table+` (account_id,contact_id,olist_id,ordinal,raw,revision`+typed.columns+`)
 SELECT $1,$2,NULLIF($3#>>'{id}','')::bigint,$4,$3,$5`+typed.values+` FROM (SELECT $3::jsonb r) item`,
			account, contactID, person, ordinal, revision); err != nil {
			return err
		}
	}
	return nil
}
