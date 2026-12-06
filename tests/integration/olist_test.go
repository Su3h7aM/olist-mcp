//go:build integration

package integration

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/testsupport"
)

const olistPrefix = "/public-api/v3"

const invoiceDocumentBody = "%PDF-1.7\n" + privateData

// privateData marks the content of every response body of the fake Olist. No
// log of the gateway can hold it.
const privateData = "fake-private-data"

// fault replaces one data response of the fake Olist.
type fault struct {
	status  int
	headers map[string]string
	// hang holds the response until the caller gives up or release is closed.
	hang    bool
	release <-chan struct{}
}

// call is a data request that reached the fake Olist.
type call struct {
	company, method, path, query string
	header                       http.Header
}

// fakeOlist serves the same IDs for every company, with different data. The
// access token alone selects the company, so a mix of tokens shows in the data.
type fakeOlist struct {
	url      string
	provider *fakeProvider

	mu                                       sync.Mutex
	faults                                   map[string][]fault
	limits                                   map[string]string
	replies                                  map[string]string
	writeReplies                             map[[2]string]writeReply
	calls                                    []call
	contractOrders, contractContactsProducts bool
	// fake holds the order, contact, product and write fixtures of each company.
	fake       *olistfake.Server
	registered map[string]bool
	// arrived gets one value for each data request, when it has room.
	arrived chan call
	// ended gets one value when the caller leaves a hanging request.
	ended chan struct{}
}

func newFakeOlist(t *testing.T, provider *fakeProvider) *fakeOlist {
	contract, err := olistfake.LoadContract(testsupport.ContractPath(t))
	if err != nil {
		t.Fatal(err)
	}
	fake, err := olistfake.NewServer(contract)
	if err != nil {
		t.Fatal(err)
	}
	o := &fakeOlist{
		provider: provider, fake: fake, registered: map[string]bool{},
		faults:  map[string][]fault{},
		limits:  map[string]string{},
		arrived: make(chan call, 1000),
		ended:   make(chan struct{}, 1000),
	}
	stop := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { o.serve(w, r, stop) }))
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(stop) }) // runs first: Close waits for the handlers
	o.url = s.URL + olistPrefix
	return o
}

// script makes the next data requests of a company get the faults in order.
func (o *fakeOlist) script(company string, faults ...fault) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.faults[company] = append(o.faults[company], faults...)
}

// setLimit overrides the high limit used to keep behavior tests responsive.
func (o *fakeOlist) setLimit(company, limit string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.limits[company] = limit
}

// reply makes the data responses of one path carry this JSON body, so that a test
// can show a shape that the gateway must report.
func (o *fakeOlist) reply(path, body string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.replies == nil {
		o.replies = map[string]string{}
	}
	o.replies[path] = body
}

type writeReply struct {
	status int
	body   string
	check  func(*http.Request)
}

func (o *fakeOlist) replyToWrite(method, path string, reply writeReply) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.writeReplies == nil {
		o.writeReplies = make(map[[2]string]writeReply)
	}
	o.writeReplies[[2]string{method, path}] = reply
}

func (o *fakeOlist) callsOf(company string) []call {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(o.calls), func(c call) bool { return c.company != company })
}

func (o *fakeOlist) callCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.calls)
}

// fixture answers as the fake Olist of the company. The fake registers the
// company with its fictional records on first use.
func (o *fakeOlist) fixture(company string, w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	if !o.registered[company] {
		o.registered[company] = true
		o.fake.Add(olistfake.DemoSeed(company))
	}
	o.mu.Unlock()
	o.fake.ServeAs(company, w, r)
}

// hasFixture reports whether the fake Olist answers the request from its
// fixtures: every write, the read-back of a created record, and the order,
// contact and product reads that a test asks for.
func hasFixture(r *http.Request, path string, orders, contactsProducts bool) bool {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	id, _ := strconv.ParseInt(segments[len(segments)-1], 10, 64)
	switch {
	case r.Method != http.MethodGet:
		return true
	case (segments[0] == "pedidos" || segments[0] == "orcamentos") && len(segments) == 2 && id >= 1_000_000_000:
		return true
	case segments[0] == "pedidos":
		return orders && (len(segments) <= 2 || len(segments) == 3 && segments[2] == "marcadores")
	case segments[0] == "contatos" || segments[0] == "produtos":
		return len(segments) == 1 && contactsProducts || len(segments) == 2 && id > 0 && (orders || contactsProducts)
	}
	return false
}

func (o *fakeOlist) serve(w http.ResponseWriter, r *http.Request, stop <-chan struct{}) {
	company, ok := o.provider.companyOf(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"mensagem": privateData})
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, olistPrefix)
	if !ok {
		http.NotFound(w, r)
		return
	}

	o.mu.Lock()
	c := call{company: company, method: r.Method, path: path, query: r.URL.RawQuery, header: r.Header.Clone()}
	o.calls = append(o.calls, c)
	contractOrders, contractContactsProducts := o.contractOrders, o.contractContactsProducts
	var next *fault
	if queue := o.faults[company]; len(queue) > 0 {
		next, o.faults[company] = &queue[0], queue[1:]
	}
	reply, replied := o.replies[path]
	mockWrite, hasMockWrite := o.writeReplies[[2]string{r.Method, path}]
	reportedLimit := o.limits[company]
	o.mu.Unlock()
	o.arrived <- c
	if reportedLimit == "" {
		reportedLimit = "60000"
	}
	w.Header().Set("X-RateLimit-Limit", reportedLimit)

	if next != nil {
		if next.hang {
			// Consume the write body so net/http can detect the caller disconnect.
			if r.Method != http.MethodGet {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
			}
			select {
			case <-next.release:
			case <-r.Context().Done():
				o.ended <- struct{}{}
				return
			case <-stop:
				return
			}
		}
		for name, value := range next.headers {
			w.Header().Set(name, value)
		}
		if next.status != 0 {
			writeJSON(w, next.status, map[string]string{"mensagem": privateData})
			return
		}
	}
	if hasMockWrite {
		if mockWrite.check != nil {
			mockWrite.check(r)
		}
		if mockWrite.body != "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(mockWrite.status)
		_, _ = io.WriteString(w, mockWrite.body)
		return
	}
	if replied {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
		return
	}
	if hasFixture(r, path, contractOrders, contractContactsProducts) {
		o.fixture(company, w, r)
		return
	}
	op, _ := catalog.Find(http.MethodGet, path)
	if op.ID == "ObterComprovanteNotaFiscalAction" {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = io.WriteString(w, invoiceDocumentBody)
		return
	}
	if !op.List {
		writeJSON(w, http.StatusOK, map[string]string{"conta": company, "caminho": path, "dados": privateData})
		return
	}
	query := r.URL.Query()
	limit, offset := 100, 0
	if query.Has("limit") {
		limit, _ = strconv.Atoi(query.Get("limit"))
	}
	if query.Has("offset") {
		offset, _ = strconv.Atoi(query.Get("offset"))
	}
	if limit < 1 || limit > 100 || offset < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"mensagem": "invalid page"})
		return
	}
	const total = 2
	items := []map[string]any{}
	base := childBaseID(path)
	for index := offset; index < total && len(items) < limit; index++ {
		id := index + 1
		if base != 0 {
			id += base
		}
		items = append(items, map[string]any{"id": id, "caminho": path, "dados": privateData})
	}
	writeJSON(w, http.StatusOK, map[string]any{"itens": items, "paginacao": map[string]int{"limit": limit, "offset": offset, "total": total}})
}

// childBaseID derives the fictional identity of a child row from the parent that
// its route names, so a page never serves a row of another parent.
func childBaseID(path string) int {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) < 2 {
		return 0
	}
	id, err := strconv.Atoi(segments[len(segments)-2])
	if err != nil || id <= 0 {
		return 0
	}
	return id * 100
}
