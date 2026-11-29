package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// ListPage is an upstream list page. The metadata must agree with the records.
type ListPage struct {
	// TotalUnknown indicates a full array page that needs another fetch.
	TotalUnknown bool                                 `json:"-"`
	Items        []json.RawMessage                    `json:"itens"`
	Page         struct{ Limit, Offset, Total int64 } `json:"paginacao"`
}

// DecodeListPage validates pagination and detects short upstream pages.
func DecodeListPage(body []byte, limit, offset int64) (ListPage, error) {
	var p ListPage
	var shape map[string]json.RawMessage
	var metadata struct{ Limit, Offset, Total *int64 }
	if json.Unmarshal(body, &shape) != nil || len(shape) != 2 ||
		json.Unmarshal(shape["paginacao"], &metadata) != nil || metadata.Limit == nil || metadata.Offset == nil || metadata.Total == nil ||
		json.Unmarshal(shape["itens"], &p.Items) != nil || p.Items == nil ||
		*metadata.Limit != limit || *metadata.Offset != offset || *metadata.Total < 0 || int64(len(p.Items)) != min(limit, max(*metadata.Total-offset, 0)) {
		return p, errors.New("invalid list page")
	}
	p.Page.Limit, p.Page.Offset, p.Page.Total = limit, offset, *metadata.Total
	return p, nil
}

func decodeResourcePage(body []byte, limit, offset int64, identify func([]byte) (int64, error)) (ListPage, error) {
	p, err := DecodeListPage(body, limit, offset)
	if err != nil {
		return p, err
	}
	return p, validateListIDs(p.Items, identify)
}

func decodeResourceArray(body []byte, offset int64, identify func([]byte) (int64, error)) (ListPage, error) {
	var page ListPage
	if offset != 0 || json.Unmarshal(body, &page.Items) != nil || page.Items == nil {
		return page, errors.New("invalid unpaginated list")
	}
	page.Page.Total = int64(len(page.Items))
	return page, validateListIDs(page.Items, identify)
}

// decodeResourceList reads an unpaginated list. The contract does not say whether
// an operation answers with a bare array or with an object that holds the records
// in itens, so both shapes are accepted. The live answer of GET /depositos on
// 2026-11-29 was the object without paginacao.
func decodeResourceList(name string, body []byte, offset int64, identify func([]byte) (int64, error)) (ListPage, error) {
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && trimmed[0] == '[' {
		return decodeResourceArray(body, offset, identify)
	}
	var page ListPage
	if offset != 0 {
		return page, listShape(name, "got an offset for an unpaginated list")
	}
	items, total, err := objectItems(name, body)
	if err != nil {
		return page, err
	}
	page.Items, page.Page.Total = items, total
	return page, validateListIDs(items, identify)
}

// objectItems reads the records of a response that holds them in itens, the
// shape that some operations answer live although the contract documents an
// array. The total comes from paginacao when the response carries one.
func objectItems(name string, body []byte) ([]json.RawMessage, int64, error) {
	var shape map[string]json.RawMessage
	if json.Unmarshal(body, &shape) != nil || shape == nil {
		return nil, 0, listShape(name, "got "+jsonKind(body))
	}
	items := shape["itens"]
	if items == nil {
		return nil, 0, listShape(name, "got object with keys "+objectKeys(shape))
	}
	var records []json.RawMessage
	if json.Unmarshal(items, &records) != nil || records == nil {
		return nil, 0, listShape(name, "got itens of "+jsonKind(items))
	}
	total := int64(len(records))
	if pagination := shape["paginacao"]; pagination != nil {
		var metadata struct{ Total *int64 }
		if json.Unmarshal(pagination, &metadata) != nil {
			return nil, 0, listShape(name, "got paginacao of "+jsonKind(pagination))
		}
		if metadata.Total != nil {
			if *metadata.Total != total {
				return nil, 0, listShape(name, "the page total does not match its records")
			}
			total = *metadata.Total
		}
	}
	return records, total, nil
}

// listShape names a problem of a response shape. It holds the keys of an object
// and no value of it, so a log line can print it (see telemetry.Failure).
func listShape(name, problem string) error {
	return &telemetry.Failure{Detail: name + " list: expected array or page, " + problem}
}

// jsonKind names the kind of a JSON value without its content.
func jsonKind(body []byte) string {
	switch trimmed := bytes.TrimSpace(body); {
	case len(trimmed) == 0:
		return "nothing"
	case trimmed[0] == '[':
		return "an array"
	case trimmed[0] == '{':
		return "an object"
	case trimmed[0] == '"':
		return "a string"
	case trimmed[0] == 't', trimmed[0] == 'f':
		return "a boolean"
	case trimmed[0] == 'n':
		return "null"
	default:
		return "a number"
	}
}

// objectKeys names the keys of an object, never its values. It caps the count, so
// that a hostile response cannot make a long log line.
func objectKeys(shape map[string]json.RawMessage) string {
	keys := slices.Sorted(maps.Keys(shape))
	if len(keys) > 8 {
		keys = append(keys[:8:8], fmt.Sprintf("+%d", len(keys)-8))
	}
	return "[" + strings.Join(keys, " ") + "]"
}

func validateListIDs(items []json.RawMessage, identify func([]byte) (int64, error)) error {
	ids := make(map[int64]bool, len(items))
	for _, item := range items {
		id, err := identify(item)
		if err != nil || ids[id] {
			return errors.New("invalid or duplicate list item")
		}
		ids[id] = true
	}
	return nil
}

// Tx is the database work needed to store one observation.
type Tx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func lockResource(ctx context.Context, tx Tx, account string) error {
	// Serialize short replica writes for an account. There is no lock during HTTP calls.
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(826, hashtext($1))", account)
	return err
}

// ReserveRevision reserves a revision before an upstream read starts.
func ReserveRevision(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (int64, error) {
	var revision int64
	err := db.QueryRow(ctx, "SELECT nextval('replica.observation_revision')").Scan(&revision)
	return revision, err
}

// storeMarkers stores the marker list of one record. keys are the properties
// that the documented marker item carries.
func (r Resource) storeMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, guard string, keys []string) error {
	if id <= 0 || !validMarkers(body, keys) {
		return errors.New("invalid resource markers")
	}
	return r.storeMarkerArray(ctx, tx, account, id, revision, body, guard)
}

func (r Resource) storeMarkerArray(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, guard string) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO `+r.Table()+` AS p (account_id,olist_id,raw,revision,markers,markers_revision)
 VALUES ($1,$2,$3,$4,$3,$4)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET markers=excluded.markers, markers_revision=excluded.markers_revision
 WHERE p.deleted_at IS NULL`+guard+`
 AND replica.observation_is_current(COALESCE(p.markers_revision,0), excluded.markers_revision, NULL, NULL)`, account, id, body, revision)
	return err
}
