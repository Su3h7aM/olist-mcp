package writes

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/readthrough"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type Service struct {
	log      *Log
	token    func(context.Context, string) (string, error)
	client   *olist.Client
	budgets  *ratelimit.Registry
	limits   *ratelimit.CredentialLimiter
	fetch    func(context.Context, string, olist.Request, *int) *olist.Response
	recorder readthrough.Recorder
	routes   map[string]refreshRoute
	specs    []replica.ResourceSpec
}

func NewService(log *Log, token func(context.Context, string) (string, error), client *olist.Client, budgets *ratelimit.Registry, limits *ratelimit.CredentialLimiter, fetch func(context.Context, string, olist.Request, *int) *olist.Response, recorder readthrough.Recorder) *Service {
	specs := replica.Registry()
	return &Service{log: log, token: token, client: client, budgets: budgets, limits: limits, fetch: fetch, recorder: recorder, routes: replicaRefreshRoutes(specs), specs: specs}
}

type Request struct {
	Operation catalog.Operation
	Target    olist.Request
	Key       string
	Body      []byte
}

type Result struct {
	Response *olist.Response
	Attempts int
	Problem  Problem
	Warning  string
	Cause    error
}

type Problem string

const (
	Internal  Problem = "internal_error"
	Conflict  Problem = "idempotency_conflict"
	Uncertain Problem = "write_uncertain"
	Inactive  Problem = "account_not_authorized"
	Token     Problem = "token"
	Budget    Problem = "budget"
)

const KeyPattern = `^[A-Za-z0-9._-]{1,128}$`

const MaxBodyBytes = 2 << 20

const writeLogTimeout = 2 * time.Second

var keyPattern = regexp.MustCompile(KeyPattern)

func ValidKey(key string) bool { return keyPattern.MatchString(key) }

func (s *Service) Execute(ctx context.Context, cred *policy.Credential, account accounts.Account, selection policy.Selection, input Request) Result {
	request := input.Target
	request.RawQuery = url.Values(selection.Parameters).Encode()
	fingerprint, err := json.Marshal(struct {
		Method, Path, Query string
		Header              http.Header
		Body                [sha256.Size]byte
	}{input.Operation.Method, request.Path, request.RawQuery, request.Header, sha256.Sum256(input.Body)})
	if err != nil {
		return Result{Problem: Internal, Cause: err}
	}
	intent := Intent{
		Key:         Key{CredentialID: cred.ID, AccountID: account.ID, RequestID: sha256.Sum256([]byte(input.Key))},
		Fingerprint: sha256.Sum256(fingerprint), OperationID: input.Operation.ID, Path: request.Path,
	}
	entry, err := s.log.Find(ctx, intent.Key)
	if err != nil {
		return Result{Problem: Internal, Cause: err}
	}
	if entry != nil {
		return replay(entry, intent)
	}
	if account.Status != accounts.StatusActive {
		return Result{Problem: Inactive}
	}
	claimed, err := s.log.Claim(ctx, intent)
	if err != nil {
		return Result{Problem: Internal, Cause: err}
	}
	if !claimed {
		entry, err := s.log.Find(ctx, intent.Key)
		if err != nil {
			return Result{Problem: Internal, Cause: err}
		}
		if entry == nil {
			return Result{Problem: Conflict}
		}
		return replay(entry, intent)
	}
	request.Token, err = s.token(ctx, account.ID)
	if err != nil {
		return s.releaseUnsent(ctx, intent.Key, Token, err)
	}
	if err := s.limits.Wait(ctx, cred.ID, account.ID, cred.RatePerMinute); err != nil {
		return s.releaseUnsent(ctx, intent.Key, Budget, err)
	}
	var before map[int64]bool
	var attempts int
	if s.recorder != nil && strings.HasSuffix(intent.Path, "/estornar-contas") {
		if filter := receivablesFilter(intent); filter != nil {
			before, _ = s.receivableIDs(ctx, intent.AccountID, filter, &attempts)
		}
	}
	budget := s.budgets.For(account.ID)
	release, _, err := budget.Acquire(ctx, ratelimit.LaneWrite)
	if err != nil {
		return s.releaseUnsent(ctx, intent.Key, Budget, err)
	}
	defer release()

	response, err := s.client.Write(ctx, input.Operation.Method, request, input.Body)
	status := 0
	if response != nil {
		status = response.Status
		budget.Observe(ratelimit.LaneWrite, status, response.Header)
	}
	release()
	return s.finish(ctx, intent, request.Token, input, status, response, err, before, attempts)
}

func (s *Service) releaseUnsent(ctx context.Context, key Key, problem Problem, cause error) Result {
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeLogTimeout)
	defer cancel()
	if err := s.log.releaseUnsent(dbCtx, key); err != nil {
		return Result{Problem: Internal, Cause: errors.Join(cause, err)}
	}
	return Result{Problem: problem, Cause: cause}
}

func (s *Service) finish(ctx context.Context, intent Intent, token string, input Request, status int, res *olist.Response, sendErr error, receivablesBefore map[int64]bool, attempts int) Result {
	result := Result{Attempts: attempts + 1}
	// A caller disconnect must leave the durable key occupied.
	dbCtx := context.WithoutCancel(ctx)
	persistCtx, cancel := context.WithTimeout(dbCtx, writeLogTimeout)
	defer cancel()
	if sendErr != nil || uncertainStatus(status) || res.EchoesToken(token) {
		err := s.log.Finish(persistCtx, intent.Key, status, nil)
		if err == nil {
			s.lookupUncertain(ctx, intent, &result)
			err = sendErr
		}
		result.Problem, result.Cause = Uncertain, err
		return result
	}
	header := make(http.Header)
	res.CopyPublicHeaders(header)
	res.Header = header
	result.Response = res
	var targets []refreshTarget
	if status < http.StatusMultipleChoices && s.recorder != nil {
		targets = readBackTargets(s.routes, intent, input.Body, res.Body)
	}
	var orderID, orderRevision int64
	for _, target := range targets {
		if target.op.ID == replica.GetOrder {
			orderID = target.id
			break
		}
	}
	var windows []windowWrite
	if status < http.StatusMultipleChoices && s.recorder != nil {
		windows = s.windowWrites(intent.Path, targets, orderID)
	}
	logged := false
	if orderID > 0 || len(windows) > 0 {
		var err error
		orderRevision, err = s.log.completeObserved(persistCtx, intent.Key, res, orderID, windows)
		logged = err == nil
		if !logged {
			result.replicaPending(err)
			fallbackCtx, stop := context.WithTimeout(dbCtx, writeLogTimeout)
			defer stop()
			persistCtx = fallbackCtx
		}
	}
	if !logged {
		if err := s.log.Finish(persistCtx, intent.Key, status, res); err != nil {
			result.Warning, result.Cause = "write_log_failed", err
		}
	}
	if status < http.StatusMultipleChoices && s.recorder != nil && intent.OperationID == cancelInvoiceXML {
		if target, ok := s.cancelledInvoice(ctx, intent, res.Body, &result); ok {
			targets = append(targets, target)
		} else {
			result.replicaPending(nil)
		}
	}
	for _, target := range targets {
		var revision int64
		if target.op.ID == replica.GetOrder && target.id == orderID {
			revision = orderRevision
		}
		s.refreshReplica(ctx, intent, target, revision, input.Operation.Method == http.MethodDelete && (target.path == intent.Path || target.isParentPage()), &result)
	}
	if status < http.StatusMultipleChoices && s.recorder != nil {
		s.refreshPostedReceivables(ctx, intent, receivablesBefore, &result)
	}
	return result
}

func uncertainStatus(status int) bool {
	return status < http.StatusOK || status >= http.StatusInternalServerError ||
		status >= http.StatusMultipleChoices && status < http.StatusBadRequest ||
		status == http.StatusRequestTimeout || status == http.StatusTooEarly
}

func replay(entry *Entry, intent Intent) Result {
	if entry.Fingerprint != intent.Fingerprint {
		return Result{Problem: Conflict}
	}
	if entry.Response == nil {
		return Result{Problem: Uncertain}
	}
	return Result{Response: entry.Response}
}
