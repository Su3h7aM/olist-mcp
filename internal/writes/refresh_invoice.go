package writes

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const cancelInvoiceXML = "CancelarXmlNotaFiscalAction"

// XML cancellation identifies the invoice by number and series. Resolve both
// against Olist before refreshing a detail, since numbers can repeat by series.
func (s *Service) cancelledInvoice(ctx context.Context, intent Intent, body []byte, result *Result) (refreshTarget, bool) {
	var identity struct {
		Number string `json:"numeroNota"`
		Series string `json:"serieNota"`
	}
	if json.Unmarshal(body, &identity) != nil || identity.Series == "" {
		return refreshTarget{}, false
	}
	number, err := strconv.ParseInt(identity.Number, 10, 64)
	if err != nil || number <= 0 {
		return refreshTarget{}, false
	}
	params := url.Values{"numero": {strconv.FormatInt(number, 10)}, "limit": {strconv.Itoa(parentPageLimit)}, "offset": {"0"}}
	response := s.fetch(ctx, intent.AccountID, olist.Request{Path: "/notas", RawQuery: params.Encode()}, &result.Attempts)
	if response == nil || response.Status != http.StatusOK {
		return refreshTarget{}, false
	}
	media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if media != "application/json" {
		return refreshTarget{}, false
	}
	id := cancelledInvoiceID(response.Body, number, identity.Series)
	if id <= 0 {
		return refreshTarget{}, false
	}
	return exactRefresh(s.routes, "/notas/"+strconv.FormatInt(id, 10))
}

func cancelledInvoiceID(body []byte, number int64, series string) int64 {
	page, err := replica.DecodeListPage(body, parentPageLimit, 0)
	if err != nil || page.Page.Total > parentPageLimit {
		return 0
	}
	var id int64
	for _, raw := range page.Items {
		var item struct {
			ID     int64  `json:"id"`
			Number string `json:"numero"`
			Series string `json:"serie"`
		}
		if json.Unmarshal(raw, &item) != nil || item.ID <= 0 {
			continue
		}
		itemNumber, err := strconv.ParseInt(item.Number, 10, 64)
		if err != nil || itemNumber != number || item.Series != series {
			continue
		}
		if id != 0 {
			return 0
		}
		id = item.ID
	}
	return id
}
