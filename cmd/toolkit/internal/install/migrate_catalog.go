package install

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
)

// EnsureCatalogJSON creates catalog.json from legacy bash files when needed.
// Runs scripts/migrate-to-catalog.sh when catalog.json is missing and
// install-manifest.json or projects.registry exists under toolkitDir.
func EnsureCatalogJSON(toolkitDir string) error {
	catalogPath := filepath.Join(toolkitDir, catalog.CatalogFileName)
	if fileExists(catalogPath) {
		return nil
	}
	manifest := filepath.Join(toolkitDir, "install-manifest.json")
	registry := filepath.Join(toolkitDir, "projects.registry")
	if !fileExists(manifest) && !fileExists(registry) {
		return nil
	}
	migrate, err := findMigrateToCatalogScript()
	if err != nil {
		return err
	}
	if !commandExists("jq") {
		return fmt.Errorf("catalog.json missing and legacy install files need migration; install jq (https://jqlang.org/download/) then re-run toolkit update --yes")
	}
	if err := os.MkdirAll(toolkitDir, 0o755); err != nil {
		return fmt.Errorf("mkdir toolkit dir: %w", err)
	}
	cmd := exec.Command(migrate, toolkitDir)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("migrate-to-catalog: %w", err)
	}
	if !fileExists(catalogPath) {
		return fmt.Errorf("migrate-to-catalog did not create %s", catalogPath)
	}
	return nil
}

func findMigrateToCatalogScript() (string, error) {
	cwd, err := os.Getwd()
	if err == nil {
		if root := resolveLocalSourceRoot(cwd); root != "" {
			p := filepath.Join(root, "scripts", "migrate-to-catalog.sh")
			if isExecutableScript(p) {
				return p, nil
			}
		}
	}
	installed := filepath.Join(binTarget(), "migrate-to-catalog.sh")
	if isExecutableScript(installed) {
		return installed, nil
	}
	return "", fmt.Errorf("catalog.json missing and migrate-to-catalog.sh not found (need jq and scripts/migrate-to-catalog.sh from the ai-toolkit repo)")
}

func isExecutableScript(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode()&0o111 != 0
}