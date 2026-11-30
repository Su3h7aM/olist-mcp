package writes

import (
	"context"
	"encoding/json"
	"strconv"
)

func (s *Service) refreshPostedStock(ctx context.Context, intent Intent, source refreshTarget, body []byte, result *Result) {
	if source.path+"/lancar-estoque" != intent.Path && source.path+"/estornar-estoque" != intent.Path {
		return
	}
	for _, id := range postedStockProducts(body) {
		path := "/estoque/" + strconv.FormatInt(id, 10)
		if target, ok := exactRefresh(s.routes, path); ok {
			s.refreshReplica(ctx, intent, target, 0, false, result)
		}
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
