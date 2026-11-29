package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/server"
)

type Reader interface {
	ReadAgent(context.Context, string, query.AgentRequest) (query.AgentPage, error)
}

type Accounts interface {
	BySlug(context.Context, string) (accounts.Account, error)
}

type ERPReader interface {
	ReadAuthorized(context.Context, *policy.Credential, string, string, int64, url.Values, *proxy.Report) (*olist.Response, *proxy.ReadFailure)
}

type tools struct {
	reader   Reader
	typed    TypedRead
	erp      ERPReader
	accounts Accounts
	writer   Writer
	byName   map[string]tool
}

type tool struct {
	name, title, description, operation string
	resource                            query.AgentResource
	detail, summary, orderDetail        bool
	write                               bool
}

func New(reader Reader, accounts Accounts, erp ERPReader, writer Writer, origin string, typed ...TypedRead) (http.Handler, error) {
	service := sdk.NewServer(&sdk.Implementation{Name: "olist-erp", Version: "0.1.0"}, &sdk.ServerOptions{
		GetSessionID: func() string { return "" },
		Capabilities: &sdk.ServerCapabilities{
			Logging: &sdk.LoggingCapabilities{},
			Tools:   &sdk.ToolCapabilities{},
		},
	})
	tools := &tools{reader: reader, erp: erp, accounts: accounts, writer: writer, byName: make(map[string]tool)}
	registerTools(tools, service)
	if len(typed) > 0 {
		tools.typed = typed[0]
		tools.registerTypedRead(service)
	}
	if writer != nil {
		registerWriteTools(tools, service)
	}
	service.AddReceivingMiddleware(tools.filterTools)
	return transport(service, tools.byName, origin)
}

func registerTools(tools *tools, service *sdk.Server) {
	addTool(tools, service, tool{
		name: "search_orders", description: "Find orders by number, status, origin or seller.",
		operation: replica.ListOrders, resource: query.AgentOrders,
	}, func(input orderSearch) arguments { return input.orderFilters.arguments(input.pageInput) })
	addTool(tools, service, tool{
		name: "summarize_orders", description: "Count orders and sum known order values per account.",
		operation: replica.ListOrders, resource: query.AgentOrders, summary: true,
	}, func(input orderSummary) arguments {
		return input.orderFilters.arguments(pageInput{accountInput: input.accountInput})
	})
	addTool(tools, service, tool{
		name: "orders_for_customer", description: "Find orders for a customer ID within each selected account.",
		operation: replica.ListOrders, resource: query.AgentOrders,
	}, func(input customerOrders) arguments {
		args := input.orderFilters.arguments(input.pageInput)
		args.request.CustomerID = input.CustomerID
		args.valid = input.CustomerID > 0
		return args
	})
	addTool(tools, service, tool{
		name: "orders_for_product", description: "Find orders with a product ID in their items. Requires order list and detail grants.",
		operation: replica.ListOrders, resource: query.AgentOrders, orderDetail: true,
	}, func(input productOrders) arguments {
		args := input.orderFilters.arguments(input.pageInput)
		args.request.ProductID = input.ProductID
		args.valid = input.ProductID > 0
		return args
	})
	addTool(tools, service, tool{
		name: "get_order", description: "Read order details by account and ID.",
		operation: replica.GetOrder, resource: query.AgentOrders, detail: true,
	}, detailArguments)
	contactLabel := replica.Contacts.Label
	contacts := strings.ToLower(contactLabel)
	const contactTypeHelp = " To identify customers or suppliers, read tipos[].descricao in the HTTP API response from GET /contatos and filter the results by that value."
	addTool(tools, service, tool{
		name: "search_contacts", title: "Search " + contactLabel,
		description: "Find " + contacts + " by name, code or status." + contactTypeHelp,
		operation:   replica.ListContacts, resource: query.AgentContacts,
	}, func(input contactSearch) arguments { return input.contactFilters.arguments(input.pageInput) })
	addTool(tools, service, tool{
		name: "count_contacts", title: "Count " + contactLabel,
		description: "Count " + contacts + " per account." + contactTypeHelp,
		operation:   replica.ListContacts, resource: query.AgentContacts, summary: true,
	}, func(input contactSummary) arguments {
		return input.contactFilters.arguments(pageInput{accountInput: input.accountInput})
	})
	addTool(tools, service, tool{
		name: "get_contact", title: "Get " + strings.TrimSuffix(contactLabel, "s"),
		description: "Read one of the " + contacts + " by account and ID." + contactTypeHelp,
		operation:   replica.GetContact, resource: query.AgentContacts, detail: true,
	}, detailArguments)
	addTool(tools, service, tool{
		name: "search_products", description: "Find products by name, SKU or status.",
		operation: replica.ListProducts, resource: query.AgentProducts,
	}, func(input productSearch) arguments { return input.productFilters.arguments(input.pageInput) })
	addTool(tools, service, tool{
		name: "count_products", description: "Count products per account.",
		operation: replica.ListProducts, resource: query.AgentProducts, summary: true,
	}, func(input productSummary) arguments {
		return input.productFilters.arguments(pageInput{accountInput: input.accountInput})
	})
	addTool(tools, service, tool{
		name: "get_product", description: "Read product details by account and ID.",
		operation: replica.GetProduct, resource: query.AgentProducts, detail: true,
	}, detailArguments)
}

func addTool[Input any](tools *tools, service *sdk.Server, spec tool, parse func(Input) arguments) {
	schema, err := jsonschema.For[Input](nil)
	if err != nil {
		panic(err)
	}
	annotations := &sdk.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(false), OpenWorldHint: new(false)}
	registerTool(tools, service, spec, schema, annotations, func(ctx context.Context, raw json.RawMessage) *sdk.CallToolResult {
		var input Input
		if json.Unmarshal(raw, &input) != nil {
			return toolError("invalid arguments")
		}
		return tools.run(ctx, spec, parse(input))
	})
}

func registerTool(tools *tools, service *sdk.Server, spec tool, schema *jsonschema.Schema, annotations *sdk.ToolAnnotations, call func(context.Context, json.RawMessage) *sdk.CallToolResult) {
	resolved, err := schema.Resolve(nil)
	if err != nil {
		panic(err)
	}
	tools.byName[spec.name] = spec
	service.AddTool(&sdk.Tool{
		Name: spec.name, Title: spec.title, Description: spec.description, InputSchema: schema,
		Annotations: annotations,
	}, func(ctx context.Context, request *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		raw := request.Params.Arguments
		if len(raw) == 0 {
			raw = json.RawMessage(`{}`)
		}
		var data map[string]any
		if err := json.Unmarshal(raw, &data); err != nil || data == nil || resolved.Validate(data) != nil {
			return toolError("invalid arguments"), nil
		}
		return call(ctx, raw), nil
	})
}

func (t *tools) filterTools(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, request sdk.Request) (sdk.Result, error) {
		credential, _ := proxy.CredentialFromContext(ctx)
		switch request := request.(type) {
		case *sdk.ListToolsRequest:
			if request.Params != nil && request.Params.Cursor != "" {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "tool list has one page"}
			}
			result, err := next(ctx, method, request)
			if err != nil {
				return nil, err
			}
			list := &toolList{Tools: []any{}}
			for _, item := range result.(*sdk.ListToolsResult).Tools {
				spec := t.byName[item.Name]
				if item.Name == readTool {
					if schema := t.typed.Reader.ReadSchema(credential); schema != nil {
						listed := *item
						listed.InputSchema = schema
						list.Tools = append(list.Tools, &listed)
					}
					continue
				}
				if spec.available(credential) {
					list.Tools = append(list.Tools, spec.listing(item))
				}
			}
			return list, nil
		case *sdk.CallToolRequest:
			if request.Params == nil {
				return toolError("invalid arguments"), nil
			}
			spec, known := t.byName[request.Params.Name]
			if !known || !t.available(spec, credential) {
				server.Report(ctx, proxy.Report{Code: "tool_unavailable"})
				return toolError("tool unavailable"), nil
			}
			server.Report(ctx, proxy.Report{Route: spec.name, OperationID: spec.operation, Code: "invalid_arguments"})
		}
		return next(ctx, method, request)
	}
}

type toolList struct {
	sdk.ListToolsResult
	Tools []any `json:"tools"`
}

type writeListing struct {
	*sdk.Tool
	Annotations struct {
		DestructiveHint *bool `json:"destructiveHint"`
		IdempotentHint  bool  `json:"idempotentHint"`
	} `json:"annotations"`
}

func (spec tool) listing(item *sdk.Tool) any {
	if !spec.write {
		return item
	}
	listing := writeListing{Tool: item}
	listing.Annotations.DestructiveHint = item.Annotations.DestructiveHint
	listing.Annotations.IdempotentHint = item.Annotations.IdempotentHint
	return listing
}

func (spec tool) available(credential *policy.Credential) bool {
	if credential != nil {
		for slug := range credential.Accounts {
			if spec.allowed(credential, slug) {
				return true
			}
		}
	}
	return false
}

func (spec tool) allowed(credential *policy.Credential, slug string) bool {
	_, err := policy.Authorize(credential, policy.Request{OperationID: spec.operation, Accounts: []string{slug}})
	return err == nil && (spec.write || spec.allowsOrderDetail(credential, slug))
}

func (spec tool) allowsOrderDetail(credential *policy.Credential, slug string) bool {
	if !spec.orderDetail {
		return true
	}
	_, err := policy.Authorize(credential, policy.Request{OperationID: replica.GetOrder, Accounts: []string{slug}})
	return err == nil
}

type accountInput struct {
	Accounts []string `json:"accounts,omitempty" jsonschema:"Account slugs. Omit to use all accounts that grant this tool."`
}

type pageInput struct {
	accountInput
	PageSize int              `json:"page_size,omitempty" jsonschema:"Rows per account (1 to 25, default 10)."`
	AfterID  map[string]int64 `json:"after_id,omitempty" jsonschema:"Resume after next_after_id from a prior page, keyed by account slug."`
}

type detailInput struct {
	Account string `json:"account" jsonschema:"One granted account slug."`
	ID      int64  `json:"id" jsonschema:"Positive Olist ID within the account."`
}

type arguments struct {
	pageInput
	request query.AgentRequest
	valid   bool
}

func detailArguments(input detailInput) arguments {
	return arguments{
		pageInput: pageInput{accountInput: accountInput{Accounts: []string{input.Account}}},
		request:   query.AgentRequest{ID: input.ID}, valid: input.ID > 0,
	}
}

type orderFilters struct {
	Number   *int64 `json:"number,omitempty" jsonschema:"Exact Olist order number."`
	Status   *int64 `json:"status_code,omitempty" jsonschema:"Exact Olist order status code."`
	Origin   *int64 `json:"origin_code,omitempty" jsonschema:"Exact Olist order origin code."`
	SellerID *int64 `json:"seller_id,omitempty" jsonschema:"Exact Olist seller ID."`
}

func (f orderFilters) arguments(page pageInput) arguments {
	filters := url.Values{}
	for name, value := range map[string]*int64{"numero": f.Number, "situacao": f.Status, "origemPedido": f.Origin, "idVendedor": f.SellerID} {
		if value != nil {
			filters.Set(name, strconv.FormatInt(*value, 10))
		}
	}
	return arguments{pageInput: page, request: query.AgentRequest{Filters: filters}, valid: true}
}

type orderSearch struct {
	pageInput
	orderFilters
}

type orderSummary struct {
	accountInput
	orderFilters
}

type customerOrders struct {
	orderSearch
	CustomerID int64 `json:"customer_id" jsonschema:"Positive Olist customer ID within the selected accounts."`
}

type productOrders struct {
	orderSearch
	ProductID int64 `json:"product_id" jsonschema:"Positive Olist product ID within the selected accounts."`
}

type contactFilters struct {
	Name   string `json:"name_contains,omitempty" jsonschema:"Case-insensitive substring in the contact name."`
	Code   string `json:"code,omitempty" jsonschema:"Exact Olist contact code."`
	Status string `json:"status_code,omitempty" jsonschema:"Exact Olist contact status code."`
}

func (f contactFilters) arguments(page pageInput) arguments {
	filters := url.Values{}
	if f.Code != "" {
		filters.Set("codigo", f.Code)
	}
	if f.Status != "" {
		filters.Set("situacao", f.Status)
	}
	return arguments{pageInput: page, request: query.AgentRequest{Filters: filters, Name: f.Name}, valid: true}
}

type contactSearch struct {
	pageInput
	contactFilters
}

type contactSummary struct {
	accountInput
	contactFilters
}

type productFilters struct {
	Name   string `json:"name_contains,omitempty" jsonschema:"Case-insensitive substring in the product name."`
	SKU    string `json:"sku,omitempty" jsonschema:"Exact product SKU."`
	Status string `json:"status_code,omitempty" jsonschema:"Exact Olist product status code."`
}

func (f productFilters) arguments(page pageInput) arguments {
	filters := url.Values{}
	if f.Status != "" {
		filters.Set("situacao", f.Status)
	}
	return arguments{pageInput: page, request: query.AgentRequest{Filters: filters, Name: f.Name, SKU: f.SKU}, valid: true}
}

type productSearch struct {
	pageInput
	productFilters
}

type productSummary struct {
	accountInput
	productFilters
}

func (t *tools) available(spec tool, credential *policy.Credential) bool {
	if spec.name == readTool {
		return t.typed.Reader.ReadSchema(credential) != nil
	}
	return spec.available(credential)
}
