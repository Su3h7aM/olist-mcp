package replicaread

import "context"

func init() {
	register("contact_types", projection{list: entityContactType, detail: entityContactType})
	register("brands", projection{list: entityBrand, detail: entityBrand})
	register("contatos", projection{list: entityContactList, detail: entityContactDetail, refs: []refSpec{
		{path: []string{"vendedor"}, idKey: "id", target: "sellers"},
		{path: []string{"tipos", "id"}, target: "contact_types"},
	}})
}

func entityContactType(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
	out := map[string]any{}
	putInt(out, row, "id", "id")
	putText(out, row, "nome", "descricao")
	return out, nil
}

func entityBrand(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
	out := map[string]any{}
	putInt(out, row, "id", "id")
	putText(out, row, "descricao", "nome")
	return out, nil
}

func entityContactList(_ context.Context, _ *Reader, _ string, row map[string]any) (map[string]any, error) {
	out := map[string]any{}
	putInt(out, row, "id", "id")
	for _, f := range [][2]string{{"nome", "nome"}, {"codigo", "codigo"}, {"fantasia", "fantasia"}, {"tipo_pessoa", "tipoPessoa"}, {"cpf_cnpj", "cpfCnpj"}, {"inscricao_estadual", "inscricaoEstadual"}, {"rg", "rg"}, {"telefone", "telefone"}, {"celular", "celular"}, {"email", "email"}, {"situacao", "situacao"}, {"status_crm", "statusCrm"}, {"data_criacao", "dataCriacao"}, {"data_atualizacao", "dataAtualizacao"}} {
		putText(out, row, f[0], f[1])
	}
	if address := contactAddress(row, false); len(address) > 0 {
		out["endereco"] = address
	}
	putRef(out, row, "seller_id", "vendedor")
	return out, nil
}

func entityContactDetail(ctx context.Context, r *Reader, account string, row map[string]any) (map[string]any, error) {
	out, err := entityContactList(ctx, r, account, row)
	if err != nil {
		return nil, err
	}
	for _, f := range [][2]string{{"inscricao_municipal", "inscricaoMunicipal"}, {"telefone_adicional", "telefoneAdicional"}, {"email_nfe", "emailNfe"}, {"site", "site"}, {"profissao", "profissao"}, {"sexo", "sexo"}, {"data_nascimento", "dataNascimento"}, {"naturalidade", "naturalidade"}, {"nome_pai", "nomePai"}, {"nome_mae", "nomeMae"}, {"cpf_pai", "cpfPai"}, {"cpf_mae", "cpfMae"}, {"observacoes", "observacoes"}, {"observacoes_do_contato", "observacoesDoContato"}} {
		putText(out, row, f[0], f[1])
	}
	putInt(out, row, "regime_tributario", "regimeTributario")
	putInt(out, row, "estado_civil", "estadoCivil")
	// The replica stores credit in cents; the API expresses it in reais.
	putMoney(out, row, "limite_credito_cents", "limiteCredito")
	if address := contactAddress(row, true); len(address) > 0 {
		out["enderecoCobranca"] = address
	}
	id, _ := intColumn(row, "id")
	persons, err := r.contactPersons(ctx, account, id)
	if err != nil {
		return nil, err
	}
	if len(persons) > 0 {
		out["contatos"] = persons
	}
	types, err := r.contactTypes(ctx, account, id)
	if err != nil {
		return nil, err
	}
	if len(types) > 0 {
		out["tipos"] = types
	}
	return out, nil
}

// contactAddress rebuilds endereco (or enderecoCobranca when billing) from
// the inlined address columns sharing one prefix.
func contactAddress(record map[string]any, billing bool) map[string]any {
	prefix := "endereco_"
	if billing {
		prefix = "endereco_cobranca_"
	}
	address := map[string]any{}
	putText(address, record, prefix+"logradouro", "endereco")
	putText(address, record, prefix+"numero", "numero")
	putText(address, record, prefix+"complemento", "complemento")
	putText(address, record, prefix+"bairro", "bairro")
	putText(address, record, prefix+"municipio", "municipio")
	putText(address, record, prefix+"uf", "uf")
	putText(address, record, prefix+"cep", "cep")
	putText(address, record, prefix+"pais", "pais")
	return address
}

// contactPersons rebuilds contatos[] by person id.
func (reader *Reader) contactPersons(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT person_id, nome, email, telefone, ramal, setor FROM contact_persons "+
			"WHERE account_id = ? AND contact_id = ? ORDER BY person_id",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		personID, ok := intColumn(child, "person_id")
		if !ok {
			continue
		}
		person := map[string]any{"id": personID}
		putText(person, child, "nome", "nome")
		putText(person, child, "email", "email")
		putText(person, child, "telefone", "telefone")
		putText(person, child, "ramal", "ramal")
		putText(person, child, "setor", "setor")
		out = append(out, person)
	}
	return out, nil
}

// contactTypes rebuilds tipos[] by type id, carrying the display name the
// writer stored on the contact_types stub or real row.
func (reader *Reader) contactTypes(ctx context.Context, account string, id int64) ([]any, error) {
	children, err := queryChildRows(ctx, reader.database,
		"SELECT l.type_id, t.nome FROM contact_type_links AS l "+
			"LEFT JOIN contact_types AS t ON t.account_id = l.account_id AND t.id = l.type_id "+
			"WHERE l.account_id = ? AND l.contact_id = ? ORDER BY l.type_id",
		account, id)
	if err != nil {
		return nil, err
	}
	var out []any
	for _, child := range children {
		typeID, ok := intColumn(child, "type_id")
		if !ok {
			continue
		}
		entry := map[string]any{"id": typeID}
		putText(entry, child, "nome", "descricao")
		out = append(out, entry)
	}
	return out, nil
}
