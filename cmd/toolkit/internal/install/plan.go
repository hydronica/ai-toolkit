package install

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
)

const (
	repoName     = "ai-toolkit"
	binSourceDir = "scripts"
	rulesDir     = "rules"
)

var (
	resourceTypes    = []string{"commands", "skills", "agents"}
	managedBinaries  = []string{"cuse", "db-query", "toolkit"}
	localBinaryPaths = []string{"cmd/cuse", "cmd/db-query", "cmd/toolkit", "Makefile"}
)

// Snapshot is the install-relevant catalog.json fields (package main maps State).
type Snapshot struct {
	Version     string
	Commit      string
	Source      string
	Mode        string
	InstalledAt string
	SourceRoot  string
	Binaries    map[string]string
}

// Plan is the computed install plan (mirrors PLAN_* in install.sh).
type Plan struct {
	AssetsAction     string // skip|install|repair
	BinariesAction   string // skip|install
	SyncRules        bool
	SourceCommit     string
	SourceVersion    string
	SourceKind       string // local|online
	Mode             string
	InstalledCommit  string
	InstalledVersion string
	InstalledMode    string
	InstalledSource  string
	SourceRoot       string
	Branch           string // current branch when LocalForced
	UsedFallback     bool
	LocalForced      bool // toolkit update --local
	Remote           remote.GitHubRemote
	Release          remote.Release // zero Tag when the latest release could not be fetched
}

// release returns the release resolved by MakePlan, fetching it when MakePlan could not.
func (p Plan) release() (remote.Release, error) {
	if p.Release.Tag != "" {
		return p.Release, nil
	}
	return p.Remote.LatestRelease()
}

// NeedsWork reports whether assets or binaries would change when applying the plan.
func (p Plan) NeedsWork() bool {
	return p.AssetsAction != "skip" || p.BinariesAction != "skip"
}
func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return os.Getenv("HOME")
}

func cursorDir() string {
	return filepath.Join(homeDir(), ".cursor")
}

func binTarget() string {
	return filepath.Join(cursorDir(), repoName)
}

func rulesTarget() string {
	return filepath.Join(binTarget(), "rules-source")
}

func detectPlatform() (string, error) {
	osName := runtime.GOOS
	arch := runtime.GOARCH
	switch arch {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("unsupported architecture: %s", arch)
	}
	switch osName {
	case "darwin", "linux", "windows":
	default:
		return "", fmt.Errorf("unsupported OS: %s", osName)
	}
	return osName + "_" + arch, nil
}

func normalizeVersion(v string) string {
	return strings.TrimPrefix(v, "v")
}

func versionsMatch(a, b string) bool {
	na, nb := normalizeVersion(a), normalizeVersion(b)
	return na != "" && na == nb
}

// resolveLocalSourceRoot finds an ai-toolkit git toplevel from cwd. Empty string means not found.
func resolveLocalSourceRoot(cwd string) string {
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return ""
		}
	}
	out, err := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return ""
	}
	top := strings.TrimSpace(string(out))
	if !strings.EqualFold(filepath.Base(top), repoName) {
		return ""
	}
	return top
}

func validateSourceRoot(root string) error {
	for _, r := range resourceTypes {
		if st, err := os.Stat(filepath.Join(root, r)); err != nil || !st.IsDir() {
			return fmt.Errorf("source missing directory: %s", r)
		}
	}
	for _, d := range []string{binSourceDir, rulesDir} {
		if st, err := os.Stat(filepath.Join(root, d)); err != nil || !st.IsDir() {
			return fmt.Errorf("source missing directory: %s", d)
		}
	}
	return nil
}

func sourceIdentity(root, kind string, rel remote.Release) (commit, version string, err error) {
	if kind == "local" {
		if root == "" {
			return "", "", fmt.Errorf("local install requires ai-toolkit source root")
		}
		out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
		if err != nil {
			return "", "", fmt.Errorf("git rev-parse HEAD: %w", err)
		}
		commit = strings.TrimSpace(string(out))
		vout, err := exec.Command("git", "-C", root, "describe", "--tags", "--always", "--dirty").Output()
		if err != nil {
			return "", "", fmt.Errorf("git describe: %w", err)
		}
		return commit, strings.TrimSpace(string(vout)), nil
	}
	short := rel.Commit
	if len(short) > 7 {
		short = short[:7]
	}
	return rel.Commit, rel.Tag + "@" + short, nil
}

func localBinarySourceVersion(root string) (string, error) {
	baseOut, err := exec.Command("git", "-C", root, "describe", "--tags", "--always").Output()
	if err != nil {
		return "", fmt.Errorf("git describe: %w", err)
	}
	base := strings.TrimSpace(string(baseOut))
	argsQuiet := append([]string{"-C", root, "diff", "--quiet", "HEAD", "--"}, localBinaryPaths...)
	argsCached := append([]string{"-C", root, "diff", "--cached", "--quiet", "--"}, localBinaryPaths...)
	if exec.Command("git", argsQuiet...).Run() == nil && exec.Command("git", argsCached...).Run() == nil {
		return base, nil
	}
	var buf strings.Builder
	for _, args := range [][]string{
		append([]string{"-C", root, "diff", "HEAD", "--"}, localBinaryPaths...),
		append([]string{"-C", root, "diff", "--cached", "--"}, localBinaryPaths...),
	} {
		out, _ := exec.Command("git", args...).Output()
		buf.Write(out)
	}
	sum := sha256.Sum256([]byte(buf.String()))
	return base + "-dirty@" + hex.EncodeToString(sum[:])[:12], nil
}

func binaryInstalledVersion(binTargetDir, name string) string {
	path := managedBinaryPath(binTargetDir, name)
	if st, err := os.Stat(path); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		// still try -version for non-exec in tests / odd modes
		if err != nil {
			return ""
		}
	}
	out, err := exec.Command(path, "-version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// MakePlan resolves source/mode from the catalog Snapshot and cwd; decides skip|install|repair.
func MakePlan(prior Snapshot, gh remote.GitHubRemote, forceLocal bool) (Plan, error) {
	p := Plan{
		InstalledCommit:  prior.Commit,
		InstalledVersion: prior.Version,
		InstalledMode:    prior.Mode,
		InstalledSource:  prior.Source,
		Remote:           gh,
	}
	var release remote.Release
	var releaseErr error
	sourceKind := "online"
	sourceRoot := ""

	if forceLocal {
		p.LocalForced = true
		if local := resolveLocalSourceRoot(""); local != "" {
			if err := validateSourceRoot(local); err != nil {
				return Plan{}, err
			}
			sourceRoot = local
		} else if prior.SourceRoot != "" {
			if err := validateSourceRoot(prior.SourceRoot); err != nil {
				return Plan{}, fmt.Errorf("--local: %w", err)
			}
			sourceRoot = prior.SourceRoot
		}
		if sourceRoot == "" {
			return Plan{}, fmt.Errorf("--local requires a local ai-toolkit clone (run from the repo or set source_root in catalog.json)")
		}
		sourceKind = "local"
		p.Branch = gitBranch(sourceRoot)
	} else {
		release, releaseErr = gh.LatestRelease()
		p.Release = release
	}

	if !forceLocal {
		if local := resolveLocalSourceRoot(""); local != "" {
			if err := validateSourceRoot(local); err != nil {
				return Plan{}, err
			}
			// Offline or API failure: still prefer local when present.
			if releaseErr != nil || localIsAtOrAhead(local, release.Commit) {
				sourceKind = "local"
				sourceRoot = local
			}
		}
	}
	if !forceLocal && sourceKind == "online" && prior.Source == "local" && prior.SourceRoot != "" {
		if err := validateSourceRoot(prior.SourceRoot); err == nil {
			if releaseErr != nil || localIsAtOrAhead(prior.SourceRoot, release.Commit) {
				sourceKind = "local"
				sourceRoot = prior.SourceRoot
			}
		}
	}
	if sourceKind == "online" && releaseErr != nil {
		return Plan{}, releaseErr
	}

	mode := prior.Mode
	if mode == "" {
		if sourceKind == "local" {
			mode = "link"
		} else {
			mode = "copy"
		}
	}
	if mode == "link" && sourceKind == "online" {
		mode = "copy"
		p.UsedFallback = true
	}

	commit, version, err := sourceIdentity(sourceRoot, sourceKind, release)
	if err != nil {
		return Plan{}, err
	}
	p.SourceCommit = commit
	p.SourceVersion = version
	p.SourceKind = sourceKind
	p.Mode = mode
	p.SourceRoot = sourceRoot

	switch {
	case prior.Commit == "":
		p.AssetsAction = "install"
	case prior.Commit != commit || prior.Mode != mode || prior.Source != sourceKind ||
		(mode == "copy" && prior.Version != version):
		p.AssetsAction = "install"
	case assetsNeedRepair(sourceRoot, mode):
		if sourceRoot == "" {
			p.AssetsAction = "install"
		} else {
			p.AssetsAction = "repair"
		}
	default:
		p.AssetsAction = "skip"
	}

	if binariesNeedUpdate(sourceKind, sourceRoot, mode, prior, release) {
		p.BinariesAction = "install"
	} else {
		p.BinariesAction = "skip"
	}

	p.SyncRules = p.AssetsAction == "install" || p.AssetsAction == "repair"
	return p, nil
}

func localIsAtOrAhead(root, releaseCommit string) bool {
	if releaseCommit == "" {
		return true
	}
	return exec.Command("git", "-C", root, "merge-base", "--is-ancestor", releaseCommit, "HEAD").Run() == nil
}

func binariesNeedUpdate(kind, root, mode string, prior Snapshot, rel remote.Release) bool {
	target := binTarget()
	if kind == "local" && commandExists("go") && fileExists(filepath.Join(root, "Makefile")) {
		expected, err := localBinarySourceVersion(root)
		if err != nil {
			return true
		}
		for _, name := range managedBinaries {
			path := filepath.Join(target, name)
			if !isExecutable(path) {
				return true
			}
			if mode == "link" {
				src := filepath.Join(root, binSourceDir, name)
				if !linkTargetMatches(path, src) {
					return true
				}
			}
			if !versionsMatch(binaryInstalledVersion(target, name), expected) {
				return true
			}
		}
		if v := prior.Binaries["cuse"]; v != "" && !versionsMatch(v, expected) {
			return true
		}
		return false
	}
	if rel.Tag == "" {
		return true
	}
	for _, name := range managedBinaries {
		if !isExecutable(filepath.Join(target, name)) {
			return true
		}
		if !versionsMatch(binaryInstalledVersion(target, name), rel.Tag) {
			return true
		}
	}
	return false
}

func assetsNeedRepair(sourceRoot, mode string) bool {
	if isSymlink(binTarget()) {
		return true
	}
	for _, resource := range resourceTypes {
		target := filepath.Join(cursorDir(), resource, repoName)
		if mode == "link" {
			if !linkTargetMatches(target, filepath.Join(sourceRoot, resource)) {
				return true
			}
		} else if !copyTargetPresent(target) {
			return true
		}
	}
	if mode == "link" {
		if !linkTargetMatches(rulesTarget(), filepath.Join(sourceRoot, rulesDir)) {
			return true
		}
	} else if !copyTargetPresent(rulesTarget()) {
		return true
	}
	if mode == "link" && sourceRoot != "" {
		for _, name := range managedBinaries {
			dest := filepath.Join(binTarget(), name)
			src := filepath.Join(sourceRoot, binSourceDir, name)
			if !linkTargetMatches(dest, src) {
				return true
			}
		}
	}
	if sourceRoot != "" {
		entries, err := os.ReadDir(filepath.Join(sourceRoot, binSourceDir))
		if err != nil {
			return true
		}
		for _, e := range entries {
			entry := filepath.Join(sourceRoot, binSourceDir, e.Name())
			if managedScriptEntryNeedsRepair(mode, entry) {
				return true
			}
		}
	}
	return false
}

func managedScriptEntryNeedsRepair(mode, entry string) bool {
	base := filepath.Base(entry)
	switch base {
	case "cuse", "db-query", "toolkit":
		return false
	}
	if base == ".env" && fileExists(filepath.Join(binTarget(), ".env")) {
		return false
	}
	dest := filepath.Join(binTarget(), base)
	if mode == "link" {
		return !linkTargetMatches(dest, entry)
	}
	return !copyTargetPresent(dest)
}

// FormatPlan prints the update plan text (toolkit update --dry-run).
func FormatPlan(p Plan) string {
	var b strings.Builder
	b.WriteString("ai-toolkit update plan\n")
	if p.InstalledCommit != "" {
		short := p.InstalledCommit
		if len(short) > 7 {
			short = short[:7]
		}
		ver := p.InstalledVersion
		if ver == "" {
			ver = "unknown"
		}
		mode := p.InstalledMode
		if mode == "" {
			mode = "?"
		}
		src := p.InstalledSource
		if src == "" {
			src = "?"
		}
		fmt.Fprintf(&b, "  Installed:  %s (%s) %s %s\n", short, ver, mode, src)
	} else {
		b.WriteString("  Installed:  (none)\n")
	}
	short := p.SourceCommit
	if len(short) > 7 {
		short = short[:7]
	}
	if p.LocalForced && p.Branch != "" {
		fmt.Fprintf(&b, "  Source:     %s (%s) %s %s (branch %s)\n", short, p.SourceVersion, p.Mode, p.SourceKind, p.Branch)
	} else {
		fmt.Fprintf(&b, "  Source:     %s (%s) %s %s\n", short, p.SourceVersion, p.Mode, p.SourceKind)
	}
	switch p.AssetsAction {
	case "skip":
		b.WriteString("  Assets:     skip (unchanged)\n")
	case "repair":
		b.WriteString("  Assets:     repair (fix missing or broken assets)\n")
	default:
		b.WriteString("  Assets:     install\n")
	}
	switch p.BinariesAction {
	case "skip":
		cuseVer := binaryInstalledVersion(binTarget(), "cuse")
		dbVer := binaryInstalledVersion(binTarget(), "db-query")
		if cuseVer == "" {
			cuseVer = "missing"
		}
		if dbVer == "" {
			dbVer = "missing"
		}
		fmt.Fprintf(&b, "  Binaries:   skip (cuse %s, db-query %s)\n", cuseVer, dbVer)
	case "install":
		if p.SourceKind == "local" && commandExists("go") && fileExists(filepath.Join(p.SourceRoot, "Makefile")) {
			if p.Mode == "link" {
				b.WriteString("  Binaries:   link from local source (make cuse updates in place)\n")
			} else {
				b.WriteString("  Binaries:   build from local source\n")
			}
		} else {
			b.WriteString("  Binaries:   download from GitHub releases\n")
		}
	default:
		b.WriteString("  Binaries:   skip\n")
	}
	if p.SyncRules {
		b.WriteString("  Rule sync:  run\n")
	} else {
		b.WriteString("  Rule sync:  skip (unchanged)\n")
	}
	return b.String()
}
