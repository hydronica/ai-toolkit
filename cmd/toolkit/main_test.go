package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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

func TestRunDashboardRejectsArgs(t *testing.T) {
	fn := func(args []string) (string, error) {
		err := runDashboard(args)
		if err != nil {
			return "", err
		}
		return "ok", nil
	}
	cases := trial.Cases[[]string, string]{
		"positional arg rejected": {
			Input:       []string{"extra"},
			ExpectedErr: errors.New("unexpected arguments: [extra]"),
		},
		"flag rejected": {
			Input:       []string{"-db", "/tmp/x.db"},
			ExpectedErr: errors.New("flag provided but not defined: -db"),
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestRunHookStdin(t *testing.T) {
	t.Setenv("CUSE_DB", filepath.Join(t.TempDir(), "cuse.db"))
	fn := func(in string) (string, error) {
		return string(runHookStdin(strings.NewReader(in))), nil
	}
	cases := trial.Cases[string, string]{
		"invalid JSON fail-open": {
			Input:    `{`,
			Expected: `{}`,
		},
		"stop": {
			Input:    `{"hook_event_name":"stop"}`,
			Expected: `{}`,
		},
		"beforeSubmitPrompt": {
			Input:    `{"hook_event_name":"beforeSubmitPrompt"}`,
			Expected: `{"continue":true}`,
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
