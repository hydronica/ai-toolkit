package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hydronica/trial"
)

func TestRunUninstall(t *testing.T) {
	// Regression: `toolkit uninstall help` used to ignore the positional arg,
	// uninstall everything, and exit 0. Extra args must be rejected first.
	fn := func(args []string) (string, error) {
		home := t.TempDir()
		old := os.Getenv("HOME")
		_ = os.Setenv("HOME", home)
		defer func() { _ = os.Setenv("HOME", old) }()
		if err := runUninstall(args); err != nil {
			return "", err
		}
		if _, err := os.Stat(filepath.Join(home, ".cursor", "ai-toolkit")); err == nil {
			return "leftover", nil
		}
		return "uninstalled", nil
	}
	cases := trial.Cases[[]string, string]{
		"positional arg rejected": {
			Input:       []string{"help"},
			ExpectedErr: errors.New("unexpected arguments: [help]"),
		},
		"no args uninstalls": {
			Input:    []string{},
			Expected: "uninstalled",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
