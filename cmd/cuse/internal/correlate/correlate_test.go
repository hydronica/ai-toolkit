package correlate

import (
	"path/filepath"
	"testing"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
	"github.com/hydronica/trial"
)

type correlateCase struct {
	turn     store.Turn
	event    store.UsageEvent
	expected string
}

func TestMatchEventConfidence(t *testing.T) {
	fn := func(in correlateCase) (string, error) {
		st, err := store.Open(filepath.Join(t.TempDir(), "cuse.db"))
		if err != nil {
			return "", err
		}
		defer st.Close()
		if err := st.UpsertTurn(in.turn); err != nil {
			return "", err
		}
		in.event.Fingerprint = store.FingerprintUsageEvent(in.event)
		windows := buildWindows([]store.Turn{in.turn}, nil)
		a := matchEvent(in.event, windows, DefaultOptions(), 999)
		return a.Confidence, nil
	}
	cases := trial.Cases[correlateCase, string]{
		"exact model match": {
			Input: correlateCase{
				turn: store.Turn{
					ConversationID: "c1", GenerationID: "g1", Model: "claude-sonnet",
					StartedMs: 1000, LastActivityMs: 2000, EndedMs: 2000,
				},
				event: store.UsageEvent{
					TimestampMs: 1500, Model: "claude-sonnet", ChargedCents: 1,
				},
			},
			Expected: store.ConfidenceExact,
		},
		"window_only single window model mismatch": {
			Input: correlateCase{
				turn: store.Turn{
					ConversationID: "c1", GenerationID: "g1", Model: "composer-2",
					StartedMs: 1000, LastActivityMs: 2000, EndedMs: 2000,
				},
				event: store.UsageEvent{
					TimestampMs: 1500, Model: "claude-4-sonnet-medium", ChargedCents: 1,
				},
			},
			Expected: store.ConfidenceWindowOnly,
		},
		"unattributed outside window": {
			Input: correlateCase{
				turn: store.Turn{
					ConversationID: "c1", GenerationID: "g1", Model: "m",
					StartedMs: 1000, LastActivityMs: 1100, EndedMs: 1100,
				},
				event: store.UsageEvent{
					TimestampMs: 50000, Model: "m", ChargedCents: 1,
				},
			},
			Expected: store.ConfidenceUnattributed,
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
	e1 := store.UsageEvent{TimestampMs: 100, Model: "a", ChargedCents: 30, Source: "api", RawJSON: "{}"}
	e2 := store.UsageEvent{TimestampMs: 200, Model: "b", ChargedCents: 70, Source: "api", RawJSON: "{}"}
	e1.Fingerprint = store.FingerprintUsageEvent(e1)
	e2.Fingerprint = store.FingerprintUsageEvent(e2)
	_, _ = st.UpsertUsageEvent(e1)
	_, _ = st.UpsertUsageEvent(e2)
	if err := st.UpsertTurn(store.Turn{
		ConversationID: "c1", GenerationID: "g1", Model: "a",
		StartedMs: 50, LastActivityMs: 150, EndedMs: 150,
	}); err != nil {
		t.Fatal(err)
	}
	if err := Run(st, DefaultOptions()); err != nil {
		t.Fatal(err)
	}
	total, byConf, err := Reconcile(st, 0, 999999)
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
}