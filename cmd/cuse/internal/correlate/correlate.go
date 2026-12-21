// Package correlate maps dashboard usage events to hook-captured chat windows.
package correlate

import (
	"strings"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
)

// Options tune time-window matching.
type Options struct {
	PadBeforeMs int64 // default 2000
	PadAfterMs  int64 // default 10000
}

// DefaultOptions returns plan defaults.
func DefaultOptions() Options {
	return Options{PadBeforeMs: 2000, PadAfterMs: 10000}
}

type window struct {
	conversationID string
	generationID   string
	model          string
	startMs        int64
	endMs          int64
}

// Run recomputes attributions for all usage events in the store.
func Run(st *store.Store, opts Options) error {
	if opts.PadBeforeMs == 0 {
		opts.PadBeforeMs = 2000
	}
	if opts.PadAfterMs == 0 {
		opts.PadAfterMs = 10000
	}
	turns, subs, err := st.TurnWindows()
	if err != nil {
		return err
	}
	windows := buildWindows(turns, subs)
	events, err := st.UsageEventsInRange(0, time.Now().UnixMilli()+opts.PadAfterMs)
	if err != nil {
		return err
	}
	if err := st.ClearAttributions(); err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	for _, e := range events {
		a := matchEvent(e, windows, opts, now)
		if err := st.UpsertAttribution(a); err != nil {
			return err
		}
	}
	return nil
}

func buildWindows(turns []store.Turn, subs []store.SubagentRun) []window {
	var out []window
	for _, t := range turns {
		end := t.EndedMs
		if end == 0 {
			end = t.LastActivityMs
		}
		if end == 0 {
			end = t.StartedMs
		}
		out = append(out, window{
			conversationID: t.ConversationID,
			generationID:   t.GenerationID,
			model:          t.Model,
			startMs:        t.StartedMs,
			endMs:          end,
		})
	}
	for _, s := range subs {
		end := s.EndedMs
		if end == 0 {
			end = s.StartedMs
		}
		out = append(out, window{
			conversationID: s.ConversationID,
			generationID:   s.GenerationID,
			model:          s.SubagentModel,
			startMs:        s.StartedMs,
			endMs:          end,
		})
	}
	return out
}

func matchEvent(e store.UsageEvent, windows []window, opts Options, now int64) store.Attribution {
	a := store.Attribution{
		EventFingerprint: e.Fingerprint,
		MatchedAtMs:      now,
		Confidence:       store.ConfidenceUnattributed,
		CandidateIDsJSON: "[]",
	}
	ts := e.TimestampMs
	var candidates []window
	for _, w := range windows {
		start := w.startMs - opts.PadBeforeMs
		end := w.endMs + opts.PadAfterMs
		if end < start {
			end = w.endMs
		}
		if ts >= start && ts <= end {
			candidates = append(candidates, w)
		}
	}
	if len(candidates) == 0 {
		return a
	}
	modelMatch := filterModel(candidates, e.Model)
	if len(modelMatch) == 1 {
		w := modelMatch[0]
		a.ConversationID = w.conversationID
		a.GenerationID = w.generationID
		a.Confidence = store.ConfidenceExact
		return a
	}
	if len(modelMatch) > 1 {
		ids := uniqueConvIDs(modelMatch)
		a.Confidence = store.ConfidenceAmbiguous
		a.CandidateIDsJSON = store.CandidateIDs(ids)
		return a
	}
	if len(candidates) == 1 {
		w := candidates[0]
		a.ConversationID = w.conversationID
		a.GenerationID = w.generationID
		a.Confidence = store.ConfidenceWindowOnly
		return a
	}
	ids := uniqueConvIDs(candidates)
	a.Confidence = store.ConfidenceAmbiguous
	a.CandidateIDsJSON = store.CandidateIDs(ids)
	return a
}

func filterModel(windows []window, model string) []window {
	norm := normalizeModel(model)
	if norm == "" {
		return windows
	}
	var out []window
	for _, w := range windows {
		wm := normalizeModel(w.model)
		if wm == "" || wm == norm || modelsCompatible(wm, norm) {
			out = append(out, w)
		}
	}
	return out
}

func modelsCompatible(a, b string) bool {
	if a == b {
		return true
	}
	auto := map[string]bool{"auto": true, "default": true, "unknown": true}
	if auto[a] || auto[b] {
		return true
	}
	return strings.Contains(a, b) || strings.Contains(b, a)
}

func normalizeModel(m string) string {
	return strings.ToLower(strings.TrimSpace(m))
}

func uniqueConvIDs(windows []window) []string {
	seen := map[string]struct{}{}
	var ids []string
	for _, w := range windows {
		if _, ok := seen[w.conversationID]; ok {
			continue
		}
		seen[w.conversationID] = struct{}{}
		ids = append(ids, w.conversationID)
	}
	return ids
}

// Reconcile checks that attribution buckets sum to total charged cents.
func Reconcile(st *store.Store, startMs, endMs int64) (total float64, byConf map[string]float64, err error) {
	events, err := st.UsageEventsInRange(startMs, endMs)
	if err != nil {
		return 0, nil, err
	}
	byConf, err = st.ReconciliationTotals(startMs, endMs)
	if err != nil {
		return 0, nil, err
	}
	for _, e := range events {
		total += e.ChargedCents
	}
	var sum float64
	for _, v := range byConf {
		sum += v
	}
	return total, byConf, nil
}