package replica

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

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

const (
	ListContacts = "ListarContatosAction"
	GetContact   = "ObterContatoAction"
	ListProducts = "ListarProdutosAction"
	GetProduct   = "ObterProdutoAction"
)

func DecodeContactProductPage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeReferencePage(body, limit, offset)
}

// StoreReferencePage retains the exact upstream list shape separately from the
// detail. In particular, the two product responses do not expose the same fields.
func (r Resource) StoreReferencePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	spec, _ := ResourceByName(r.Name)
	updateField := spec.UpdateFilter
	typed := projectFields(spec.typedFields, false, "p", "list_item")
	for i, body := range page.Items {
		var item fields
		if err := json.Unmarshal(body, &item); err != nil || item.id("id") <= 0 {
			return telemetry.NewCause("invalid contact or product list item")
		}
		id := item.id("id")
		if _, err := StoreRecord(ctx, tx, account, r.Name, revision, body, false); err != nil {
			return err
		}
		updated := referenceUpdatedAt(item, updateField)
		// A list change invalidates older detail observations. On the first
		// list, a known detail can be reused unless the list has evidence of
		// a change. The rolling refresh checks changes absent from the list.
		if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` p SET list_item=$3,list_revision=$4,
 reference_item=CASE WHEN p.detail_loaded THEN p.reference_item END,
 deleted_at=NULL,missed_scans=0,
 olist_updated_at=COALESCE($5,p.olist_updated_at),
 (detail_pending,revision)=(SELECT p.detail_pending OR refresh, CASE WHEN refresh THEN $4 ELSE p.revision END
  FROM (SELECT p.revision <= $4 AND (
   NOT p.detail_loaded OR p.deleted_at IS NOT NULL OR
   CASE WHEN p.list_item IS NULL THEN $3::jsonb->>$6 IS NOT NULL AND
    ($5::timestamptz IS NULL OR p.olist_updated_at IS NULL OR $5 > p.olist_updated_at)
   ELSE p.list_item IS DISTINCT FROM $3 END
  ) AS refresh) candidate)`+typed.observedAssignments+`
 FROM (SELECT $3::jsonb r) item
 WHERE p.account_id=$1 AND p.olist_id=$2
 AND (p.deleted_at IS NULL OR p.revision < $4)
 AND replica.observation_is_current(COALESCE(p.list_revision,0),$4,p.olist_updated_at,$5)`, account, id, body, revision, updated, updateField); err != nil {
			return err
		}
		if r.Name == Contacts.Name {
			if err := storeContactTypes(ctx, tx, account, id, revision, body, true); err != nil {
				return err
			}
		}
		if scan != 0 {
			if err := r.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	return r.mergeListPage(ctx, tx, account, page, revision, scan)
}

func (r Resource) StoreReferenceDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	value, err := olistReference(body)
	if err != nil || id <= 0 || value.ID() != id {
		return telemetry.NewCause("invalid contact or product detail")
	}
	_, err = StoreReference(ctx, tx, account, r.Name, revision, value, true)
	return err
}

func storePriceListReferences(ctx context.Context, tx Tx, account string, page ListPage, revision, _ int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	for _, item := range page.Items {
		var raw fields
		if err := json.Unmarshal(item, &raw); err != nil {
			return err
		}
		body, err := json.Marshal(fields{"id": raw["id"], "sku": raw["sku"], "descricao": raw["descricao"]})
		if err != nil {
			return err
		}
		if _, err := StoreRecord(ctx, tx, account, Products.Name, revision, body, false); err != nil {
			return err
		}
	}
	return nil
}

func referenceUpdatedAt(f fields, key string) *time.Time {
	var stamp string
	if json.Unmarshal(f[key], &stamp) == nil {
		if t, err := time.Parse(time.RFC3339, stamp); err == nil {
			return &t
		}
		if t, err := time.ParseInLocation(time.DateTime, stamp, brasilia); err == nil {
			return &t
		}
	}
	return nil
}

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

const (
	ListContactPeople = "ListarContatosContatoAction"
	GetContactPeople  = "ObterContatoContatoAction"
)

var contactPeople = Resource{Name: "contact_people"}
var contactTypeMemberships = Resource{Name: "contact_type_memberships"}

// contactParitySpecs returns the group d entries of the replica parity work.
// The people of a contact have no standalone route: both their routes need the
// parent ID, so the contact detail fills them.
func contactChildSpecs() []ResourceSpec {
	return []ResourceSpec{
		{Resource: contactTypeMemberships, Parent: Contacts, Relations: []ResourceRelation{{"contact_id", Contacts}, {"contact_type_id", contactTypes}}},
		{
			Resource: contactPeople, Parent: Contacts,
			Relations:       []ResourceRelation{{"contact_id", Contacts}},
			ChildOperations: []string{ListContactPeople, GetContactPeople},
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "phone", detailPath: "telefone"},
				{column: "extension", detailPath: "ramal"},
				{column: "email", detailPath: "email"},
				{column: "sector", detailPath: "setor"},
			},
		},
	}
}

// Contacts covers the standalone list and details.
var Contacts = Resource{Name: ContactsName, Label: "Contacts", Cadence: cadenceChanges}

var sellers = Resource{Name: "sellers", Label: "Sellers", Cadence: cadenceReference}

const sellerStatusScope = schemaProperties + "ListagemVendedoresModelResponse/properties/situacao"

var contactsTypedFields = []typedField{
	{column: "name", detailPath: "nome"},
	{column: "code", detailPath: "codigo"},
	{column: "trade_name", detailPath: "fantasia"},
	{column: "tax_id_display", detailPath: "cpfCnpj"},
	{column: "state_registration", detailPath: "inscricaoEstadual"},
	{column: "city_registration", detailPath: "inscricaoMunicipal", detailOnly: true},
	{column: "rg", detailPath: "rg"},
	contactStatusCodes.letterStatus(),
	personTypeCodes.textField(typedField{column: "person_type", detailPath: "tipoPessoa", enum: schemaProperties + "ContatoModel/properties/tipoPessoa"}),
	crmStatusCodes.textField(typedField{column: "crm_status", detailPath: "statusCrm", enum: schemaProperties + "ObterContatoModelResponse/properties/statusCrm"}),
	{column: "email", detailPath: "email"},
	{column: "phone", detailPath: "telefone"},
	{column: "mobile_phone", detailPath: "celular"},
	{column: "additional_phone", detailPath: "telefoneAdicional", detailOnly: true},
	{column: "invoice_email", detailPath: "emailNfe", detailOnly: true},
	{column: "site", detailPath: "site", detailOnly: true},
	taxRegimeCodes.field(typedField{column: "tax_regime", cast: "bigint", detailPath: "regimeTributario", detailOnly: true, enum: schemaProperties + "ContatoModel/properties/regimeTributario"}),
	maritalStatusCodes.field(typedField{column: "marital_status", cast: "bigint", detailPath: "estadoCivil", detailOnly: true, enum: schemaProperties + "ContatoModel/properties/estadoCivil"}),
	sexCodes.textField(typedField{column: "sex", detailPath: "sexo", detailOnly: true, enum: schemaProperties + "ContatoModel/properties/sexo"}),
	{column: "birth_date", cast: "date", detailPath: "dataNascimento", detailOnly: true},
	{column: "profession", detailPath: "profissao", detailOnly: true},
	{column: "birthplace", detailPath: "naturalidade", detailOnly: true},
	{column: "father_name", detailPath: "nomePai", detailOnly: true},
	{column: "mother_name", detailPath: "nomeMae", detailOnly: true},
	{column: "father_tax_id", detailPath: "cpfPai", detailOnly: true},
	{column: "mother_tax_id", detailPath: "cpfMae", detailOnly: true},
	{column: "credit_limit_amount", cast: "numeric", detailPath: "limiteCredito", detailOnly: true},
	{column: "notes", detailPath: "observacoes", detailOnly: true},
	{column: "contact_notes", detailPath: "observacoesDoContato", detailOnly: true},
	{column: "created_at", cast: "timestamptz", detailPath: "dataCriacao"},
	{column: "address", cast: "jsonb", detailPath: "endereco"},
	{column: "billing_address", cast: "jsonb", detailPath: "enderecoCobranca", detailOnly: true}}

func contactSpec() ResourceSpec {
	return ResourceSpec{
		Resource: Contacts, Reference: true, typedFields: contactsTypedFields,
		ListOperation: ListContacts, UpdateFilter: updateFilter, UpdateLayout: time.DateTime,
		DecodePage: DecodeContactProductPage, StorePage: Contacts.StoreReferencePage,
		Detail: DetailPolicy{Operation: GetContact, UpdateField: updateFilter, PendingPredicate: detailPending,
			PendingDate: updatedAt, MissingFields: ",detail_loaded=false", Store: StoreContactDetail},
		Relations: []ResourceRelation{{"seller_id", sellers}, {"price_list_id", priceLists}},
	}
}

func sellerSpec() ResourceSpec {
	return ResourceSpec{Resource: sellers, Reference: true, typedFields: []typedField{{column: "name", detailPath: "nome",
		transform: func(value string) string { return "COALESCE(" + value + ",r#>>'{contato,nome}')" }},
		contactStatusCodes.textField(typedField{column: "status", detailPath: "situacao", enum: sellerStatusScope})}, ListOperation: "ListarVendedoresAction",
		DecodePage: decodeReferencePage, StorePage: storeSellerPage, Relations: []ResourceRelation{sellerContact.ResourceRelation}}
}
