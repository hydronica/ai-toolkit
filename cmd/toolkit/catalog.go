package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	toolkitDirName       = "ai-toolkit"
	installManifestName  = "install-manifest.json"
	projectsRegistryName = "projects.registry"
	registryHeader       = `# ai-toolkit project registry — managed by install-rules.sh; do not edit by hand unless you know the format
# columns: absolute_path|filter|mode`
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
// Path: ~/.cursor/ai-toolkit/install-manifest.json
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

// LoadState reads install-manifest.json under dir.
// If Projects is empty and projects.registry exists, registry rows are imported
// into the returned State (persist on the next SaveState).
func LoadState(dir string) (State, error) {
	var state State
	data, err := os.ReadFile(filepath.Join(dir, installManifestName))
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &state); err != nil {
			return State{}, fmt.Errorf("parse install-manifest: %w", err)
		}
	case !os.IsNotExist(err):
		return State{}, fmt.Errorf("read install-manifest: %w", err)
	}

	if len(state.Projects) > 0 {
		return state, nil
	}

	registryPath := filepath.Join(dir, projectsRegistryName)
	if _, err := os.Stat(registryPath); err != nil {
		if os.IsNotExist(err) {
			return state, nil
		}
		return State{}, fmt.Errorf("stat projects.registry: %w", err)
	}
	projects, err := ImportRegistry(registryPath)
	if err != nil {
		return State{}, err
	}
	state.Projects = projects
	return state, nil
}

// SaveState writes install-manifest.json (two-space indent) and write-through
// projects.registry for bash dual-run.
func SaveState(dir string, state State) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir toolkit dir: %w", err)
	}
	data, err := state.marshalIndent()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, installManifestName), data, 0o644); err != nil {
		return fmt.Errorf("write install-manifest: %w", err)
	}
	return WriteRegistry(filepath.Join(dir, projectsRegistryName), state.Projects)
}

// ImportRegistry parses a pipe-delimited projects.registry file.
// Blank lines and # comments are skipped; malformed rows and invalid modes are skipped.
func ImportRegistry(path string) ([]Project, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read projects.registry: %w", err)
	}
	return parseRegistry(string(data)), nil
}

// WriteRegistry writes projects in the bash registry format (header + pipe rows).
func WriteRegistry(path string, projects []Project) error {
	var b strings.Builder
	b.WriteString(registryHeader)
	b.WriteByte('\n')
	for _, p := range projects {
		fmt.Fprintf(&b, "%s|%s|%s\n", p.Path, p.Filter, p.Mode)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir registry dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write projects.registry: %w", err)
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
		return nil, fmt.Errorf("encode install-manifest: %w", err)
	}
	return buf.Bytes(), nil
}

func parseRegistry(data string) []Project {
	var projects []Project
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "|", 3)
		if len(parts) != 3 {
			continue
		}
		path, filter, mode := parts[0], parts[1], parts[2]
		if path == "" || filter == "" || mode == "" {
			continue
		}
		if mode != "link" && mode != "copy" {
			continue
		}
		projects = append(projects, Project{Path: path, Filter: filter, Mode: mode})
	}
	return projects
}
