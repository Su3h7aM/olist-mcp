package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestActivityQueriesPostgres(t *testing.T) {
	pool, s := testStore(t)
	ctx := t.Context()
	suffix := strings.ToLower(rand.Text()[:8])
	first, second := "act_a_"+suffix, "act_b_"+suffix
	var accountID string
	if err := pool.QueryRow(ctx, "INSERT INTO accounts(slug,name) VALUES($1,'First') RETURNING id::text", first).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO accounts(slug,name) VALUES($1,'Second')", second); err != nil {
		t.Fatal(err)
	}
	var userID, otherUserID string
	if err := pool.QueryRow(ctx, "INSERT INTO dashboard_users(username,password_hash) VALUES($1,'x') RETURNING id::text", "auditor_"+suffix).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "INSERT INTO dashboard_users(username,password_hash) VALUES($1,'x') RETURNING id::text", "auditorx"+suffix).Scan(&otherUserID); err != nil {
		t.Fatal(err)
	}
	credential, err := s.CreateCredential(ctx, "activity-"+suffix, "olgw_activity", sha256.Sum256([]byte(suffix)),
		AuditEvent{ActorID: userID, Action: "credential.create"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, query := range []string{
			"DELETE FROM access_log WHERE request_id LIKE '%'||$1",
			"DELETE FROM admin_audit WHERE target IN (SELECT id::text FROM credentials WHERE name LIKE '%'||$1) OR action='test.'||$1 OR actor_id IN (SELECT id FROM dashboard_users WHERE username LIKE '%'||$1)",
			"DELETE FROM credentials WHERE name LIKE '%'||$1",
			"DELETE FROM accounts WHERE slug LIKE '%'||$1",
			"DELETE FROM dashboard_users WHERE username LIKE '%'||$1",
		} {
			if _, err := pool.Exec(ctx, query, suffix); err != nil {
				t.Error(err)
			}
		}
	})

	// A far future period keeps the rows of other tests out of the summaries.
	base := time.Date(2090, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(time.Now().UnixNano()%1e15) * time.Microsecond)
	row := func(name string, offset int, account string, status int, identified bool) AccessLogEntry {
		entry := AccessLogEntry{OccurredAt: base.Add(time.Duration(offset) * time.Second), RequestID: name + suffix, AccountSlug: account, Method: "GET", Path: "/v1/pedidos", Status: status}
		if identified {
			entry.CredentialID, entry.CredentialName = &credential.ID, credential.Name
		}
		return entry
	}
	start, err := s.LatestAccessLogID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// "slow" starts before "ok" but is logged after it.
	if err := s.InsertAccessLogs(ctx, []AccessLogEntry{
		row("ok", 20, first+","+second, 200, true),
		row("slow", 10, first, 429, true),
		row("denied", 30, "", 401, false),
		row("failed", 40, second, 502, true),
	}); err != nil {
		t.Fatal(err)
	}
	latest, err := s.LatestAccessLogID(ctx)
	if err != nil || latest < start+4 {
		t.Fatalf("latest = %d %v", latest, err)
	}
	names := func(filter AccessLogFilter) []string {
		t.Helper()
		if filter.Since.IsZero() {
			filter.Since = base
		}
		rows, err := s.ListAccessLogs(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		var result []string
		for _, row := range rows {
			result = append(result, strings.TrimSuffix(row.RequestID, suffix))
		}
		return result
	}
	all, err := s.ListAccessLogs(ctx, AccessLogFilter{Since: base})
	if err != nil || len(all) != 4 {
		t.Fatalf("rows = %d %v", len(all), err)
	}
	ids := map[string]int64{}
	for _, entry := range all {
		ids[strings.TrimSuffix(entry.RequestID, suffix)] = entry.ID
	}
	for name, tc := range map[string]struct {
		filter AccessLogFilter
		want   []string
	}{
		"newest first":   {AccessLogFilter{}, []string{"failed", "denied", "ok", "slow"}},
		"anonymous":      {AccessLogFilter{Anonymous: true}, []string{"denied"}},
		"errors":         {AccessLogFilter{MinStatus: 400, MaxStatus: 499}, []string{"denied", "slow"}},
		"account":        {AccessLogFilter{AccountSlug: second}, []string{"failed", "ok"}},
		"period":         {AccessLogFilter{Since: base.Add(15 * time.Second), Until: base.Add(30 * time.Second)}, []string{"denied", "ok"}},
		"after":          {AccessLogFilter{AfterID: ids["slow"]}, []string{"failed", "denied"}},
		"up to":          {AccessLogFilter{UpToID: ids["slow"]}, []string{"ok", "slow"}},
		"next page":      {AccessLogFilter{OlderThanID: ids["ok"]}, []string{"slow"}},
		"not a UUID":     {AccessLogFilter{CredentialID: "none-of-them"}, nil},
		"one credential": {AccessLogFilter{CredentialID: credential.ID, MinStatus: 200, MaxStatus: 399}, []string{"ok"}},
	} {
		if got := names(tc.filter); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", name, got, tc.want)
		}
	}
	entry, err := s.AccessLog(ctx, ids["ok"])
	if err != nil || entry.RequestID != "ok"+suffix {
		t.Fatalf("one row = %+v %v", entry, err)
	}
	if _, err := s.AccessLog(ctx, -1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing row = %v", err)
	}

	byCredential, err := s.UsageByCredential(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Usage{{credential.ID, credential.Name, 3, 2, 1}, {"", "", 1, 1, 0}}; !slices.Equal(byCredential, want) {
		t.Errorf("by credential = %+v, want %+v", byCredential, want)
	}
	byAccount, err := s.UsageByAccount(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Usage{{first, "First", 2, 1, 1}, {second, "Second", 2, 1, 0}}; !slices.Equal(byAccount, want) {
		t.Errorf("by account = %+v, want %+v", byAccount, want)
	}

	const orderCreate = "CriarPedidoAction"
	var denied []AccessLogEntry
	for index, account := range []string{first, first, first, second, first + "," + second} {
		entry := row("olist-denial-"+string(rune('a'+index)), 50+index, account, http.StatusForbidden, true)
		entry.OperationID, entry.Method, entry.Attempts = orderCreate, http.MethodPost, 1
		if index == 2 {
			entry.Attempts, entry.ErrorCode = 0, "operation_not_allowed"
		}
		denied = append(denied, entry)
	}
	if err := s.InsertAccessLogs(ctx, denied); err != nil {
		t.Fatal(err)
	}
	for i, account := range []string{first, second} {
		want := denied[1+2*i].OccurredAt.Truncate(time.Microsecond)
		denials, err := s.OlistDenials(ctx, account)
		if err != nil || len(denials) != 1 || !denials[orderCreate].Equal(want) {
			t.Fatalf("denials for %s = %v, %v; want %s", account, denials, err, want)
		}
	}

	for _, target := range []string{accountID, userID, "00000000-0000-0000-0000-000000000000", ""} {
		if err := s.Audit(ctx, AuditEvent{Action: "test." + suffix, Target: target}); err != nil {
			t.Fatal(err)
		}
	}
	audit, err := s.ListAudit(ctx, AuditFilter{Limit: 5})
	if err != nil || len(audit) != 5 {
		t.Fatalf("audit = %+v %v", audit, err)
	}
	kinds := []string{audit[0].TargetKind, audit[1].TargetKind, audit[2].TargetKind, audit[3].TargetKind, audit[4].TargetKind}
	if want := []string{"", "", "user", "account", "credential"}; !slices.Equal(kinds, want) {
		t.Errorf("kinds = %q, want %q", kinds, want)
	}
	if created := audit[4]; created.Actor != "auditor_"+suffix || created.TargetName != credential.Name || created.TargetRef != credential.ID {
		t.Errorf("credential entry = %+v", created)
	}
	if account := audit[3]; account.TargetName != "First" || account.TargetRef != first || account.Actor != "" {
		t.Errorf("account entry = %+v", account)
	}
	older, err := s.ListAudit(ctx, AuditFilter{OlderThanID: audit[3].ID, Limit: 1})
	if err != nil || len(older) != 1 || older[0].ID != audit[4].ID {
		t.Errorf("older = %+v %v", older, err)
	}

	// Category, literal case-insensitive actor, combined filter + OlderThanID pagination.
	for _, ev := range []AuditEvent{
		{ActorID: userID, Action: "account.delete", Target: accountID},
		{ActorID: userID, Action: "accounts.other", Target: accountID},
		{ActorID: userID, Action: "account", Target: accountID},
		{ActorID: userID, Action: "user.login", Target: userID},
		{ActorID: otherUserID, Action: "account.enable", Target: accountID},
		{ActorID: userID, Action: "account.disable", Target: accountID},
	} {
		if err := s.Audit(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	filter := AuditFilter{Kind: "account", Actor: "ITOR_" + strings.ToUpper(suffix), Limit: 1}
	for _, want := range []string{"account.disable", "account.delete"} {
		rows, err := s.ListAudit(ctx, filter)
		if err != nil || len(rows) != 1 || rows[0].Action != want || rows[0].Actor != "auditor_"+suffix {
			t.Fatalf("audit page = %+v %v, want %s", rows, err, want)
		}
		filter.OlderThanID = rows[0].ID
	}
	if rows, err := s.ListAudit(ctx, filter); err != nil || len(rows) != 0 {
		t.Errorf("end of audit = %+v %v", rows, err)
	}
	// Literal '_' must match auditor_ (and NOT auditorx); literal '%' must match nothing.
	if rows, err := s.ListAudit(ctx, AuditFilter{Kind: "account", Actor: "AUDITOR_" + suffix, Limit: 5}); err != nil || len(rows) != 2 {
		t.Errorf("literal underscore = %+v %v", rows, err)
	}
	for _, bad := range []AuditFilter{
		{Actor: "%" + suffix, Limit: 5},
		{Actor: "itor%" + suffix, Limit: 5},
		{Actor: "itor\x00" + suffix, Limit: 5},
		{Actor: "itor\xff" + suffix, Limit: 5},
		{Kind: "account\x00", Limit: 5},
		{Kind: "\xff", Limit: 5},
	} {
		if rows, err := s.ListAudit(ctx, bad); err != nil || len(rows) != 0 {
			t.Errorf("audit filter %+v = %+v %v", bad, rows, err)
		}
	}
	for _, bad := range []AccessLogFilter{
		{AccountSlug: "a\x00b", Limit: 5},
		{AccountSlug: "\xff", Limit: 5},
		{OperationID: "op\x00", Limit: 5},
		{OperationID: "\xff", Limit: 5},
		{CredentialID: "\xff", Limit: 5},
	} {
		if rows, err := s.ListAccessLogs(ctx, bad); err != nil || len(rows) != 0 {
			t.Errorf("access log filter %+v = %+v %v", bad, rows, err)
		}
	}
}

func TestTextFiltersRejectInvalidUTF8AndNUL(t *testing.T) {
	s := &Store{}
	ctx := t.Context()
	for _, filter := range []AuditFilter{
		{Kind: "account\x00"},
		{Kind: "\xff"},
		{Actor: "admin\x00"},
		{Actor: "\xfe\xff"},
	} {
		rows, err := s.ListAudit(ctx, filter)
		if err != nil || len(rows) != 0 {
			t.Errorf("ListAudit(%+v) = %+v, %v; want nil, nil", filter, rows, err)
		}
	}
	for _, filter := range []AccessLogFilter{
		{AccountSlug: "north\x00"},
		{AccountSlug: "\xff"},
		{OperationID: "op\x00"},
		{OperationID: "\xfe"},
		{CredentialID: "\xff"},
	} {
		rows, err := s.ListAccessLogs(ctx, filter)
		if err != nil || len(rows) != 0 {
			t.Errorf("ListAccessLogs(%+v) = %+v, %v; want nil, nil", filter, rows, err)
		}
	}
}

func TestSessionCheckWithoutIdleTimeKeepsTheExpiryPostgres(t *testing.T) {
	pool, s := testStore(t)
	ctx := t.Context()
	username := "idle_" + strings.ToLower(rand.Text()[:8])
	var userID string
	if err := pool.QueryRow(ctx, "INSERT INTO dashboard_users(username,password_hash) VALUES($1,'x') RETURNING id::text", username).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM dashboard_users WHERE id=$1", userID)
	})
	now := time.Now().UTC().Truncate(time.Microsecond)
	hash := sha256.Sum256([]byte(username))
	idle := now.Add(time.Minute)
	if _, err := pool.Exec(ctx, "INSERT INTO dashboard_sessions(session_hash,user_id,expires_at,idle_expires_at) VALUES($1,$2,$3,$4)", hash[:], userID, now.Add(time.Hour), idle); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, hash[:], now.Add(30*time.Second), 0, time.Minute); err != nil {
		t.Fatal(err)
	}
	var stored time.Time
	if err := pool.QueryRow(ctx, "SELECT idle_expires_at FROM dashboard_sessions WHERE session_hash=$1", hash[:]).Scan(&stored); err != nil || !stored.Equal(idle) {
		t.Fatalf("idle expiry = %v %v, want %v", stored, err, idle)
	}
	if _, err := s.SessionUser(ctx, hash[:], idle, 0, time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session = %v", err)
	}
}
