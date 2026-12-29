package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hydronica/trial"

	_ "modernc.org/sqlite"
)

func seedTestDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cuse.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stmts := []string{
		`CREATE TABLE usage_events (
			fingerprint TEXT PRIMARY KEY, timestamp_ms INTEGER, model TEXT, kind TEXT,
			is_token_based INTEGER, is_chargeable INTEGER, is_headless INTEGER,
			requests_costs REAL, input_tokens INTEGER, output_tokens INTEGER,
			cache_write_tokens INTEGER, cache_read_tokens INTEGER,
			total_cents REAL, cursor_token_fee_cents REAL, charged_cents REAL,
			source TEXT, raw_json TEXT)`,
		`CREATE TABLE conversations (
			conversation_id TEXT PRIMARY KEY, workspace_root TEXT, title TEXT,
			composer_mode TEXT, transcript_path TEXT, cursor_version TEXT,
			started_ms INTEGER, last_seen_ms INTEGER, ended_ms INTEGER)`,
		`CREATE TABLE turns (
			conversation_id TEXT, generation_id TEXT, model TEXT, model_id TEXT,
			started_ms INTEGER, last_activity_ms INTEGER, ended_ms INTEGER,
			status TEXT, loop_count INTEGER, PRIMARY KEY (conversation_id, generation_id))`,
		`CREATE TABLE event_attributions (
			event_fingerprint TEXT PRIMARY KEY, conversation_id TEXT, generation_id TEXT,
			confidence TEXT, candidate_ids_json TEXT, matched_at_ms INTEGER)`,
		`CREATE TABLE sync_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UnixMilli()
	_, _ = db.Exec(`INSERT INTO usage_events(
		fingerprint, timestamp_ms, model, kind, is_token_based, is_chargeable, is_headless,
		requests_costs, input_tokens, output_tokens, cache_write_tokens, cache_read_tokens,
		total_cents, cursor_token_fee_cents, charged_cents, source, raw_json
	) VALUES ('fp1', ?, 'composer-2', 'k', 1,1,0,0,10,20,0,0,100,0,100,'api','{}')`, now)
	_, _ = db.Exec(`INSERT INTO usage_events(
		fingerprint, timestamp_ms, model, kind, is_token_based, is_chargeable, is_headless,
		requests_costs, input_tokens, output_tokens, cache_write_tokens, cache_read_tokens,
		total_cents, cursor_token_fee_cents, charged_cents, source, raw_json
	) VALUES ('fp2', ?, 'composer-2', 'k', 1,1,0,0,5,5,0,0,50,0,50,'api','{}')`, now)
	_, _ = db.Exec(`INSERT INTO conversations VALUES('conv-abcdef','/proj','My chat','','','',?,?,0)`, now-1000, now)
	_, _ = db.Exec(`INSERT INTO turns VALUES('conv-abcdef','gen-1','composer-2','',?, ?,0,'',0)`, now-500, now)
	_, _ = db.Exec(`INSERT INTO event_attributions VALUES('fp1','conv-abcdef','gen-1','exact','[]',?)`, now)
	periodStart := time.Now().Add(-10 * 24 * time.Hour).UnixMilli()
	periodEnd := time.Now().Add(20 * 24 * time.Hour).UnixMilli()
	_, _ = db.Exec(`INSERT INTO sync_state VALUES('billing_cycle_start_ms', ?)`, fmt.Sprintf("%d", periodStart))
	_, _ = db.Exec(`INSERT INTO sync_state VALUES('billing_cycle_end_ms', ?)`, fmt.Sprintf("%d", periodEnd))
	_, _ = db.Exec(`INSERT INTO sync_state VALUES('usage_auto_percent', '10')`)
	_, _ = db.Exec(`INSERT INTO sync_state VALUES('usage_api_percent', '20')`)
	_, _ = db.Exec(`INSERT INTO sync_state VALUES('usage_fetched_at_ms', ?)`, fmt.Sprintf("%d", now))
	return path
}

type summaryProbe struct {
	ModelName   string
	ChatID      string
	ChatCharged float64
}

func TestAPISummaryGolden(t *testing.T) {
	path := seedTestDB(t)
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	handler := NewRouter(st)

	fn := func(query string) (summaryProbe, error) {
		req := httptest.NewRequest(http.MethodGet, "/api/summary?"+query, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			return summaryProbe{}, fmt.Errorf("status %d: %s", rec.Code, rec.Body.String())
		}
		var resp summaryResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			return summaryProbe{}, err
		}
		if len(resp.Models) == 0 {
			return summaryProbe{}, fmt.Errorf("no models")
		}
		if len(resp.Chats) == 0 {
			return summaryProbe{}, fmt.Errorf("no chats")
		}
		return summaryProbe{
			ModelName:   resp.Models[0].Model,
			ChatID:      resp.Chats[0].ConversationID,
			ChatCharged: resp.Chats[0].ChargedCents,
		}, nil
	}
	cases := trial.Cases[string, summaryProbe]{
		"default 30d": {
			Input:    "since=30d",
			Expected: summaryProbe{ModelName: "composer-2", ChatID: "conv-abcdef", ChatCharged: 150},
		},
		"7d window": {
			Input:    "since=7d",
			Expected: summaryProbe{ModelName: "composer-2", ChatID: "conv-abcdef", ChatCharged: 150},
		},
		"90d window": {
			Input:    "since=90d",
			Expected: summaryProbe{ModelName: "composer-2", ChatID: "conv-abcdef", ChatCharged: 150},
		},
		"current period": {
			Input:    "since=period",
			Expected: summaryProbe{ModelName: "composer-2", ChatID: "conv-abcdef", ChatCharged: 150},
		},
		"this month": {
			Input:    "since=month",
			Expected: summaryProbe{ModelName: "composer-2", ChatID: "conv-abcdef", ChatCharged: 150},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestAPISummaryBilling(t *testing.T) {
	path := seedTestDB(t)
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	req := httptest.NewRequest(http.MethodGet, "/api/summary?since=30d", nil)
	rec := httptest.NewRecorder()
	NewRouter(st).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp summaryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Billing.PeriodStartMs == 0 || resp.Billing.PeriodEndMs == 0 {
		t.Fatalf("billing period missing: %+v", resp.Billing)
	}
	if resp.Billing.AutoPercent == nil || *resp.Billing.AutoPercent != 10 {
		t.Fatalf("auto: %+v", resp.Billing.AutoPercent)
	}
	if resp.Billing.APIPercent == nil || *resp.Billing.APIPercent != 20 {
		t.Fatalf("api: %+v", resp.Billing.APIPercent)
	}
	if resp.Billing.FetchedAtMs == 0 {
		t.Fatal("expected fetched_at_ms")
	}
}

func TestAPISummaryBillingStalePeriodHidesPercents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cuse.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	augStart := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	sepEnd := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	_, _ = db.Exec(`CREATE TABLE usage_events (
		fingerprint TEXT PRIMARY KEY, timestamp_ms INTEGER, model TEXT, kind TEXT,
		is_token_based INTEGER, is_chargeable INTEGER, is_headless INTEGER,
		requests_costs REAL, input_tokens INTEGER, output_tokens INTEGER,
		cache_write_tokens INTEGER, cache_read_tokens INTEGER,
		total_cents REAL, cursor_token_fee_cents REAL, charged_cents REAL,
		source TEXT, raw_json TEXT)`)
	_, _ = db.Exec(`CREATE TABLE sync_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	_, _ = db.Exec(`INSERT INTO sync_state VALUES('billing_cycle_start_ms', ?)`, fmt.Sprintf("%d", augStart))
	_, _ = db.Exec(`INSERT INTO sync_state VALUES('billing_cycle_end_ms', ?)`, fmt.Sprintf("%d", sepEnd))
	_, _ = db.Exec(`INSERT INTO sync_state VALUES('usage_auto_percent', '50')`)
	_ = db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	req := httptest.NewRequest(http.MethodGet, "/api/summary?since=30d", nil)
	rec := httptest.NewRecorder()
	NewRouter(st).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var resp summaryResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Billing.AutoPercent != nil || resp.Billing.APIPercent != nil {
		t.Fatalf("expected percents hidden, got %+v", resp.Billing)
	}
	if resp.Billing.PeriodStartMs == 0 {
		t.Fatal("expected aligned period")
	}
}

func TestResolveListenPort(t *testing.T) {
	fn := func(port int) (int, error) {
		return resolveListenPort(port)
	}
	cases := trial.Cases[int, int]{
		"zero uses default": {Input: 0, Expected: DefaultPort},
		"explicit 8765":     {Input: 8765, Expected: 8765},
		"explicit 9999":     {Input: 9999, Expected: 9999},
	}
	trial.New(fn, cases).SubTest(t)

	bad := trial.Cases[int, int]{
		"negative": {Input: -1, ExpectedErr: errors.New("invalid dashboard_port")},
		"too high": {Input: 70000, ExpectedErr: errors.New("invalid dashboard_port")},
	}
	trial.New(fn, bad).SubTest(t)
}

func TestOpenMissingSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.db")
	_, err := Open(path)
	if err == nil || !strings.Contains(err.Error(), "cuse sync") {
		t.Fatalf("got %v", err)
	}
}

func TestAPIChatDetail(t *testing.T) {
	path := seedTestDB(t)
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	req := httptest.NewRequest(http.MethodGet, "/api/chats/conv-abcd?since=30d", nil)
	rec := httptest.NewRecorder()
	NewRouter(st).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp chatDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Conversation.ConversationID != "conv-abcdef" {
		t.Fatalf("got %q", resp.Conversation.ConversationID)
	}
	if len(resp.Turns) != 1 || resp.Turns[0].GenerationID != "gen-1" {
		t.Fatalf("turns %+v", resp.Turns)
	}
}

func TestParseTimeRange(t *testing.T) {
	loc := time.FixedZone("MST", -7*3600)
	now := time.Date(2026, 12, 28, 19, 7, 0, 0, loc)
	augStart := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	sepStart := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	decStartUTC := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	novStartUTC := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	thisMonth := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)

	type input struct {
		Since       string
		PeriodStart int64
		PeriodEnd   int64
	}
	type rangeOut struct {
		StartMs int64
		EndMs   int64
	}
	fn := func(in input) (rangeOut, error) {
		start, end, err := ParseTimeRange(in.Since, now, in.PeriodStart, in.PeriodEnd)
		return rangeOut{StartMs: start, EndMs: end}, err
	}
	cases := trial.Cases[input, rangeOut]{
		"last 7 days": {
			Input:    input{Since: Since7d},
			Expected: rangeOut{StartMs: now.Add(-7 * 24 * time.Hour).UnixMilli(), EndMs: now.UnixMilli()},
		},
		"last 30 days": {
			Input:    input{Since: Since30d},
			Expected: rangeOut{StartMs: now.Add(-30 * 24 * time.Hour).UnixMilli(), EndMs: now.UnixMilli()},
		},
		"last 90 days": {
			Input:    input{Since: Since90d},
			Expected: rangeOut{StartMs: now.Add(-90 * 24 * time.Hour).UnixMilli(), EndMs: now.UnixMilli()},
		},
		"this month": {
			Input:    input{Since: SinceMonth},
			Expected: rangeOut{StartMs: thisMonth.UnixMilli(), EndMs: now.UnixMilli()},
		},
		"last month": {
			Input:    input{Since: SinceLastMonth},
			Expected: rangeOut{StartMs: thisMonth.AddDate(0, -1, 0).UnixMilli(), EndMs: thisMonth.Add(-time.Millisecond).UnixMilli()},
		},
		"current billing period rolls to this cycle": {
			Input:    input{Since: SincePeriod, PeriodStart: augStart, PeriodEnd: sepStart},
			Expected: rangeOut{StartMs: decStartUTC, EndMs: now.UnixMilli()},
		},
		"last billing period": {
			Input:    input{Since: SinceLastPeriod, PeriodStart: augStart, PeriodEnd: sepStart},
			Expected: rangeOut{StartMs: novStartUTC, EndMs: decStartUTC - 1},
		},
		"empty since uses current period": {
			Input:    input{Since: "", PeriodStart: augStart, PeriodEnd: sepStart},
			Expected: rangeOut{StartMs: decStartUTC, EndMs: now.UnixMilli()},
		},
		"iso date": {
			Input:    input{Since: "2026-12-01"},
			Expected: rangeOut{StartMs: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli(), EndMs: now.UnixMilli()},
		},
		"period unknown": {
			Input:       input{Since: SincePeriod},
			ExpectedErr: errors.New("billing period unknown; run cuse sync"),
		},
		"rejects unknown since": {
			Input:       input{Since: "nope"},
			ExpectedErr: errors.New("parse since"),
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func waitCuseJob(t *testing.T, handler http.Handler, want string) cuseJobView {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		req := httptest.NewRequest(http.MethodGet, "/api/cuse/status", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var data cuseStartResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if data.Job.Status == want {
			return data.Job
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job did not reach %q", want)
	return cuseJobView{}
}

func TestCuseJobEndpoints(t *testing.T) {
	path := seedTestDB(t)
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	block := make(chan struct{})
	var gotArgs []string
	h := newHandler(st, ServeOpts{DBPath: path, CusePath: "/fake/cuse"})
	h.runner = func(ctx context.Context, cusePath string, args []string) ([]byte, error) {
		gotArgs = append([]string(nil), args...)
		<-block
		return []byte("ok-output"), nil
	}
	handler := h.router()

	post := func(h http.Handler, action string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/cuse", strings.NewReader(fmt.Sprintf(`{"action":%q}`, action)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(dashboardRequestHeader, dashboardRequestValue)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	noHdr := httptest.NewRequest(http.MethodPost, "/api/cuse", strings.NewReader(`{"action":"sync"}`))
	noHdr.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, noHdr)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing header: status %d", rec.Code)
	}
	if post(handler, "nope").Code != http.StatusBadRequest {
		t.Fatal("bad action")
	}
	if post(handler, "usage").Code != http.StatusBadRequest {
		t.Fatal("usage action removed")
	}
	if post(handler, "sync").Code != http.StatusAccepted {
		t.Fatal("expected accepted")
	}
	if post(handler, "sync").Code != http.StatusConflict {
		t.Fatal("expected conflict")
	}
	close(block)
	job := waitCuseJob(t, handler, "succeeded")
	if job.Output != "ok-output" {
		t.Fatalf("output %q", job.Output)
	}
	if len(gotArgs) < 1 || gotArgs[0] != "sync" {
		t.Fatalf("sync args %v", gotArgs)
	}

	gotArgs = nil
	h2 := newHandler(st, ServeOpts{DBPath: path, CusePath: "/fake/cuse"})
	h2.runner = func(ctx context.Context, cusePath string, args []string) ([]byte, error) {
		gotArgs = append([]string(nil), args...)
		return nil, errors.New("boom")
	}
	handler2 := h2.router()
	if post(handler2, "sync").Code != http.StatusAccepted {
		t.Fatal("sync start")
	}
	waitCuseJob(t, handler2, "failed")
	if len(gotArgs) < 3 || gotArgs[0] != "sync" || gotArgs[1] != "--db" || gotArgs[2] != path {
		t.Fatalf("sync args %v", gotArgs)
	}
}
