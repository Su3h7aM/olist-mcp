package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// holdRule says which row an item of a list page can write its declarations to.
type holdRule int

const (
	// holdCurrent is the row that the item wrote and that no newer record replaced.
	holdCurrent holdRule = iota
	// holdList is the row whose list item this is, whatever else it holds.
	holdList
	// holdUnchecked is holdList, and a newer embedded identity keeps the links of
	// a row only when a detail was checked.
	holdUnchecked
	// holdNone leaves the item to swept.
	holdNone
)

// apply writes what one observation declares onto the row that holds it: the
// references and codes, the hook of the table and the owned collections.
func (t *Table) apply(ctx context.Context, tx Tx, r record) error {
	if r.linkable {
		if err := t.link(ctx, tx, r); err != nil {
			return err
		}
	}
	if t.hook != nil {
		if err := t.hook(ctx, tx, r); err != nil {
			return err
		}
	}
	return t.storeCollections(ctx, tx, r)
}

// link points the columns of a row at the references that the response carries
// and writes the codes with their own guards. A field that the observation omits
// keeps its value, and a present reference that names no row clears it.
func (t *Table) link(ctx context.Context, tx Tx, r record) error {
	args := []any{r.row}
	var set []string
	assign := func(column string, value any) {
		args = append(args, value)
		set = append(set, column+"=$"+strconv.Itoa(len(args)))
	}
	for _, relation := range t.Relations {
		if relation.catalogue || relation.path(r.detail) == "" {
			continue
		}
		value, err := relation.value(r.item, r.detail)
		if err != nil {
			return err
		}
		if !value.Present() {
			continue
		}
		key, err := reference{relation, value}.store(ctx, tx, r.account, r.revision)
		if err != nil {
			return err
		}
		assign(relation.Column, key)
	}
	var payload []string
	for _, field := range t.typedFields {
		switch {
		case field.custom == customAlways:
			payload = append(payload, field.column+"="+payloadValue(field, field.detailPath))
		case field.custom == customPresent && rawAt(r.item, field.detailPath) != nil:
			code, err := field.codeValue(r.item)
			if err != nil {
				return err
			}
			assign(field.column, code)
		}
	}
	from := ""
	if len(payload) > 0 {
		set = append(set, payload...)
		args = append(args, r.body)
		from = fmt.Sprintf(" FROM (SELECT $%d::jsonb r) observed", len(args))
	}
	if len(set) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE `+t.Table()+` SET `+strings.Join(set, ",")+from+` WHERE id=$1`, args...)
	return err
}

// appliesLists reports whether a list item declares more than its columns.
func (t *Table) appliesLists() bool {
	return t.held != holdNone && (slices.ContainsFunc(t.Relations, func(r ResourceRelation) bool { return r.list != "" }) ||
		slices.ContainsFunc(t.typedFields, func(f typedField) bool { return f.custom == customAlways || f.custom == customPresent }) ||
		slices.ContainsFunc(t.Collections, func(c Collection) bool { return c.onList }))
}

// observeListed runs after the upsert of one list item.
func (t *Table) observeListed(ctx context.Context, tx Tx, r record) error {
	applies := t.appliesLists()
	if !applies && t.swept == nil {
		return nil
	}
	var err error
	if r.item, err = decodeObject(r.body, telemetry.NewCause("invalid list item")); err != nil {
		return err
	}
	if t.swept != nil {
		if err := t.swept(ctx, tx, r); err != nil {
			return err
		}
	}
	if !applies {
		return nil
	}
	guard, unchecked := " AND revision <= $3 AND deleted_at IS NULL", "false"
	switch t.held {
	case holdList:
		guard = ""
	case holdUnchecked:
		guard, unchecked = " AND deleted_at IS NULL", "detail_checked_at IS NULL"
	}
	err = tx.QueryRow(ctx, `SELECT id,revision,`+unchecked+` FROM `+t.Table()+`
 WHERE account_id=$1 AND olist_id=$2 AND list_revision=$3 AND list_item=$4`+guard,
		r.account, r.id, r.revision, r.body).Scan(&r.row, &r.stored, &r.unchecked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	r.linkable = t.held != holdUnchecked || r.unchecked || r.stored <= r.revision
	return t.apply(ctx, tx, r)
}

// PageSize is the page size of every list read.
const PageSize = 100

// Observed names what Observe stored. Stage is the stage of the sync that owns the
// kind of response, and Offset is the offset of a list page.
type Observed struct {
	Stage  string
	Offset *int64
}

const (
	StageList      = "list"
	StageDetail    = "detail"
	StageReference = "reference"
	StageMarkers   = "markers"
)

// Observe stores one successful response of a read that no sync job made: a list
// page, a detail or a marker list. A response that no resource owns, or that its
// request parameters make partial, stores nothing.
func Observe(ctx context.Context, tx pgx.Tx, account, operation string, id, revision int64, params url.Values, body []byte) (Observed, error) {
	var out Observed
	for _, t := range registry {
		switch {
		case t.ListOperation != "" && (operation == t.ListOperation || operation == t.AlternateListOperation) && t.StoreParentPage == nil:
			// A list that names its parent needs a sweep of every parent, and no
			// account-wide page or sweep table exists for it.
			out.Stage = StageList
			value, _ := strconv.ParseInt(params.Get("offset"), 10, 64)
			out.Offset = &value
			if operation == ListPayables && len(params) != pagingParameters(params) {
				return out, nil
			}
			spec := *t
			if operation == ListProducts && params.Has("idListaPreco") {
				spec.StorePage = storePriceListReferences
			}
			return out, spec.observePage(ctx, tx, account, revision, params, body, spec.ListRoute(operation))
		case t.Detail.Operation != "" && (operation == t.Detail.Operation || operation == t.AlternateDetailOperation) &&
			(t.Detail.Store != nil || t.Reference) && len(params) == 0:
			out.Stage = StageReference
			if t.Detail.Store != nil {
				out.Stage = StageDetail
			}
			return out, t.ObserveDetail(ctx, tx, account, id, revision, body)
		case operation == t.MarkerOperation && t.StoreMarkers != nil && len(params) == 0:
			out.Stage = StageMarkers
			return out, t.StoreMarkers(ctx, tx, account, id, revision, body)
		}
	}
	return out, nil
}

// ObserveDetail stores a detail that a caller read. A reference resource without a
// detail stage keeps the record as a reference.
func (t Table) ObserveDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	if t.Detail.Store != nil {
		return t.Detail.Store(ctx, tx, account, id, revision, body)
	}
	if ReferenceID(body) != id {
		return telemetry.NewCause("replica reference ID does not match request")
	}
	_, err := StoreRecord(ctx, tx, account, t.Name, revision, body, true)
	return err
}

func (t Table) observePage(ctx context.Context, tx pgx.Tx, account string, revision int64, params url.Values, body []byte, route ListRoute) error {
	limit, offset := int64(PageSize), int64(0)
	for name, dst := range map[string]*int64{"limit": &limit, "offset": &offset} {
		if raw := params[name]; len(raw) != 0 {
			value, err := strconv.ParseInt(raw[0], 10, 64)
			if len(raw) != 1 || err != nil {
				return nil
			}
			*dst = value
		}
	}
	if limit < 1 || limit > PageSize || offset < 0 {
		return nil
	}
	page, err := t.DecodePage(body, limit, offset)
	if err != nil {
		return err
	}
	// A complete page publishes only the route that returned it.
	var scan int64
	complete := t.PartitionFilter == "" && offset == 0 && (t.Unpaginated || !page.TotalUnknown && page.Page.Total <= limit) && len(params) == pagingParameters(params)
	if complete {
		if complete, err = t.HoldsWholeList(ctx, tx, account); err != nil {
			return err
		}
	}
	if complete {
		started, err := t.StartReadSweep(ctx, tx, account, revision, route)
		if err != nil {
			return err
		}
		if started {
			scan = revision
		}
	}
	store := t.StorePage
	if route == AlternateRoute {
		store = t.StoreAlternatePage
	}
	if err := store(ctx, tx, account, page, revision, scan, false); err != nil {
		return err
	}
	if scan == 0 {
		return nil
	}
	if err := t.CompleteRouteSweep(ctx, tx, account, scan, page.Page.Total, route); err != nil || route == AlternateRoute {
		return err
	}
	return t.ObserveList(ctx, tx, account, nil)
}

func pagingParameters(params url.Values) int {
	count := 0
	for _, name := range []string{"limit", "offset"} {
		if params.Has(name) {
			count++
		}
	}
	return count
}

func decodeCode(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var code string
	if err := json.Unmarshal(raw, &code); err != nil {
		var number int64
		if err := json.Unmarshal(raw, &number); err != nil {
			return nil, telemetry.WrapCause("invalid Olist enum type", err)
		}
		code = string(raw)
	}
	return &code, nil
}

// codeValue reads one code of a record. A blank code is no code.
func (field typedField) codeValue(item fields) (*string, error) {
	value, err := decodeCode(rawAt(item, field.detailPath))
	if value != nil && strings.TrimSpace(*value) == "" {
		return nil, err
	}
	return value, err
}
