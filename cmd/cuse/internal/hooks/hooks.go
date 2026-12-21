// Package hooks handles Cursor hook stdin events and hooks.json registration.
package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
)

const hookCommandMarker = " cuse hook"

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
	Store *store.Store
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
		return h.Store.UpsertConversation(store.Conversation{
			ConversationID: convID,
			WorkspaceRoot:  root,
			ComposerMode:   ev.ComposerMode,
			TranscriptPath: transcript,
			CursorVersion:  ev.CursorVersion,
			StartedMs:      now,
			LastSeenMs:     now,
		})
	case "sessionEnd":
		return h.Store.UpsertConversation(store.Conversation{
			ConversationID: convID,
			LastSeenMs:     now,
			EndedMs:        now,
		})
	case "beforeSubmitPrompt":
		title := ""
		if os.Getenv("CUSE_NO_PROMPT_TITLE") == "" && ev.Prompt != "" {
			title = truncate(ev.Prompt, 80)
		}
		if err := h.Store.UpsertConversation(store.Conversation{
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
		return h.Store.UpsertTurn(store.Turn{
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
		return h.Store.UpsertTurn(store.Turn{
			ConversationID: convID,
			GenerationID:   gen,
			Model:          ev.Model,
			ModelID:        ev.ModelID,
			LastActivityMs: now,
		})
	case "stop":
		gen := ev.GenerationID
		if gen == "" {
			return h.Store.UpsertConversation(store.Conversation{
				ConversationID: convID,
				LastSeenMs:     now,
			})
		}
		return h.Store.UpsertTurn(store.Turn{
			ConversationID: convID,
			GenerationID:   gen,
			LastActivityMs: now,
			EndedMs:        now,
			Status:         ev.Status,
			LoopCount:      ev.LoopCount,
		})
	case "subagentStart":
		return h.Store.InsertSubagentRun(store.SubagentRun{
			ConversationID: convID,
			GenerationID:   ev.GenerationID,
			SubagentType:   ev.SubagentType,
			SubagentModel:  ev.SubagentModel,
			StartedMs:      now,
			Status:         "running",
		})
	case "subagentStop":
		return h.Store.InsertSubagentRun(store.SubagentRun{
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

// hooksConfig is Cursor hooks.json schema v1.
type hooksConfig struct {
	Version int                       `json:"version"`
	Hooks   map[string][]hookDef      `json:"hooks"`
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

// InstallHooks registers cuse hook on managed events in hooks.json.
func InstallHooks(hooksPath, hookCommand string) error {
	cfg, err := loadHooksConfig(hooksPath)
	if err != nil {
		return err
	}
	if cfg.Hooks == nil {
		cfg.Hooks = map[string][]hookDef{}
	}
	def := hookDef{Command: hookCommand + hookCommandMarker}
	for _, name := range managedEvents {
		list := cfg.Hooks[name]
		if !hasCuseHook(list) {
			list = append(list, def)
			cfg.Hooks[name] = list
		}
	}
	return saveHooksConfig(hooksPath, cfg)
}

// UninstallHooks removes cuse-managed hook entries only.
func UninstallHooks(hooksPath string) error {
	cfg, err := loadHooksConfig(hooksPath)
	if err != nil {
		return err
	}
	for name, list := range cfg.Hooks {
		var kept []hookDef
		for _, d := range list {
			if isCuseHook(d.Command) {
				continue
			}
			kept = append(kept, d)
		}
		if len(kept) == 0 {
			delete(cfg.Hooks, name)
		} else {
			cfg.Hooks[name] = kept
		}
	}
	return saveHooksConfig(hooksPath, cfg)
}

// HooksStatus reports whether cuse hooks are installed.
func HooksStatus(hooksPath string) (installed bool, err error) {
	cfg, err := loadHooksConfig(hooksPath)
	if err != nil {
		return false, err
	}
	for _, name := range managedEvents {
		if !hasCuseHook(cfg.Hooks[name]) {
			return false, nil
		}
	}
	return true, nil
}

func hasCuseHook(list []hookDef) bool {
	for _, d := range list {
		if isCuseHook(d.Command) {
			return true
		}
	}
	return false
}

func isCuseHook(cmd string) bool {
	return strings.Contains(cmd, hookCommandMarker) || strings.HasSuffix(strings.TrimSpace(cmd), "cuse hook")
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

// ResolveHookCommand returns the absolute path to `cuse hook`.
func ResolveHookCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return exe, nil
}