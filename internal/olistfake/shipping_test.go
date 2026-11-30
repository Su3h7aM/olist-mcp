package olistfake

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestXMLCancellationUsesInvoiceNumberAndSeries(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{
		Access: "test-access", Refresh: "test-refresh", Lists: map[string]map[int64]object{},
		Records: map[string]object{"/notas/8": {"id": 8, "numero": "202", "serie": "1", "situacao": 1}},
	}
	server, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for key, value := range map[string]string{"numeroNota": "202", "serieNota": "1", "xml": "fictional.xml"} {
		if err := form.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, APIPath+"/notas/xml/cancelar", &body)
	req.Header.Set("Authorization", "Bearer "+seed.Access)
	req.Header.Set("Content-Type", form.FormDataContentType())
	res := httptest.NewRecorder()
	server.ServeHTTP(res, req)
	if res.Code != http.StatusOK || seed.Records["/notas/8"]["situacao"] != 3 {
		t.Fatalf("cancellation did not change the invoice, HTTP %d", res.Code)
	}
}

func TestShipmentUpdateAndOneStepShipping(t *testing.T) {
	s := newParityFake(t)
	s.seed.Records["/pedidos/8"] = object{"id": 8}
	created := decodeObject(parityWrite(t, s, "CriarAgrupamentoAction", "/expedicao", `{"idsPedidos":[8]}`))
	groupID := asID(created["id"])
	group := recordPath("/expedicao", groupID)
	shipments := objectRows(s.seed.Records[group]["expedicoes"])
	if len(shipments) != 1 {
		t.Fatal("group did not receive the order shipment")
	}
	id := asID(shipments[0]["id"])
	path := recordPath(group+"/expedicao", id)
	parityWrite(t, s, "AlterarExpedicaoAgrupamentoAction", path, `{"descricao":"Write only","volume":{"pesoBruto":2}}`)
	if field(shipments[0], "volume.pesoBruto") != 2.0 || shipments[0]["descricao"] != nil {
		t.Fatal("shipment update did not publish the new volume in the group detail")
	}
	second := decodeObject(parityWrite(t, s, "CriarAgrupamentoAction", "/expedicao", `{"idsExpedicoes":[`+strconv.FormatInt(id, 10)+`]}`))
	secondGroup := recordPath("/expedicao", asID(second["id"]))
	if s.seed.Records[path] != nil || s.seed.Records[recordPath(secondGroup+"/expedicao", id)] == nil ||
		s.seed.Lists["/expedicao"][groupID]["quantidadeObjetos"] != 0 {
		t.Fatal("the existing shipment did not move to the new group")
	}
	items := objectRows(decodeObject(parityWrite(t, s, "OneStepShippingAction", "/expedicao/etiquetas", `{"idsPedidos":[8]}`))["itens"])
	if len(items) != 1 || asID(items[0]["idPedido"]) != 8 {
		t.Fatal("one-step shipping did not return the requested order")
	}
	group = recordPath("/expedicao", asID(items[0]["idAgrupamento"]))
	path = recordPath(group+"/expedicao", asID(items[0]["idExpedicao"]))
	if s.seed.Records[path]["situacao"] != "Concluída" || items[0]["urls"] == nil {
		t.Fatal("one-step shipping did not complete the shipment and return labels")
	}
}

func TestShippingGroupAddsAndCompletesShipments(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{
		Access: "test-access", Refresh: "test-refresh", Lists: map[string]map[int64]object{},
		Records: map[string]object{"/pedidos/8": {"id": 8}},
	}
	server, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	created := server.mutate("/expedicao", contract.operations["CriarAgrupamentoAction"], object{"idsPedidos": []any{8.0}})
	group, _ := created.body.(object)
	path := recordPath("/expedicao", asID(group["id"]))
	if created.status != http.StatusOK || len(objectRows(seed.Records[path]["expedicoes"])) != 1 {
		t.Fatal("the grouping did not contain the shipment")
	}
	server.mutate(path+"/origens", contract.operations["AdicionarOrigensAgrupamentoAction"], object{"objetosAvulsos": []object{{"descricao": "Fictional parcel"}}})
	server.mutate(path+"/concluir", contract.operations["ConcluirAgrupamentoAction"], nil)
	shipments := objectRows(seed.Records[path]["expedicoes"])
	if len(shipments) != 2 || shipments[0]["situacao"] != "Concluída" || shipments[1]["situacao"] != "Concluída" {
		t.Fatal("group completion did not update both shipments")
	}
}
