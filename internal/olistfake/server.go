package olistfake

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

const (
	APIPath       = "/public-api/v3"
	TokenPath     = "/oauth/token"
	AuthorizePath = "/oauth/authorize"
	maxBody       = 8 << 20

	// Keep the Gateway's request pacing active without inheriting the pilot plan.
	sandboxMinuteLimit = "240"
)

// Seed holds one account's isolated OAuth pair and upstream observations.
// Collection keys and record keys are concrete upstream paths without APIPath.
// Client and Secret name a demo account for the authorization-code grant. The
// sandbox leaves them empty.
type Seed struct {
	Client, Secret string `json:",omitempty"`
	// Ascending sorts lists by ascending ID unless the request says otherwise.
	// NumberBase moves the document numbers of new records, so that accounts
	// that create the same ID show different numbers.
	Ascending       bool  `json:",omitempty"`
	NumberBase      int64 `json:",omitempty"`
	Access, Refresh string
	// Forbidden lists collection paths that answer 403.
	Forbidden []string `json:",omitempty"`
	Records   map[string]object
	Lists     map[string]map[int64]object
}

// ReadSeed refuses to start the fake without a bootstrap result.
func ReadSeed(path string) (Seed, error) {
	file, err := os.Open(path)
	if err != nil {
		return Seed{}, errors.New("cannot open sandbox seed")
	}
	defer file.Close()
	var seed Seed
	decoder := json.NewDecoder(file)
	if decoder.Decode(&seed) != nil || decoder.Decode(new(any)) != io.EOF || !seed.valid() {
		return Seed{}, errors.New("invalid sandbox seed")
	}
	return seed, nil
}

func (s Seed) valid() bool {
	return s.Access != "" && s.Refresh != "" && s.Records != nil && s.Lists != nil
}

// Call records an upstream attempt without a copied identifier or body.
type Call struct {
	Operation string `json:"operation"`
	Status    int    `json:"status"`
}

// state is the data of one account. Its caller holds the server lock.
type state struct {
	contract     *Contract
	seed         Seed
	nextID       int64
	postings     map[string]posting
	serviceParts map[string][]object
}

func newState(contract *Contract, seed Seed) *state {
	s := &state{contract: contract, seed: seed, postings: make(map[string]posting), serviceParts: make(map[string][]object)}
	s.reserveIDs()
	return s
}

// reserveIDs makes new IDs larger than every ID of the seed.
func (s *state) reserveIDs() {
	s.nextID = max(s.nextID, 1000000000)
	for name := range s.seed.Records {
		for part := range strings.SplitSeq(name, "/") {
			id, _ := strconv.ParseInt(part, 10, 64)
			s.nextID = max(s.nextID, id)
		}
	}
	for _, rows := range s.seed.Lists {
		for id := range rows {
			s.nextID = max(s.nextID, id)
		}
	}
}

// Server serves one state for each seed. An access token selects the account.
type Server struct {
	contract       *Contract
	mutex          sync.Mutex
	accounts       []*state
	callback       string
	calls          []Call
	limited        int
	limitOperation string
}

func NewServer(contract *Contract, seeds ...Seed) (*Server, error) {
	if contract == nil {
		return nil, errors.New("the fake needs a contract and seed")
	}
	server := &Server{contract: contract}
	for _, seed := range seeds {
		if !seed.valid() {
			return nil, errors.New("the fake needs a contract and seed")
		}
		server.accounts = append(server.accounts, newState(contract, seed))
	}
	return server, nil
}

// Add serves one more account from now on.
func (s *Server) Add(seed Seed) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.accounts = append(s.accounts, newState(s.contract, seed))
}

// AllowCallback sets the only redirect URI that the consent page accepts.
func (s *Server) AllowCallback(callback string) { s.callback = callback }

type response struct {
	status int
	body   any
	mime   string
}

func result(status int, body any) response { return response{status: status, body: body} }

func problem(status int, message string) response {
	return result(status, object{"mensagem": message})
}

// ServeHTTP serves the API with the access token of the request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.serve(w, r, nil) }

// ServeAs serves the API as the account with the client ID, without a token.
func (s *Server) ServeAs(client string, w http.ResponseWriter, r *http.Request) {
	s.mutex.Lock()
	i := slices.IndexFunc(s.accounts, func(a *state) bool { return a.seed.Client == client })
	var account *state
	if i >= 0 {
		account = s.accounts[i]
	}
	s.mutex.Unlock()
	if account == nil {
		http.NotFound(w, r)
		return
	}
	s.serve(w, r, account)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, as *state) {
	s.mutex.Lock()
	res := s.dispatch(r, as)
	// Snapshot the response under the lock. HTTP clients can be slow.
	var body []byte
	if res.body != nil {
		if res.mime != "" {
			body, _ = res.body.([]byte)
		} else {
			res.mime = "application/json"
			body, _ = json.Marshal(res.body)
		}
	}
	s.mutex.Unlock()
	if res.mime != "" {
		w.Header().Set("Content-Type", res.mime)
	}
	if res.status >= http.StatusOK && res.status < http.StatusMultipleChoices && strings.HasPrefix(r.URL.Path, APIPath+"/") {
		w.Header().Set("X-RateLimit-Limit", sandboxMinuteLimit)
	}
	if res.status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "1")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1")
	}
	w.WriteHeader(res.status)
	if len(body) != 0 {
		_, _ = w.Write(body)
	}
}

func (s *Server) dispatch(r *http.Request, as *state) response {
	switch r.Method + " " + r.URL.Path {
	case "GET /healthz":
		return result(http.StatusNoContent, nil)
	case "GET /_sandbox/calls":
		if op := r.URL.Query().Get("operation"); op != "" {
			attempts, succeeded := 0, 0
			for _, call := range s.calls {
				if call.Operation == op {
					attempts++
					if call.Status >= 200 && call.Status < 300 {
						succeeded++
					}
				}
			}
			return result(http.StatusOK, object{"attempts": attempts, "succeeded": succeeded})
		}
		return result(http.StatusOK, append([]Call{}, s.calls...))
	case "POST /_sandbox/rate-limit":
		var input struct {
			Operation string
			Count     int
		}
		if json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&input) != nil || input.Count < 0 || input.Count > 10000 ||
			(input.Operation != "" && s.contract.operations[input.Operation].ID == "") {
			return problem(http.StatusBadRequest, "invalid rate limit control")
		}
		s.limited, s.limitOperation = input.Count, input.Operation
		return result(http.StatusNoContent, nil)
	case "GET " + AuthorizePath:
		return s.consent(r)
	case "POST " + TokenPath:
		res := s.token(r)
		s.calls = append(s.calls, Call{Operation: "oauth_token", Status: res.status})
		return res
	}
	path, ok := strings.CutPrefix(r.URL.EscapedPath(), APIPath)
	if !ok {
		return problem(http.StatusNotFound, "unknown route")
	}
	matched, found := catalog.Find(r.Method, path)
	if !found {
		s.calls = append(s.calls, Call{Operation: "unmatched", Status: http.StatusNotFound})
		return problem(http.StatusNotFound, "unknown operation")
	}
	op := s.contract.operations[matched.ID]
	res := s.serveOperation(r, path, op, as)
	s.calls = append(s.calls, Call{Operation: op.ID, Status: res.status})
	return res
}

var consentPage = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en"><head><title>Demo Olist consent</title><meta name="viewport" content="width=device-width, initial-scale=1"></head>
<body><main><h1>Demo Olist consent</h1><p>Authorize {{.Client}}?</p><form method="get" action="{{.Callback}}">
<input type="hidden" name="state" value="{{.State}}"><button name="code" value="{{.Client}}">Accept</button>
<button name="error" value="access_denied">Deny</button></form></main></body></html>`))

// consent is the page where a demo user accepts or denies an account.
func (s *Server) consent(r *http.Request) response {
	q := r.URL.Query()
	if s.callback == "" || q.Get("redirect_uri") != s.callback || q.Get("state") == "" || q.Get("client_id") == "" {
		return problem(http.StatusBadRequest, "invalid consent request")
	}
	var page bytes.Buffer
	_ = consentPage.Execute(&page, struct{ Client, State, Callback string }{q.Get("client_id"), q.Get("state"), s.callback})
	return response{status: http.StatusOK, body: page.Bytes(), mime: "text/html; charset=utf-8"}
}

func (s *Server) token(r *http.Request) response {
	r.Body = io.NopCloser(io.LimitReader(r.Body, 4096))
	if r.ParseForm() != nil {
		return result(http.StatusBadRequest, object{"error": "invalid_grant"})
	}
	form := r.PostForm
	for _, account := range s.accounts {
		seed := account.seed
		var granted bool
		switch form.Get("grant_type") {
		case "refresh_token":
			granted = equal(form.Get("refresh_token"), seed.Refresh)
		case "authorization_code":
			granted = seed.Client != "" && equal(form.Get("code"), seed.Client) && form.Get("client_id") == seed.Client
		}
		if granted && (seed.Secret == "" || equal(form.Get("client_secret"), seed.Secret)) {
			return result(http.StatusOK, object{
				"access_token": seed.Access, "refresh_token": seed.Refresh, "token_type": "Bearer",
				"expires_in": 14400, "refresh_expires_in": 86400,
			})
		}
	}
	return result(http.StatusBadRequest, object{"error": "invalid_grant"})
}

func equal(left, right string) bool {
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

// authenticate returns the account of the bearer token. It checks every account
// so that the time taken does not show which token matched.
func (s *Server) authenticate(r *http.Request) *state {
	var found *state
	for _, account := range s.accounts {
		if equal(r.Header.Get("Authorization"), "Bearer "+account.seed.Access) {
			found = account
		}
	}
	return found
}

func (s *Server) serveOperation(r *http.Request, path string, op operation, as *state) response {
	if as == nil {
		if as = s.authenticate(r); as == nil {
			return problem(http.StatusUnauthorized, "invalid sandbox access token")
		}
	}
	if slices.Contains(as.seed.Forbidden, path) {
		return result(http.StatusForbidden, nil)
	}
	if s.limited > 0 && (s.limitOperation == "" || s.limitOperation == op.ID) {
		s.limited--
		return result(http.StatusTooManyRequests, nil)
	}
	for name, values := range r.URL.Query() {
		p, ok := op.QueryParameter(strings.TrimSuffix(name, "[]"))
		if !ok || !validParameter(p, values) {
			return problem(http.StatusBadRequest, "invalid query parameter")
		}
	}
	if op.Method == http.MethodGet {
		return as.read(r.URL.Query(), path, op)
	}
	body, err := s.contract.readBody(r, op)
	if err != nil {
		return problem(http.StatusBadRequest, err.Error())
	}
	return as.mutate(path, op, body)
}

func validParameter(p catalog.Parameter, values []string) bool {
	if !p.Array && len(values) != 1 {
		return false
	}
	for _, value := range values {
		parts := []string{value}
		if p.Array {
			parts = strings.Split(value, ",")
		}
		for _, part := range parts {
			if !p.Valid(part) {
				return false
			}
		}
	}
	return true
}

func (c *Contract) readBody(r *http.Request, op operation) (any, error) {
	if op.request == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(data) > maxBody {
		return nil, errors.New("invalid request body size")
	}
	if !op.required && len(data) == 0 {
		return nil, nil
	}
	kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != op.mediaType {
		return nil, fmt.Errorf("expected %s request", op.mediaType)
	}
	var value any
	if kind == "application/json" {
		err = json.Unmarshal(data, &value)
	} else {
		value, err = c.multipartBody(data, params["boundary"], op)
	}
	if err != nil || op.request.Validate(value) != nil {
		return nil, errors.New("request body does not match the Olist schema")
	}
	return value, nil
}

func parentPath(path string) string {
	return path[:strings.LastIndexByte(path, '/')]
}

func recordPath(path string, id int64) string {
	return path + "/" + strconv.FormatInt(id, 10)
}
