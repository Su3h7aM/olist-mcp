package olistfake

import (
	"maps"
	"net/http"
	"strconv"
	"time"
)

func (s *Server) cancelInvoiceXML(op operation, patch object) response {
	number, series := patch["numeroNota"], patch["serieNota"]
	for path, row := range s.seed.Records {
		if parentPath(path) != "/notas" || number == nil || scalarString(row["numero"]) != number || scalarString(row["serie"]) != series {
			continue
		}
		s.update(path, object{"situacao": 3})
		if patch["estornarContas"] == "S" {
			s.postAccounts(path, true)
		}
		if patch["estornarEstoque"] == "S" {
			s.postStock(path, true, nil)
		}
		return result(op.status, s.contract.project(op.response, patch))
	}
	return problem(http.StatusNotFound, "invoice number and series not in seed")
}

func (s *Server) createShippingGroup(op operation, patch object) response {
	if !s.shippingSourcesExist(patch) {
		return problem(http.StatusNotFound, "shipment source not in seed")
	}
	id := s.create("/expedicao", object{"data": time.Now().Format(time.DateOnly)})
	path := recordPath("/expedicao", id)
	s.update(path, object{"identificacao": strconv.FormatInt(id, 10)})
	shipments := s.addShippingSources(path, patch)
	if op.ID == "OneStepShippingAction" {
		s.completeShippingGroup(path)
		items := make([]object, 0, len(shipments))
		for _, shipment := range shipments {
			items = append(items, object{"idPedido": shipment["idObjeto"], "idExpedicao": shipment["id"], "idAgrupamento": id, "urls": fictionalLabelURLs()})
		}
		return result(op.status, object{"itens": items})
	}
	ids := make([]int64, 0, len(shipments))
	for _, shipment := range shipments {
		ids = append(ids, asID(shipment["id"]))
	}
	return result(op.status, object{"id": id, "idsExpedicao": ids})
}

var shippingSources = []struct{ field, collection, kind, relation string }{
	{"idsNotasFiscais", "/notas", "nota", "notaFiscal"},
	{"idsPedidos", "/pedidos", "pedido", "venda"},
}

func (s *Server) shippingSourcesExist(patch object) bool {
	for _, source := range shippingSources {
		ids, _ := patch[source.field].([]any)
		for _, id := range ids {
			if s.seed.Records[recordPath(source.collection, asID(id))] == nil {
				return false
			}
		}
	}
	return true
}

func (s *Server) addShippingSources(path string, patch object) []object {
	collection := path + "/expedicao"
	var added []object
	add := func(row object, sourceID int64, sourceType string) {
		row["idObjeto"], row["tipoObjeto"], row["situacao"] = sourceID, sourceType, "Pendente"
		id := s.create(collection, row)
		added = append(added, s.seed.Records[recordPath(collection, id)])
	}
	for _, source := range shippingSources {
		ids, _ := patch[source.field].([]any)
		for _, id := range ids {
			add(object{source.relation: object{"id": id}}, asID(id), source.kind)
		}
	}
	for _, shipment := range objectRows(patch["objetosAvulsos"]) {
		add(maps.Clone(shipment), 0, "avulso")
	}
	return added
}

func (s *Server) completeShippingGroup(path string) {
	for _, row := range objectRows(s.seed.Records[path]["expedicoes"]) {
		row["situacao"] = "Concluída"
		if child := s.seed.Records[recordPath(path+"/expedicao", asID(row["id"]))]; child != nil {
			child["situacao"] = row["situacao"]
		}
	}
}

func (s *Server) updateShippingGroup(path string, op operation, patch object) response {
	if op.ID == "ConcluirAgrupamentoAction" {
		s.completeShippingGroup(path)
	} else if s.shippingSourcesExist(patch) {
		s.addShippingSources(path, patch)
	} else {
		return problem(http.StatusNotFound, "shipment source not in seed")
	}
	return s.writeResponse(op, asID(s.seed.Records[path]["id"]))
}
