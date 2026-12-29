// Package hooks handles Cursor hook stdin events and hooks.json registration.
package hooks

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	hookSubcommand    = " hook"
	legacyCuseMarker  = " cuse hook"
	toolkitHookSuffix = "toolkit hook"
	cuseHookSuffix    = "cuse hook"
	promptTitleEnv    = "CUSE_NO_PROMPT_TITLE"
)

// HookEvent is the common Cursor hook stdin payload.
type HookEvent struct {
	HookEventName  string   `json:"hook_event_name"`
	ConversationID string   `json:"conversation_id"`
	GenerationID   string   `json:"generation_id"`
	Model          string   `json:"model"`
	ModelID        string   `json:"model_id"`
	CursorVersion  string   `json:"cursor_version"`
	WorkspaceRoots []string `json:"workspace_roots"`
	TranscriptPath *string  `json:"transcript_path"`
	Prompt         string   `json:"prompt"`
	Status         string   `json:"status"`
	LoopCount      int      `json:"loop_count"`
	SessionID      string   `json:"session_id"`
	ComposerMode   string   `json:"composer_mode"`
	SubagentType   string   `json:"subagent_type"`
	SubagentModel  string   `json:"subagent_model"`
}

// Handler persists hook telemetry; failures must not propagate to Cursor.
type Handler struct {
	Store *Store
}

// Run reads stdin, writes telemetry, returns JSON output for Cursor and always nil error.
func (h *Handler) Run(stdin []byte) ([]byte, error) {
	var ev HookEvent
	if err := json.Unmarshal(stdin, &ev); err != nil {
		return []byte(`{}`), nil
	}
	if h != nil && h.Store != nil {
		_ = h.handleEvent(ev)
	}
	return outputForEvent(ev.HookEventName), nil
}

func outputForEvent(name string) []byte {
	if name == "beforeSubmitPrompt" {
		return []byte(`{"continue":true}`)
	}
	return []byte(`{}`)
}

func (h *Handler) handleEvent(ev HookEvent) error {
	now := time.Now().UnixMilli()
	convID := ev.ConversationID
	if convID == "" {
		convID = ev.SessionID
	}
	if convID == "" {
		return nil
	}
	root := ""
	if len(ev.WorkspaceRoots) > 0 {
		root = ev.WorkspaceRoots[0]
	}
	transcript := ""
	if ev.TranscriptPath != nil {
		transcript = *ev.TranscriptPath
	}

	switch ev.HookEventName {
	case "sessionStart":
		return h.Store.UpsertConversation(Conversation{
			ConversationID: convID,
			WorkspaceRoot:  root,
			ComposerMode:   ev.ComposerMode,
			TranscriptPath: transcript,
			CursorVersion:  ev.CursorVersion,
			StartedMs:      now,
			LastSeenMs:     now,
		})
	case "sessionEnd":
		return h.Store.UpsertConversation(Conversation{
			ConversationID: convID,
			LastSeenMs:     now,
			EndedMs:        now,
		})
	case "beforeSubmitPrompt":
		title := ""
		if os.Getenv(promptTitleEnv) == "" && ev.Prompt != "" {
			title = truncate(ev.Prompt, 80)
		}
		if err := h.Store.UpsertConversation(Conversation{
			ConversationID: convID,
			WorkspaceRoot:  root,
			Title:          title,
			TranscriptPath: transcript,
			CursorVersion:  ev.CursorVersion,
			StartedMs:      now,
			LastSeenMs:     now,
		}); err != nil {
			return err
		}
		gen := ev.GenerationID
		if gen == "" {
			gen = fmt.Sprintf("gen-%d", now)
		}
		return h.Store.UpsertTurn(Turn{
			ConversationID: convID,
			GenerationID:   gen,
			Model:          ev.Model,
			ModelID:        ev.ModelID,
			StartedMs:      now,
			LastActivityMs: now,
		})
	case "afterAgentResponse":
		gen := ev.GenerationID
		if gen == "" {
			return nil
		}
		return h.Store.UpsertTurn(Turn{
			ConversationID: convID,
			GenerationID:   gen,
			Model:          ev.Model,
			ModelID:        ev.ModelID,
			LastActivityMs: now,
		})
	case "stop":
		gen := ev.GenerationID
		if gen == "" {
			return h.Store.UpsertConversation(Conversation{
				ConversationID: convID,
				LastSeenMs:     now,
			})
		}
		return h.Store.UpsertTurn(Turn{
			ConversationID: convID,
			GenerationID:   gen,
			LastActivityMs: now,
			EndedMs:        now,
			Status:         ev.Status,
			LoopCount:      ev.LoopCount,
		})
	case "subagentStart":
		return h.Store.InsertSubagentRun(SubagentRun{
			ConversationID: convID,
			GenerationID:   ev.GenerationID,
			SubagentType:   ev.SubagentType,
			SubagentModel:  ev.SubagentModel,
			StartedMs:      now,
			Status:         "running",
		})
	case "subagentStop":
		return h.Store.InsertSubagentRun(SubagentRun{
			ConversationID: convID,
			GenerationID:   ev.GenerationID,
			SubagentType:   ev.SubagentType,
			EndedMs:        now,
			Status:         ev.Status,
		})
	default:
		return nil
	}
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Conversation is hook-captured chat metadata (same schema as cuse.db).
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
	ConversationID string
	GenerationID   string
	SubagentType   string
	SubagentModel  string
	StartedMs      int64
	EndedMs        int64
	Status         string
}

// Store writes hook telemetry into cuse.db so cuse reports can correlate spend.
type Store sql.DB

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
	s := (*Store)(db)
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	return (*sql.DB)(s).Close()
}

func (s *Store) migrate() error {
	stmts := []string{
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
	}
	for _, stmt := range stmts {
		if _, err := (*sql.DB)(s).Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

// UpsertConversation merges conversation metadata.
func (s *Store) UpsertConversation(c Conversation) error {
	if s == nil {
		return fmt.Errorf("nil store")
	}
	_, err := (*sql.DB)(s).Exec(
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
	if s == nil {
		return fmt.Errorf("nil store")
	}
	_, err := (*sql.DB)(s).Exec(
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
	if s == nil {
		return fmt.Errorf("nil store")
	}
	if r.EndedMs > 0 {
		_, err := (*sql.DB)(s).Exec(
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
	_, err := (*sql.DB)(s).Exec(
		`INSERT INTO subagent_runs(
			conversation_id, generation_id, subagent_type, subagent_model,
			started_ms, ended_ms, status
		) VALUES(?,?,?,?,?,?,?)`,
		r.ConversationID, r.GenerationID, r.SubagentType, r.SubagentModel,
		r.StartedMs, r.EndedMs, r.Status,
	)
	return err
}

// TurnCount returns turns for a conversation.
func (s *Store) TurnCount(conversationID string) (int64, error) {
	if s == nil {
		return 0, fmt.Errorf("nil store")
	}
	var n int64
	err := (*sql.DB)(s).QueryRow(`SELECT COUNT(*) FROM turns WHERE conversation_id=?`, conversationID).Scan(&n)
	return n, err
}

type hooksConfig struct {
	Version int                  `json:"version"`
	Hooks   map[string][]hookDef `json:"hooks"`
}

type hookDef struct {
	Command string `json:"command"`
}

var managedEvents = []string{
	"sessionStart",
	"beforeSubmitPrompt",
	"afterAgentResponse",
	"stop",
	"sessionEnd",
	"subagentStart",
	"subagentStop",
}

// InstallHooks registers toolkit hook on managed events, replacing leftover cuse entries.
func InstallHooks(hooksPath, hookCommand string) error {
	cfg, err := loadHooksConfig(hooksPath)
	if err != nil {
		return err
	}
	if cfg.Hooks == nil {
		cfg.Hooks = map[string][]hookDef{}
	}
	def := hookDef{Command: hookCommand + hookSubcommand}
	for _, name := range managedEvents {
		list := stripManaged(cfg.Hooks[name])
		cfg.Hooks[name] = append(list, def)
	}
	return saveHooksConfig(hooksPath, cfg)
}

// UninstallHooks removes toolkit-managed and leftover cuse-managed hook entries.
func UninstallHooks(hooksPath string) error {
	cfg, err := loadHooksConfig(hooksPath)
	if err != nil {
		return err
	}
	for name, list := range cfg.Hooks {
		kept := stripManaged(list)
		if len(kept) == 0 {
			delete(cfg.Hooks, name)
		} else {
			cfg.Hooks[name] = kept
		}
	}
	return saveHooksConfig(hooksPath, cfg)
}

// HooksStatus reports whether toolkit hooks are installed on every managed event.
func HooksStatus(hooksPath string) (installed bool, err error) {
	cfg, err := loadHooksConfig(hooksPath)
	if err != nil {
		return false, err
	}
	for _, name := range managedEvents {
		if !hasToolkitHook(cfg.Hooks[name]) {
			return false, nil
		}
	}
	return true, nil
}

func stripManaged(list []hookDef) []hookDef {
	var kept []hookDef
	for _, d := range list {
		if isManagedHook(d.Command) {
			continue
		}
		kept = append(kept, d)
	}
	return kept
}

func hasToolkitHook(list []hookDef) bool {
	for _, d := range list {
		if isToolkitHook(d.Command) {
			return true
		}
	}
	return false
}

func isManagedHook(cmd string) bool {
	return isToolkitHook(cmd) || isLegacyCuseHook(cmd)
}

func isToolkitHook(cmd string) bool {
	c := strings.TrimSpace(cmd)
	return strings.Contains(c, " toolkit hook") || strings.HasSuffix(c, toolkitHookSuffix)
}

func isLegacyCuseHook(cmd string) bool {
	c := strings.TrimSpace(cmd)
	return strings.Contains(c, legacyCuseMarker) || strings.HasSuffix(c, cuseHookSuffix)
}

func loadHooksConfig(path string) (hooksConfig, error) {
	var cfg hooksConfig
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return hooksConfig{Version: 1, Hooks: map[string][]hookDef{}}, nil
		}
		return hooksConfig{}, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return hooksConfig{}, err
	}
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.Hooks == nil {
		cfg.Hooks = map[string][]hookDef{}
	}
	return cfg, nil
}

func saveHooksConfig(path string, cfg hooksConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

// DefaultHooksPath returns ~/.cursor/hooks.json.
func DefaultHooksPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "hooks.json"
	}
	return filepath.Join(home, ".cursor", "hooks.json")
}

// ResolveHookCommand returns the absolute path to this toolkit binary.
func ResolveHookCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return exe, nil
}
