package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const (
	toolkitDirName  = "ai-toolkit"
	catalogFileName = "catalog.json"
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
// Go reads and writes only this file. Bash still maintains install-manifest.json
// and projects.registry; install.sh runs scripts/migrate-to-catalog.sh when
// catalog.json is missing (sources unchanged).
type State struct {
	Version     string            `json:"version"`
	Commit      string            `json:"commit"`
	Source      string            `json:"source"`
	Mode        string            `json:"mode"`
	InstalledAt string            `json:"installed_at"`
	Binaries    map[string]string `json:"binaries,omitempty"`
	Projects    []Project         `json:"projects,omitempty"`
}

// Project is one registered project entry.
type Project struct {
	Path   string `json:"path"`
	Filter string `json:"filter"`
	Mode   string `json:"mode"` // link|copy
}

// DefaultManifest is the baked-in rule-stack catalog.
// Keep in sync with rules/manifest.json and rules/manifest.sh until Phase 3.
var DefaultManifest = Manifest{
	OrgRules: []string{"agent-behavior.mdc"},
	Stacks: map[string]Stack{
		"go": {
			Detect: []string{"go.mod", "go.work"},
			Rules: []string{
				"go-standards.mdc",
				"go-testing.mdc",
				"go-project-structure.md",
			},
		},
	},
}

// DefaultToolkitDir returns ~/.cursor/ai-toolkit.
func DefaultToolkitDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.Getenv("HOME"), ".cursor", toolkitDirName)
	}
	return filepath.Join(home, ".cursor", toolkitDirName)
}

// LoadState reads catalog.json under dir. Missing file yields a zero State.
func LoadState(dir string) (State, error) {
	var state State
	data, err := os.ReadFile(filepath.Join(dir, catalogFileName))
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

// SaveState writes catalog.json (two-space indent). It never reads or writes
// install-manifest.json or projects.registry (bash / migrate-to-catalog.sh).
func SaveState(dir string, state State) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir toolkit dir: %w", err)
	}
	data, err := state.marshalIndent()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, catalogFileName), data, 0o644); err != nil {
		return fmt.Errorf("write catalog: %w", err)
	}
	return nil
}

// marshalIndent encodes the state as two-space pretty-printed JSON.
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
