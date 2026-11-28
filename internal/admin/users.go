package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/netip"
	"regexp"
	"sync"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"golang.org/x/time/rate"
)

const (
	SessionLifetime      = 8 * time.Hour
	SessionIdleTimeout   = 30 * time.Minute
	SessionTouchInterval = time.Minute

	loginPerIPEvery = 2 * time.Second
	loginPerIPBurst = 8
	loginGlobalRate = rate.Limit(10)
	loginGlobalCap  = 64
	loginMaxIPs     = 1024
	loginIPTTL      = 15 * time.Minute
	loginWorkCap    = 8
)

var (
	ErrLogin        = errors.New("incorrect username or password")
	ErrLoginLimit   = errors.New("too many login attempts")
	ErrSession      = errors.New("session is missing or expired")
	errUsername     = errors.New("username must start with a letter or digit and contain at most 64 letters, digits, dots, underscores or hyphens")
	usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
)

type UserStore interface {
	CreateUser(context.Context, string, string, storage.AuditEvent) error
	UserByName(context.Context, string) (storage.DashboardUser, error)
	ResetPassword(context.Context, string, string, storage.AuditEvent) error
	StartSession(context.Context, storage.DashboardUser, []byte, []byte, time.Time, time.Time, time.Time, storage.AuditEvent) error
	SessionUser(context.Context, []byte, time.Time, time.Duration, time.Duration) (string, error)
	EndSession(context.Context, []byte, storage.AuditEvent) error
	Audit(context.Context, storage.AuditEvent) error
}

type ipLimiter struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type Users struct {
	store  UserStore
	mu     sync.Mutex
	byIP   map[netip.Addr]*ipLimiter
	maxIPs int
	ipTTL  time.Duration
	global *rate.Limiter
	work   chan struct{}
	now    func() time.Time
}

func NewUsers(store UserStore) *Users {
	return &Users{
		store:  store,
		byIP:   make(map[netip.Addr]*ipLimiter),
		maxIPs: loginMaxIPs,
		ipTTL:  loginIPTTL,
		global: rate.NewLimiter(loginGlobalRate, loginGlobalCap),
		work:   make(chan struct{}, loginWorkCap),
		now:    time.Now,
	}
}

func (u *Users) allowLogin(ip netip.Addr, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	entry, ok := u.byIP[ip]
	if !ok {
		if len(u.byIP) >= u.maxIPs {
			u.evictLocked(now)
		}
		entry = &ipLimiter{limiter: rate.NewLimiter(rate.Every(loginPerIPEvery), loginPerIPBurst)}
		u.byIP[ip] = entry
	}
	entry.lastSeen = now
	if !entry.limiter.AllowN(now, 1) {
		return false
	}
	return u.global.AllowN(now, 1)
}

func (u *Users) evictLocked(now time.Time) {
	for addr, entry := range u.byIP {
		if now.Sub(entry.lastSeen) >= u.ipTTL {
			delete(u.byIP, addr)
		}
	}
	if len(u.byIP) < u.maxIPs {
		return
	}
	var oldestAddr netip.Addr
	var oldestTime time.Time
	first := true
	for addr, entry := range u.byIP {
		if first || entry.lastSeen.Before(oldestTime) {
			oldestAddr, oldestTime, first = addr, entry.lastSeen, false
		}
	}
	if !first {
		delete(u.byIP, oldestAddr)
	}
}

func (u *Users) Create(ctx context.Context, username string, password []byte) error {
	return u.changePassword(ctx, username, password, "user.create", u.store.CreateUser)
}

func (u *Users) Reset(ctx context.Context, username string, password []byte) error {
	return u.changePassword(ctx, username, password, "user.reset_password", u.store.ResetPassword)
}

func (u *Users) changePassword(ctx context.Context, username string, password []byte, action string, write func(context.Context, string, string, storage.AuditEvent) error) error {
	if !usernamePattern.MatchString(username) {
		return errUsername
	}
	hash, err := passwordHash(password)
	if err != nil {
		return err
	}
	return write(ctx, username, hash, storage.AuditEvent{Action: action})
}

func UserError(err error) string {
	for _, known := range []error{errUsername, errPasswordPolicy, storage.ErrUserExists} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	if errors.Is(err, storage.ErrNotFound) {
		return "user not found"
	}
	return "user storage is unavailable"
}

func (u *Users) Login(ctx context.Context, username string, password []byte, previous string, ip netip.Addr) (string, error) {
	now := u.now()
	if !u.allowLogin(ip, now) {
		return "", ErrLoginLimit
	}
	select {
	case u.work <- struct{}{}:
		defer func() { <-u.work }()
	default:
		return "", ErrLoginLimit
	}
	var user storage.DashboardUser
	if usernamePattern.MatchString(username) {
		var err error
		user, err = u.store.UserByName(ctx, username)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return "", err
		}
	}
	if !checkPassword(user.PasswordHash, password) || user.ID == "" {
		err := u.store.Audit(ctx, storage.AuditEvent{Action: "user.login_denied", ClientIP: ip})
		if err != nil {
			return "", err
		}
		return "", ErrLogin
	}
	next := rand.Text()
	now = u.now()
	err := u.store.StartSession(ctx, user, sessionHash(previous), sessionHash(next), now, now.Add(SessionLifetime), now.Add(SessionIdleTimeout), storage.AuditEvent{ActorID: user.ID, Action: "user.login", ClientIP: ip})
	if errors.Is(err, storage.ErrNotFound) {
		return "", ErrLogin
	}
	if err != nil {
		return "", err
	}
	return next, nil
}

func (u *Users) Authenticate(ctx context.Context, token string) (string, error) {
	return u.session(ctx, token, SessionIdleTimeout)
}

// session returns the user of a valid session and moves its idle expiry to
// idle from now, when that is later.
func (u *Users) session(ctx context.Context, token string, idle time.Duration) (string, error) {
	hash := sessionHash(token)
	if hash == nil {
		return "", ErrSession
	}
	id, err := u.store.SessionUser(ctx, hash, u.now(), idle, SessionTouchInterval)
	if errors.Is(err, storage.ErrNotFound) {
		return "", ErrSession
	}
	return id, err
}

// Active checks that a session is still valid without extending it. A request
// that stays open, like a live view, is no activity of the operator.
func (u *Users) Active(ctx context.Context, token string) error {
	// With no idle time to add, the store never moves the idle expiry.
	_, err := u.session(ctx, token, 0)
	return err
}

func (u *Users) Logout(ctx context.Context, actor, token string, ip netip.Addr) error {
	return u.store.EndSession(ctx, sessionHash(token), storage.AuditEvent{ActorID: actor, Action: "user.logout", ClientIP: ip})
}

func sessionHash(token string) []byte {
	if token == "" {
		return nil
	}
	hash := sha256.Sum256([]byte(token))
	return hash[:]
}

func SessionCSRF(token string) string {
	hash := sha256.Sum256([]byte("dashboard csrf\x00" + token))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

func ValidCSRF(expected, received string) bool {
	return expected != "" && subtle.ConstantTimeCompare([]byte(expected), []byte(received)) == 1
}
