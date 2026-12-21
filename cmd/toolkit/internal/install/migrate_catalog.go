package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
)

// EnsureCatalogJSON creates catalog.json from legacy bash files when needed.
// Migration runs before any new installation assets are downloaded, so it
// must live in the binary: no repo checkout, helper script, or jq. Legacy
// files are left unchanged. Registry rows are pipe-delimited
// path|filter|mode; blank, comment, malformed, and bad-mode rows are skipped.
func EnsureCatalogJSON(toolkitDir string) error {
	catalogPath := filepath.Join(toolkitDir, catalog.CatalogFileName)
	if fileExists(catalogPath) {
		return nil
	}
	manifestPath := filepath.Join(toolkitDir, "install-manifest.json")
	registryPath := filepath.Join(toolkitDir, "projects.registry")
	hasManifest := fileExists(manifestPath)
	hasRegistry := fileExists(registryPath)
	if !hasManifest && !hasRegistry {
		return nil
	}

	state := catalog.State{AutoUpdate: true}
	if hasManifest {
		data, err := os.ReadFile(manifestPath)
		if err != nil {
			return fmt.Errorf("read install-manifest.json: %w", err)
		}
		if trimmed := strings.TrimSpace(string(data)); trimmed == "" || trimmed[0] != '{' {
			return fmt.Errorf("install-manifest.json root must be an object")
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil {
			return fmt.Errorf("parse install-manifest.json: %w", err)
		}
		if err := json.Unmarshal(data, &state); err != nil {
			return fmt.Errorf("parse install-manifest.json: %w", err)
		}
		if _, ok := raw["auto_update"]; !ok {
			state.AutoUpdate = true
		}
	}
	if hasRegistry {
		projects, err := parseLegacyRegistry(registryPath)
		if err != nil {
			return err
		}
		state.Projects = projects
	}
	return catalog.SaveState(toolkitDir, state)
}

func parseLegacyRegistry(path string) ([]catalog.Project, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read projects.registry: %w", err)
	}
	var projects []catalog.Project
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Split(line, "|")
		if len(fields) != 3 {
			continue
		}
		path, filter, mode := fields[0], fields[1], fields[2]
		if path == "" || filter == "" || mode == "" {
			continue
		}
		if mode != "link" && mode != "copy" {
			continue
		}
		projects = append(projects, catalog.Project{Path: path})
	}
	return projects, nil
}
