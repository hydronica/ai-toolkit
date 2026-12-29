package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hydronica/trial"
)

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
		"missing file defaults auto_update enabled": {
			Input:    "",
			Expected: State{AutoUpdate: true},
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
				AutoUpdate:  true,
				Projects: []Project{
					{Path: "/Users/jane/code/api-service"},
				},
			},
		},
		"omitted auto_update defaults enabled": {
			Input: `{"commit": "abc"}`,
			Expected: State{
				Commit:     "abc",
				AutoUpdate: true,
			},
		},
		"auto update fields": {
			Input: `{
  "auto_update": false,
  "source_root": "/Users/jane/ai-toolkit",
  "last_update_check": "2026-12-01T12:00:00Z"
}
`,
			Expected: State{
				AutoUpdate:      false,
				SourceRoot:      "/Users/jane/ai-toolkit",
				LastUpdateCheck: "2026-12-01T12:00:00Z",
			},
		},
		"dashboard_port": {
			Input: `{"dashboard_port": 8766}`,
			Expected: State{
				AutoUpdate:    true,
				DashboardPort: 8766,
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
				AutoUpdate: true,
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
				Version:       "1.0.0",
				Commit:        "abc123",
				Source:        "local",
				Mode:          "link",
				InstalledAt:   "2026-01-01T00:00:00Z",
				AutoUpdate:    true,
				DashboardPort: 8765,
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
  "auto_update": true,
  "binaries": {
    "cuse": "0.1.0",
    "db-query": "0.2.0"
  },
  "dashboard_port": 8765,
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
