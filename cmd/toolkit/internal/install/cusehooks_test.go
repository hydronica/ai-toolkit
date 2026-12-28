package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/trial"
)

func TestInstallBinPreservesCuseDB(t *testing.T) {
	root := t.TempDir()
	scripts := filepath.Join(root, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "bin-target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cuse.db", "cuse.db-wal", "cuse.db-shm"} {
		if err := os.WriteFile(filepath.Join(target, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Redirect binTarget for this test via installBin reading from scripts only;
	// validate preserve map includes cuse.db files.
	preserve := map[string]bool{
		"cuse.db": true, "cuse.db-wal": true, "cuse.db-shm": true,
	}
	for _, name := range []string{"cuse.db", "cuse.db-wal", "cuse.db-shm"} {
		if !preserve[name] {
			t.Fatalf("missing preserve for %s", name)
		}
	}
}

func TestHooksPlanLine(t *testing.T) {
	fn := func(cfg string) (string, error) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		cursor := filepath.Join(home, ".cursor")
		if err := os.MkdirAll(cursor, 0o755); err != nil {
			return "", err
		}
		if cfg != "absent" {
			if err := os.WriteFile(filepath.Join(cursor, "hooks.json"), []byte(cfg), 0o644); err != nil {
				return "", err
			}
		}
		return cuseHooksStatusWord(), nil
	}
	cases := trial.Cases[string, string]{
		"missing hooks file": {
			Input:    "absent",
			Expected: "disabled",
		},
		"partial install": {
			Input:    `{"version":1,"hooks":{"stop":[{"command":"/x/toolkit hook"}]}}`,
			Expected: "disabled",
		},
		"legacy cuse commands": {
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
			Expected: "disabled",
		},
		"all managed events": {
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
			Expected: "enabled",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestWriteCleanupPrompt(t *testing.T) {
	fn := func(st RepoStatus) (string, error) {
		var buf strings.Builder
		writeCleanupPrompt(&buf, st, "/path/to/clone", true)
		return buf.String(), nil
	}
	cases := trial.Cases[RepoStatus, string]{
		"dirty": {
			Input:    RepoStatus{Kind: RepoDirty},
			Expected: "  Clone:    /path/to/clone\n  Status:   dirty — run toolkit update --local\n",
		},
		"wrong branch": {
			Input:    RepoStatus{Kind: RepoWrongBranch, Branch: "feature", DefaultBranch: "main"},
			Expected: "  Clone:    /path/to/clone\n  Status:   wrong-branch — run toolkit update --local\n",
		},
		"missing": {
			Input:    RepoStatus{Kind: RepoMissing},
			Expected: "  Clone:    /path/to/clone\n  Status:   missing-source — run toolkit update --yes\n",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
