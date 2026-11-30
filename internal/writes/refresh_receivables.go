package writes

import (
	"context"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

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
	response := s.fetch(ctx, account, olist.Request{Path: "/contas-receber", RawQuery: filter.Encode()}, attempts)
	if response == nil || response.Status != http.StatusOK {
		return nil, false
	}
	media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if media != "application/json" {
		return nil, false
	}
	page, err := replica.DecodeListPage(response.Body, parentPageLimit, 0)
	if err != nil || page.Page.Total > parentPageLimit {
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
		if target, ok := exactRefresh(s.routes, "/contas-receber/"+strconv.FormatInt(id, 10)); ok {
			s.refreshReplica(ctx, intent, target, 0, false, result)
		}
	}
	for id := range before {
		if !after[id] {
			path := "/contas-receber/" + strconv.FormatInt(id, 10)
			if target, ok := exactRefresh(s.routes, path); ok {
				// A filtered list can lose a match while the entry still exists.
				s.refreshReplica(ctx, intent, target, 0, true, result)
			}
		}
	}
}
