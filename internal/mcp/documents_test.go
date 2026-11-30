package mcp

import (
	"net/http"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

func TestDocumentResultLimitIncludesBlobEncoding(t *testing.T) {
	document, _ := catalog.DocumentByOperation(catalog.InvoiceDocument)
	res := &olist.Response{Header: http.Header{"Content-Type": {"application/pdf"}}}
	res.Body = make([]byte, maxResultBytes*3/4)
	report := proxy.Report{Account: "empresa_01"}
	result := presentDocument(&report, document, "/notas/8/comprovante", res)
	if !result.IsError || report.Code != "response_too_large" {
		t.Fatal("encoded proof exceeded the result limit")
	}
	res.Body = res.Body[:len(res.Body)/2]
	report.Code = ""
	if presentDocument(&report, document, "/notas/8/comprovante", res).IsError || report.Code != "" {
		t.Fatal("proof below the result limit was refused")
	}
}
