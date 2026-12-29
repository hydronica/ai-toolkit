// Package correlate maps dashboard usage events to hook-captured chats.
package correlate

import (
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

type chatWindow struct {
	conversationID string
	startMs        int64
	endMs          int64
}

// Run recomputes attributions for all usage events in the store.
// Events are matched to chats (conversation lifetimes), not individual turns.
// Events that do not fall in exactly one chat window stay unattributed.
func Run(st *store.Store, opts Options) error {
	if opts.PadBeforeMs == 0 {
		opts.PadBeforeMs = 2000
	}
	if opts.PadAfterMs == 0 {
		opts.PadAfterMs = 10000
	}
	convs, err := st.Conversations()
	if err != nil {
		return err
	}
	turns, subs, err := st.TurnWindows()
	if err != nil {
		return err
	}
	windows := buildChatWindows(convs, turns, subs, opts)
	events, err := st.UsageEventsInRange(0, time.Now().UnixMilli()+opts.PadAfterMs)
	if err != nil {
		return err
	}
	if err := st.ClearAttributions(); err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	for _, e := range events {
		a := matchEvent(e, windows, now)
		if err := st.UpsertAttribution(a); err != nil {
			return err
		}
	}
	return nil
}

func buildChatWindows(convs []store.Conversation, turns []store.Turn, subs []store.SubagentRun, opts Options) []chatWindow {
	var out []chatWindow
	for _, c := range convs {
		start, end := chatBounds(c, turns, subs)
		if start == 0 && end == 0 {
			continue
		}
		if start == 0 {
			start = end
		}
		if end == 0 {
			end = start
		}
		start -= opts.PadBeforeMs
		end += opts.PadAfterMs
		out = append(out, chatWindow{
			conversationID: c.ConversationID,
			startMs:        start,
			endMs:          end,
		})
	}
	return out
}

func chatBounds(c store.Conversation, turns []store.Turn, subs []store.SubagentRun) (start, end int64) {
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
	for _, s := range subs {
		if s.ConversationID != c.ConversationID {
			continue
		}
		consider(s.StartedMs)
		consider(s.EndedMs)
	}
	return start, end
}

func matchEvent(e store.UsageEvent, windows []chatWindow, now int64) store.Attribution {
	a := store.Attribution{
		EventFingerprint: e.Fingerprint,
		MatchedAtMs:      now,
		Confidence:       store.ConfidenceUnattributed,
		CandidateIDsJSON: "[]",
	}
	var hits []chatWindow
	for _, w := range windows {
		if e.TimestampMs >= w.startMs && e.TimestampMs <= w.endMs {
			hits = append(hits, w)
		}
	}
	if len(hits) == 0 {
		return a
	}
	if len(hits) == 1 {
		a.ConversationID = hits[0].conversationID
		a.Confidence = store.ConfidenceExact
		return a
	}
	a.Confidence = store.ConfidenceAmbiguous
	a.CandidateIDsJSON = store.CandidateIDs(uniqueConvIDs(hits))
	return a
}

func uniqueConvIDs(windows []chatWindow) []string {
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
	return total, byConf, nil
}
