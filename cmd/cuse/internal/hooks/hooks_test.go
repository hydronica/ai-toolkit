package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/ai-toolkit/cmd/cuse/internal/store"
	"github.com/hydronica/trial"
)

func TestRunBeforeSubmitPrompt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cuse.db")
	st, err := store.Open(path)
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

func TestInstallUninstallPreservesOtherHooks(t *testing.T) {
	fn := func(_ string) (bool, error) {
		dir := t.TempDir()
		path := filepath.Join(dir, "hooks.json")
		if err := os.WriteFile(path, []byte(`{"version":1,"hooks":{"stop":[{"command":"./other.sh"}]}}`), 0o644); err != nil {
			return false, err
		}
		cmd := filepath.Join(dir, "cuse")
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
		return strings.Contains(string(data), "./other.sh"), nil
	}
	cases := trial.Cases[string, bool]{
		"keeps other": {Input: "", Expected: true},
	}
	trial.New(fn, cases).SubTest(t)
}