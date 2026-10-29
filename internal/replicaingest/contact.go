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

func (row *ContactRow) set(col string) {
	row.Present[col] = true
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

func (row *ContactRow) value(col string) any {
	switch col {
	case "codigo":
		return row.Codigo
	case "nome":
		return row.Nome
	case "fantasia":
		return row.Fantasia
	case "cpf_cnpj":
		return row.CPFCNPJ
	case "rg":
		return row.RG
	case "inscricao_estadual":
		return row.InscricaoEstadual
	case "inscricao_municipal":
		return row.InscricaoMunicipal
	case "email":
		return row.Email
	case "email_nfe":
		return row.EmailNfe
	case "celular":
		return row.Celular
	case "telefone":
		return row.Telefone
	case "telefone_adicional":
		return row.TelefoneAdicional
	case "site":
		return row.Site
	case "tipo_pessoa":
		return row.TipoPessoa
	case "situacao":
		return row.Situacao
	case "status_crm":
		return row.StatusCrm
	case "seller_id":
		return row.SellerID
	case "endereco_logradouro":
		return row.EnderecoLogradouro
	case "endereco_numero":
		return row.EnderecoNumero
	case "endereco_complemento":
		return row.EnderecoComplemento
	case "endereco_bairro":
		return row.EnderecoBairro
	case "endereco_municipio":
		return row.EnderecoMunicipio
	case "endereco_uf":
		return row.EnderecoUF
	case "endereco_cep":
		return row.EnderecoCEP
	case "endereco_pais":
		return row.EnderecoPais
	case "endereco_cobranca_logradouro":
		return row.EnderecoCobrancaLogradouro
	case "endereco_cobranca_numero":
		return row.EnderecoCobrancaNumero
	case "endereco_cobranca_complemento":
		return row.EnderecoCobrancaComplemento
	case "endereco_cobranca_bairro":
		return row.EnderecoCobrancaBairro
	case "endereco_cobranca_municipio":
		return row.EnderecoCobrancaMunicipio
	case "endereco_cobranca_uf":
		return row.EnderecoCobrancaUF
	case "endereco_cobranca_cep":
		return row.EnderecoCobrancaCEP
	case "endereco_cobranca_pais":
		return row.EnderecoCobrancaPais
	case "cpf_mae":
		return row.CPFMAe
	case "cpf_pai":
		return row.CPFPai
	case "nome_mae":
		return row.NomeMae
	case "nome_pai":
		return row.NomePai
	case "data_nascimento":
		return row.DataNascimento
	case "estado_civil":
		return row.EstadoCivil
	case "naturalidade":
		return row.Naturalidade
	case "profissao":
		return row.Profissao
	case "sexo":
		return row.Sexo
	case "limite_credito_cents":
		return row.LimiteCreditoCents
	case "regime_tributario":
		return row.RegimeTributario
	case "observacoes":
		return row.Observacoes
	case "observacoes_do_contato":
		return row.ObservacoesDoContato
	case "data_criacao":
		return row.DataCriacao
	case "data_atualizacao":
		return row.DataAtualizacao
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
	for _, key := range unknownTop(end, enderecoKnown) {
		res.add(prefix + key)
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
	colPrefix := ""
	if cobranca {
		colPrefix = "endereco_cobranca_"
	} else {
		colPrefix = "endereco_"
	}
	if endereco, ok := optString(end, res, prefix, "endereco"); ok {
		set(colPrefix+"logradouro", endereco, ok)
	}
	if numero, ok := optString(end, res, prefix, "numero"); ok {
		set(colPrefix+"numero", numero, ok)
	}
	if complemento, ok := optString(end, res, prefix, "complemento"); ok {
		set(colPrefix+"complemento", complemento, ok)
	}
	if bairro, ok := optString(end, res, prefix, "bairro"); ok {
		set(colPrefix+"bairro", bairro, ok)
	}
	if municipio, ok := optString(end, res, prefix, "municipio"); ok {
		set(colPrefix+"municipio", municipio, ok)
	}
	if uf, ok := optString(end, res, prefix, "uf"); ok {
		set(colPrefix+"uf", uf, ok)
	}
	if cep, ok := optString(end, res, prefix, "cep"); ok {
		set(colPrefix+"cep", cep, ok)
	}
	if pais, ok := optString(end, res, prefix, "pais"); ok {
		set(colPrefix+"pais", pais, ok)
	}
}

// MapContactList maps one /contatos list item (ListagemContatoModelResponse). Children (contatos[], tipos[]) are not mapped here: a list write never touches children.
func MapContactList(raw json.RawMessage) (*ContactList, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, contactListKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: contact list item without id")
	}
	contactList := &ContactList{Row: newContactRow(*id)}
	if err := mapContactBase(object, &res, contactList.Row, "", &contactList.Stubs, false); err != nil {
		return nil, res, err
	}
	// The list also nests contatos[] and tipos[], but a list write never
	// touches children, so they are only noted as deferred, not skipped.
	return contactList, res.finish(), nil
}

// MapContactDetail maps one GET /contatos/{id} detail (ObterContatoModelResponse).
func MapContactDetail(raw json.RawMessage) (*ContactDetail, Result, error) {
	var res Result
	object, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, key := range unknownTop(object, contactDetailKnown) {
		res.add(key)
	}
	id, ok := optID(object, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: contact detail without id")
	}
	detail := &ContactDetail{Row: newContactRow(*id)}
	if err := mapContactBase(object, &res, detail.Row, "", &detail.Stubs, true); err != nil {
		return nil, res, err
	}
	if inscricaoMunicipal, ok := optString(object, &res, "", "inscricaoMunicipal"); ok {
		detail.Row.InscricaoMunicipal = inscricaoMunicipal
		detail.Row.set("inscricao_municipal")
	}
	if emailNfe, ok := optString(object, &res, "", "emailNfe"); ok {
		detail.Row.EmailNfe = emailNfe
		detail.Row.set("email_nfe")
	}
	if telefoneAdicional, ok := optString(object, &res, "", "telefoneAdicional"); ok {
		detail.Row.TelefoneAdicional = telefoneAdicional
		detail.Row.set("telefone_adicional")
	}
	if site, ok := optString(object, &res, "", "site"); ok {
		detail.Row.Site = site
		detail.Row.set("site")
	}
	if cpfMae, ok := optString(object, &res, "", "cpfMae"); ok {
		detail.Row.CPFMAe = cpfMae
		detail.Row.set("cpf_mae")
	}
	if cpfPai, ok := optString(object, &res, "", "cpfPai"); ok {
		detail.Row.CPFPai = cpfPai
		detail.Row.set("cpf_pai")
	}
	if nomeMae, ok := optString(object, &res, "", "nomeMae"); ok {
		detail.Row.NomeMae = nomeMae
		detail.Row.set("nome_mae")
	}
	if nomePai, ok := optString(object, &res, "", "nomePai"); ok {
		detail.Row.NomePai = nomePai
		detail.Row.set("nome_pai")
	}
	// dataNascimento is a DATE: ParseTimestamp returns it unchanged.
	if dataNascimento, ok := optTime(object, &res, "", "dataNascimento"); ok {
		detail.Row.DataNascimento = dataNascimento
		detail.Row.set("data_nascimento")
	}
	if estadoCivil, ok := optInt(object, &res, "", "estadoCivil"); ok {
		if err := checkIntEnum("estadoCivil", *estadoCivil, estadoCivilSet); err != nil {
			return nil, res, err
		}
		detail.Row.EstadoCivil = estadoCivil
		detail.Row.set("estado_civil")
	}
	if naturalidade, ok := optString(object, &res, "", "naturalidade"); ok {
		detail.Row.Naturalidade = naturalidade
		detail.Row.set("naturalidade")
	}
	if profissao, ok := optString(object, &res, "", "profissao"); ok {
		detail.Row.Profissao = profissao
		detail.Row.set("profissao")
	}
	if sexo, ok := optString(object, &res, "", "sexo"); ok {
		if err := checkEnum("sexo", *sexo, sexoSet); err != nil {
			return nil, res, err
		}
		detail.Row.Sexo = sexo
		detail.Row.set("sexo")
	}
	if limiteCredito, ok := optMoney(object, &res, "", "limiteCredito"); ok {
		detail.Row.LimiteCreditoCents = limiteCredito
		detail.Row.set("limite_credito_cents")
	}
	if regimeTributario, ok := optInt(object, &res, "", "regimeTributario"); ok {
		if err := checkIntEnum("regimeTributario", *regimeTributario, regimeTributarioSet); err != nil {
			return nil, res, err
		}
		detail.Row.RegimeTributario = regimeTributario
		detail.Row.set("regime_tributario")
	}
	if observacoes, ok := optString(object, &res, "", "observacoes"); ok {
		detail.Row.Observacoes = observacoes
		detail.Row.set("observacoes")
	}
	if observacoesDoContato, ok := optString(object, &res, "", "observacoesDoContato"); ok {
		detail.Row.ObservacoesDoContato = observacoesDoContato
		detail.Row.set("observacoes_do_contato")
	}
	if arr, ok := optArray(object, &res, "", "contatos"); ok {
		for _, item := range arr {
			personObj, err := asObject(item)
			if err != nil {
				res.add("contatos")
				continue
			}
			for _, key := range unknownTop(personObj, map[string]bool{"email": true, "id": true, "nome": true, "ramal": true, "setor": true, "telefone": true}) {
				res.add("contatos." + key)
			}
			pid, ok := optID(personObj, &res, "contatos.", "id")
			if !ok {
				res.add("contatos.id")
				continue
			}
			person := ContactPerson{PersonID: *pid}
			if personName, ok := optString(personObj, &res, "contatos.", "nome"); ok {
				person.Nome = personName
			}
			if emailValue, ok := optString(personObj, &res, "contatos.", "email"); ok {
				person.Email = emailValue
			}
			if telefoneValue, ok := optString(personObj, &res, "contatos.", "telefone"); ok {
				person.Telefone = telefoneValue
			}
			if ramal, ok := optString(personObj, &res, "contatos.", "ramal"); ok {
				person.Ramal = ramal
			}
			if setor, ok := optString(personObj, &res, "contatos.", "setor"); ok {
				person.Setor = setor
			}
			detail.Persons = append(detail.Persons, person)
		}
	}
	if arr, ok := optArray(object, &res, "", "tipos"); ok {
		for _, item := range arr {
			typeObj, err := asObject(item)
			if err != nil {
				res.add("tipos")
				continue
			}
			for _, key := range unknownTop(typeObj, map[string]bool{"descricao": true, "id": true}) {
				res.add("tipos." + key)
			}
			tid, ok := optID(typeObj, &res, "tipos.", "id")
			if !ok {
				res.add("tipos.id")
				continue
			}
			typeRef := ContactTypeRef{TypeID: *tid}
			texts := map[string]string{}
			if nome, ok := optString(typeObj, &res, "tipos.", "descricao"); ok {
				typeRef.Nome = nome
				texts["nome"] = *nome
			}
			detail.TypeLinks = append(detail.TypeLinks, typeRef)
			detail.Stubs = append(detail.Stubs, Stub{Table: "contact_types", ID: *tid, Texts: texts})
		}
	}
	return detail, res.finish(), nil
}
