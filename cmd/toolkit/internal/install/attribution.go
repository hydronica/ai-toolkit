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

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/gitreport"
)

// --- Attribution ---

// attrStatus is enabled / disabled / unknown (read or parse failure).
type attrStatus int

const (
	attrUnknown attrStatus = iota
	attrEnabled
	attrDisabled
)

func (s attrStatus) on() bool { return s == attrEnabled }

func (s attrStatus) String() string {
	switch s {
	case attrEnabled:
		return "enabled"
	case attrDisabled:
		return "disabled"
	default:
		return "unknown"
	}
}

func boolPtrStatus(v *bool) attrStatus {
	if v == nil {
		return attrEnabled // Cursor default when the key is absent
	}
	if *v {
		return attrEnabled
	}
	return attrDisabled
}

// Attribution prints CLI/IDE attribution status (encoding/json, no jq) to out.
func Attribution(out io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	fmt.Fprintln(out, "Cursor attribution:")
	cliConfig := cursorCLIConfigPath()
	commits, prs := readCLIAttribution(cliConfig)
	printAttributionLine(out, "CLI commits", commits, "could not read cli-config.json")
	printAttributionLine(out, "CLI PRs", prs, "could not read cli-config.json")
	if commits.on() || prs.on() {
		fmt.Fprintf(out, "    Disable in %s:\n", cliConfig)
		fmt.Fprintln(out, "      attribution.attributeCommitsToAgent: false")
		fmt.Fprintln(out, "      attribution.attributePRsToAgent: false")
	}

	if !commandExists("sqlite3") {
		fmt.Fprintln(out, "  IDE commits: skipped (sqlite3 not installed)")
		fmt.Fprintln(out, "  IDE PRs:     skipped (sqlite3 not installed)")
		return nil
	}
	vscdb, ok := cursorIDEVSCDBPath()
	if !ok || !fileExists(vscdb) {
		fmt.Fprintln(out, "  IDE commits: unknown (Cursor state database not found)")
		fmt.Fprintln(out, "  IDE PRs:     unknown (Cursor state database not found)")
		fmt.Fprintln(out, "    Check Cursor Settings → Git & PRs → Attribution after opening Cursor")
		return nil
	}
	ideCommits := readIDEAttributionFlag(vscdb, "cursor/attributeCommitsToAgent")
	idePRs := readIDEAttributionFlag(vscdb, "cursor/attributePRsToAgent")
	printAttributionLine(out, "IDE commits", ideCommits, "")
	printAttributionLine(out, "IDE PRs", idePRs, "")
	if ideCommits.on() || idePRs.on() {
		fmt.Fprintln(out, "    Disable in Cursor Settings → Git & PRs → Attribution")
	}
	return nil
}

func cursorCLIConfigPath() string {
	if d := os.Getenv("CURSOR_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "cli-config.json")
	}
	if runtime.GOOS == "linux" {
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			return filepath.Join(xdg, "cursor", "cli-config.json")
		}
	}
	return filepath.Join(homeDir(), ".cursor", "cli-config.json")
}

func cursorIDEVSCDBPath() (string, bool) {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(homeDir(), "Library", "Application Support", "Cursor", "User", "globalStorage", "state.vscdb"), true
	case "linux":
		return filepath.Join(homeDir(), ".config", "Cursor", "User", "globalStorage", "state.vscdb"), true
	case "windows":
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "Cursor", "User", "globalStorage", "state.vscdb"), true
		}
		return "", false
	default:
		return "", false
	}
}

func readCLIAttribution(config string) (commits, prs attrStatus) {
	data, err := os.ReadFile(config)
	if err != nil {
		if os.IsNotExist(err) {
			return attrEnabled, attrEnabled
		}
		return attrUnknown, attrUnknown
	}
	var root struct {
		Attribution *struct {
			AttributeCommitsToAgent *bool `json:"attributeCommitsToAgent"`
			AttributePRsToAgent     *bool `json:"attributePRsToAgent"`
		} `json:"attribution"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return attrUnknown, attrUnknown
	}
	if root.Attribution == nil {
		return attrEnabled, attrEnabled
	}
	return boolPtrStatus(root.Attribution.AttributeCommitsToAgent),
		boolPtrStatus(root.Attribution.AttributePRsToAgent)
}

func readIDEAttributionFlag(vscdb, storageKey string) attrStatus {
	// Keys are package constants; single-quoted for the sqlite3 CLI.
	query := "SELECT value FROM ItemTable WHERE key = '" + storageKey + "' LIMIT 1;"
	out, err := exec.Command("sqlite3", vscdb, query).Output()
	if err != nil {
		return attrEnabled
	}
	switch strings.TrimSpace(string(out)) {
	case "true", "1":
		return attrEnabled
	case "false", "0":
		return attrDisabled
	default:
		return attrEnabled
	}
}

func printAttributionLine(w io.Writer, label string, s attrStatus, unknownHint string) {
	if s == attrUnknown && unknownHint != "" {
		fmt.Fprintf(w, "  %s: unknown (%s)\n", label, unknownHint)
		return
	}
	fmt.Fprintf(w, "  %s: %s\n", label, s)
}

func checkGH(out io.Writer) {
	if out == nil {
		out = io.Discard
	}
	switch {
	case gitreport.ResolveToken() != "":
		fmt.Fprintln(out, "GitHub token: available for toolkit pr / release / branch (GH_PAT, GH_TOKEN, or GITHUB_TOKEN).")
	case commandExists("gh"):
		if exec.Command("gh", "auth", "status").Run() == nil {
			fmt.Fprintln(out, "GitHub token: available via gh auth login (toolkit reads the stored token).")
		} else {
			fmt.Fprintln(out, "GitHub token: not found. Set GH_PAT, GH_TOKEN, or GITHUB_TOKEN; or run: gh auth login")
			fmt.Fprintln(out, "  toolkit pr / release / branch skip GitHub metadata without a token.")
		}
	default:
		fmt.Fprintln(out, "GitHub token: not found. Set GH_PAT, GH_TOKEN, or GITHUB_TOKEN for toolkit pr / release / branch.")
		fmt.Fprintln(out, "  Optional: install gh and run gh auth login (toolkit reuses the stored token).")
	}
}
