package install

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// --- Attribution ---

// CheckAttribution prints CLI/IDE attribution status (encoding/json, no jq).
func CheckAttribution(opts Options) error {
	fmt.Fprintln(opts.out(), "Cursor attribution:")
	cliConfig := cursorCLIConfigPath(opts)
	commits := readCLIAttributionFlag(cliConfig, "attributeCommitsToAgent")
	prs := readCLIAttributionFlag(cliConfig, "attributePRsToAgent")
	cliAttributionLine(opts.out(), "CLI commits", commits)
	cliAttributionLine(opts.out(), "CLI PRs", prs)
	if commits == "true" || prs == "true" {
		fmt.Fprintf(opts.out(), "    Disable in %s:\n", cliConfig)
		fmt.Fprintln(opts.out(), "      attribution.attributeCommitsToAgent: false")
		fmt.Fprintln(opts.out(), "      attribution.attributePRsToAgent: false")
	}

	if !commandExists("sqlite3") {
		fmt.Fprintln(opts.out(), "  IDE commits: skipped (sqlite3 not installed)")
		fmt.Fprintln(opts.out(), "  IDE PRs:     skipped (sqlite3 not installed)")
		return nil
	}
	vscdb, ok := cursorIDEVSCDBPath(opts)
	if !ok || !fileExists(vscdb) {
		fmt.Fprintln(opts.out(), "  IDE commits: unknown (Cursor state database not found)")
		fmt.Fprintln(opts.out(), "  IDE PRs:     unknown (Cursor state database not found)")
		fmt.Fprintln(opts.out(), "    Check Cursor Settings → Git & PRs → Attribution after opening Cursor")
		return nil
	}
	ideCommits := readIDEAttributionFlag(vscdb, "cursor/attributeCommitsToAgent")
	idePRs := readIDEAttributionFlag(vscdb, "cursor/attributePRsToAgent")
	fmt.Fprintf(opts.out(), "  IDE commits: %s\n", attributionStatusLabel(ideCommits))
	fmt.Fprintf(opts.out(), "  IDE PRs:     %s\n", attributionStatusLabel(idePRs))
	if ideCommits == "true" || idePRs == "true" {
		fmt.Fprintln(opts.out(), "    Disable in Cursor Settings → Git & PRs → Attribution")
	}
	return nil
}

func cursorCLIConfigPath(opts Options) string {
	if d := os.Getenv("CURSOR_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "cli-config.json")
	}
	if runtime.GOOS == "linux" {
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			return filepath.Join(xdg, "cursor", "cli-config.json")
		}
	}
	return filepath.Join(opts.home(), ".cursor", "cli-config.json")
}

func cursorIDEVSCDBPath(opts Options) (string, bool) {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(opts.home(), "Library", "Application Support", "Cursor", "User", "globalStorage", "state.vscdb"), true
	case "linux":
		return filepath.Join(opts.home(), ".config", "Cursor", "User", "globalStorage", "state.vscdb"), true
	case "windows":
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "Cursor", "User", "globalStorage", "state.vscdb"), true
		}
		return "", false
	default:
		return "", false
	}
}

func readCLIAttributionFlag(config, key string) string {
	data, err := os.ReadFile(config)
	if err != nil {
		if os.IsNotExist(err) {
			return "true"
		}
		return "unknown"
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return "unknown"
	}
	raw, ok := root["attribution"]
	if !ok || string(raw) == "null" {
		return "true"
	}
	var attr map[string]any
	if err := json.Unmarshal(raw, &attr); err != nil {
		return "unknown"
	}
	v, ok := attr[key]
	if !ok {
		return "true"
	}
	switch t := v.(type) {
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return "true"
	}
}

func readIDEAttributionFlag(vscdb, storageKey string) string {
	out, err := exec.Command("sqlite3", vscdb, "SELECT value FROM ItemTable WHERE key = '"+storageKey+"' LIMIT 1;").Output()
	if err != nil {
		return "true"
	}
	switch strings.TrimSpace(string(out)) {
	case "true", "1":
		return "true"
	case "false", "0":
		return "false"
	default:
		return "true"
	}
}

func attributionStatusLabel(v string) string {
	switch v {
	case "true":
		return "enabled"
	case "false":
		return "disabled"
	default:
		return "unknown"
	}
}

func cliAttributionLine(w io.Writer, label, value string) {
	switch value {
	case "true":
		fmt.Fprintf(w, "  %s: enabled\n", label)
	case "false":
		fmt.Fprintf(w, "  %s: disabled\n", label)
	default:
		fmt.Fprintf(w, "  %s: unknown (could not read cli-config.json)\n", label)
	}
}

func checkGH(opts Options) {
	if !commandExists("gh") {
		fmt.Fprintln(opts.out(), "GitHub CLI (gh) is not installed. pr_sum.sh, release_sum.sh, and branch_sum.sh require it.")
		fmt.Fprintln(opts.out(), "  Install: https://cli.github.com/")
		fmt.Fprintln(opts.out(), "  Then run: gh auth login")
		return
	}
	if exec.Command("gh", "auth", "status").Run() != nil {
		fmt.Fprintln(opts.out(), "GitHub CLI is installed but not authenticated.")
		fmt.Fprintln(opts.out(), "  Run: gh auth login")
		fmt.Fprintln(opts.out(), "  Required for pr_sum.sh, release_sum.sh, and branch_sum.sh.")
	}
}
