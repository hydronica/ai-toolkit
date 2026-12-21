// Package report formats usage and chat breakdowns for the terminal and JSON.
package report

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
)

// FormatModels renders per-model rollup.
func FormatModels(rows []store.ModelRollupRow, jsonOut bool) string {
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].ChargedCents > rows[j].ChargedCents
	})
	if jsonOut {
		b, _ := json.MarshalIndent(rows, "", "  ")
		return string(b) + "\n"
	}
	var total float64
	for _, r := range rows {
		total += r.ChargedCents
	}
	var b strings.Builder
	fmt.Fprintln(&b, "Model usage")
	fmt.Fprintln(&b, "-----------")
	for _, r := range rows {
		pct := 0.0
		if total > 0 {
			pct = (r.ChargedCents / total) * 100
		}
		fmt.Fprintf(&b, "  %-28s %8s  %5.1f%%  events %d\n",
			r.Model, formatDollars(r.ChargedCents), pct, r.EventCount)
	}
	fmt.Fprintf(&b, "\nTotal charged: %s\n", formatDollars(total))
	return b.String()
}

// FormatChats renders chat summaries plus reconciliation footnote.
func FormatChats(chats []store.ConversationSummary, recon map[string]float64, jsonOut bool) string {
	if jsonOut {
		payload := struct {
			Chats           []store.ConversationSummary `json:"chats"`
			Reconciliation  map[string]float64          `json:"reconciliation"`
		}{Chats: chats, Reconciliation: recon}
		b, _ := json.MarshalIndent(payload, "", "  ")
		return string(b) + "\n"
	}
	var b strings.Builder
	fmt.Fprintln(&b, "Chats")
	fmt.Fprintln(&b, "-----")
	for _, c := range chats {
		short := shortID(c.ConversationID)
		title := c.Title
		if title == "" {
			title = "—"
		}
		fmt.Fprintf(&b, "  %s  %s\n", short, title)
		fmt.Fprintf(&b, "      workspace %s  turns %d  models %d  cost %s\n",
			baseName(c.WorkspaceRoot), c.TurnCount, c.ModelCount, formatDollars(c.ChargedCents))
	}
	if len(recon) > 0 {
		fmt.Fprintln(&b, "\nReconciliation (charged cents by confidence):")
		for _, k := range []string{store.ConfidenceExact, store.ConfidenceWindowOnly, store.ConfidenceAmbiguous, store.ConfidenceUnattributed} {
			fmt.Fprintf(&b, "  %-14s %s\n", k+":", formatDollars(recon[k]))
		}
	}
	return b.String()
}

// ChatDetail is JSON/terminal detail for one conversation.
type ChatDetail struct {
	Conversation store.Conversation `json:"conversation"`
	Turns        []store.Turn       `json:"turns"`
	Models       []store.ModelRollupRow `json:"models"`
}

// FormatChat renders one conversation drill-down.
func FormatChat(d ChatDetail, jsonOut bool) string {
	if jsonOut {
		b, _ := json.MarshalIndent(d, "", "  ")
		return string(b) + "\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Chat %s\n", shortID(d.Conversation.ConversationID))
	fmt.Fprintf(&b, "  workspace: %s\n", d.Conversation.WorkspaceRoot)
	if d.Conversation.Title != "" {
		fmt.Fprintf(&b, "  title:     %s\n", d.Conversation.Title)
	}
	fmt.Fprintln(&b, "\nTurns:")
	for _, t := range d.Turns {
		fmt.Fprintf(&b, "  %s  model %s  %s → %s\n",
			t.GenerationID, t.Model,
			formatMs(t.StartedMs), formatMs(t.EndedMs))
	}
	fmt.Fprintln(&b, "\nModels:")
	b.WriteString(FormatModels(d.Models, false))
	return b.String()
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func baseName(p string) string {
	p = strings.TrimSuffix(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func formatMs(ms int64) string {
	if ms == 0 {
		return "—"
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04")
}

func formatDollars(cents float64) string {
	return fmt.Sprintf("$%.2f", cents/100)
}