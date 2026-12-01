package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hydronica/trial"
)

func TestDefaultManifestMatchesJSON(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := wd
	for {
		if _, err := os.Stat(filepath.Join(root, "rules", "manifest.json")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatalf("rules/manifest.json not found walking up from %s", wd)
		}
		root = parent
	}
	data, err := os.ReadFile(filepath.Join(root, "rules", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fromJSON Manifest
	if err := json.Unmarshal(data, &fromJSON); err != nil {
		t.Fatal(err)
	}
	if ok, diff := trial.Equal(DefaultManifest, fromJSON); !ok {
		t.Fatalf("DefaultManifest drifted from rules/manifest.json:\n%s", diff)
	}
}

func TestLoadState(t *testing.T) {
	fn := func(content string) (State, error) {
		dir, err := os.MkdirTemp("", "toolkit-load-*")
		if err != nil {
			return State{}, err
		}
		defer os.RemoveAll(dir)
		if content != "" {
			if err := os.WriteFile(filepath.Join(dir, CatalogFileName), []byte(content), 0o644); err != nil {
				return State{}, err
			}
		}
		return LoadState(dir)
	}
	cases := trial.Cases[string, State]{
		"missing file yields zero state": {
			Input:    "",
			Expected: State{},
		},
		"reads catalog.json": {
			Input: `{
  "version": "1.0.0",
  "commit": "abc",
  "source": "local",
  "mode": "link",
  "installed_at": "2026-01-01T00:00:00Z",
  "projects": [
    {
      "path": "/Users/jane/code/api-service"
    }
  ]
}
`,
			Expected: State{
				Version:     "1.0.0",
				Commit:      "abc",
				Source:      "local",
				Mode:        "link",
				InstalledAt: "2026-01-01T00:00:00Z",
				Projects: []Project{
					{Path: "/Users/jane/code/api-service"},
				},
			},
		},
		"ignores legacy project filter and mode": {
			Input: `{
  "projects": [
    {
      "path": "/Users/jane/code/api-service",
      "filter": "go",
      "mode": "copy"
    }
  ]
}
`,
			Expected: State{
				Projects: []Project{
					{Path: "/Users/jane/code/api-service"},
				},
			},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestSaveState(t *testing.T) {
	fn := func(state State) (string, error) {
		dir, err := os.MkdirTemp("", "toolkit-save-*")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)
		if err := SaveState(dir, state); err != nil {
			return "", err
		}
		data, err := os.ReadFile(filepath.Join(dir, CatalogFileName))
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	cases := trial.Cases[State, string]{
		"round-trip two-space pretty-print": {
			Input: State{
				Version:     "1.0.0",
				Commit:      "abc123",
				Source:      "local",
				Mode:        "link",
				InstalledAt: "2026-01-01T00:00:00Z",
				Binaries: map[string]string{
					"cuse":     "0.1.0",
					"db-query": "0.2.0",
				},
				Projects: []Project{
					{Path: "/Users/jane/code/api-service"},
				},
			},
			Expected: `{
  "version": "1.0.0",
  "commit": "abc123",
  "source": "local",
  "mode": "link",
  "installed_at": "2026-01-01T00:00:00Z",
  "binaries": {
    "cuse": "0.1.0",
    "db-query": "0.2.0"
  },
  "projects": [
    {
      "path": "/Users/jane/code/api-service"
    }
  ]
}
`,
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
