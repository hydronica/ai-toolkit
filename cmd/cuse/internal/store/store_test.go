package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFingerprintDedup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cuse.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	e := UsageEvent{
		TimestampMs:  1000,
		Model:        "composer-2",
		Kind:         "USAGE_EVENT_KIND_USAGE_BASED",
		ChargedCents: 50,
		Source:       "api",
		RawJSON:      `{}`,
	}
	ok1, err := s.UpsertUsageEvent(e)
	if err != nil || !ok1 {
		t.Fatalf("first insert: ok=%v err=%v", ok1, err)
	}
	ok2, err := s.UpsertUsageEvent(e)
	if err != nil || ok2 {
		t.Fatalf("second insert: ok=%v err=%v", ok2, err)
	}
}

func TestConversationTurnLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cuse.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertConversation(Conversation{
		ConversationID: "conv-1",
		WorkspaceRoot:  "/proj",
		StartedMs:      100,
		LastSeenMs:     200,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertTurn(Turn{
		ConversationID: "conv-1",
		GenerationID:   "gen-1",
		Model:          "claude-sonnet",
		StartedMs:      150,
		LastActivityMs: 180,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertTurn(Turn{
		ConversationID: "conv-1",
		GenerationID:   "gen-1",
		LastActivityMs: 190,
		EndedMs:        190,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertConversation(Conversation{
		ConversationID: "conv-1",
		LastSeenMs:     190,
		EndedMs:        190,
	}); err != nil {
		t.Fatal(err)
	}
	var n, started, convStarted int64
	if err := s.db.QueryRow(`SELECT COUNT(*), started_ms FROM turns WHERE conversation_id='conv-1'`).Scan(&n, &started); err != nil || n != 1 {
		t.Fatalf("count=%d err=%v", n, err)
	}
	if started != 150 {
		t.Fatalf("turn started_ms wiped: got %d", started)
	}
	if err := s.db.QueryRow(`SELECT started_ms FROM conversations WHERE conversation_id='conv-1'`).Scan(&convStarted); err != nil {
		t.Fatal(err)
	}
	if convStarted != 100 {
		t.Fatalf("conversation started_ms wiped: got %d", convStarted)
	}
}

func TestSyncState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cuse.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetSyncState("watermark_ms", "12345"); err != nil {
		t.Fatal(err)
	}
	v, ok, err := s.GetSyncState("watermark_ms")
	if err != nil || !ok || v != "12345" {
		t.Fatalf("got %q ok=%v err=%v", v, ok, err)
	}
}

func TestDefaultDBPathEnv(t *testing.T) {
	t.Setenv("CUSE_DB", "/tmp/custom.db")
	if got := DefaultDBPath(); got != "/tmp/custom.db" {
		t.Fatalf("got %q", got)
	}
}

func TestOpenCreatesParentDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "cuse.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
