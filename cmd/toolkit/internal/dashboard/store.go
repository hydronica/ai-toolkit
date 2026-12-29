package dashboard

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// since query values for dashboard time windows.
const (
	SincePeriod     = "period"
	SinceLastPeriod = "last-period"
	SinceMonth      = "month"
	SinceLastMonth  = "last-month"
	Since7d         = "7d"
	Since30d        = "30d"
	Since90d        = "90d"
)

const (
	syncKeyBillingStart   = "billing_cycle_start_ms"
	syncKeyBillingEnd     = "billing_cycle_end_ms"
	syncKeyUsageAuto      = "usage_auto_percent"
	syncKeyUsageAPI       = "usage_api_percent"
	syncKeyUsageFetchedAt = "usage_fetched_at_ms"
)

// UsageSnapshot is billing usage metadata from sync_state.
type UsageSnapshot struct {
	PeriodStartMs int64    `json:"period_start_ms"`
	PeriodEndMs   int64    `json:"period_end_ms"`
	FetchedAtMs   int64    `json:"fetched_at_ms"`
	AutoPercent   *float64 `json:"auto_percent,omitempty"`
	APIPercent    *float64 `json:"api_percent,omitempty"`
}

// Confidence labels match cuse event_attributions.
const (
	ConfidenceExact        = "exact"
	ConfidenceWindowOnly   = "window_only"
	ConfidenceAmbiguous    = "ambiguous"
	ConfidenceUnattributed = "unattributed"
)

// Store reads cuse.db usage and hook telemetry (read-only usage; WAL needs RW open).
type Store struct {
	db *sql.DB
}

// UsageEvent is one dashboard usage row.
type UsageEvent struct {
	Fingerprint         string
	TimestampMs         int64
	Model               string
	Kind                string
	IsTokenBased        bool
	IsChargeable        bool
	IsHeadless          bool
	RequestsCosts       float64
	InputTokens         int64
	OutputTokens        int64
	CacheWriteTokens    int64
	CacheReadTokens     int64
	TotalCents          float64
	CursorTokenFeeCents float64
	ChargedCents        float64
	Source              string
	RawJSON             string
}

// Conversation is hook-captured chat metadata.
type Conversation struct {
	ConversationID string `json:"conversation_id"`
	WorkspaceRoot  string `json:"workspace_root"`
	Title          string `json:"title"`
	ComposerMode   string `json:"composer_mode"`
	TranscriptPath string `json:"transcript_path"`
	CursorVersion  string `json:"cursor_version"`
	StartedMs      int64  `json:"started_ms"`
	LastSeenMs     int64  `json:"last_seen_ms"`
	EndedMs        int64  `json:"ended_ms"`
}

// Turn is one user generation within a conversation.
type Turn struct {
	ConversationID string `json:"conversation_id"`
	GenerationID   string `json:"generation_id"`
	Model          string `json:"model"`
	ModelID        string `json:"model_id"`
	StartedMs      int64  `json:"started_ms"`
	LastActivityMs int64  `json:"last_activity_ms"`
	EndedMs        int64  `json:"ended_ms"`
	Status         string `json:"status"`
	LoopCount      int    `json:"loop_count"`
}

// ModelRollupRow is per-model totals.
type ModelRollupRow struct {
	Model            string  `json:"model"`
	EventCount       int64   `json:"event_count"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	ChargedCents     float64 `json:"charged_cents"`
	TotalCents       float64 `json:"total_cents"`
	CursorFeeCents   float64 `json:"cursor_fee_cents"`
}

// ConversationSummary is a chat list row.
type ConversationSummary struct {
	ConversationID string  `json:"conversation_id"`
	WorkspaceRoot  string  `json:"workspace_root"`
	Title          string  `json:"title"`
	ComposerMode   string  `json:"composer_mode"`
	StartedMs      int64   `json:"started_ms"`
	LastSeenMs     int64   `json:"last_seen_ms"`
	EndedMs        int64   `json:"ended_ms"`
	TurnCount      int64   `json:"turn_count"`
	ChargedCents   float64 `json:"charged_cents"`
	ModelCount     int     `json:"model_count"`
}

// Open opens cuse.db for dashboard reads.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(2000)&_pragma=journal_mode(WAL)", filepath.ToSlash(path))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.requireSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) requireSchema() error {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='usage_events'`,
	).Scan(&n)
	if err != nil {
		return fmt.Errorf("check schema: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("usage database not initialized; run cuse sync first")
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// BillingCycle reads the current Cursor billing window stored by cuse sync.
func (s *Store) BillingCycle() (startMs, endMs int64, err error) {
	startMs, err = s.syncStateInt64(syncKeyBillingStart)
	if err != nil {
		return 0, 0, err
	}
	endMs, err = s.syncStateInt64(syncKeyBillingEnd)
	if err != nil {
		return 0, 0, err
	}
	return startMs, endMs, nil
}

// UsageSnapshot reads usage snapshot keys from sync_state.
func (s *Store) UsageSnapshot() (UsageSnapshot, error) {
	var out UsageSnapshot
	start, err := s.syncStateInt64(syncKeyBillingStart)
	if err != nil {
		return out, err
	}
	end, err := s.syncStateInt64(syncKeyBillingEnd)
	if err != nil {
		return out, err
	}
	fetched, err := s.syncStateInt64(syncKeyUsageFetchedAt)
	if err != nil {
		return out, err
	}
	out.PeriodStartMs = start
	out.PeriodEndMs = end
	out.FetchedAtMs = fetched
	auto, ok, err := s.syncStateFloat64(syncKeyUsageAuto)
	if err != nil {
		return out, err
	}
	if ok {
		out.AutoPercent = &auto
	}
	api, ok, err := s.syncStateFloat64(syncKeyUsageAPI)
	if err != nil {
		return out, err
	}
	if ok {
		out.APIPercent = &api
	}
	return out, nil
}

func (s *Store) syncStateFloat64(key string) (float64, bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM sync_state WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows || isMissingTable(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if v == "" {
		return 0, false, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false, fmt.Errorf("sync_state %s: %w", key, err)
	}
	return f, true, nil
}

func (s *Store) syncStateInt64(key string) (int64, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM sync_state WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows || isMissingTable(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("sync_state %s: %w", key, err)
	}
	return n, nil
}

// ParseTimeRange converts a since preset to millisecond bounds.
// periodStart and periodEnd are the last synced billing cycle; unused for other presets.
func ParseTimeRange(since string, now time.Time, periodStart, periodEnd int64) (startMs, endMs int64, err error) {
	if now.IsZero() {
		now = time.Now()
	}
	endMs = now.UnixMilli()
	if since == "" {
		since = SincePeriod
	}
	switch since {
	case Since7d:
		startMs = now.Add(-7 * 24 * time.Hour).UnixMilli()
	case Since30d:
		startMs = now.Add(-30 * 24 * time.Hour).UnixMilli()
	case Since90d:
		startMs = now.Add(-90 * 24 * time.Hour).UnixMilli()
	case SinceMonth:
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		startMs = start.UnixMilli()
	case SinceLastMonth:
		thisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		startMs = thisMonth.AddDate(0, -1, 0).UnixMilli()
		endMs = thisMonth.Add(-time.Millisecond).UnixMilli()
	case SincePeriod:
		startMs, _, err = alignedBillingRange(periodStart, periodEnd, now)
		if err != nil {
			return 0, 0, err
		}
		endMs = now.UnixMilli()
	case SinceLastPeriod:
		return lastBillingRange(periodStart, periodEnd, now)
	default:
		t, parseErr := time.Parse("2006-01-02", since)
		if parseErr != nil {
			return 0, 0, fmt.Errorf("parse since: %w", parseErr)
		}
		startMs = t.UnixMilli()
	}
	return startMs, endMs, err
}

func alignedBillingRange(periodStart, periodEnd int64, now time.Time) (startMs, endMs int64, err error) {
	if periodStart == 0 || periodEnd == 0 {
		return 0, 0, fmt.Errorf("billing period unknown; run cuse sync")
	}
	if periodEnd <= periodStart {
		return 0, 0, fmt.Errorf("invalid billing period")
	}
	start := time.UnixMilli(periodStart).UTC()
	end := time.UnixMilli(periodEnd).UTC()
	nowUTC := now.UTC()
	for !nowUTC.Before(end) {
		start = start.AddDate(0, 1, 0)
		end = end.AddDate(0, 1, 0)
	}
	for nowUTC.Before(start) {
		start = start.AddDate(0, -1, 0)
		end = end.AddDate(0, -1, 0)
	}
	return start.UnixMilli(), end.UnixMilli(), nil
}

func lastBillingRange(periodStart, periodEnd int64, now time.Time) (startMs, endMs int64, err error) {
	startMs, endMs, err = alignedBillingRange(periodStart, periodEnd, now)
	if err != nil {
		return 0, 0, err
	}
	start := time.UnixMilli(startMs).UTC().AddDate(0, -1, 0)
	end := time.UnixMilli(endMs).UTC().AddDate(0, -1, 0)
	return start.UnixMilli(), end.UnixMilli() - 1, nil
}

func (s *Store) usageEventsInRange(startMs, endMs int64) ([]UsageEvent, error) {
	rows, err := s.db.Query(
		`SELECT fingerprint, timestamp_ms, model, kind,
			is_token_based, is_chargeable, is_headless,
			requests_costs, input_tokens, output_tokens,
			cache_write_tokens, cache_read_tokens,
			total_cents, cursor_token_fee_cents, charged_cents,
			source, raw_json
		 FROM usage_events WHERE timestamp_ms >= ? AND timestamp_ms <= ?
		 ORDER BY timestamp_ms`,
		startMs, endMs,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageEvent
	for rows.Next() {
		var e UsageEvent
		var tok, chg, head int
		if err := rows.Scan(
			&e.Fingerprint, &e.TimestampMs, &e.Model, &e.Kind,
			&tok, &chg, &head,
			&e.RequestsCosts, &e.InputTokens, &e.OutputTokens,
			&e.CacheWriteTokens, &e.CacheReadTokens,
			&e.TotalCents, &e.CursorTokenFeeCents, &e.ChargedCents,
			&e.Source, &e.RawJSON,
		); err != nil {
			return nil, err
		}
		e.IsTokenBased = tok == 1
		e.IsChargeable = chg == 1
		e.IsHeadless = head == 1
		out = append(out, e)
	}
	return out, rows.Err()
}

func isMissingTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}

type chatWindow struct {
	conversationID string
	startMs        int64
	endMs          int64
}

const (
	chatPadBeforeMs int64 = 2000
	chatPadAfterMs  int64 = 10000
)

func (s *Store) chatWindows() ([]chatWindow, error) {
	convs, err := s.conversations()
	if err != nil {
		return nil, err
	}
	turns, err := s.turns()
	if err != nil {
		return nil, err
	}
	var out []chatWindow
	for _, c := range convs {
		start, end := chatBounds(c, turns)
		if start == 0 && end == 0 {
			continue
		}
		if start == 0 {
			start = end
		}
		if end == 0 {
			end = start
		}
		out = append(out, chatWindow{
			conversationID: c.ConversationID,
			startMs:        start - chatPadBeforeMs,
			endMs:          end + chatPadAfterMs,
		})
	}
	return out, nil
}

func chatBounds(c Conversation, turns []Turn) (start, end int64) {
	consider := func(ms int64) {
		if ms <= 0 {
			return
		}
		if start == 0 || ms < start {
			start = ms
		}
		if ms > end {
			end = ms
		}
	}
	consider(c.StartedMs)
	consider(c.LastSeenMs)
	consider(c.EndedMs)
	for _, t := range turns {
		if t.ConversationID != c.ConversationID {
			continue
		}
		consider(t.StartedMs)
		consider(t.LastActivityMs)
		consider(t.EndedMs)
	}
	return start, end
}

func matchChat(ts int64, windows []chatWindow) (id string, ambiguous bool) {
	for _, w := range windows {
		if ts < w.startMs || ts > w.endMs {
			continue
		}
		if id != "" && id != w.conversationID {
			return "", true
		}
		id = w.conversationID
	}
	return id, false
}

func (s *Store) conversations() ([]Conversation, error) {
	rows, err := s.db.Query(
		`SELECT conversation_id, workspace_root, title, composer_mode, transcript_path,
			cursor_version, started_ms, last_seen_ms, ended_ms FROM conversations`,
	)
	if err != nil {
		if isMissingTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []Conversation
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(
			&c.ConversationID, &c.WorkspaceRoot, &c.Title, &c.ComposerMode, &c.TranscriptPath,
			&c.CursorVersion, &c.StartedMs, &c.LastSeenMs, &c.EndedMs,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) turns() ([]Turn, error) {
	rows, err := s.db.Query(
		`SELECT conversation_id, generation_id, model, model_id, started_ms, last_activity_ms, ended_ms, status, loop_count
		 FROM turns`,
	)
	if err != nil {
		if isMissingTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []Turn
	for rows.Next() {
		var t Turn
		if err := rows.Scan(
			&t.ConversationID, &t.GenerationID, &t.Model, &t.ModelID,
			&t.StartedMs, &t.LastActivityMs, &t.EndedMs, &t.Status, &t.LoopCount,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ModelRollup aggregates usage in a time range. When convIDs is non-nil, only events
// that fall in those chat windows are included.
func (s *Store) ModelRollup(startMs, endMs int64, convIDs map[string]bool) ([]ModelRollupRow, error) {
	events, err := s.usageEventsInRange(startMs, endMs)
	if err != nil {
		return nil, err
	}
	var windows []chatWindow
	if convIDs != nil {
		windows, err = s.chatWindows()
		if err != nil {
			return nil, err
		}
	}
	byModel := map[string]*ModelRollupRow{}
	for _, e := range events {
		if convIDs != nil {
			id, _ := matchChat(e.TimestampMs, windows)
			if id == "" || !convIDs[id] {
				continue
			}
		}
		row := byModel[e.Model]
		if row == nil {
			row = &ModelRollupRow{Model: e.Model}
			byModel[e.Model] = row
		}
		row.EventCount++
		row.InputTokens += e.InputTokens
		row.OutputTokens += e.OutputTokens
		row.CacheWriteTokens += e.CacheWriteTokens
		row.CacheReadTokens += e.CacheReadTokens
		row.ChargedCents += e.ChargedCents
		row.TotalCents += e.TotalCents
		row.CursorFeeCents += e.CursorTokenFeeCents
	}
	var out []ModelRollupRow
	for _, r := range byModel {
		out = append(out, *r)
	}
	return out, nil
}

// ConversationsInRange lists conversations active in [startMs, endMs].
func (s *Store) ConversationsInRange(startMs, endMs int64, workspace string, limit int) ([]ConversationSummary, error) {
	q := `SELECT c.conversation_id, c.workspace_root, c.title, c.composer_mode,
		c.started_ms, c.last_seen_ms, c.ended_ms,
		(SELECT COUNT(*) FROM turns t WHERE t.conversation_id=c.conversation_id) AS turn_count
		FROM conversations c
		WHERE c.last_seen_ms >= ? AND (c.started_ms = 0 OR c.started_ms <= ?)`
	args := []any{startMs, endMs}
	if workspace != "" {
		q += ` AND c.workspace_root = ?`
		args = append(args, workspace)
	}
	q += ` ORDER BY c.last_seen_ms DESC`
	if limit > 0 {
		q += fmt.Sprintf(` LIMIT %d`, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		if isMissingTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	windows, err := s.chatWindows()
	if err != nil {
		return nil, err
	}
	events, err := s.usageEventsInRange(startMs, endMs)
	if err != nil {
		return nil, err
	}
	costByConv := map[string]float64{}
	modelsByConv := map[string]map[string]struct{}{}
	for _, e := range events {
		id, _ := matchChat(e.TimestampMs, windows)
		if id == "" {
			continue
		}
		costByConv[id] += e.ChargedCents
		if modelsByConv[id] == nil {
			modelsByConv[id] = map[string]struct{}{}
		}
		modelsByConv[id][e.Model] = struct{}{}
	}
	var out []ConversationSummary
	for rows.Next() {
		var cs ConversationSummary
		var ended int64
		if err := rows.Scan(
			&cs.ConversationID, &cs.WorkspaceRoot, &cs.Title, &cs.ComposerMode,
			&cs.StartedMs, &cs.LastSeenMs, &ended, &cs.TurnCount,
		); err != nil {
			return nil, err
		}
		cs.EndedMs = ended
		cs.ChargedCents = costByConv[cs.ConversationID]
		cs.ModelCount = len(modelsByConv[cs.ConversationID])
		out = append(out, cs)
	}
	return out, rows.Err()
}

// ReconciliationTotals sums charged cents by attribution confidence.
func (s *Store) ReconciliationTotals(startMs, endMs int64) (map[string]float64, error) {
	events, err := s.usageEventsInRange(startMs, endMs)
	if err != nil {
		return nil, err
	}
	windows, err := s.chatWindows()
	if err != nil {
		return nil, err
	}
	totals := map[string]float64{
		ConfidenceExact:        0,
		ConfidenceWindowOnly:   0,
		ConfidenceAmbiguous:    0,
		ConfidenceUnattributed: 0,
	}
	for _, e := range events {
		id, ambiguous := matchChat(e.TimestampMs, windows)
		conf := ConfidenceUnattributed
		if ambiguous {
			conf = ConfidenceAmbiguous
		} else if id != "" {
			conf = ConfidenceExact
		}
		totals[conf] += e.ChargedCents
	}
	return totals, nil
}

// GetConversation loads one conversation row.
func (s *Store) GetConversation(id string) (Conversation, error) {
	var c Conversation
	err := s.db.QueryRow(
		`SELECT conversation_id, workspace_root, title, composer_mode, transcript_path,
			cursor_version, started_ms, last_seen_ms, ended_ms FROM conversations WHERE conversation_id=?`,
		id,
	).Scan(&c.ConversationID, &c.WorkspaceRoot, &c.Title, &c.ComposerMode, &c.TranscriptPath,
		&c.CursorVersion, &c.StartedMs, &c.LastSeenMs, &c.EndedMs)
	return c, err
}

// TurnsForConversation lists turns for a chat.
func (s *Store) TurnsForConversation(id string) ([]Turn, error) {
	rows, err := s.db.Query(
		`SELECT conversation_id, generation_id, model, model_id, started_ms, last_activity_ms, ended_ms, status, loop_count
		 FROM turns WHERE conversation_id=? ORDER BY started_ms`,
		id,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Turn
	for rows.Next() {
		var t Turn
		if err := rows.Scan(
			&t.ConversationID, &t.GenerationID, &t.Model, &t.ModelID,
			&t.StartedMs, &t.LastActivityMs, &t.EndedMs, &t.Status, &t.LoopCount,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ConversationIDsForWorkspace returns conversation IDs under workspace root.
func (s *Store) ConversationIDsForWorkspace(workspace string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT conversation_id FROM conversations WHERE workspace_root=?`, workspace)
	if err != nil {
		if isMissingTable(err) {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	defer rows.Close()
	m := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		m[id] = true
	}
	return m, rows.Err()
}

// FindConversationByPrefix returns the conversation ID matching id prefix.
func (s *Store) FindConversationByPrefix(prefix string) (string, error) {
	var id string
	err := s.db.QueryRow(
		`SELECT conversation_id FROM conversations WHERE conversation_id LIKE ? ESCAPE '\' LIMIT 1`,
		escapeLike(prefix)+"%",
	).Scan(&id)
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("no conversation matching %q", prefix)
	}
	return id, err
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}
