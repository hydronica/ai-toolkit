package install

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/trial"
)

func TestAttribution(t *testing.T) {
	fn := func(cfg string) (string, error) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		cursor := filepath.Join(home, ".cursor")
		if err := os.MkdirAll(cursor, 0o755); err != nil {
			return "", err
		}
		cfgPath := filepath.Join(cursor, "cli-config.json")
		if cfg != "" {
			if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
				return "", err
			}
		}
		oldCfg := os.Getenv("CURSOR_CONFIG_DIR")
		oldXDG := os.Getenv("XDG_CONFIG_HOME")
		_ = os.Setenv("CURSOR_CONFIG_DIR", cursor)
		_ = os.Setenv("XDG_CONFIG_HOME", "")
		defer func() {
			_ = os.Setenv("CURSOR_CONFIG_DIR", oldCfg)
			_ = os.Setenv("XDG_CONFIG_HOME", oldXDG)
		}()

		var buf bytes.Buffer
		if aerr := Attribution(&buf); aerr != nil {
			return "", aerr
		}
		lines := []string{}
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.HasPrefix(line, "  CLI ") {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n"), nil
	}
	cases := trial.Cases[string, string]{
		"disabled via json": {
			Input: `{
  "attribution": {
    "attributeCommitsToAgent": false,
    "attributePRsToAgent": false
  }
}`,
			Expected: "  CLI commits: disabled\n  CLI PRs: disabled",
		},
		"missing config defaults enabled": {
			Input:    "",
			Expected: "  CLI commits: enabled\n  CLI PRs: enabled",
		},
		"malformed json is unknown": {
			Input:    "{not json",
			Expected: "  CLI commits: unknown (could not read cli-config.json)\n  CLI PRs: unknown (could not read cli-config.json)",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
