package install

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
)

const (
	repoName = "ai-toolkit"
	rulesDir = "rules"
)

// legacyShimCutoff is when generated *_sum.sh stubs stop being installed.
var legacyShimCutoff = time.Date(2027, time.July, 1, 0, 0, 0, 0, time.UTC)

type legacyShim struct {
	file    string
	command string
}

var legacyShims = []legacyShim{
	{file: "pr_sum.sh", command: "pr"},
	{file: "review_sum.sh", command: "review"},
	{file: "release_sum.sh", command: "release"},
	{file: "branch_sum.sh", command: "branch"},
}

// Copied into ~/.cursor/ai-toolkit under old install_bin; migration lives in toolkit now.
var staleBinInstallFiles = []string{
	"migrate-to-catalog.sh",
	"test_install_layout.sh",
}

var (
	resourceTypes    = []string{"commands", "skills", "agents"}
	managedBinaries  = []string{"cuse", "db-query", "toolkit"}
	localBinaryPaths = []string{"cmd/cuse", "cmd/db-query", "cmd/toolkit"}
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

// localSourceBuildable reports whether sourceRoot has Go modules for managed binaries.
func localSourceBuildable(root string) bool {
	if !commandExists("go") {
		return false
	}
	for _, name := range managedBinaries {
		cmdDir := filepath.Join(root, "cmd", name)
		if st, err := os.Stat(filepath.Join(cmdDir, "go.mod")); err != nil || st.IsDir() {
			return false
		}
		if st, err := os.Stat(filepath.Join(cmdDir, "main.go")); err != nil || st.IsDir() {
			return false
		}
	}
	return true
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
	if st, err := os.Stat(filepath.Join(root, rulesDir)); err != nil || !st.IsDir() {
		return fmt.Errorf("source missing directory: %s", rulesDir)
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
	case assetsNeedRepair(sourceRoot, mode, time.Now()):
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
	if kind == "local" && localSourceBuildable(root) {
		expected, err := localBinarySourceVersion(root)
		if err != nil {
			return true
		}
		for _, name := range managedBinaries {
			if !isExecutable(managedBinaryPath(target, name)) {
				return true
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
		if !isExecutable(managedBinaryPath(target, name)) {
			return true
		}
		if !versionsMatch(binaryInstalledVersion(target, name), rel.Tag) {
			return true
		}
	}
	return false
}

func assetsNeedRepair(sourceRoot, mode string, now time.Time) bool {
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
	if staleBinInstallFilesPresent(binTarget()) {
		return true
	}
	return legacyShimsNeedRepair(now)
}

func staleBinInstallFilesPresent(binDir string) bool {
	for _, name := range staleBinInstallFiles {
		if exists(filepath.Join(binDir, name)) {
			return true
		}
	}
	return false
}

func legacyShimsNeedRepair(now time.Time) bool {
	bin := binTarget()
	beforeCutoff := now.Before(legacyShimCutoff)
	for _, shim := range legacyShims {
		path := filepath.Join(bin, shim.file)
		present := fileExists(path)
		if beforeCutoff && !present {
			return true
		}
		if !beforeCutoff && present {
			return true
		}
	}
	return false
}

func writePlanLinePlain(w io.Writer, label, value string) {
	fmt.Fprintf(w, "  %-10s %s\n", label+":", value)
}

func shortCommit(full string) string {
	if len(full) > 7 {
		return full[:7]
	}
	return full
}

func installedCommitWarn(p Plan) bool {
	if p.InstalledCommit == "" {
		return true
	}
	return p.InstalledCommit != p.SourceCommit
}

func writePlanLineColoredCommit(w io.Writer, pal palette, label, commit, rest string, commitWarn bool) {
	fmt.Fprintf(w, "  %-10s %s%s\n", label+":", pal.statusColor(commit, commitWarn), rest)
}

func writeSourceLine(w io.Writer, pal palette, p Plan) {
	short := shortCommit(p.SourceCommit)
	var rest string
	if p.LocalForced && p.Branch != "" {
		rest = fmt.Sprintf(" (%s) %s %s (branch %s)", p.SourceVersion, p.Mode, p.SourceKind, p.Branch)
	} else {
		rest = fmt.Sprintf(" (%s) %s %s", p.SourceVersion, p.Mode, p.SourceKind)
	}
	rest = pal.colorDirty(rest)
	fmt.Fprintf(w, "  %-10s %s%s\n", "Source:", short, rest)
}

func writePlanBody(w io.Writer, pal palette, p Plan) {
	if p.InstalledCommit != "" {
		short := shortCommit(p.InstalledCommit)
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
		rest := fmt.Sprintf(" (%s) %s %s", ver, mode, src)
		writePlanLineColoredCommit(w, pal, "Installed", short, rest, installedCommitWarn(p))
	} else {
		writePlanLinePlain(w, "Installed", pal.colorStatusPrefix("(none)", true))
	}
	writeSourceLine(w, pal, p)

	switch p.AssetsAction {
	case "skip":
		writePlanLinePlain(w, "Assets", "skip (unchanged)")
	case "repair":
		writePlanLinePlain(w, "Assets", "repair (fix missing or broken assets)")
	default:
		writePlanLinePlain(w, "Assets", "install")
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
		writePlanLinePlain(w, "Binaries", fmt.Sprintf("skip (cuse %s, db-query %s)", cuseVer, dbVer))
	case "install":
		if p.SourceKind == "local" && localSourceBuildable(p.SourceRoot) {
			writePlanLinePlain(w, "Binaries", "build from local source into ~/.cursor/ai-toolkit")
		} else {
			writePlanLinePlain(w, "Binaries", "download from GitHub releases")
		}
	default:
		writePlanLinePlain(w, "Binaries", "skip")
	}
	if p.SyncRules {
		writePlanLinePlain(w, "Rule sync", "run")
	} else {
		writePlanLinePlain(w, "Rule sync", "skip (unchanged)")
	}
	writeHooksLine(w, pal)
}

// WritePlanReport prints the update plan, optional clone path, and repo status.
func WritePlanReport(out io.Writer, p Plan, cloneRoot string, repoSt RepoStatus) {
	if out == nil {
		out = os.Stdout
	}
	pal := paletteFor(out)
	fmt.Fprintln(out, "ai-toolkit update plan")
	writePlanBody(out, pal, p)
	writeRepoFooter(out, cloneRoot, repoSt)
}

// FormatPlan is the plain plan body (no clone footer); used in tests and golden output.
func FormatPlan(p Plan) string {
	var b strings.Builder
	writePlanBody(&b, palette{}, p)
	return "ai-toolkit update plan\n" + b.String()
}
