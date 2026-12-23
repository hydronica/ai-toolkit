package install

import (
	"bytes"
	"fmt"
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
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.HasPrefix(line, "  Attribution CLI:") {
				return line, nil
			}
		}
		return "", fmt.Errorf("no CLI attribution line in:\n%s", buf.String())
	}
	cases := trial.Cases[string, string]{
		"disabled via json": {
			Input: `{
  "attribution": {
    "attributeCommitsToAgent": false,
    "attributePRsToAgent": false
  }
}`,
			Expected: "  Attribution CLI: disabled | PRs: disabled",
		},
		"missing config defaults enabled": {
			Input:    "",
			Expected: "  Attribution CLI: enabled | PRs: enabled",
		},
		"malformed json is unknown": {
			Input:    "{not json",
			Expected: "  Attribution CLI: unknown | PRs: unknown",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
