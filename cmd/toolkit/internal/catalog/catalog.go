// Package catalog holds toolkit install snapshot and rule-stack manifest types.
package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const (
	ToolkitDirName  = "ai-toolkit"
	CatalogFileName = "catalog.json"
)

// Manifest is the rule-stack catalog (org rules + language stacks).
type Manifest struct {
	OrgRules []string         `json:"org_rules"`
	Stacks   map[string]Stack `json:"stacks"`
}

// Stack is one language/toolchain entry in the catalog.
type Stack struct {
	Detect []string `json:"detect"`
	Rules  []string `json:"rules"`
}

// State is the single user JSON file: install snapshot plus registered projects.
// Path: ~/.cursor/ai-toolkit/catalog.json
type State struct {
	Version     string            `json:"version"`
	Commit      string            `json:"commit"`
	Source      string            `json:"source"`
	Mode        string            `json:"mode"`
	InstalledAt string            `json:"installed_at"`
	Binaries    map[string]string `json:"binaries,omitempty"`
	Projects    []Project         `json:"projects,omitempty"`
}

// Project is one registered project entry. Rule selection is automatic and
// link vs copy comes from State.Mode.
type Project struct {
	Path string `json:"path"`
}

// DefaultManifest is the baked-in rule-stack catalog.
// Keep in sync with rules/manifest.json and rules/manifest.sh.
var DefaultManifest = Manifest{
	OrgRules: []string{
		"agent-behavior.mdc",
		"docs.mdc",
		"drawio.mdc",
	},
	Stacks: map[string]Stack{
		"go": {
			Detect: []string{"go.mod", "go.work"},
			Rules: []string{
				"go-standards.mdc",
				"go-testing.mdc",
				"go-project-structure.md",
			},
		},
		"bruno": {
			Detect: []string{"bruno", "bruno.json", "collection.bru"},
			Rules:  []string{"bruno.mdc"},
		},
	},
}

// DefaultToolkitDir returns ~/.cursor/ai-toolkit.
func DefaultToolkitDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.Getenv("HOME"), ".cursor", ToolkitDirName)
	}
	return filepath.Join(home, ".cursor", ToolkitDirName)
}

// LoadState reads catalog.json under dir. Missing file yields a zero State.
func LoadState(dir string) (State, error) {
	var state State
	data, err := os.ReadFile(filepath.Join(dir, CatalogFileName))
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &state); err != nil {
			return State{}, fmt.Errorf("parse catalog: %w", err)
		}
		return state, nil
	case os.IsNotExist(err):
		return State{}, nil
	default:
		return State{}, fmt.Errorf("read catalog: %w", err)
	}
}

// SaveState writes catalog.json (two-space indent).
func SaveState(dir string, state State) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir toolkit dir: %w", err)
	}
	data, err := state.marshalIndent()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, CatalogFileName), data, 0o644); err != nil {
		return fmt.Errorf("write catalog: %w", err)
	}
	return nil
}

func (s State) marshalIndent() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, fmt.Errorf("encode catalog: %w", err)
	}
	return buf.Bytes(), nil
}

// RegisterProject records the project path once.
func (s *State) RegisterProject(path string) {
	if !slices.ContainsFunc(s.Projects, func(p Project) bool { return p.Path == path }) {
		s.Projects = append(s.Projects, Project{Path: path})
	}
}

// UnregisterProject removes the project and reports whether it was registered.
func (s *State) UnregisterProject(path string) bool {
	n := len(s.Projects)
	s.Projects = slices.DeleteFunc(s.Projects, func(p Project) bool { return p.Path == path })
	return len(s.Projects) < n
}
