package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Su3h7aM/olist-mcp/internal/advisory"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	causeItems     = "expected an array in itens"
	causeListCount = "the page total does not match its records"
)

// ListPage is an upstream list page. The metadata must agree with the records.
type ListPage struct {
	// TotalUnknown indicates a full array page that needs another fetch.
	TotalUnknown bool                                 `json:"-"`
	Items        []json.RawMessage                    `json:"itens"`
	Page         struct{ Limit, Offset, Total int64 } `json:"paginacao"`
	ids          []int64
}

// IDs returns the identities validated by the resource decoder.
func (p ListPage) IDs() []int64 {
	if p.ids != nil {
		return p.ids
	}
	ids := make([]int64, 0, len(p.Items))
	for _, item := range p.Items {
		ids = append(ids, ReferenceID(item))
	}
	return ids
}

func (p *ListPage) identify(identify func([]byte) (int64, error)) error {
	var err error
	p.ids, err = listIDs(p.Items, identify)
	return err
}

// DecodeListPage validates pagination and detects short upstream pages. It reads
// the two documented keys and ignores every other key (0109 rule 1).
func DecodeListPage(body []byte, limit, offset int64) (p ListPage, failure error) {
	defer func() { failure = responseShapeFailure(failure, body) }()
	var shape map[string]json.RawMessage
	var metadata struct{ Limit, Offset, Total *int64 }
	if err := json.Unmarshal(body, &shape); err != nil || shape == nil {
		return p, telemetry.WrapCause("expected a paginated list object", err)
	}
	if err := json.Unmarshal(shape["paginacao"], &metadata); err != nil || metadata.Limit == nil || metadata.Offset == nil || metadata.Total == nil {
		return p, telemetry.WrapCause("expected integer limit, offset and total in paginacao", err)
	}
	if err := json.Unmarshal(shape["itens"], &p.Items); err != nil || p.Items == nil {
		return p, telemetry.WrapCause(causeItems, err)
	}
	if *metadata.Limit != limit || *metadata.Offset != offset || *metadata.Total < 0 {
		return p, telemetry.NewCause("list pagination does not match the request")
	}
	if int64(len(p.Items)) != min(limit, max(*metadata.Total-offset, 0)) {
		return p, telemetry.NewCause(causeListCount)
	}
	p.Page.Limit, p.Page.Offset, p.Page.Total = limit, offset, *metadata.Total
	return p, nil
}

func decodeResourcePage(body []byte, limit, offset int64, identify func([]byte) (int64, error)) (ListPage, error) {
	p, err := DecodeListPage(body, limit, offset)
	if err != nil {
		return p, err
	}
	err = p.identify(identify)
	return p, responseShapeFailure(err, body)
}

func decodeResourceArray(body []byte, offset int64, identify func([]byte) (int64, error)) (page ListPage, failure error) {
	defer func() { failure = responseShapeFailure(failure, body) }()
	if offset != 0 || json.Unmarshal(body, &page.Items) != nil || page.Items == nil {
		return page, telemetry.NewCause("invalid unpaginated list")
	}
	page.Page.Total = int64(len(page.Items))
	err := page.identify(identify)
	return page, err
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
		return page, listShape(name, "got an offset for an unpaginated list", "", telemetry.NewCause("unpaginated list cannot have an offset"))
	}
	items, total, err := objectItems(name, body)
	if err != nil {
		return page, err
	}
	page.Items, page.Page.Total = items, total
	err = page.identify(identify)
	return page, err
}

// objectItems reads the records of a response that holds them in itens, the
// shape that some operations answer live although the contract documents an
// array. The total comes from paginacao when the response carries one.
func objectItems(name string, body []byte) ([]json.RawMessage, int64, error) {
	var shape map[string]json.RawMessage
	if json.Unmarshal(body, &shape) != nil || shape == nil {
		return nil, 0, listShape(name, "got ", jsonKind(body), telemetry.NewCause("expected an array or a list object"))
	}
	items := shape["itens"]
	if items == nil {
		keys, _ := objectKeys(shape)
		return nil, 0, listShape(name, "got object with keys ", keys, errListItemsMissing)
	}
	var records []json.RawMessage
	if json.Unmarshal(items, &records) != nil || records == nil {
		return nil, 0, listShape(name, "got itens of ", jsonKind(items), telemetry.NewCause(causeItems))
	}
	total := int64(len(records))
	if pagination := shape["paginacao"]; pagination != nil {
		var metadata struct{ Total *int64 }
		if json.Unmarshal(pagination, &metadata) != nil {
			return nil, 0, listShape(name, "got paginacao of ", jsonKind(pagination), telemetry.NewCause("expected an object in paginacao"))
		}
		if metadata.Total != nil {
			if *metadata.Total != total {
				return nil, 0, listShape(name, causeListCount, "", telemetry.NewCause(causeListCount))
			}
			total = *metadata.Total
		}
	}
	return records, total, nil
}

// listShape names a problem of a response shape. It holds the keys of an object
// and no value of it, so a log line can print it (see telemetry.Failure).
var errListItemsMissing = telemetry.NewCause("list object is missing itens")

func listShape(name, problem, shape string, cause error) error {
	return &telemetry.Failure{Detail: name + " list: expected array or page, " + problem + shape, Cause: cause}
}

func responseShapeFailure(err error, body []byte) error {
	if err == nil {
		return nil
	}
	shape := "response is " + jsonKind(body)
	var object map[string]json.RawMessage
	if json.Unmarshal(body, &object) == nil && object != nil {
		keys, unknown := objectKeys(object)
		shape += " with keys " + keys
		if unknown != 0 {
			shape += " and " + strconv.Itoa(unknown) + " unrecognized keys"
		}
	}
	return &telemetry.Failure{Detail: shape, Cause: err}
}

// jsonKind names the kind of a JSON value without its content.
func jsonKind(body []byte) string {
	switch trimmed := bytes.TrimSpace(body); {
	case len(trimmed) == 0:
		return "empty"
	case !json.Valid(trimmed):
		return "invalid JSON"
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

// objectKeys reports only recognized schema keys. Arbitrary keys can hold data.
func objectKeys(shape map[string]json.RawMessage) (string, int) {
	var keys []string
	for _, key := range []string{"conta", "dados", "descricao", "filhas", "id", "itens", "mensagem", "paginacao"} {
		if _, ok := shape[key]; ok {
			keys = append(keys, key)
		}
	}
	return "[" + strings.Join(keys, " ") + "]", len(shape) - len(keys)
}

func validateListIDs(items []json.RawMessage, identify func([]byte) (int64, error)) error {
	_, err := listIDs(items, identify)
	return err
}

func listIDs(items []json.RawMessage, identify func([]byte) (int64, error)) ([]int64, error) {
	seen := make(map[int64]bool, len(items))
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		id, err := identify(item)
		if err != nil {
			return nil, err
		}
		if seen[id] {
			return nil, telemetry.NewCause("duplicate list item identity")
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

// Tx is the database work needed to store one observation.
type Tx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func lockResource(ctx context.Context, tx Tx, account string) error {
	// Serialize short replica writes for an account. There is no lock during HTTP calls.
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", advisory.ReplicaAccount, account)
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

// storeMarkers stores the marker list of one record. A null or empty body is no
// observation, so the stored markers stay.
func (r Resource) storeMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, guard string) error {
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	if id <= 0 || !validMarkers(body) {
		return telemetry.NewCause("invalid resource markers")
	}
	return r.storeMarkerArray(ctx, tx, account, id, revision, body, guard, authoritativeObservation)
}

// storeMarkerArray stores a validated marker array in the parent payload and in
// the typed rows. source says where the array came from.
func (r Resource) storeMarkerArray(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, guard string,
	source observationSource) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	var parentRevision int64
	err := tx.QueryRow(ctx, `INSERT INTO `+r.Table()+` AS p (account_id,olist_id,raw,revision,markers,markers_revision)
 VALUES ($1,$2,$3,$4,$3,$4)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET markers=excluded.markers, markers_revision=excluded.markers_revision
 WHERE p.deleted_at IS NULL`+guard+`
 AND replica.observation_is_current(COALESCE(p.markers_revision,0), excluded.markers_revision, NULL, NULL)
 RETURNING p.revision`, account, id, body, revision).Scan(&parentRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return r.storeMarkerRows(ctx, tx, account, id, parentRevision, revision, body, source)
}

// DecodeChildPage decodes the answer of a child route. A route that the contract
// reads with pagination must answer a page: its paging and its count are checked,
// so a partial page is never read as one complete collection and a route that
// starts answering something else is a failure. With limit 0 the body is the
// whole collection that the sync assembled, and its total must equal its rows.
func DecodeChildPage(body []byte, limit, offset int64) (ListPage, error) {
	var shape map[string]json.RawMessage
	if json.Unmarshal(body, &shape) != nil || shape == nil || shape["itens"] == nil || shape["paginacao"] == nil {
		return ListPage{}, telemetry.NewCause("expected a child page with itens and paginacao")
	}
	if limit > 0 {
		page, err := DecodeListPage(body, limit, offset)
		if err != nil {
			return ListPage{}, err
		}
		return page, validateListIDs(page.Items, referenceListID)
	}
	if offset != 0 {
		return ListPage{}, telemetry.NewCause("unexpected child page offset")
	}
	items, total, err := objectItems("child page", body)
	if err != nil {
		return ListPage{}, err
	}
	var page ListPage
	page.Items, page.Page.Limit, page.Page.Total = items, limit, total
	return page, validateListIDs(items, referenceListID)
}

// LockAccount serializes an external tombstone with normal replica ingestion.
func LockAccount(ctx context.Context, tx Tx, account string) error {
	return lockResource(ctx, tx, account)
}
