package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hydronica/trial"
)

func TestFetchFilteredPageOriginAndAuth(t *testing.T) {
	var gotOrigin string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotOrigin = r.Header.Get("Origin")
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		if strings.Contains(r.URL.Path, "get-filtered") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"totalUsageEventsCount":1,"usageEventsDisplay":[{"timestamp":"1000","model":"m","kind":"k","chargedCents":10,"tokenUsage":{"inputTokens":1,"outputTokens":2,"totalCents":10}}]}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL}
	_, err := c.FetchFilteredPage(context.Background(), "tok", 0, 0, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if gotOrigin != "https://cursor.com" {
		t.Fatalf("origin %q", gotOrigin)
	}
}

func TestFetchFilteredPage401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL}
	_, err := c.FetchFilteredPage(context.Background(), "x", 0, 0, 1, 10)
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("got %v", err)
	}

	// A dead token gets a 200 HTML app page from the dashboard routes, not
	// a 401. Both endpoints must report that as an auth failure; the CSV
	// export must not silently parse the page as zero rows.
	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><html><body>login</body></html>"))
	}))
	defer htmlSrv.Close()
	c = &Client{BaseURL: htmlSrv.URL}
	if _, err := c.FetchFilteredPage(context.Background(), "x", 0, 0, 1, 10); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("filtered HTML response: got %v, want ErrAuthFailed", err)
	}
	if _, err := c.FetchUsageCSV(context.Background(), "x"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("CSV HTML response: got %v, want ErrAuthFailed", err)
	}
}

func TestChargedCentsFallback(t *testing.T) {
	fn := func(body string) (float64, error) {
		var ev usageEventDisplay
		if err := json.Unmarshal([]byte(body), &ev); err != nil {
			return 0, err
		}
		return mapDisplayEvent(ev, "api").ChargedCents, nil
	}
	cases := trial.Cases[string, float64]{
		"uses chargedCents": {
			Input:    `{"timestamp":"1","model":"m","kind":"k","chargedCents":99,"cursorTokenFee":1,"tokenUsage":{"totalCents":50}}`,
			Expected: 99,
		},
		"falls back to total+fee": {
			Input:    `{"timestamp":"1","model":"m","kind":"k","chargedCents":0,"cursorTokenFee":2,"tokenUsage":{"totalCents":50}}`,
			Expected: 52,
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestParseUsageCSV(t *testing.T) {
	csv := `Date,Kind,Model,Input (w/o Cache Write),Input (w/ Cache Write),Cache Read,Output Tokens,Total Tokens,Requests,Cost
2026-01-02T12:00:00Z,Usage-based,composer-2,10,0,5,20,35,1,$0.50
`
	events, err := ParseUsageCSV(strings.NewReader(csv))
	if err != nil || len(events) != 1 {
		t.Fatalf("len=%d err=%v", len(events), err)
	}
	if events[0].Model != "composer-2" || events[0].ChargedCents != 50 {
		t.Fatalf("%+v", events[0])
	}
}

func TestFetchAllFilteredPagination(t *testing.T) {
	page := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page++
		body, _ := io.ReadAll(r.Body)
		_ = body
		if page == 1 {
			_, _ = w.Write([]byte(`{"totalUsageEventsCount":2,"usageEventsDisplay":[{"timestamp":"1","model":"a","kind":"k"},{"timestamp":"2","model":"b","kind":"k"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"totalUsageEventsCount":2,"usageEventsDisplay":[]}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL}
	events, err := c.FetchAllFilteredEvents(context.Background(), "t", 0, 0, 2)
	if err != nil || len(events) != 2 {
		t.Fatalf("len=%d err=%v", len(events), err)
	}
}
