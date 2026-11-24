package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/hydronica/trial"
)

// TestDefaultManifestMatchesJSON guards drift between DefaultManifest and
// rules/manifest.json (CONTRIBUTING.md relies on this check in CI).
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

func TestImportRegistry(t *testing.T) {
	fn := func(content string) ([]Project, error) {
		dir, err := os.MkdirTemp("", "toolkit-import-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, projectsRegistryName)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return nil, err
		}
		return ImportRegistry(path)
	}
	cases := trial.Cases[string, []Project]{
		"parses header and rows": {
			Input: registryHeader + "\n" +
				"/Users/jane/code/api-service|auto|link\n" +
				"/Users/jane/code/other|go|copy\n",
			Expected: []Project{
				{Path: "/Users/jane/code/api-service", Filter: "auto", Mode: "link"},
				{Path: "/Users/jane/code/other", Filter: "go", Mode: "copy"},
			},
		},
		"skips blanks comments and bad rows": {
			Input: registryHeader + "\n" +
				"\n" +
				"# note\n" +
				"|auto|link\n" +
				"/bad|auto|symlink\n" +
				"/ok|all|link\n",
			Expected: []Project{
				{Path: "/ok", Filter: "all", Mode: "link"},
			},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestWriteRegistry(t *testing.T) {
	fn := func(projects []Project) (string, error) {
		dir, err := os.MkdirTemp("", "toolkit-write-reg-*")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, projectsRegistryName)
		if err := WriteRegistry(path, projects); err != nil {
			return "", err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	cases := trial.Cases[[]Project, string]{
		"header and pipe rows": {
			Input: []Project{
				{Path: "/Users/jane/code/api-service", Filter: "auto", Mode: "link"},
				{Path: "/Users/jane/code/other", Filter: "go", Mode: "copy"},
			},
			Expected: registryHeader + "\n" +
				"/Users/jane/code/api-service|auto|link\n" +
				"/Users/jane/code/other|go|copy\n",
		},
		"empty projects writes header only": {
			Input:    nil,
			Expected: registryHeader + "\n",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestLoadState(t *testing.T) {
	type input struct {
		Manifest string
		Registry string
	}
	fn := func(in input) (State, error) {
		dir, err := os.MkdirTemp("", "toolkit-load-*")
		if err != nil {
			return State{}, err
		}
		defer os.RemoveAll(dir)
		if in.Manifest != "" {
			if err := os.WriteFile(filepath.Join(dir, installManifestName), []byte(in.Manifest), 0o644); err != nil {
				return State{}, err
			}
		}
		if in.Registry != "" {
			if err := os.WriteFile(filepath.Join(dir, projectsRegistryName), []byte(in.Registry), 0o644); err != nil {
				return State{}, err
			}
		}
		return LoadState(dir)
	}
	cases := trial.Cases[input, State]{
		"missing files yields zero state": {
			Input:    input{},
			Expected: State{},
		},
		"registry only imports projects": {
			Input: input{
				Registry: registryHeader + "\n/Users/jane/code/api-service|auto|link\n",
			},
			Expected: State{
				Projects: []Project{
					{Path: "/Users/jane/code/api-service", Filter: "auto", Mode: "link"},
				},
			},
		},
		"json with projects ignores registry": {
			Input: input{
				Manifest: `{
  "version": "1.0.0",
  "commit": "abc",
  "source": "local",
  "mode": "link",
  "installed_at": "2026-01-01T00:00:00Z",
  "projects": [
    {
      "path": "/from-json",
      "filter": "auto",
      "mode": "copy"
    }
  ]
}
`,
				Registry: registryHeader + "\n/from-registry|go|link\n",
			},
			Expected: State{
				Version:     "1.0.0",
				Commit:      "abc",
				Source:      "local",
				Mode:        "link",
				InstalledAt: "2026-01-01T00:00:00Z",
				Projects: []Project{
					{Path: "/from-json", Filter: "auto", Mode: "copy"},
				},
			},
		},
		"json without projects imports registry": {
			Input: input{
				Manifest: `{
  "version": "1.0.0",
  "commit": "abc",
  "source": "local",
  "mode": "link",
  "installed_at": "2026-01-01T00:00:00Z"
}
`,
				Registry: registryHeader + "\n/Users/jane/code/api-service|auto|link\n",
			},
			Expected: State{
				Version:     "1.0.0",
				Commit:      "abc",
				Source:      "local",
				Mode:        "link",
				InstalledAt: "2026-01-01T00:00:00Z",
				Projects: []Project{
					{Path: "/Users/jane/code/api-service", Filter: "auto", Mode: "link"},
				},
			},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestSaveState(t *testing.T) {
	type input struct {
		State    State
		Artifact string // "manifest" or "registry"
	}
	fn := func(in input) (string, error) {
		dir, err := os.MkdirTemp("", "toolkit-save-*")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)
		if err := SaveState(dir, in.State); err != nil {
			return "", err
		}
		switch in.Artifact {
		case "manifest":
			data, err := os.ReadFile(filepath.Join(dir, installManifestName))
			if err != nil {
				return "", err
			}
			return string(data), nil
		case "registry":
			data, err := os.ReadFile(filepath.Join(dir, projectsRegistryName))
			if err != nil {
				return "", err
			}
			return string(data), nil
		default:
			return "", fmt.Errorf("unknown artifact %q", in.Artifact)
		}
	}
	sample := State{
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
			{Path: "/Users/jane/code/api-service", Filter: "auto", Mode: "link"},
		},
	}
	cases := trial.Cases[input, string]{
		"round-trip two-space pretty-print": {
			Input: input{State: sample, Artifact: "manifest"},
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
      "path": "/Users/jane/code/api-service",
      "filter": "auto",
      "mode": "link"
    }
  ]
}
`,
		},
		"write-through projects.registry": {
			Input: input{State: sample, Artifact: "registry"},
			Expected: registryHeader + "\n" +
				"/Users/jane/code/api-service|auto|link\n",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
