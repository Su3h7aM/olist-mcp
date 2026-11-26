package replicaread

// documentContact reconstructs the contact snapshot captured with an invoice
// or order. It never substitutes the independently changing contacts row.
func documentContact(row map[string]any) any {
	fields := map[string]string{"cliente_id": "id", "cliente_nome": "nome", "cliente_codigo": "codigo", "cliente_fantasia": "fantasia", "cliente_tipo_pessoa": "tipoPessoa", "cliente_cpf_cnpj": "cpfCnpj", "cliente_inscricao_estadual": "inscricaoEstadual", "cliente_rg": "rg", "cliente_telefone": "telefone", "cliente_celular": "celular", "cliente_email": "email"}
	addressFields := map[string]string{"cliente_endereco_endereco": "endereco", "cliente_endereco_numero": "numero", "cliente_endereco_complemento": "complemento", "cliente_endereco_bairro": "bairro", "cliente_endereco_municipio": "municipio", "cliente_endereco_cep": "cep", "cliente_endereco_uf": "uf", "cliente_endereco_pais": "pais"}
	object := make(map[string]any, len(fields)+1)
	address := make(map[string]any, len(addressFields))
	exists, hasAddress := false, false
	for column, key := range fields {
		object[key] = row[column]
		if row[column] != nil {
			exists = true
		}
	}
	for column, key := range addressFields {
		address[key] = row[column]
		if row[column] != nil {
			hasAddress = true
			exists = true
		}
	}
	if !exists {
		return nil
	}
	object["endereco"] = nil
	if hasAddress {
		object["endereco"] = address
	}
	return object
}
