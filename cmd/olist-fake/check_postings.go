package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/query"
)

func postingFilter(operation, path string) url.Values {
	parts := strings.Split(path, "/")
	if len(parts) != 4 {
		return nil
	}
	switch operation {
	case "LancarContasPedidoAction", "EstornarContasPedidoAction":
		return url.Values{"idVenda": {parts[2]}}
	case "LancarContasNotaFiscalAction", "EstornarContasNotaFiscalAction":
		return url.Values{"idNota": {parts[2]}}
	}
	return nil
}

func (c *checker) postedReceivables(ctx context.Context, filter url.Values) ([]int64, error) {
	endpoint := "http://127.0.0.1:8788" + olistfake.APIPath + "/contas-receber?" + filter.Encode()
	res, err := c.fakeGET(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var page struct {
		Items      []struct{ ID int64 } `json:"itens"`
		Pagination struct{ Total int }  `json:"paginacao"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&page) != nil || len(page.Items) != page.Pagination.Total {
		return nil, errors.New("cannot read a complete fake receipt list")
	}
	ids := make([]int64, 0, len(page.Items))
	for _, item := range page.Items {
		if item.ID <= 0 {
			return nil, errors.New("invalid ID in fake receipt list")
		}
		ids = append(ids, item.ID)
	}
	return ids, nil
}

func (c *checker) checkReceivablePosting(ctx context.Context, filter url.Values, reversal bool, before []int64) error {
	after, err := c.postedReceivables(ctx, filter)
	if err != nil {
		return err
	}
	from, to := before, after
	if reversal {
		from, to = after, before
	}
	changed := 0
	for _, id := range to {
		if slices.Contains(from, id) {
			continue
		}
		changed++
		page, err := c.read(ctx, "receivables", id)
		if reversal {
			var readErr query.ReadError
			if errors.As(err, &readErr) && readErr.Code == "not_found" || err == nil && len(page.Rows) == 0 {
				continue
			}
			return errors.New("reversed receivable is still visible or its read failed")
		}
		if err != nil || len(page.Rows) != 1 {
			return errors.New("posted receivable could not be read back")
		}
	}
	if changed == 0 {
		return errors.New("the fake did not change the source receivables")
	}
	return nil
}

const (
	serviceOrderStockPosting = "LancarEstoqueOrdemServicoAction"
	serviceOrderPartQuantity = 2.0
)

func (c *checker) fakeStockBalance(ctx context.Context, productID int64) (float64, error) {
	if productID <= 0 {
		return 0, errors.New("no fictional service-order part product")
	}
	endpoint := "http://127.0.0.1:8788" + olistfake.APIPath + "/estoque/" + strconv.FormatInt(productID, 10)
	res, err := c.fakeGET(ctx, endpoint)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		// A product with no stock position starts with a zero balance.
		return 0, nil
	}
	var stock struct {
		ID      int64
		Balance *float64 `json:"saldo"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&stock) != nil || stock.ID != productID || stock.Balance == nil {
		return 0, errors.New("invalid stock response for the fictional part")
	}
	return *stock.Balance, nil
}

func (c *checker) fakeGET(ctx context.Context, endpoint string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("cannot build the fake GET request")
	}
	req.Header.Set("Authorization", "Bearer "+c.seed.Access)
	res, err := c.mcp.client.Do(req)
	if err != nil {
		return nil, errors.New("cannot reach the fake GET endpoint")
	}
	return res, nil
}

func expectedStockDelta(operation string) float64 {
	switch operation {
	case "LancarEstoquePedidoAction", "LancarEstoqueNotaFiscalAction":
		return -1
	case "AtualizarProdutoEstoqueAction", "LancarEstoqueOrdemCompraAction", "EstornarEstoquePedidoAction", "EstornarEstoqueNotaFiscalAction":
		return 1
	case serviceOrderStockPosting:
		return -serviceOrderPartQuantity
	}
	return 0
}

func (c *checker) checkStockPosting(ctx context.Context, operation string, product int64, want float64) error {
	balance, err := c.fakeStockBalance(ctx, product)
	if err != nil {
		return err
	}
	if math.Abs(balance-want) > 1e-8 {
		return errors.New("the fake stock balance did not change by the posted quantity")
	}
	if operation == serviceOrderStockPosting {
		return nil
	}
	page, err := c.read(ctx, "stock_items", product, "balance")
	if err != nil {
		return err
	}
	var row struct {
		ID      int64
		Balance string
	}
	if len(page.Rows) != 1 || json.Unmarshal(page.Rows[0].Data, &row) != nil || row.ID != product {
		return errors.New("MCP stock did not return a decimal quantity for the product")
	}
	quantity, err := strconv.ParseFloat(row.Balance, 64)
	if err != nil || !(math.Abs(quantity-want) <= 1e-8) {
		return errors.New("MCP stock balance did not change by the posted quantity")
	}
	return nil
}
