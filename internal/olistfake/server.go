package olistfake

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

const (
	APIPath   = "/public-api/v3"
	TokenPath = "/oauth/token"
	maxBody   = 8 << 20

	// Keep the Gateway's request pacing active without inheriting the pilot plan.
	sandboxMinuteLimit = "240"
)

// Seed holds one account's isolated OAuth pair and upstream observations.
// Collection keys and record keys are concrete upstream paths without APIPath.
type Seed struct {
	Access, Refresh string
	Records         map[string]object
	Lists           map[string]map[int64]object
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

type Server struct {
	contract       *Contract
	seed           Seed
	mutex          sync.Mutex
	calls          []Call
	limited        int
	limitOperation string
	nextID         int64
	postings       map[string]posting
	serviceParts   map[string][]object
}

func NewServer(contract *Contract, seed Seed) (*Server, error) {
	if contract == nil || !seed.valid() {
		return nil, errors.New("the fake needs a contract and seed")
	}
	server := &Server{contract: contract, seed: seed, nextID: 1000000000, postings: make(map[string]posting), serviceParts: make(map[string][]object)}
	for name := range seed.Records {
		for part := range strings.SplitSeq(name, "/") {
			id, _ := strconv.ParseInt(part, 10, 64)
			server.nextID = max(server.nextID, id)
		}
	}
	for _, rows := range seed.Lists {
		for id := range rows {
			server.nextID = max(server.nextID, id)
		}
	}
	return server, nil
}

type response struct {
	status int
	body   any
	mime   string
}

func result(status int, body any) response { return response{status: status, body: body} }

func problem(status int, message string) response {
	return result(status, object{"mensagem": message})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mutex.Lock()
	res := s.dispatch(r)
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

func (s *Server) dispatch(r *http.Request) response {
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
	res := s.serveOperation(r, path, op)
	s.calls = append(s.calls, Call{Operation: op.ID, Status: res.status})
	return res
}

func (s *Server) token(r *http.Request) response {
	r.Body = io.NopCloser(io.LimitReader(r.Body, 4096))
	if r.ParseForm() != nil || r.PostForm.Get("grant_type") != "refresh_token" ||
		!equal(r.PostForm.Get("refresh_token"), s.seed.Refresh) {
		return result(http.StatusBadRequest, object{"error": "invalid_grant"})
	}
	return result(http.StatusOK, object{
		"access_token": s.seed.Access, "refresh_token": s.seed.Refresh, "token_type": "Bearer",
		"expires_in": 14400, "refresh_expires_in": 86400,
	})
}

func equal(left, right string) bool {
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func (s *Server) serveOperation(r *http.Request, path string, op operation) response {
	if !equal(r.Header.Get("Authorization"), "Bearer "+s.seed.Access) {
		return problem(http.StatusUnauthorized, "invalid sandbox access token")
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
		return s.read(r.URL.Query(), path, op)
	}
	body, err := s.contract.readBody(r, op)
	if err != nil {
		return problem(http.StatusBadRequest, err.Error())
	}
	return s.mutate(path, op, body)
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
