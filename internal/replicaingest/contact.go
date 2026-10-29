package replicaingest

import (
	"encoding/json"
	"fmt"
)

// ContactRow matches the contacts table columns. Present records which
// columns this payload carried, so a list write updates only those.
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

func (r *ContactRow) set(col string) {
	r.Present[col] = true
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

func (r *ContactRow) value(col string) any {
	switch col {
	case "codigo":
		return r.Codigo
	case "nome":
		return r.Nome
	case "fantasia":
		return r.Fantasia
	case "cpf_cnpj":
		return r.CPFCNPJ
	case "rg":
		return r.RG
	case "inscricao_estadual":
		return r.InscricaoEstadual
	case "inscricao_municipal":
		return r.InscricaoMunicipal
	case "email":
		return r.Email
	case "email_nfe":
		return r.EmailNfe
	case "celular":
		return r.Celular
	case "telefone":
		return r.Telefone
	case "telefone_adicional":
		return r.TelefoneAdicional
	case "site":
		return r.Site
	case "tipo_pessoa":
		return r.TipoPessoa
	case "situacao":
		return r.Situacao
	case "status_crm":
		return r.StatusCrm
	case "seller_id":
		return r.SellerID
	case "endereco_logradouro":
		return r.EnderecoLogradouro
	case "endereco_numero":
		return r.EnderecoNumero
	case "endereco_complemento":
		return r.EnderecoComplemento
	case "endereco_bairro":
		return r.EnderecoBairro
	case "endereco_municipio":
		return r.EnderecoMunicipio
	case "endereco_uf":
		return r.EnderecoUF
	case "endereco_cep":
		return r.EnderecoCEP
	case "endereco_pais":
		return r.EnderecoPais
	case "endereco_cobranca_logradouro":
		return r.EnderecoCobrancaLogradouro
	case "endereco_cobranca_numero":
		return r.EnderecoCobrancaNumero
	case "endereco_cobranca_complemento":
		return r.EnderecoCobrancaComplemento
	case "endereco_cobranca_bairro":
		return r.EnderecoCobrancaBairro
	case "endereco_cobranca_municipio":
		return r.EnderecoCobrancaMunicipio
	case "endereco_cobranca_uf":
		return r.EnderecoCobrancaUF
	case "endereco_cobranca_cep":
		return r.EnderecoCobrancaCEP
	case "endereco_cobranca_pais":
		return r.EnderecoCobrancaPais
	case "cpf_mae":
		return r.CPFMAe
	case "cpf_pai":
		return r.CPFPai
	case "nome_mae":
		return r.NomeMae
	case "nome_pai":
		return r.NomePai
	case "data_nascimento":
		return r.DataNascimento
	case "estado_civil":
		return r.EstadoCivil
	case "naturalidade":
		return r.Naturalidade
	case "profissao":
		return r.Profissao
	case "sexo":
		return r.Sexo
	case "limite_credito_cents":
		return r.LimiteCreditoCents
	case "regime_tributario":
		return r.RegimeTributario
	case "observacoes":
		return r.Observacoes
	case "observacoes_do_contato":
		return r.ObservacoesDoContato
	case "data_criacao":
		return r.DataCriacao
	case "data_atualizacao":
		return r.DataAtualizacao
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

func mapContactBase(o rawObj, res *Result, row *ContactRow, prefix string, stubs *[]Stub, detail bool) error {
	if v, ok := optString(o, res, prefix, "codigo"); ok {
		row.Codigo = v
		row.set("codigo")
	}
	if v, ok := optString(o, res, prefix, "nome"); ok {
		row.Nome = v
		row.set("nome")
	}
	if v, ok := optString(o, res, prefix, "fantasia"); ok {
		row.Fantasia = v
		row.set("fantasia")
	}
	if v, ok := optString(o, res, prefix, "cpfCnpj"); ok {
		row.CPFCNPJ = v
		row.set("cpf_cnpj")
	}
	if v, ok := optString(o, res, prefix, "rg"); ok {
		row.RG = v
		row.set("rg")
	}
	if v, ok := optString(o, res, prefix, "inscricaoEstadual"); ok {
		row.InscricaoEstadual = v
		row.set("inscricao_estadual")
	}
	if v, ok := optString(o, res, prefix, "email"); ok {
		row.Email = v
		row.set("email")
	}
	if v, ok := optString(o, res, prefix, "celular"); ok {
		row.Celular = v
		row.set("celular")
	}
	if v, ok := optString(o, res, prefix, "telefone"); ok {
		row.Telefone = v
		row.set("telefone")
	}
	if v, ok := optString(o, res, prefix, "tipoPessoa"); ok {
		if err := checkEnum(prefix+"tipoPessoa", *v, contactTipoPessoaSet); err != nil {
			return err
		}
		row.TipoPessoa = v
		row.set("tipo_pessoa")
	}
	if v, ok := optString(o, res, prefix, "situacao"); ok {
		if err := checkEnum(prefix+"situacao", *v, contactSituacaoSet); err != nil {
			return err
		}
		row.Situacao = v
		row.set("situacao")
	}
	if v, ok := optString(o, res, prefix, "statusCrm"); ok {
		if err := checkEnum(prefix+"statusCrm", *v, contactStatusCrmSet); err != nil {
			return err
		}
		row.StatusCrm = v
		row.set("status_crm")
	}
	if v, ok := optTime(o, res, prefix, "dataCriacao"); ok {
		row.DataCriacao = v
		row.set("data_criacao")
	}
	if v, ok := optTime(o, res, prefix, "dataAtualizacao"); ok {
		row.DataAtualizacao = v
		row.set("data_atualizacao")
	}
	if end, ok := optObj(o, res, prefix, "endereco"); ok {
		mapEndereco(end, res, prefix+"endereco.", row, false)
	}
	if detail {
		if end, ok := optObj(o, res, prefix, "enderecoCobranca"); ok {
			mapEndereco(end, res, prefix+"enderecoCobranca.", row, true)
		}
	}
	// vendedor nests VendedorResponseModel (id, nome). sellers carries no
	// name column, so the name is counted as skipped.
	if vend, ok := optObj(o, res, prefix, "vendedor"); ok {
		for _, k := range unknownTop(vend, map[string]bool{"id": true, "nome": true}) {
			res.add(prefix + "vendedor." + k)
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
	for _, k := range unknownTop(end, enderecoKnown) {
		res.add(prefix + k)
	}
	set := func(col string, v *string, ok bool) {
		if ok {
			switch col {
			case "endereco_logradouro":
				row.EnderecoLogradouro = v
			case "endereco_numero":
				row.EnderecoNumero = v
			case "endereco_complemento":
				row.EnderecoComplemento = v
			case "endereco_bairro":
				row.EnderecoBairro = v
			case "endereco_municipio":
				row.EnderecoMunicipio = v
			case "endereco_uf":
				row.EnderecoUF = v
			case "endereco_cep":
				row.EnderecoCEP = v
			case "endereco_pais":
				row.EnderecoPais = v
			case "endereco_cobranca_logradouro":
				row.EnderecoCobrancaLogradouro = v
			case "endereco_cobranca_numero":
				row.EnderecoCobrancaNumero = v
			case "endereco_cobranca_complemento":
				row.EnderecoCobrancaComplemento = v
			case "endereco_cobranca_bairro":
				row.EnderecoCobrancaBairro = v
			case "endereco_cobranca_municipio":
				row.EnderecoCobrancaMunicipio = v
			case "endereco_cobranca_uf":
				row.EnderecoCobrancaUF = v
			case "endereco_cobranca_cep":
				row.EnderecoCobrancaCEP = v
			case "endereco_cobranca_pais":
				row.EnderecoCobrancaPais = v
			}
			row.set(col)
		}
	}
	p := ""
	if cobranca {
		p = "endereco_cobranca_"
	} else {
		p = "endereco_"
	}
	if v, ok := optString(end, res, prefix, "endereco"); ok {
		set(p+"logradouro", v, ok)
	}
	if v, ok := optString(end, res, prefix, "numero"); ok {
		set(p+"numero", v, ok)
	}
	if v, ok := optString(end, res, prefix, "complemento"); ok {
		set(p+"complemento", v, ok)
	}
	if v, ok := optString(end, res, prefix, "bairro"); ok {
		set(p+"bairro", v, ok)
	}
	if v, ok := optString(end, res, prefix, "municipio"); ok {
		set(p+"municipio", v, ok)
	}
	if v, ok := optString(end, res, prefix, "uf"); ok {
		set(p+"uf", v, ok)
	}
	if v, ok := optString(end, res, prefix, "cep"); ok {
		set(p+"cep", v, ok)
	}
	if v, ok := optString(end, res, prefix, "pais"); ok {
		set(p+"pais", v, ok)
	}
}

// MapContactList maps one /contatos list item
// (ListagemContatoModelResponse). Children (contatos[], tipos[]) are not
// mapped here: a list write never touches children.
func MapContactList(raw json.RawMessage) (*ContactList, Result, error) {
	var res Result
	o, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, k := range unknownTop(o, contactListKnown) {
		res.add(k)
	}
	id, ok := optID(o, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: contact list item without id")
	}
	c := &ContactList{Row: newContactRow(*id)}
	if err := mapContactBase(o, &res, c.Row, "", &c.Stubs, false); err != nil {
		return nil, res, err
	}
	// The list also nests contatos[] and tipos[], but a list write never
	// touches children, so they are only noted as deferred, not skipped.
	return c, res.finish(), nil
}

// MapContactDetail maps one GET /contatos/{id} detail
// (ObterContatoModelResponse).
func MapContactDetail(raw json.RawMessage) (*ContactDetail, Result, error) {
	var res Result
	o, err := asObject(raw)
	if err != nil {
		return nil, res, err
	}
	for _, k := range unknownTop(o, contactDetailKnown) {
		res.add(k)
	}
	id, ok := optID(o, &res, "", "id")
	if !ok {
		return nil, res, fmt.Errorf("replicaingest: contact detail without id")
	}
	d := &ContactDetail{Row: newContactRow(*id)}
	if err := mapContactBase(o, &res, d.Row, "", &d.Stubs, true); err != nil {
		return nil, res, err
	}
	if v, ok := optString(o, &res, "", "inscricaoMunicipal"); ok {
		d.Row.InscricaoMunicipal = v
		d.Row.set("inscricao_municipal")
	}
	if v, ok := optString(o, &res, "", "emailNfe"); ok {
		d.Row.EmailNfe = v
		d.Row.set("email_nfe")
	}
	if v, ok := optString(o, &res, "", "telefoneAdicional"); ok {
		d.Row.TelefoneAdicional = v
		d.Row.set("telefone_adicional")
	}
	if v, ok := optString(o, &res, "", "site"); ok {
		d.Row.Site = v
		d.Row.set("site")
	}
	if v, ok := optString(o, &res, "", "cpfMae"); ok {
		d.Row.CPFMAe = v
		d.Row.set("cpf_mae")
	}
	if v, ok := optString(o, &res, "", "cpfPai"); ok {
		d.Row.CPFPai = v
		d.Row.set("cpf_pai")
	}
	if v, ok := optString(o, &res, "", "nomeMae"); ok {
		d.Row.NomeMae = v
		d.Row.set("nome_mae")
	}
	if v, ok := optString(o, &res, "", "nomePai"); ok {
		d.Row.NomePai = v
		d.Row.set("nome_pai")
	}
	// dataNascimento is a DATE: ParseTimestamp returns it unchanged.
	if v, ok := optTime(o, &res, "", "dataNascimento"); ok {
		d.Row.DataNascimento = v
		d.Row.set("data_nascimento")
	}
	if v, ok := optInt(o, &res, "", "estadoCivil"); ok {
		if err := checkIntEnum("estadoCivil", *v, estadoCivilSet); err != nil {
			return nil, res, err
		}
		d.Row.EstadoCivil = v
		d.Row.set("estado_civil")
	}
	if v, ok := optString(o, &res, "", "naturalidade"); ok {
		d.Row.Naturalidade = v
		d.Row.set("naturalidade")
	}
	if v, ok := optString(o, &res, "", "profissao"); ok {
		d.Row.Profissao = v
		d.Row.set("profissao")
	}
	if v, ok := optString(o, &res, "", "sexo"); ok {
		if err := checkEnum("sexo", *v, sexoSet); err != nil {
			return nil, res, err
		}
		d.Row.Sexo = v
		d.Row.set("sexo")
	}
	if v, ok := optMoney(o, &res, "", "limiteCredito"); ok {
		d.Row.LimiteCreditoCents = v
		d.Row.set("limite_credito_cents")
	}
	if v, ok := optInt(o, &res, "", "regimeTributario"); ok {
		if err := checkIntEnum("regimeTributario", *v, regimeTributarioSet); err != nil {
			return nil, res, err
		}
		d.Row.RegimeTributario = v
		d.Row.set("regime_tributario")
	}
	if v, ok := optString(o, &res, "", "observacoes"); ok {
		d.Row.Observacoes = v
		d.Row.set("observacoes")
	}
	if v, ok := optString(o, &res, "", "observacoesDoContato"); ok {
		d.Row.ObservacoesDoContato = v
		d.Row.set("observacoes_do_contato")
	}
	if arr, ok := optArray(o, &res, "", "contatos"); ok {
		for _, item := range arr {
			po, err := asObject(item)
			if err != nil {
				res.add("contatos")
				continue
			}
			for _, k := range unknownTop(po, map[string]bool{"email": true, "id": true, "nome": true, "ramal": true, "setor": true, "telefone": true}) {
				res.add("contatos." + k)
			}
			pid, ok := optID(po, &res, "contatos.", "id")
			if !ok {
				res.add("contatos.id")
				continue
			}
			p := ContactPerson{PersonID: *pid}
			if v, ok := optString(po, &res, "contatos.", "nome"); ok {
				p.Nome = v
			}
			if v, ok := optString(po, &res, "contatos.", "email"); ok {
				p.Email = v
			}
			if v, ok := optString(po, &res, "contatos.", "telefone"); ok {
				p.Telefone = v
			}
			if v, ok := optString(po, &res, "contatos.", "ramal"); ok {
				p.Ramal = v
			}
			if v, ok := optString(po, &res, "contatos.", "setor"); ok {
				p.Setor = v
			}
			d.Persons = append(d.Persons, p)
		}
	}
	if arr, ok := optArray(o, &res, "", "tipos"); ok {
		for _, item := range arr {
			to, err := asObject(item)
			if err != nil {
				res.add("tipos")
				continue
			}
			for _, k := range unknownTop(to, map[string]bool{"descricao": true, "id": true}) {
				res.add("tipos." + k)
			}
			tid, ok := optID(to, &res, "tipos.", "id")
			if !ok {
				res.add("tipos.id")
				continue
			}
			t := ContactTypeRef{TypeID: *tid}
			texts := map[string]string{}
			if nome, ok := optString(to, &res, "tipos.", "descricao"); ok {
				t.Nome = nome
				texts["nome"] = *nome
			}
			d.TypeLinks = append(d.TypeLinks, t)
			d.Stubs = append(d.Stubs, Stub{Table: "contact_types", ID: *tid, Texts: texts})
		}
	}
	return d, res.finish(), nil
}
