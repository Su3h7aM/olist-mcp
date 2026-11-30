package olistfake

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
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
