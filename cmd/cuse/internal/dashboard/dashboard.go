// Package dashboard fetches per-event usage from Cursor's web dashboard API.
package dashboard

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
)

// ErrAuthFailed mirrors main package auth errors for callers using errors.Is.
var ErrAuthFailed = errors.New("auth failed")

const (
	defaultBaseURL = "https://cursor.com"
	userAgent      = "Mozilla/5.0 (Windows NT 10.0; rv:109.0) Gecko/20100101 Firefox/115.0"
)

// Client calls Cursor dashboard usage endpoints.
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
	Debug      bool
}

// filteredResponse is POST /api/dashboard/get-filtered-usage-events.
type filteredResponse struct {
	TotalUsageEventsCount int                 `json:"totalUsageEventsCount"`
	UsageEventsDisplay    []usageEventDisplay `json:"usageEventsDisplay"`
	Error                 string              `json:"error"`
}

type usageEventDisplay struct {
	Timestamp        string      `json:"timestamp"`
	Model            string      `json:"model"`
	Kind             string      `json:"kind"`
	RequestsCosts    float64     `json:"requestsCosts"`
	IsTokenBasedCall bool        `json:"isTokenBasedCall"`
	IsChargeable     bool        `json:"isChargeable"`
	IsHeadless       bool        `json:"isHeadless"`
	CursorTokenFee   float64     `json:"cursorTokenFee"`
	ChargedCents     float64     `json:"chargedCents"`
	TokenUsage       *tokenUsage `json:"tokenUsage"`
}

type tokenUsage struct {
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	TotalCents       float64 `json:"totalCents"`
}

// FetchFilteredPage requests one page of usage events.
func (c *Client) FetchFilteredPage(ctx context.Context, cookie string, startMs, endMs int64, page, pageSize int) (filteredResponse, error) {
	cookie = normalizeCookie(cookie)
	base := c.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	body := map[string]any{
		"page":     page,
		"pageSize": pageSize,
	}
	if startMs > 0 {
		body["startDate"] = fmt.Sprintf("%d", startMs)
	}
	if endMs > 0 {
		body["endDate"] = fmt.Sprintf("%d", endMs)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return filteredResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/dashboard/get-filtered-usage-events", strings.NewReader(string(raw)))
	if err != nil {
		return filteredResponse{}, err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://cursor.com")

	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	if c.Debug {
		fmt.Fprintf(os.Stderr, "[debug] POST %s\n", req.URL)
	}
	resp, err := client.Do(req)
	if err != nil {
		return filteredResponse{}, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return filteredResponse{}, err
	}
	if c.Debug {
		fmt.Fprintf(os.Stderr, "[debug] status %d\n", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return filteredResponse{}, fmt.Errorf("HTTP 401: %w", ErrAuthFailed)
	}
	if isHTMLResponse(resp, data) {
		return filteredResponse{}, fmt.Errorf("unexpected HTML response (status %d, content-type %q): %w", resp.StatusCode, resp.Header.Get("Content-Type"), ErrAuthFailed)
	}
	var out filteredResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return filteredResponse{}, fmt.Errorf("parse filtered events: %w", err)
	}
	if out.Error != "" {
		return filteredResponse{}, fmt.Errorf("API error %q: %w", out.Error, ErrAuthFailed)
	}
	return out, nil
}

// FetchAllFilteredEvents paginates until all events in range are retrieved.
func (c *Client) FetchAllFilteredEvents(ctx context.Context, cookie string, startMs, endMs int64, pageSize int) ([]store.UsageEvent, error) {
	if pageSize <= 0 {
		pageSize = 500
	}
	var all []store.UsageEvent
	page := 1
	for {
		resp, err := c.FetchFilteredPage(ctx, cookie, startMs, endMs, page, pageSize)
		if err != nil {
			return nil, err
		}
		for _, ev := range resp.UsageEventsDisplay {
			all = append(all, mapDisplayEvent(ev, "api"))
		}
		if len(resp.UsageEventsDisplay) < pageSize {
			break
		}
		if resp.TotalUsageEventsCount > 0 && len(all) >= resp.TotalUsageEventsCount {
			break
		}
		page++
	}
	return all, nil
}

func mapDisplayEvent(ev usageEventDisplay, source string) store.UsageEvent {
	ts, _ := strconv.ParseInt(ev.Timestamp, 10, 64)
	raw, _ := json.Marshal(ev)
	charged := ev.ChargedCents
	total := 0.0
	var in, out, cw, cr int64
	if ev.TokenUsage != nil {
		in = ev.TokenUsage.InputTokens
		out = ev.TokenUsage.OutputTokens
		cw = ev.TokenUsage.CacheWriteTokens
		cr = ev.TokenUsage.CacheReadTokens
		total = ev.TokenUsage.TotalCents
		if charged == 0 {
			charged = total + ev.CursorTokenFee
		}
	}
	e := store.UsageEvent{
		TimestampMs:         ts,
		Model:               ev.Model,
		Kind:                ev.Kind,
		IsTokenBased:        ev.IsTokenBasedCall,
		IsChargeable:        ev.IsChargeable,
		IsHeadless:          ev.IsHeadless,
		RequestsCosts:       ev.RequestsCosts,
		InputTokens:         in,
		OutputTokens:        out,
		CacheWriteTokens:    cw,
		CacheReadTokens:     cr,
		TotalCents:          total,
		CursorTokenFeeCents: ev.CursorTokenFee,
		ChargedCents:        charged,
		Source:              source,
		RawJSON:             string(raw),
	}
	e.Fingerprint = store.FingerprintUsageEvent(e)
	return e
}

// FetchUsageCSV downloads export-usage-events-csv?strategy=tokens.
func (c *Client) FetchUsageCSV(ctx context.Context, cookie string) ([]store.UsageEvent, error) {
	cookie = normalizeCookie(cookie)
	base := c.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/dashboard/export-usage-events-csv?strategy=tokens", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("User-Agent", userAgent)
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("HTTP 401: %w", ErrAuthFailed)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if isHTMLResponse(resp, data) {
		return nil, fmt.Errorf("unexpected HTML response (status %d, content-type %q): %w", resp.StatusCode, resp.Header.Get("Content-Type"), ErrAuthFailed)
	}
	return ParseUsageCSV(strings.NewReader(string(data)))
}

// isHTMLResponse reports whether an API response is an HTML page (login
// page or bot challenge) instead of the expected payload. These dashboard
// routes answer a dead session token with a 200 HTML app page, not a 401,
// so HTML must surface as an auth failure: for the CSV export it would
// otherwise parse as a silent zero-row result.
func isHTMLResponse(resp *http.Response, body []byte) bool {
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && trimmed[0] == '<'
}

// ParseUsageCSV parses dashboard CSV by header names.
func ParseUsageCSV(r io.Reader) ([]store.UsageEvent, error) {
	reader := csv.NewReader(r)
	reader.TrimLeadingSpace = true
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read csv: %w", err)
	}
	if len(rows) < 2 {
		return nil, nil
	}
	header := map[string]int{}
	for i, h := range rows[0] {
		header[strings.TrimSpace(h)] = i
	}
	idx := func(name string) int {
		if i, ok := header[name]; ok {
			return i
		}
		return -1
	}
	var out []store.UsageEvent
	for _, row := range rows[1:] {
		e, ok := parseCSVRow(row, idx)
		if ok {
			out = append(out, e)
		}
	}
	return out, nil
}

func parseCSVRow(row []string, idx func(string) int) (store.UsageEvent, bool) {
	get := func(name string) string {
		i := idx(name)
		if i < 0 || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}
	date := get("Date")
	if date == "" {
		return store.UsageEvent{}, false
	}
	ts := parseCSVDateMs(date)
	model := get("Model")
	kind := get("Kind")
	in := parseInt64(get("Input (w/o Cache Write)"))
	cw := parseInt64(get("Input (w/ Cache Write)"))
	cr := parseInt64(get("Cache Read"))
	outTok := parseInt64(get("Output Tokens"))
	cost := parseFloat(get("Cost"))
	reqs := parseFloat(get("Requests"))
	e := store.UsageEvent{
		TimestampMs:      ts,
		Model:            model,
		Kind:             kind,
		IsTokenBased:     true,
		InputTokens:      in,
		CacheWriteTokens: cw,
		CacheReadTokens:  cr,
		OutputTokens:     outTok,
		ChargedCents:     cost * 100,
		TotalCents:       cost * 100,
		RequestsCosts:    reqs,
		Source:           "csv",
		RawJSON:          "{}",
	}
	e.Fingerprint = store.FingerprintUsageEvent(e)
	return e, true
}

func parseCSVDateMs(s string) int64 {
	layouts := []string{
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.000Z",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func parseInt64(s string) int64 {
	s = strings.ReplaceAll(s, ",", "")
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}

func parseFloat(s string) float64 {
	s = strings.TrimPrefix(strings.TrimSpace(s), "$")
	s = strings.ReplaceAll(s, ",", "")
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func normalizeCookie(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, "\r")
	if strings.HasPrefix(v, "WorkosCursorSessionToken=") {
		return v
	}
	return "WorkosCursorSessionToken=" + v
}

// ParseUsageCSVFile reads a local CSV path.
func ParseUsageCSVFile(path string) ([]store.UsageEvent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseUsageCSV(f)
}
