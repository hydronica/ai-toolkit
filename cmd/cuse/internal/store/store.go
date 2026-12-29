// Package store persists usage events, hook telemetry, and attributions in SQLite.
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

// DefaultDBPath returns ~/.cursor/ai-toolkit/cuse.db unless CUSE_DB is set.
func DefaultDBPath() string {
	if p := os.Getenv("CUSE_DB"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "cuse.db"
	}
	return filepath.Join(home, ".cursor", "ai-toolkit", "cuse.db")
}

// Store wraps a SQLite database for cuse telemetry and usage events.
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
	Source              string // api | csv
	RawJSON             string
}

// Conversation is hook-captured chat metadata.
type Conversation struct {
	ConversationID string
	WorkspaceRoot  string
	Title          string
	ComposerMode   string
	TranscriptPath string
	CursorVersion  string
	StartedMs      int64
	LastSeenMs     int64
	EndedMs        int64
}

// Turn is one user generation within a conversation.
type Turn struct {
	ConversationID string
	GenerationID   string
	Model          string
	ModelID        string
	StartedMs      int64
	LastActivityMs int64
	EndedMs        int64
	Status         string
	LoopCount      int
}

// SubagentRun is a Task/subagent lifecycle window.
type SubagentRun struct {
	ID             int64
	ConversationID string
	GenerationID   string
	SubagentType   string
	SubagentModel  string
	StartedMs      int64
	EndedMs        int64
	Status         string
}

// Attribution confidence labels.
const (
	ConfidenceExact        = "exact"
	ConfidenceWindowOnly   = "window_only"
	ConfidenceAmbiguous    = "ambiguous"
	ConfidenceUnattributed = "unattributed"
)

// Attribution links a usage event to a chat when the event falls in that chat's time window.
type Attribution struct {
	EventFingerprint string
	ConversationID   string
	GenerationID     string
	Confidence       string
	CandidateIDsJSON string
	MatchedAtMs      int64
}

// Open opens or creates the database at path.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return nil, fmt.Errorf("mkdir db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(2000)&_pragma=journal_mode(WAL)", filepath.ToSlash(path))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS schema_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS usage_events (
			fingerprint TEXT PRIMARY KEY,
			timestamp_ms INTEGER NOT NULL,
			model TEXT NOT NULL,
			kind TEXT NOT NULL,
			is_token_based INTEGER NOT NULL,
			is_chargeable INTEGER NOT NULL,
			is_headless INTEGER NOT NULL,
			requests_costs REAL NOT NULL,
			input_tokens INTEGER NOT NULL,
			output_tokens INTEGER NOT NULL,
			cache_write_tokens INTEGER NOT NULL,
			cache_read_tokens INTEGER NOT NULL,
			total_cents REAL NOT NULL,
			cursor_token_fee_cents REAL NOT NULL,
			charged_cents REAL NOT NULL,
			source TEXT NOT NULL,
			raw_json TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_usage_events_ts ON usage_events(timestamp_ms)`,
		`CREATE TABLE IF NOT EXISTS conversations (
			conversation_id TEXT PRIMARY KEY,
			workspace_root TEXT NOT NULL,
			title TEXT NOT NULL,
			composer_mode TEXT NOT NULL,
			transcript_path TEXT NOT NULL,
			cursor_version TEXT NOT NULL,
			started_ms INTEGER NOT NULL,
			last_seen_ms INTEGER NOT NULL,
			ended_ms INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS turns (
			conversation_id TEXT NOT NULL,
			generation_id TEXT NOT NULL,
			model TEXT NOT NULL,
			model_id TEXT NOT NULL,
			started_ms INTEGER NOT NULL,
			last_activity_ms INTEGER NOT NULL,
			ended_ms INTEGER NOT NULL,
			status TEXT NOT NULL,
			loop_count INTEGER NOT NULL,
			PRIMARY KEY (conversation_id, generation_id)
		)`,
		`CREATE TABLE IF NOT EXISTS subagent_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conversation_id TEXT NOT NULL,
			generation_id TEXT NOT NULL,
			subagent_type TEXT NOT NULL,
			subagent_model TEXT NOT NULL,
			started_ms INTEGER NOT NULL,
			ended_ms INTEGER NOT NULL,
			status TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS event_attributions (
			event_fingerprint TEXT PRIMARY KEY,
			conversation_id TEXT,
			generation_id TEXT NOT NULL,
			confidence TEXT NOT NULL,
			candidate_ids_json TEXT NOT NULL,
			matched_at_ms INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS sync_state (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	_, err := s.db.Exec(
		`INSERT INTO schema_meta(key, value) VALUES('version', ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		fmt.Sprintf("%d", schemaVersion),
	)
	return err
}

// FingerprintUsageEvent hashes canonical fields for deduplication.
func FingerprintUsageEvent(e UsageEvent) string {
	payload := fmt.Sprintf("%d|%s|%s|%0.2f|%d|%d|%d|%d|%0.2f|%0.2f",
		e.TimestampMs, e.Model, e.Kind,
		e.RequestsCosts,
		e.InputTokens, e.OutputTokens, e.CacheWriteTokens, e.CacheReadTokens,
		e.TotalCents, e.ChargedCents,
	)
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// UpsertUsageEvent inserts an event if the fingerprint is new.
func (s *Store) UpsertUsageEvent(e UsageEvent) (inserted bool, err error) {
	if e.Fingerprint == "" {
		e.Fingerprint = FingerprintUsageEvent(e)
	}
	res, err := s.db.Exec(
		`INSERT OR IGNORE INTO usage_events(
			fingerprint, timestamp_ms, model, kind,
			is_token_based, is_chargeable, is_headless,
			requests_costs, input_tokens, output_tokens,
			cache_write_tokens, cache_read_tokens,
			total_cents, cursor_token_fee_cents, charged_cents,
			source, raw_json
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.Fingerprint, e.TimestampMs, e.Model, e.Kind,
		boolInt(e.IsTokenBased), boolInt(e.IsChargeable), boolInt(e.IsHeadless),
		e.RequestsCosts, e.InputTokens, e.OutputTokens,
		e.CacheWriteTokens, e.CacheReadTokens,
		e.TotalCents, e.CursorTokenFeeCents, e.ChargedCents,
		e.Source, e.RawJSON,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// UpsertConversation merges conversation metadata.
func (s *Store) UpsertConversation(c Conversation) error {
	_, err := s.db.Exec(
		`INSERT INTO conversations(
			conversation_id, workspace_root, title, composer_mode,
			transcript_path, cursor_version, started_ms, last_seen_ms, ended_ms
		) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(conversation_id) DO UPDATE SET
			workspace_root=CASE WHEN excluded.workspace_root!='' THEN excluded.workspace_root ELSE conversations.workspace_root END,
			title=CASE WHEN excluded.title!='' THEN excluded.title ELSE conversations.title END,
			composer_mode=CASE WHEN excluded.composer_mode!='' THEN excluded.composer_mode ELSE conversations.composer_mode END,
			transcript_path=CASE WHEN excluded.transcript_path!='' THEN excluded.transcript_path ELSE conversations.transcript_path END,
			cursor_version=CASE WHEN excluded.cursor_version!='' THEN excluded.cursor_version ELSE conversations.cursor_version END,
			started_ms=CASE
				WHEN excluded.started_ms=0 THEN conversations.started_ms
				WHEN conversations.started_ms=0 THEN excluded.started_ms
				WHEN excluded.started_ms < conversations.started_ms THEN excluded.started_ms
				ELSE conversations.started_ms
			END,
			last_seen_ms=CASE WHEN excluded.last_seen_ms > conversations.last_seen_ms THEN excluded.last_seen_ms ELSE conversations.last_seen_ms END,
			ended_ms=CASE WHEN excluded.ended_ms > conversations.ended_ms THEN excluded.ended_ms ELSE conversations.ended_ms END`,
		c.ConversationID, c.WorkspaceRoot, c.Title, c.ComposerMode,
		c.TranscriptPath, c.CursorVersion, c.StartedMs, c.LastSeenMs, c.EndedMs,
	)
	return err
}

// UpsertTurn merges turn windows.
func (s *Store) UpsertTurn(t Turn) error {
	_, err := s.db.Exec(
		`INSERT INTO turns(
			conversation_id, generation_id, model, model_id,
			started_ms, last_activity_ms, ended_ms, status, loop_count
		) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(conversation_id, generation_id) DO UPDATE SET
			model=CASE WHEN excluded.model!='' AND excluded.model!='unknown' THEN excluded.model ELSE turns.model END,
			model_id=CASE WHEN excluded.model_id!='' THEN excluded.model_id ELSE turns.model_id END,
			started_ms=CASE
				WHEN excluded.started_ms=0 THEN turns.started_ms
				WHEN turns.started_ms=0 THEN excluded.started_ms
				WHEN excluded.started_ms < turns.started_ms THEN excluded.started_ms
				ELSE turns.started_ms
			END,
			last_activity_ms=CASE WHEN excluded.last_activity_ms > turns.last_activity_ms THEN excluded.last_activity_ms ELSE turns.last_activity_ms END,
			ended_ms=CASE WHEN excluded.ended_ms > turns.ended_ms THEN excluded.ended_ms ELSE turns.ended_ms END,
			status=CASE WHEN excluded.status!='' THEN excluded.status ELSE turns.status END,
			loop_count=CASE WHEN excluded.loop_count > turns.loop_count THEN excluded.loop_count ELSE turns.loop_count END`,
		t.ConversationID, t.GenerationID, t.Model, t.ModelID,
		t.StartedMs, t.LastActivityMs, t.EndedMs, t.Status, t.LoopCount,
	)
	return err
}

// InsertSubagentRun records a subagent window; closes the latest open row when EndedMs is set.
func (s *Store) InsertSubagentRun(r SubagentRun) error {
	if r.EndedMs > 0 {
		_, err := s.db.Exec(
			`UPDATE subagent_runs SET ended_ms=?, status=?
			 WHERE id = (
			   SELECT id FROM subagent_runs
			   WHERE conversation_id=? AND generation_id=? AND subagent_type=? AND ended_ms=0
			   ORDER BY id DESC LIMIT 1
			 )`,
			r.EndedMs, r.Status, r.ConversationID, r.GenerationID, r.SubagentType,
		)
		return err
	}
	_, err := s.db.Exec(
		`INSERT INTO subagent_runs(
			conversation_id, generation_id, subagent_type, subagent_model,
			started_ms, ended_ms, status
		) VALUES(?,?,?,?,?,?,?)`,
		r.ConversationID, r.GenerationID, r.SubagentType, r.SubagentModel,
		r.StartedMs, r.EndedMs, r.Status,
	)
	return err
}

// SetSyncState stores a key/value watermark.
func (s *Store) SetSyncState(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO sync_state(key, value) VALUES(?,?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		key, value,
	)
	return err
}

const (
	syncKeyUsageAuto      = "usage_auto_percent"
	syncKeyUsageAPI       = "usage_api_percent"
	syncKeyUsageFetchedAt = "usage_fetched_at_ms"
	syncKeyBillingStart   = "billing_cycle_start_ms"
	syncKeyBillingEnd     = "billing_cycle_end_ms"
)

// UsageSnapshotParams is input for SaveUsageSnapshot.
type UsageSnapshotParams struct {
	PeriodStartMs int64
	PeriodEndMs   int64
	FetchedAtMs   int64
	AutoPercent   *float64
	APIPercent    *float64
}

// UsageSnapshot is billing usage metadata read from sync_state.
type UsageSnapshot struct {
	PeriodStartMs int64
	PeriodEndMs   int64
	FetchedAtMs   int64
	AutoPercent   *float64
	APIPercent    *float64
}

// SaveUsageSnapshot writes billing cycle bounds and usage percents to sync_state.
func (s *Store) SaveUsageSnapshot(p UsageSnapshotParams) error {
	if p.PeriodStartMs > 0 && p.PeriodEndMs > 0 {
		if err := s.SetSyncState(syncKeyBillingStart, strconv.FormatInt(p.PeriodStartMs, 10)); err != nil {
			return err
		}
		if err := s.SetSyncState(syncKeyBillingEnd, strconv.FormatInt(p.PeriodEndMs, 10)); err != nil {
			return err
		}
	}
	if err := s.setSyncPercent(syncKeyUsageAuto, p.AutoPercent); err != nil {
		return err
	}
	if err := s.setSyncPercent(syncKeyUsageAPI, p.APIPercent); err != nil {
		return err
	}
	if p.FetchedAtMs > 0 {
		return s.SetSyncState(syncKeyUsageFetchedAt, strconv.FormatInt(p.FetchedAtMs, 10))
	}
	return nil
}

func (s *Store) setSyncPercent(key string, v *float64) error {
	if v == nil {
		return s.SetSyncState(key, "")
	}
	return s.SetSyncState(key, strconv.FormatFloat(*v, 'f', -1, 64))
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

func (s *Store) syncStateInt64(key string) (int64, error) {
	v, ok, err := s.GetSyncState(key)
	if err != nil {
		return 0, err
	}
	if !ok || v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("sync_state %s: %w", key, err)
	}
	return n, nil
}

func (s *Store) syncStateFloat64(key string) (float64, bool, error) {
	v, ok, err := s.GetSyncState(key)
	if err != nil {
		return 0, false, err
	}
	if !ok || v == "" {
		return 0, false, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false, fmt.Errorf("sync_state %s: %w", key, err)
	}
	return f, true, nil
}

// GetSyncState reads a sync_state value.
func (s *Store) GetSyncState(key string) (string, bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM sync_state WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// ClearAttributions removes all attribution rows before recompute.
func (s *Store) ClearAttributions() error {
	_, err := s.db.Exec(`DELETE FROM event_attributions`)
	return err
}

// UpsertAttribution writes one attribution result.
func (s *Store) UpsertAttribution(a Attribution) error {
	_, err := s.db.Exec(
		`INSERT INTO event_attributions(
			event_fingerprint, conversation_id, generation_id,
			confidence, candidate_ids_json, matched_at_ms
		) VALUES(?,?,?,?,?,?)
		ON CONFLICT(event_fingerprint) DO UPDATE SET
			conversation_id=excluded.conversation_id,
			generation_id=excluded.generation_id,
			confidence=excluded.confidence,
			candidate_ids_json=excluded.candidate_ids_json,
			matched_at_ms=excluded.matched_at_ms`,
		a.EventFingerprint, nullString(a.ConversationID), a.GenerationID,
		a.Confidence, a.CandidateIDsJSON, a.MatchedAtMs,
	)
	return err
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// UsageEventsInRange returns events with timestamp in [startMs, endMs].
func (s *Store) UsageEventsInRange(startMs, endMs int64) ([]UsageEvent, error) {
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

// TurnWindows returns turns and subagent runs for correlation.
func (s *Store) TurnWindows() ([]Turn, []SubagentRun, error) {
	trows, err := s.db.Query(
		`SELECT conversation_id, generation_id, model, model_id,
			started_ms, last_activity_ms, ended_ms, status, loop_count FROM turns`,
	)
	if err != nil {
		return nil, nil, err
	}
	defer trows.Close()
	var turns []Turn
	for trows.Next() {
		var t Turn
		if err := trows.Scan(
			&t.ConversationID, &t.GenerationID, &t.Model, &t.ModelID,
			&t.StartedMs, &t.LastActivityMs, &t.EndedMs, &t.Status, &t.LoopCount,
		); err != nil {
			return nil, nil, err
		}
		turns = append(turns, t)
	}
	if err := trows.Err(); err != nil {
		return nil, nil, err
	}
	srows, err := s.db.Query(
		`SELECT id, conversation_id, generation_id, subagent_type, subagent_model,
			started_ms, ended_ms, status FROM subagent_runs`,
	)
	if err != nil {
		return nil, nil, err
	}
	defer srows.Close()
	var subs []SubagentRun
	for srows.Next() {
		var r SubagentRun
		if err := srows.Scan(
			&r.ID, &r.ConversationID, &r.GenerationID, &r.SubagentType, &r.SubagentModel,
			&r.StartedMs, &r.EndedMs, &r.Status,
		); err != nil {
			return nil, nil, err
		}
		subs = append(subs, r)
	}
	return turns, subs, srows.Err()
}

// Conversations lists all conversation rows.
func (s *Store) Conversations() ([]Conversation, error) {
	rows, err := s.db.Query(
		`SELECT conversation_id, workspace_root, title, composer_mode, transcript_path,
			cursor_version, started_ms, last_seen_ms, ended_ms FROM conversations`,
	)
	if err != nil {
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

// ModelRollup aggregates usage in a time range. When convIDs is non-nil, only events
// attributed to those conversations are included (empty map yields no rows).
func (s *Store) ModelRollup(startMs, endMs int64, convIDs map[string]bool) ([]ModelRollupRow, error) {
	events, err := s.UsageEventsInRange(startMs, endMs)
	if err != nil {
		return nil, err
	}
	attrs, err := s.loadAttributions()
	if err != nil {
		return nil, err
	}
	byModel := map[string]*ModelRollupRow{}
	for _, e := range events {
		if convIDs != nil {
			a := attrs[e.Fingerprint]
			if a == nil || a.ConversationID == "" || !convIDs[a.ConversationID] {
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

func (s *Store) loadAttributions() (map[string]*Attribution, error) {
	rows, err := s.db.Query(
		`SELECT event_fingerprint, COALESCE(conversation_id,''), generation_id,
			confidence, candidate_ids_json, matched_at_ms FROM event_attributions`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]*Attribution{}
	for rows.Next() {
		var a Attribution
		if err := rows.Scan(
			&a.EventFingerprint, &a.ConversationID, &a.GenerationID,
			&a.Confidence, &a.CandidateIDsJSON, &a.MatchedAtMs,
		); err != nil {
			return nil, err
		}
		m[a.EventFingerprint] = &a
	}
	return m, rows.Err()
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
		return nil, err
	}
	defer rows.Close()
	attrs, err := s.loadAttributions()
	if err != nil {
		return nil, err
	}
	events, err := s.UsageEventsInRange(startMs, endMs)
	if err != nil {
		return nil, err
	}
	costByConv := map[string]float64{}
	modelsByConv := map[string]map[string]struct{}{}
	for _, e := range events {
		a := attrs[e.Fingerprint]
		if a == nil || a.ConversationID == "" {
			continue
		}
		costByConv[a.ConversationID] += e.ChargedCents
		if modelsByConv[a.ConversationID] == nil {
			modelsByConv[a.ConversationID] = map[string]struct{}{}
		}
		modelsByConv[a.ConversationID][e.Model] = struct{}{}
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

// ConversationSummary is a chat list row.
type ConversationSummary struct {
	ConversationID string
	WorkspaceRoot  string
	Title          string
	ComposerMode   string
	StartedMs      int64
	LastSeenMs     int64
	EndedMs        int64
	TurnCount      int64
	ChargedCents   float64
	ModelCount     int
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

// ReconciliationTotals sums charged cents by attribution confidence.
func (s *Store) ReconciliationTotals(startMs, endMs int64) (map[string]float64, error) {
	events, err := s.UsageEventsInRange(startMs, endMs)
	if err != nil {
		return nil, err
	}
	attrs, err := s.loadAttributions()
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
		conf := ConfidenceUnattributed
		if a := attrs[e.Fingerprint]; a != nil && a.Confidence != "" {
			conf = a.Confidence
		}
		totals[conf] += e.ChargedCents
	}
	return totals, nil
}

// CandidateIDs marshals a slice for storage.
func CandidateIDs(ids []string) string {
	b, _ := json.Marshal(ids)
	return string(b)
}

// NowMs returns current time in milliseconds (for tests).
func NowMs() int64 {
	return time.Now().UnixMilli()
}

// ConversationIDsForWorkspace returns conversation IDs under workspace root.
func (s *Store) ConversationIDsForWorkspace(workspace string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT conversation_id FROM conversations WHERE workspace_root=?`, workspace)
	if err != nil {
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

// TurnCount returns turns for a conversation.
func (s *Store) TurnCount(conversationID string) (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM turns WHERE conversation_id=?`, conversationID).Scan(&n)
	return n, err
}
