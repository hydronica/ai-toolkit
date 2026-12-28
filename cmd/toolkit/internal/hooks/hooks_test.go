package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/trial"
)

func TestRunBeforeSubmitPrompt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cuse.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := &Handler{Store: st}
	in := `{"hook_event_name":"beforeSubmitPrompt","conversation_id":"c1","generation_id":"g1","model":"m","prompt":"hello world","workspace_roots":["/w"]}`
	out, err := h.Run([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal(out, &resp); err != nil || resp["continue"] != true {
		t.Fatalf("out=%s", out)
	}
	n, err := st.TurnCount("c1")
	if err != nil || n != 1 {
		t.Fatalf("turns %d err=%v", n, err)
	}
}

func TestRunInvalidJSONFailOpen(t *testing.T) {
	h := &Handler{}
	out, err := h.Run([]byte(`{`))
	if err != nil || string(out) != `{}` {
		t.Fatalf("out=%s err=%v", out, err)
	}
}

func TestRunStopReturnsEmptyJSON(t *testing.T) {
	h := &Handler{}
	out, err := h.Run([]byte(`{"hook_event_name":"stop","conversation_id":"c1"}`))
	if err != nil || string(out) != `{}` {
		t.Fatalf("out=%s err=%v", out, err)
	}
	if err := json.Unmarshal(out, &map[string]any{}); err != nil {
		t.Fatalf("stdout not JSON: %v", err)
	}
}

func TestInstallHooksCommand(t *testing.T) {
	fn := func(existing string) (string, error) {
		dir := t.TempDir()
		path := filepath.Join(dir, "hooks.json")
		if existing != "" {
			if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
				return "", err
			}
		}
		cmd := filepath.Join(dir, "toolkit")
		if err := InstallHooks(path, cmd); err != nil {
			return "", err
		}
		cfg, err := loadHooksConfig(path)
		if err != nil {
			return "", err
		}
		if len(cfg.Hooks["stop"]) == 0 {
			return "", fmt.Errorf("missing stop hook")
		}
		got := cfg.Hooks["stop"][0].Command
		want := cmd + " hook"
		if got != want {
			return got, nil
		}
		return "exe hook", nil
	}
	cases := trial.Cases[string, string]{
		"writes {exe} hook not {exe} toolkit hook": {
			Input:    "",
			Expected: "exe hook",
		},
		"replaces cuse cuse hook": {
			Input:    `{"version":1,"hooks":{"stop":[{"command":"/x/cuse cuse hook"}]}}`,
			Expected: "exe hook",
		},
		"replaces cuse hook": {
			Input:    `{"version":1,"hooks":{"stop":[{"command":"/x/cuse hook"}]}}`,
			Expected: "exe hook",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestInstallUninstallPreservesOtherHooks(t *testing.T) {
	fn := func(_ string) (bool, error) {
		dir := t.TempDir()
		path := filepath.Join(dir, "hooks.json")
		if err := os.WriteFile(path, []byte(`{"version":1,"hooks":{"stop":[{"command":"./other.sh"}]}}`), 0o644); err != nil {
			return false, err
		}
		cmd := filepath.Join(dir, "toolkit")
		if err := InstallHooks(path, cmd); err != nil {
			return false, err
		}
		installed, err := HooksStatus(path)
		if err != nil || !installed {
			return false, fmt.Errorf("status installed=%v err=%v", installed, err)
		}
		if err := UninstallHooks(path); err != nil {
			return false, err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if strings.Contains(string(data), "toolkit hook") || strings.Contains(string(data), "cuse hook") {
			return false, fmt.Errorf("managed hook left behind: %s", data)
		}
		return strings.Contains(string(data), "./other.sh"), nil
	}
	cases := trial.Cases[string, bool]{
		"keeps other": {Input: "", Expected: true},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestUninstallRemovesLegacyCuse(t *testing.T) {
	fn := func(_ string) (bool, error) {
		dir := t.TempDir()
		path := filepath.Join(dir, "hooks.json")
		cfg := `{"version":1,"hooks":{"stop":[{"command":"/x/cuse cuse hook"},{"command":"./other.sh"}]}}`
		if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
			return false, err
		}
		if err := UninstallHooks(path); err != nil {
			return false, err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if strings.Contains(string(data), "cuse hook") {
			return false, fmt.Errorf("legacy cuse left: %s", data)
		}
		return strings.Contains(string(data), "./other.sh"), nil
	}
	cases := trial.Cases[string, bool]{
		"strips cuse keeps other": {Input: "", Expected: true},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestHooksStatusIgnoresLegacyCuse(t *testing.T) {
	fn := func(cfg string) (bool, error) {
		dir := t.TempDir()
		path := filepath.Join(dir, "hooks.json")
		if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
			return false, err
		}
		return HooksStatus(path)
	}
	cases := trial.Cases[string, bool]{
		"legacy cuse cuse hook is not installed": {
			Input: `{
  "version": 1,
  "hooks": {
    "sessionStart": [{"command": "/x/cuse cuse hook"}],
    "beforeSubmitPrompt": [{"command": "/x/cuse cuse hook"}],
    "afterAgentResponse": [{"command": "/x/cuse cuse hook"}],
    "stop": [{"command": "/x/cuse cuse hook"}],
    "sessionEnd": [{"command": "/x/cuse cuse hook"}],
    "subagentStart": [{"command": "/x/cuse cuse hook"}],
    "subagentStop": [{"command": "/x/cuse cuse hook"}]
  }
}`,
			Expected: false,
		},
		"toolkit hook is installed": {
			Input: `{
  "version": 1,
  "hooks": {
    "sessionStart": [{"command": "/x/toolkit hook"}],
    "beforeSubmitPrompt": [{"command": "/x/toolkit hook"}],
    "afterAgentResponse": [{"command": "/x/toolkit hook"}],
    "stop": [{"command": "/x/toolkit hook"}],
    "sessionEnd": [{"command": "/x/toolkit hook"}],
    "subagentStart": [{"command": "/x/toolkit hook"}],
    "subagentStop": [{"command": "/x/toolkit hook"}]
  }
}`,
			Expected: true,
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
