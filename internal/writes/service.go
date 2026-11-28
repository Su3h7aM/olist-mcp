package writes

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

type Service struct {
	log      *Log
	token    func(context.Context, string) (string, error)
	client   *olist.Client
	budgets  *ratelimit.Registry
	limits   *ratelimit.CredentialLimiter
	fetch    func(context.Context, string, olist.Request, *int) *olist.Response
	recorder OrderRecorder
}

func NewService(log *Log, token func(context.Context, string) (string, error), client *olist.Client, budgets *ratelimit.Registry, limits *ratelimit.CredentialLimiter, fetch func(context.Context, string, olist.Request, *int) *olist.Response, recorder OrderRecorder) *Service {
	return &Service{log: log, token: token, client: client, budgets: budgets, limits: limits, fetch: fetch, recorder: recorder}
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

func ValidKey(key string) bool {
	return len(key) > 0 && len(key) <= 128 && !strings.ContainsFunc(key, func(char rune) bool {
		return !('a' <= char && char <= 'z' || 'A' <= char && char <= 'Z' || '0' <= char && char <= '9' || char == '-' || char == '.' || char == '_')
	})
}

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
	request.Token, err = s.token(ctx, account.ID)
	if err != nil {
		return Result{Problem: Token, Cause: err}
	}
	if err := s.limits.Wait(ctx, cred.ID, account.ID, cred.RatePerMinute); err != nil {
		return Result{Problem: Budget, Cause: err}
	}
	budget := s.budgets.For(account.ID)
	release, err := budget.Acquire(ctx, ratelimit.LaneWrite)
	if err != nil {
		return Result{Problem: Budget, Cause: err}
	}
	defer release()
	claimed, err := s.log.Claim(ctx, intent)
	if err != nil {
		return Result{Problem: Internal, Cause: err}
	}
	if !claimed {
		entry, err := s.log.Find(ctx, intent.Key)
		if err != nil {
			return Result{Problem: Internal, Cause: err}
		}
		return replay(entry, intent)
	}

	response, err := s.client.Write(ctx, input.Operation.Method, request, input.Body)
	status := 0
	if response != nil {
		status = response.Status
		budget.Observe(ratelimit.LaneWrite, status, response.Header)
	}
	release()
	return s.finish(ctx, intent, request.Token, status, response, err)
}

func (s *Service) finish(ctx context.Context, intent Intent, token string, status int, res *olist.Response, sendErr error) Result {
	result := Result{Attempts: 1}
	// A caller disconnect must leave the durable key occupied.
	dbCtx := context.WithoutCancel(ctx)
	persistCtx, cancel := context.WithTimeout(dbCtx, 2*time.Second)
	defer cancel()
	if sendErr != nil || status >= http.StatusInternalServerError || status < http.StatusOK || status >= http.StatusMultipleChoices && status < http.StatusBadRequest || res.EchoesToken(token) {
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
	var orderID, revision int64
	if status < http.StatusMultipleChoices && s.recorder != nil {
		orderID = writtenOrderID(intent.Path, intent.OperationID, res.Body)
	}
	if orderID > 0 {
		var err error
		revision, err = s.log.CompleteOrder(persistCtx, intent.Key, res, orderID)
		if err == nil {
			s.refreshOrder(ctx, intent.AccountID, orderID, revision, &result)
			return result
		}
		result.replicaPending(err)
		fallbackCtx, stop := context.WithTimeout(dbCtx, 2*time.Second)
		defer stop()
		persistCtx = fallbackCtx
	}
	// Keep the Olist result if the replica fence could not be committed.
	if err := s.log.Finish(persistCtx, intent.Key, status, res); err != nil {
		result.Warning, result.Cause = "write_log_failed", err
	}
	if orderID > 0 {
		s.refreshOrder(ctx, intent.AccountID, orderID, revision, &result)
	}
	return result
}

func replay(entry *Entry, intent Intent) Result {
	if entry != nil && entry.Fingerprint != intent.Fingerprint {
		return Result{Problem: Conflict}
	}
	if entry == nil || entry.Response == nil {
		return Result{Problem: Uncertain}
	}
	return Result{Response: entry.Response}
}
