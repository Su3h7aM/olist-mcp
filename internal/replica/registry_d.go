package replica

const (
	ListContactPeople = "ListarContatosContatoAction"
	GetContactPeople  = "ObterContatoContatoAction"
)

var contactPeople = Resource{Name: "contact_people"}

// contactParitySpecs returns the group d entries of the replica parity work.
// The people of a contact have no standalone route: both their routes need the
// parent ID, so the contact detail fills them.
func contactParitySpecs() []ResourceSpec {
	return []ResourceSpec{{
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
	}}
}
