package replica

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListContacts = "ListarContatosAction"
	GetContact   = "ObterContatoAction"
	ListProducts = "ListarProdutosAction"
	GetProduct   = "ObterProdutoAction"

	ListContactPeople = "ListarContatosContatoAction"
	GetContactPeople  = "ObterContatoContatoAction"

	sellerStatusScope = schemaProperties + "ListagemVendedoresModelResponse/properties/situacao"
)

// Contacts covers the standalone list and details.
var Contacts = Resource{Name: ContactsName, Label: "Contacts", Cadence: cadenceChanges}

var (
	sellers                = Resource{Name: "sellers", Label: "Sellers", Cadence: cadenceReference}
	contactPeople          = Resource{Name: "contact_people"}
	contactTypeMemberships = Resource{Name: "contact_type_memberships"}
)

// validPeople checks the people of a contact detail and the documented, nullable
// identity of each one.
func validPeople(people []json.RawMessage) ([]json.RawMessage, error) {
	for _, person := range people {
		var row fields
		if json.Unmarshal(person, &row) != nil || row == nil {
			return nil, telemetry.NewCause("invalid contact person")
		}
		data, present := row["id"]
		if !present || string(data) == "null" {
			continue
		}
		var id int64
		if json.Unmarshal(data, &id) != nil || id <= 0 {
			return nil, telemetry.NewCause("invalid contact person identity")
		}
	}
	return people, nil
}

// storePriceListReferences keeps the identity of the products of a product list
// that a price list filtered: its prices are not those of the product.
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

// storeContactTypes replaces the type memberships that a contact list item or
// detail carries. A membership has no tombstone: it exists or it does not.
func storeContactTypes(ctx context.Context, tx Tx, r record) error {
	rows, observed, err := ownedRows(r.item["tipos"], false)
	if err != nil || !observed {
		return err
	}
	refs, _, err := uniqueReferences(rows)
	if err != nil {
		return err
	}
	guard := "revision=$3 AND detail=$4"
	if !r.detail {
		guard = "list_revision=$3 AND list_item=$4"
	}
	_, keep, err := resolveChildParent(ctx, tx, contactTypeMemberships.table(), r.account, r.id, r.revision, r.revision, "contact_types")
	if err != nil || !keep {
		return err
	}
	var localID int64
	err = tx.QueryRow(ctx, `UPDATE replica.contacts SET contact_types_revision=$3,contact_types_checked_at=statement_timestamp() WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL AND `+guard+` RETURNING id`, r.account, r.id, r.revision, r.body).Scan(&localID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	targets := make([]int64, 0, len(refs))
	for _, ref := range refs {
		target, err := StoreReference(ctx, tx, r.account, contactTypes.Name, r.revision, ref, false)
		if err != nil {
			return err
		}
		targets = append(targets, *target)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM replica.contact_type_memberships WHERE account_id=$1 AND contact_id=$2 AND NOT (contact_type_id = ANY($3))`, r.account, localID, targets); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO replica.contact_type_memberships (account_id,contact_id,contact_type_id)
 SELECT $1,$2,unnest($3::bigint[]) ON CONFLICT DO NOTHING`, r.account, localID, targets)
	return err
}

// contactChildTables declares the owned rows of a contact. The people have no
// standalone route: both their routes need the parent ID, so the contact detail
// fills them.
func contactChildTables() []*Table {
	contact := rel("contact_id", Contacts)
	return []*Table{
		{Resource: contactTypeMemberships, Key: KeyLink, Parent: Contacts, Relations: []ResourceRelation{contact, rel("contact_type_id", contactTypes)}},
		{
			Resource: contactPeople, Key: KeyPosition, Parent: Contacts, rows: snapshotRows | unscopedKey | hardDelete,
			Relations:       []ResourceRelation{contact},
			ChildOperations: []string{ListContactPeople, GetContactPeople},
			typedFields: columns(integers("olist_id:id"),
				text("name:nome phone:telefone extension:ramal email sector:setor")),
		},
	}
}

func contactFields() []typedField {
	status := func(column, path, schema string, lookup CodeLookup) typedField {
		return lookup.column(column, path, schemaEnum(schema, path))
	}
	return columns(
		text("name:nome code:codigo trade_name:fantasia tax_id_display:cpfCnpj state_registration:inscricaoEstadual"),
		detailOnly(text("city_registration:inscricaoMunicipal")),
		text("rg"),
		[]typedField{
			contactStatusCodes.letterStatus(),
			status("person_type", "tipoPessoa", "ContatoModel", personTypeCodes),
			crmStatusCodes.column("crm_status", "statusCrm", schemaEnum("ObterContatoModelResponse", "statusCrm")),
		},
		text("email phone:telefone mobile_phone:celular"),
		detailOnly(
			text("additional_phone:telefoneAdicional invoice_email:emailNfe site"),
			[]typedField{
				status("tax_regime", "regimeTributario", "ContatoModel", taxRegimeCodes).cast64(),
				status("marital_status", "estadoCivil", "ContatoModel", maritalStatusCodes).cast64(),
				status("sex", "sexo", "ContatoModel", sexCodes),
			},
			dates("birth_date:dataNascimento"),
			text("profession:profissao birthplace:naturalidade father_name:nomePai mother_name:nomeMae father_tax_id:cpfPai mother_tax_id:cpfMae"),
			numeric("credit_limit_amount:limiteCredito"),
			text("notes:observacoes contact_notes:observacoesDoContato"),
		),
		typed("timestamptz", "created_at:dataCriacao"),
		objects("address:endereco"),
		detailOnly(objects("billing_address:enderecoCobranca")),
	)
}

func contactTable() *Table {
	t := &Table{
		Resource: Contacts, Reference: true, typedFields: contactFields(),
		ListOperation: ListContacts, UpdateFilter: updateFilter, UpdateLayout: time.DateTime,
		Relations: []ResourceRelation{detailRef("seller_id", sellers, "vendedor"), detailRef("price_list_id", priceLists, "listaPreco")},
		// The people are replaced only when the detail won the contact row.
		Collections: []Collection{{Child: contactPeople, path: "contatos", prepare: validPeople, IDIsData: true}},
		swept:       storeContactTypes, hook: storeContactTypes,
	}
	t.StorePage = t.storeChangedPage
	t.Detail = referenceDetail(GetContact)
	t.Detail.UpdateField, t.Detail.PendingDate = updateFilter, updatedAt
	t.Detail.Store = func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
		if id <= 0 || ReferenceID(body) != id {
			return telemetry.NewCause("invalid contact detail")
		}
		return t.storeStage(ctx, tx, account, id, revision, body)
	}
	return t
}

func sellerTable() *Table {
	status := contactStatusCodes.column("status", "situacao", sellerStatusScope)
	name := typedField{column: "name", detailPath: "nome",
		transform: func(value string) string { return "COALESCE(" + value + ",r#>>'{contato,nome}')" }}
	return &Table{Resource: sellers, Reference: true, typedFields: []typedField{name, status}, ListOperation: "ListarVendedoresAction",
		Relations: []ResourceRelation{ref("contact_id", Contacts, "contato")}}
}
