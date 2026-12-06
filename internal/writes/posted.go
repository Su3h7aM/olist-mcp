package writes

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
)

// The reads after a write whose effects its path does not name, and the read that
// records the target of an uncertain write.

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
	page, ok := jsonBody(s.fetch(ctx, intent.AccountID, olist.Request{Path: "/notas", RawQuery: params.Encode()}, &result.Attempts))
	if !ok {
		return refreshTarget{}, false
	}
	id := cancelledInvoiceID(page, number, identity.Series)
	if id <= 0 {
		return refreshTarget{}, false
	}
	return exactRefresh(s.routes, "/notas/"+strconv.FormatInt(id, 10))
}

func cancelledInvoiceID(body []byte, number int64, series string) int64 {
	page, ok := completePage(body)
	if !ok {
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

func receivablesFilter(intent Intent) url.Values {
	filter := ""
	switch intent.OperationID {
	case "LancarContasPedidoAction", "EstornarContasPedidoAction":
		filter = "idVenda"
	case "LancarContasNotaFiscalAction", "EstornarContasNotaFiscalAction":
		filter = "idNota"
	default:
		return nil
	}
	_, id := olist.ResourceID(intent.Path)
	if id <= 0 {
		return nil
	}
	return url.Values{filter: {strconv.FormatInt(id, 10)}, "limit": {strconv.Itoa(parentPageLimit)}, "offset": {"0"}}
}

func (s *Service) receivableIDs(ctx context.Context, account string, filter url.Values, attempts *int) (map[int64]bool, bool) {
	body, ok := jsonBody(s.fetch(ctx, account, olist.Request{Path: "/contas-receber", RawQuery: filter.Encode()}, attempts))
	if !ok {
		return nil, false
	}
	page, ok := completePage(body)
	if !ok {
		return nil, false
	}
	ids := make(map[int64]bool, len(page.Items))
	for _, item := range page.Items {
		id := readID(item, "id")
		if id <= 0 || ids[id] {
			return nil, false
		}
		ids[id] = true
	}
	return ids, true
}

func (s *Service) refreshPostedReceivables(ctx context.Context, intent Intent, before map[int64]bool, result *Result) {
	filter := receivablesFilter(intent)
	if filter == nil {
		return
	}
	after, ok := s.receivableIDs(ctx, intent.AccountID, filter, &result.Attempts)
	if !ok {
		result.replicaPending(nil)
		return
	}
	isReversal := strings.HasSuffix(intent.Path, "/estornar-contas")
	if (isReversal && before == nil) || (!isReversal && len(after) == 0) {
		result.replicaPending(nil)
	}
	for id := range after {
		s.refreshRecord(ctx, intent, "/contas-receber/", id, false, result)
	}
	for id := range before {
		if !after[id] {
			// A filtered list can lose a match while the entry still exists.
			s.refreshRecord(ctx, intent, "/contas-receber/", id, true, result)
		}
	}
}

func (s *Service) refreshPostedStock(ctx context.Context, intent Intent, source refreshTarget, body []byte, result *Result) {
	if source.path+"/lancar-estoque" != intent.Path && source.path+"/estornar-estoque" != intent.Path {
		return
	}
	for _, id := range postedStockProducts(body) {
		s.refreshRecord(ctx, intent, "/estoque/", id, false, result)
	}
}

func postedStockProducts(body []byte) []int64 {
	var detail struct {
		Items []struct {
			ProductID int64 `json:"idProduto"`
			Product   struct {
				ID int64 `json:"id"`
			} `json:"produto"`
		} `json:"itens"`
	}
	if json.Unmarshal(body, &detail) != nil {
		return nil
	}
	seen := make(map[int64]bool)
	var ids []int64
	for _, item := range detail.Items {
		id := item.ProductID
		if id == 0 {
			id = item.Product.ID
		}
		if id > 0 && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids
}

// lookupUncertain records a read of a known target for operator review.
// Its existence or current state cannot establish whether this write ran.
func (s *Service) lookupUncertain(ctx context.Context, intent Intent, result *Result) {
	resource, id := olist.ResourceID(intent.Path)
	if id <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	path := "/" + resource + "/" + strconv.FormatInt(id, 10)
	observed := s.fetch(ctx, intent.AccountID, olist.Request{Path: path}, &result.Attempts)
	if observed != nil {
		_ = s.log.RecordLookup(ctx, intent.Key, observed.Status)
	}
}
