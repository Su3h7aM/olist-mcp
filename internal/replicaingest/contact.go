package replicaingest

import (
	"encoding/json"
	"fmt"
)

// ContactRow matches the contacts table columns. Present records which columns this payload carried, so a list write updates only those.
type ContactRow struct {
	ID      int64
	Present map[string]bool

	Codigo             *string
	Nome               *string
	Fantasia           *string
	CPFCNPJ            *string
	RG                 *string
	InscricaoEstadual  *string
	InscricaoMunicipal *string
	Email              *string
	EmailNfe           *string
	Celular            *string
	Telefone           *string
	TelefoneAdicional  *string
	Site               *string
	TipoPessoa         *string
	Situacao           *string
	StatusCrm          *string
	SellerID           *int64

	EnderecoLogradouro  *string
	EnderecoNumero      *string
	EnderecoComplemento *string
	EnderecoBairro      *string
	EnderecoMunicipio   *string
	EnderecoUF          *string
	EnderecoCEP         *string
	EnderecoPais        *string

	EnderecoCobrancaLogradouro  *string
	EnderecoCobrancaNumero      *string
	EnderecoCobrancaComplemento *string
	EnderecoCobrancaBairro      *string
	EnderecoCobrancaMunicipio   *string
	EnderecoCobrancaUF          *string
	EnderecoCobrancaCEP         *string
	EnderecoCobrancaPais        *string

	CPFMAe               *string
	CPFPai               *string
	NomeMae              *string
	NomePai              *string
	DataNascimento       *string
	EstadoCivil          *int64
	Naturalidade         *string
	Profissao            *string
	Sexo                 *string
	LimiteCreditoCents   *int64
	RegimeTributario     *int64
	Observacoes          *string
	ObservacoesDoContato *string
	DataCriacao          *string
	DataAtualizacao      *string
}

func newContactRow(id int64) *ContactRow {
	return &ContactRow{ID: id, Present: map[string]bool{}}
}

func (row2 *ContactRow) set(col string) {
	row2.Present[col] = true
}

// contactColumns lists every mapped contacts column in a stable order.
var contactColumns = []string{
	"codigo", "nome", "fantasia", "cpf_cnpj", "rg", "inscricao_estadual", "inscricao_municipal",
	"email", "email_nfe", "celular", "telefone", "telefone_adicional", "site",
	"tipo_pessoa", "situacao", "status_crm", "seller_id",
	"endereco_logradouro", "endereco_numero", "endereco_complemento", "endereco_bairro",
	"endereco_municipio", "endereco_uf", "endereco_cep", "endereco_pais",
	"endereco_cobranca_logradouro", "endereco_cobranca_numero", "endereco_cobranca_complemento",
	"endereco_cobranca_bairro", "endereco_cobranca_municipio", "endereco_cobranca_uf",
	"endereco_cobranca_cep", "endereco_cobranca_pais",
	"cpf_mae", "cpf_pai", "nome_mae", "nome_pai", "data_nascimento", "estado_civil",
	"naturalidade", "profissao", "sexo", "limite_credito_cents", "regime_tributario",
	"observacoes", "observacoes_do_contato", "data_criacao", "data_atualizacao",
}

// contactListColumns is the set of columns the /contatos list item carries
// (ListagemContatoModelResponse; contatos[] and tipos[] are children and
// are only written by a detail write).
var contactListColumns = map[string]bool{
	"codigo": true, "nome": true, "fantasia": true, "cpf_cnpj": true, "rg": true,
	"inscricao_estadual": true, "email": true, "celular": true, "telefone": true,
	"tipo_pessoa": true, "situacao": true, "status_crm": true, "seller_id": true,
	"endereco_logradouro": true, "endereco_numero": true, "endereco_complemento": true,
	"endereco_bairro": true, "endereco_municipio": true, "endereco_uf": true,
	"endereco_cep": true, "endereco_pais": true,
	"data_criacao": true, "data_atualizacao": true,
}

func (row3 *ContactRow) value(col string) any {
	switch col {
	case "codigo":
		return row3.Codigo
	case "nome":
		return row3.Nome
	case "fantasia":
		return row3.Fantasia
	case "cpf_cnpj":
		return row3.CPFCNPJ
	case "rg":
		return row3.RG
	case "inscricao_estadual":
		return row3.InscricaoEstadual
	case "inscricao_municipal":
		return row3.InscricaoMunicipal
	case "email":
		return row3.Email
	case "email_nfe":
		return row3.EmailNfe
	case "celular":
		return row3.Celular
	case "telefone":
		return row3.Telefone
	case "telefone_adicional":
		return row3.TelefoneAdicional
	case "site":
		return row3.Site
	case "tipo_pessoa":
		return row3.TipoPessoa
	case "situacao":
		return row3.Situacao
	case "status_crm":
		return row3.StatusCrm
	case "seller_id":
		return row3.SellerID
	case "endereco_logradouro":
		return row3.EnderecoLogradouro
	case "endereco_numero":
		return row3.EnderecoNumero
	case "endereco_complemento":
		return row3.EnderecoComplemento
	case "endereco_bairro":
		return row3.EnderecoBairro
	case "endereco_municipio":
		return row3.EnderecoMunicipio
	case "endereco_uf":
		return row3.EnderecoUF
	case "endereco_cep":
		return row3.EnderecoCEP
	case "endereco_pais":
		return row3.EnderecoPais
	case "endereco_cobranca_logradouro":
		return row3.EnderecoCobrancaLogradouro
	case "endereco_cobranca_numero":
		return row3.EnderecoCobrancaNumero
	case "endereco_cobranca_complemento":
		return row3.EnderecoCobrancaComplemento
	case "endereco_cobranca_bairro":
		return row3.EnderecoCobrancaBairro
	case "endereco_cobranca_municipio":
		return row3.EnderecoCobrancaMunicipio
	case "endereco_cobranca_uf":
		return row3.EnderecoCobrancaUF
	case "endereco_cobranca_cep":
		return row3.EnderecoCobrancaCEP
	case "endereco_cobranca_pais":
		return row3.EnderecoCobrancaPais
	case "cpf_mae":
		return row3.CPFMAe
	case "cpf_pai":
		return row3.CPFPai
	case "nome_mae":
		return row3.NomeMae
	case "nome_pai":
		return row3.NomePai
	case "data_nascimento":
		return row3.DataNascimento
	case "estado_civil":
		return row3.EstadoCivil
	case "naturalidade":
		return row3.Naturalidade
	case "profissao":
		return row3.Profissao
	case "sexo":
		return row3.Sexo
	case "limite_credito_cents":
		return row3.LimiteCreditoCents
	case "regime_tributario":
		return row3.RegimeTributario
	case "observacoes":
		return row3.Observacoes
	case "observacoes_do_contato":
		return row3.ObservacoesDoContato
	case "data_criacao":
		return row3.DataCriacao
	case "data_atualizacao":
		return row3.DataAtualizacao
	}
	return nil
}

// ContactPerson matches contact_persons.
type ContactPerson struct {
	PersonID int64
	Nome     *string
	Email    *string
	Telefone *string
	Ramal    *string
	Setor    *string
}

// ContactTypeRef is one tipos[] entry with its stub name.
type ContactTypeRef struct {
	TypeID int64
	Nome   *string
}

// ContactList is one mapped /contatos list item.
type ContactList struct {
	Row   *ContactRow
	Stubs []Stub
}

// ContactDetail is one mapped GET /contatos/{id} detail.
type ContactDetail struct {
	Row       *ContactRow
	Persons   []ContactPerson
	TypeLinks []ContactTypeRef
	Stubs     []Stub
}

var contactListKnown = map[string]bool{
	"celular": true, "codigo": true, "contatos": true, "cpfCnpj": true,
	"dataAtualizacao": true, "dataCriacao": true, "email": true, "endereco": true,
	"fantasia": true, "id": true, "inscricaoEstadual": true, "nome": true,
	"rg": true, "situacao": true, "statusCrm": true, "telefone": true,
	"tipoPessoa": true, "tipos": true, "vendedor": true,
}

var contactDetailKnown = map[string]bool{
	"celular": true, "codigo": true, "contatos": true, "cpfCnpj": true,
	"cpfMae": true, "cpfPai": true, "dataAtualizacao": true, "dataCriacao": true,
	"dataNascimento": true, "email": true, "emailNfe": true, "endereco": true,
	"enderecoCobranca": true, "estadoCivil": true, "fantasia": true, "id": true,
	"inscricaoEstadual": true, "inscricaoMunicipal": true, "limiteCredito": true,
	"naturalidade": true, "nome": true, "nomeMae": true, "nomePai": true,
	"observacoes": true, "observacoesDoContato": true, "profissao": true,
	"regimeTributario": true, "rg": true, "sexo": true, "site": true,
	"situacao": true, "statusCrm": true, "telefone": true, "telefoneAdicional": true,
	"tipoPessoa": true, "tipos": true, "vendedor": true,
}

var enderecoKnown = map[string]bool{
	"bairro": true, "cep": true, "complemento": true, "endereco": true,
	"municipio": true, "numero": true, "pais": true, "uf": true,
}

func mapContactBase(object rawObj, res *Result, row *ContactRow, prefix string, stubs *[]Stub, detail bool) error {
	if codigo, ok := optString(object, res, prefix, "codigo"); ok {
		row.Codigo = codigo
		row.set("codigo")
	}
	if nomeValue, ok := optString(object, res, prefix, "nome"); ok {
		row.Nome = nomeValue
		row.set("nome")
	}
	if fantasia, ok := optString(object, res, prefix, "fantasia"); ok {
		row.Fantasia = fantasia
		row.set("fantasia")
	}
	if cpfCnpj, ok := optString(object, res, prefix, "cpfCnpj"); ok {
		row.CPFCNPJ = cpfCnpj
		row.set("cpf_cnpj")
	}
	if rg, ok := optString(object, res, prefix, "rg"); ok {
		row.RG = rg
		row.set("rg")
	}
	if inscricaoEstadual, ok := optString(object, res, prefix, "inscricaoEstadual"); ok {
		row.InscricaoEstadual = inscricaoEstadual
		row.set("inscricao_estadual")
	}
	if email, ok := optString(object, res, prefix, "email"); ok {
		row.Email = email
		row.set("email")
	}
	if celular, ok := optString(object, res, prefix, "celular"); ok {
		row.Celular = celular
		row.set("celular")
	}
	if telefone, ok := optString(object, res, prefix, "telefone"); ok {
		row.Telefone = telefone
		row.set("telefone")
	}
	if tipoPessoa, ok := optString(object, res, prefix, "tipoPessoa"); ok {
		if err := checkEnum(prefix+"tipoPessoa", *tipoPessoa, contactTipoPessoaSet); err != nil {
			return err
		}
		row.TipoPessoa = tipoPessoa
		row.set("tipo_pessoa")
	}
	if situacao, ok := optString(object, res, prefix, "situacao"); ok {
		if err := checkEnum(prefix+"situacao", *situacao, contactSituacaoSet); err != nil {
			return err
		}
		row.Situacao = situacao
		row.set("situacao")
	}
	if statusCrm, ok := optString(object, res, prefix, "statusCrm"); ok {
		if err := checkEnum(prefix+"statusCrm", *statusCrm, contactStatusCrmSet); err != nil {
			return err
		}
		row.StatusCrm = statusCrm
		row.set("status_crm")
	}
	if dataCriacao, ok := optTime(object, res, prefix, "dataCriacao"); ok {
		row.DataCriacao = dataCriacao
		row.set("data_criacao")
	}
	if dataAtualizacao, ok := optTime(object, res, prefix, "dataAtualizacao"); ok {
		row.DataAtualizacao = dataAtualizacao
		row.set("data_atualizacao")
	}
	if end, ok := optObj(object, res, prefix, "endereco"); ok {
		mapEndereco(end, res, prefix+"endereco.", row, false)
	}
	if detail {
		if end, ok := optObj(object, res, prefix, "enderecoCobranca"); ok {
			mapEndereco(end, res, prefix+"enderecoCobranca.", row, true)
		}
	}
	// vendedor nests VendedorResponseModel (id, nome). sellers carries no
	// name column, so the name is counted as skipped.
	if vend, ok := optObj(object, res, prefix, "vendedor"); ok {
		for _, key := range unknownTop(vend, map[string]bool{"id": true, "nome": true}) {
			res.add(prefix + "vendedor." + key)
		}
		if id, ok := optID(vend, res, prefix+"vendedor.", "id"); ok {
			row.SellerID = id
			row.set("seller_id")
			*stubs = append(*stubs, Stub{Table: "sellers", ID: *id})
		}
		if _, ok := optString(vend, res, prefix+"vendedor.", "nome"); ok {
			res.add(prefix + "vendedor.nome")
		}
	}
	return nil
}

func mapEndereco(end rawObj, res *Result, prefix string, row *ContactRow, cobranca bool) {
	for _, key2 := range unknownTop(end, enderecoKnown) {
		res.add(prefix + key2)
	}
	set := func(col string, enderecoLogradouro *string, ok bool) {
		if ok {
			switch col {
			case "endereco_logradouro":
				row.EnderecoLogradouro = enderecoLogradouro
			case "endereco_numero":
				row.EnderecoNumero = enderecoLogradouro
			case "endereco_complemento":
				row.EnderecoComplemento = enderecoLogradouro
			case "endereco_bairro":
				row.EnderecoBairro = enderecoLogradouro
			case "endereco_municipio":
				row.EnderecoMunicipio = enderecoLogradouro
			case "endereco_uf":
				row.EnderecoUF = enderecoLogradouro
			case "endereco_cep":
				row.EnderecoCEP = enderecoLogradouro
			case "endereco_pais":
				row.EnderecoPais = enderecoLogradouro
			case "endereco_cobranca_logradouro":
				row.EnderecoCobrancaLogradouro = enderecoLogradouro
			case "endereco_cobranca_numero":
				row.EnderecoCobrancaNumero = enderecoLogradouro
			case "endereco_cobranca_complemento":
				row.EnderecoCobrancaComplemento = enderecoLogradouro
			case "endereco_cobranca_bairro":
				row.EnderecoCobrancaBairro = enderecoLogradouro
			case "endereco_cobranca_municipio":
				row.EnderecoCobrancaMunicipio = enderecoLogradouro
			case "endereco_cobranca_uf":
				row.EnderecoCobrancaUF = enderecoLogradouro
			case "endereco_cobranca_cep":
				row.EnderecoCobrancaCEP = enderecoLogradouro
			case "endereco_cobranca_pais":
				row.EnderecoCobrancaPais = enderecoLogradouro
			}
			row.set(col)
		}
	}
	item2 := ""
	if cobranca {
		item2 = "endereco_cobranca_"
	} else {
		item2 = "endereco_"
	}
	if endereco, ok := optString(end, res, prefix, "endereco"); ok {
		set(item2+"logradouro", endereco, ok)
	}
	if numero, ok := optString(end, res, prefix, "numero"); ok {
		set(item2+"numero", numero, ok)
	}
	if complemento, ok := optString(end, res, prefix, "complemento"); ok {
		set(item2+"complemento", complemento, ok)
	}
	if bairro, ok := optString(end, res, prefix, "bairro"); ok {
		set(item2+"bairro", bairro, ok)
	}
	if municipio, ok := optString(end, res, prefix, "municipio"); ok {
		set(item2+"municipio", municipio, ok)
	}
	if uf, ok := optString(end, res, prefix, "uf"); ok {
		set(item2+"uf", uf, ok)
	}
	if cep, ok := optString(end, res, prefix, "cep"); ok {
		set(item2+"cep", cep, ok)
	}
	if pais, ok := optString(end, res, prefix, "pais"); ok {
		set(item2+"pais", pais, ok)
	}
}

// MapContactList maps one /contatos list item (ListagemContatoModelResponse). Children (contatos[], tipos[]) are not mapped here: a list write never touches children.
func MapContactList(raw json.RawMessage) (*ContactList, Result, error) {
	var res Result
	object2, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key3 := range unknownTop(object2, contactListKnown) {
		res.add(key3)
	}
	id, ok := optID(object2, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: contact list item without id")
	}
	contactList := &ContactList{Row: newContactRow(*id)}
	if err := mapContactBase(object2, &res, contactList.Row, "", &contactList.Stubs, false); err != nil {
		return nil, res, err
	}
	// The list also nests contatos[] and tipos[], but a list write never
	// touches children, so they are only noted as deferred, not skipped.
	return contactList, res.finish(), nil
}

// MapContactDetail maps one GET /contatos/{id} detail (ObterContatoModelResponse).
func MapContactDetail(raw json.RawMessage) (*ContactDetail, Result, error) {
	var res Result
	object3, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key4 := range unknownTop(object3, contactDetailKnown) {
		res.add(key4)
	}
	id, ok := optID(object3, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: contact detail without id")
	}
	detail2 := &ContactDetail{Row: newContactRow(*id)}
	if err := mapContactBase(object3, &res, detail2.Row, "", &detail2.Stubs, true); err != nil {
		return nil, res, err
	}
	if inscricaoMunicipal, ok := optString(object3, &res, "", "inscricaoMunicipal"); ok {
		detail2.Row.InscricaoMunicipal = inscricaoMunicipal
		detail2.Row.set("inscricao_municipal")
	}
	if emailNfe, ok := optString(object3, &res, "", "emailNfe"); ok {
		detail2.Row.EmailNfe = emailNfe
		detail2.Row.set("email_nfe")
	}
	if telefoneAdicional, ok := optString(object3, &res, "", "telefoneAdicional"); ok {
		detail2.Row.TelefoneAdicional = telefoneAdicional
		detail2.Row.set("telefone_adicional")
	}
	if site, ok := optString(object3, &res, "", "site"); ok {
		detail2.Row.Site = site
		detail2.Row.set("site")
	}
	if cpfMae, ok := optString(object3, &res, "", "cpfMae"); ok {
		detail2.Row.CPFMAe = cpfMae
		detail2.Row.set("cpf_mae")
	}
	if cpfPai, ok := optString(object3, &res, "", "cpfPai"); ok {
		detail2.Row.CPFPai = cpfPai
		detail2.Row.set("cpf_pai")
	}
	if nomeMae, ok := optString(object3, &res, "", "nomeMae"); ok {
		detail2.Row.NomeMae = nomeMae
		detail2.Row.set("nome_mae")
	}
	if nomePai, ok := optString(object3, &res, "", "nomePai"); ok {
		detail2.Row.NomePai = nomePai
		detail2.Row.set("nome_pai")
	}
	// dataNascimento is a DATE: ParseTimestamp returns it unchanged.
	if dataNascimento, ok := optTime(object3, &res, "", "dataNascimento"); ok {
		detail2.Row.DataNascimento = dataNascimento
		detail2.Row.set("data_nascimento")
	}
	if estadoCivil, ok := optInt(object3, &res, "", "estadoCivil"); ok {
		if err := checkIntEnum("estadoCivil", *estadoCivil, estadoCivilSet); err != nil {
			return nil, res, err
		}
		detail2.Row.EstadoCivil = estadoCivil
		detail2.Row.set("estado_civil")
	}
	if naturalidade, ok := optString(object3, &res, "", "naturalidade"); ok {
		detail2.Row.Naturalidade = naturalidade
		detail2.Row.set("naturalidade")
	}
	if profissao, ok := optString(object3, &res, "", "profissao"); ok {
		detail2.Row.Profissao = profissao
		detail2.Row.set("profissao")
	}
	if sexo, ok := optString(object3, &res, "", "sexo"); ok {
		if err := checkEnum("sexo", *sexo, sexoSet); err != nil {
			return nil, res, err
		}
		detail2.Row.Sexo = sexo
		detail2.Row.set("sexo")
	}
	if limiteCredito, ok := optMoney(object3, &res, "", "limiteCredito"); ok {
		detail2.Row.LimiteCreditoCents = limiteCredito
		detail2.Row.set("limite_credito_cents")
	}
	if regimeTributario, ok := optInt(object3, &res, "", "regimeTributario"); ok {
		if err := checkIntEnum("regimeTributario", *regimeTributario, regimeTributarioSet); err != nil {
			return nil, res, err
		}
		detail2.Row.RegimeTributario = regimeTributario
		detail2.Row.set("regime_tributario")
	}
	if observacoes, ok := optString(object3, &res, "", "observacoes"); ok {
		detail2.Row.Observacoes = observacoes
		detail2.Row.set("observacoes")
	}
	if observacoesDoContato, ok := optString(object3, &res, "", "observacoesDoContato"); ok {
		detail2.Row.ObservacoesDoContato = observacoesDoContato
		detail2.Row.set("observacoes_do_contato")
	}
	if arr, ok := optArray(object3, &res, "", "contatos"); ok {
		for _, item := range arr {
			po, err := asObject(item)
			if err != nil {
				res.add("contatos")
				continue
			}
			for _, key5 := range unknownTop(po, map[string]bool{"email": true, "id": true, "nome": true, "ramal": true, "setor": true, "telefone": true}) {
				res.add("contatos." + key5)
			}
			pid, ok := optID(po, &res, "contatos.", "id")
			if !ok {
				res.add("contatos.id")
				continue
			}
			item4 := ContactPerson{PersonID: *pid}
			if value42, ok := optString(po, &res, "contatos.", "nome"); ok {
				item4.Nome = value42
			}
			if emailValue, ok := optString(po, &res, "contatos.", "email"); ok {
				item4.Email = emailValue
			}
			if telefoneValue, ok := optString(po, &res, "contatos.", "telefone"); ok {
				item4.Telefone = telefoneValue
			}
			if ramal, ok := optString(po, &res, "contatos.", "ramal"); ok {
				item4.Ramal = ramal
			}
			if setor, ok := optString(po, &res, "contatos.", "setor"); ok {
				item4.Setor = setor
			}
			detail2.Persons = append(detail2.Persons, item4)
		}
	}
	if arr, ok := optArray(object3, &res, "", "tipos"); ok {
		for _, item := range arr {
			to, err := asObject(item)
			if err != nil {
				res.add("tipos")
				continue
			}
			for _, key6 := range unknownTop(to, map[string]bool{"descricao": true, "id": true}) {
				res.add("tipos." + key6)
			}
			tid, ok := optID(to, &res, "tipos.", "id")
			if !ok {
				res.add("tipos.id")
				continue
			}
			test := ContactTypeRef{TypeID: *tid}
			texts := map[string]string{}
			if nome, ok := optString(to, &res, "tipos.", "descricao"); ok {
				test.Nome = nome
				texts["nome"] = *nome
			}
			detail2.TypeLinks = append(detail2.TypeLinks, test)
			detail2.Stubs = append(detail2.Stubs, Stub{Table: "contact_types", ID: *tid, Texts: texts})
		}
	}
	return detail2, res.finish(), nil
}
