package correlate

import (
	"path/filepath"
	"testing"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
	"github.com/hydronica/trial"
)

type correlateCase struct {
	convs []store.Conversation
	turns []store.Turn
	event store.UsageEvent
}

type matchOut struct {
	Confidence     string
	ConversationID string
}

func TestMatchEventConfidence(t *testing.T) {
	fn := func(in correlateCase) (matchOut, error) {
		windows := buildChatWindows(in.convs, in.turns, nil, DefaultOptions())
		a := matchEvent(in.event, windows, 999)
		return matchOut{Confidence: a.Confidence, ConversationID: a.ConversationID}, nil
	}
	cases := trial.Cases[correlateCase, matchOut]{
		"event inside one chat": {
			Input: correlateCase{
				convs: []store.Conversation{{
					ConversationID: "c1", StartedMs: 1000, LastSeenMs: 2000,
				}},
				event: store.UsageEvent{TimestampMs: 1500, Model: "claude-sonnet", ChargedCents: 1},
			},
			Expected: matchOut{Confidence: store.ConfidenceExact, ConversationID: "c1"},
		},
		"different model still matches the chat": {
			Input: correlateCase{
				convs: []store.Conversation{{
					ConversationID: "c1", StartedMs: 1000, LastSeenMs: 2000,
				}},
				turns: []store.Turn{{
					ConversationID: "c1", GenerationID: "g1", Model: "composer-2",
					StartedMs: 1000, LastActivityMs: 2000, EndedMs: 2000,
				}},
				event: store.UsageEvent{TimestampMs: 1500, Model: "claude-4-sonnet-medium", ChargedCents: 1},
			},
			Expected: matchOut{Confidence: store.ConfidenceExact, ConversationID: "c1"},
		},
		"unattributed outside chat window": {
			Input: correlateCase{
				convs: []store.Conversation{{
					ConversationID: "c1", StartedMs: 1000, LastSeenMs: 1100,
				}},
				event: store.UsageEvent{TimestampMs: 50000, Model: "m", ChargedCents: 1},
			},
			Expected: matchOut{Confidence: store.ConfidenceUnattributed},
		},
		"zero started_ms does not match earlier events": {
			Input: correlateCase{
				convs: []store.Conversation{{
					ConversationID: "c1", StartedMs: 0, LastSeenMs: 1_000_000, EndedMs: 1_000_000,
				}},
				turns: []store.Turn{{
					ConversationID: "c1", GenerationID: "g1", Model: "m",
					StartedMs: 0, LastActivityMs: 1_000_000, EndedMs: 1_000_000,
				}},
				event: store.UsageEvent{TimestampMs: 100, Model: "m", ChargedCents: 1},
			},
			Expected: matchOut{Confidence: store.ConfidenceUnattributed},
		},
		"overlapping chats stay unmatched": {
			Input: correlateCase{
				convs: []store.Conversation{
					{ConversationID: "c1", StartedMs: 1000, LastSeenMs: 3000},
					{ConversationID: "c2", StartedMs: 1500, LastSeenMs: 4000},
				},
				event: store.UsageEvent{TimestampMs: 2000, Model: "m", ChargedCents: 1},
			},
			Expected: matchOut{Confidence: store.ConfidenceAmbiguous},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestReconcileHundredPercent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cuse.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e1 := store.UsageEvent{TimestampMs: 1_000_000, Model: "a", ChargedCents: 30, Source: "api", RawJSON: "{}"}
	e2 := store.UsageEvent{TimestampMs: 2_000_000, Model: "b", ChargedCents: 70, Source: "api", RawJSON: "{}"}
	e1.Fingerprint = store.FingerprintUsageEvent(e1)
	e2.Fingerprint = store.FingerprintUsageEvent(e2)
	_, _ = st.UpsertUsageEvent(e1)
	_, _ = st.UpsertUsageEvent(e2)
	if err := st.UpsertConversation(store.Conversation{
		ConversationID: "c1", StartedMs: 900_000, LastSeenMs: 1_100_000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTurn(store.Turn{
		ConversationID: "c1", GenerationID: "g1", Model: "a",
		StartedMs: 900_000, LastActivityMs: 1_100_000, EndedMs: 1_100_000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := Run(st, DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	total, byConf, err := Reconcile(st, 0, 9_999_999)
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, v := range byConf {
		sum += v
	}
	if total != 100 || sum != 100 {
		t.Fatalf("total=%v sum=%v by=%v", total, sum, byConf)
	}
	if byConf[store.ConfidenceExact] != 30 || byConf[store.ConfidenceUnattributed] != 70 {
		t.Fatalf("expected 30 attributed and 70 unmatched, by=%v", byConf)
	}
}
