package report

import (
	"strings"
	"testing"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
)

func TestFormatModelsGolden(t *testing.T) {
	rows := []store.ModelRollupRow{
		{Model: "composer-2", EventCount: 2, ChargedCents: 150},
		{Model: "claude-sonnet", EventCount: 1, ChargedCents: 50},
	}
	out := FormatModels(rows, false)
	for _, want := range []string{"Model usage", "composer-2", "75.0%", "Total charged: $2.00"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestFormatModelsJSON(t *testing.T) {
	s := FormatModels([]store.ModelRollupRow{{Model: "m", ChargedCents: 1}}, true)
	if !strings.Contains(s, `"charged_cents"`) {
		t.Fatalf("%s", s)
	}
}