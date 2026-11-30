// Package install ports install.sh / uninstall.sh into Go.
// Rule sync is skipped with a warning until Phase 3.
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
)

const (
	repoName        = "ai-toolkit"
	binSourceDir    = "scripts"
	rulesDir        = "rules"
	githubRepo      = "hydronica/ai-toolkit"
	defaultAPIBase  = "https://api.github.com"
	defaultCodeLoad = "https://codeload.github.com"
)

var (
	resourceTypes    = []string{"commands", "skills", "agents"}
	managedBinaries  = []string{"cuse", "db-query"}
	localBinaryPaths = []string{"cmd/cuse", "cmd/db-query", "Makefile"}
)

// Options configures install, check, uninstall, and attribution.
type Options struct {
	Home         string // empty = os.UserHomeDir / $HOME
	SourceRoot   string // local clone; empty resolves from cwd
	Mode         string // link|copy|"" (auto)
	Force        bool
	Check        bool
	SyncRules    bool // force sync (Phase 2: warning only)
	NoSyncRules  bool
	APIBase      string // injectable GitHub API base (tests)
	CodeLoadBase string // injectable codeload base (tests)
	Stdout       io.Writer
	Stderr       io.Writer
}

// Prior is the previously installed catalog state (from catalog.json).
type Prior struct {
	Version  string
	Commit   string
	Source   string
	Mode     string
	Binaries map[string]string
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
	UsedFallback     bool
}

// Result is written into catalog.json by the caller (package main).
type Result struct {
	Version     string
	Commit      string
	Source      string
	Mode        string
	InstalledAt string
	Binaries    map[string]string
}

func (o Options) home() string {
	if o.Home != "" {
		return o.Home
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return os.Getenv("HOME")
}

func (o Options) cursorDir() string {
	return filepath.Join(o.home(), ".cursor")
}

func (o Options) binTarget() string {
	return filepath.Join(o.cursorDir(), repoName)
}

func (o Options) rulesTarget() string {
	return filepath.Join(o.binTarget(), "rules-source")
}

func (o Options) apiBase() string {
	if o.APIBase != "" {
		return strings.TrimRight(o.APIBase, "/")
	}
	return defaultAPIBase
}

func (o Options) codeLoadBase() string {
	if o.CodeLoadBase != "" {
		return strings.TrimRight(o.CodeLoadBase, "/")
	}
	return defaultCodeLoad
}

func (o Options) out() io.Writer {
	if o.Stdout != nil {
		return o.Stdout
	}
	return os.Stdout
}

func (o Options) errOut() io.Writer {
	if o.Stderr != nil {
		return o.Stderr
	}
	return os.Stderr
}

// DetectPlatform returns os_arch for release asset names (as install.sh).
func DetectPlatform() (string, error) {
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

// NormalizeVersion strips a leading "v".
func NormalizeVersion(v string) string {
	return strings.TrimPrefix(v, "v")
}

// VersionsMatch compares versions after normalizing a leading "v".
func VersionsMatch(a, b string) bool {
	na, nb := NormalizeVersion(a), NormalizeVersion(b)
	return na != "" && na == nb
}

// ResolveLocalSourceRoot finds an ai-toolkit git toplevel from cwd, if any.
func ResolveLocalSourceRoot(cwd string) (string, bool) {
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return "", false
		}
	}
	out, err := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", false
	}
	top := strings.TrimSpace(string(out))
	if !strings.EqualFold(filepath.Base(top), repoName) {
		return "", false
	}
	return top, true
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

func sourceIdentity(root, kind string, opts Options) (commit, version string, err error) {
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
	tag, sha, err := resolveOnlineRelease(opts)
	if err != nil {
		return "", "", err
	}
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	return sha, tag + "@" + short, nil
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

func binaryInstalledVersion(binTarget, name string) string {
	path := filepath.Join(binTarget, name)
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

// MakePlan resolves source/mode and decides skip|install|repair for assets and binaries.
func MakePlan(opts Options, prior Prior) (Plan, error) {
	var p Plan
	p.InstalledCommit = prior.Commit
	p.InstalledVersion = prior.Version
	p.InstalledMode = prior.Mode
	p.InstalledSource = prior.Source

	sourceKind := "online"
	sourceRoot := opts.SourceRoot
	if sourceRoot == "" {
		if local, ok := ResolveLocalSourceRoot(""); ok {
			if err := validateSourceRoot(local); err != nil {
				return Plan{}, err
			}
			tag, releaseCommit, err := resolveOnlineRelease(opts)
			_ = tag
			if err == nil && localIsAtOrAhead(local, releaseCommit) {
				sourceKind = "local"
				sourceRoot = local
			} else if err != nil {
				// Offline or API failure: still prefer local when present.
				sourceKind = "local"
				sourceRoot = local
			}
		}
	} else {
		if err := validateSourceRoot(sourceRoot); err != nil {
			return Plan{}, err
		}
		sourceKind = "local"
	}

	mode := opts.Mode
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

	commit, version, err := sourceIdentity(sourceRoot, sourceKind, opts)
	if err != nil {
		return Plan{}, err
	}
	p.SourceCommit = commit
	p.SourceVersion = version
	p.SourceKind = sourceKind
	p.Mode = mode
	p.SourceRoot = sourceRoot

	switch {
	case opts.Force:
		p.AssetsAction = "install"
	case prior.Commit == "":
		p.AssetsAction = "install"
	case prior.Commit != commit || prior.Mode != mode || prior.Source != sourceKind ||
		(mode == "copy" && prior.Version != version):
		p.AssetsAction = "install"
	case assetsNeedRepair(opts, sourceRoot, mode):
		if sourceRoot == "" {
			p.AssetsAction = "install"
		} else {
			p.AssetsAction = "repair"
		}
	default:
		p.AssetsAction = "skip"
	}

	if binariesNeedUpdate(opts, sourceKind, sourceRoot, mode, prior) {
		p.BinariesAction = "install"
	} else {
		p.BinariesAction = "skip"
	}

	switch {
	case opts.NoSyncRules:
		p.SyncRules = false
	case opts.SyncRules:
		p.SyncRules = true
	case p.AssetsAction == "install" || p.AssetsAction == "repair":
		p.SyncRules = true
	default:
		p.SyncRules = false
	}
	return p, nil
}

func localIsAtOrAhead(root, releaseCommit string) bool {
	if releaseCommit == "" {
		return true
	}
	return exec.Command("git", "-C", root, "merge-base", "--is-ancestor", releaseCommit, "HEAD").Run() == nil
}

func binariesNeedUpdate(opts Options, kind, root, mode string, prior Prior) bool {
	if opts.Force {
		return true
	}
	binTarget := opts.binTarget()
	if kind == "local" && commandExists("go") && fileExists(filepath.Join(root, "Makefile")) {
		expected, err := localBinarySourceVersion(root)
		if err != nil {
			return true
		}
		for _, name := range managedBinaries {
			path := filepath.Join(binTarget, name)
			if !isExecutable(path) {
				return true
			}
			if mode == "link" {
				src := filepath.Join(root, binSourceDir, name)
				if !linkTargetMatches(path, src) {
					return true
				}
			}
			if !VersionsMatch(binaryInstalledVersion(binTarget, name), expected) {
				return true
			}
		}
		if v := prior.Binaries["cuse"]; v != "" && !VersionsMatch(v, expected) {
			return true
		}
		return false
	}
	tag, _, err := resolveOnlineRelease(opts)
	if err != nil {
		return true
	}
	for _, name := range managedBinaries {
		if !isExecutable(filepath.Join(binTarget, name)) {
			return true
		}
		if !VersionsMatch(binaryInstalledVersion(binTarget, name), tag) {
			return true
		}
	}
	return false
}

func assetsNeedRepair(opts Options, sourceRoot, mode string) bool {
	if isSymlink(opts.binTarget()) {
		return true
	}
	for _, resource := range resourceTypes {
		target := filepath.Join(opts.cursorDir(), resource, repoName)
		if mode == "link" {
			if !linkTargetMatches(target, filepath.Join(sourceRoot, resource)) {
				return true
			}
		} else if !copyTargetPresent(target) {
			return true
		}
	}
	if mode == "link" {
		if !linkTargetMatches(opts.rulesTarget(), filepath.Join(sourceRoot, rulesDir)) {
			return true
		}
	} else if !copyTargetPresent(opts.rulesTarget()) {
		return true
	}
	if mode == "link" && sourceRoot != "" {
		for _, name := range managedBinaries {
			dest := filepath.Join(opts.binTarget(), name)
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
			if managedScriptEntryNeedsRepair(opts, sourceRoot, mode, entry) {
				return true
			}
		}
	} else if mode == "copy" && !fileExists(filepath.Join(opts.binTarget(), "install-rules.sh")) {
		return true
	}
	return false
}

func managedScriptEntryNeedsRepair(opts Options, sourceRoot, mode, entry string) bool {
	base := filepath.Base(entry)
	switch base {
	case "cuse", "db-query":
		return false
	}
	if base == ".env" && fileExists(filepath.Join(opts.binTarget(), ".env")) {
		return false
	}
	dest := filepath.Join(opts.binTarget(), base)
	if mode == "link" {
		return !linkTargetMatches(dest, entry)
	}
	return !copyTargetPresent(dest)
}

// FormatPlan prints the install plan text (install.sh --check).
func FormatPlan(p Plan, sourceRoot string) string {
	var b strings.Builder
	b.WriteString("ai-toolkit install plan\n")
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
	fmt.Fprintf(&b, "  Source:     %s (%s) %s %s\n", short, p.SourceVersion, p.Mode, p.SourceKind)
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
		// versions filled by caller context if needed; keep stable for tests
		b.WriteString("  Binaries:   skip\n")
	case "install":
		if p.SourceKind == "local" && commandExists("go") && fileExists(filepath.Join(sourceRoot, "Makefile")) {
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
		b.WriteString("  Rule sync:  skip (unchanged; use --sync-rules to force)\n")
	}
	return b.String()
}

// Run executes the plan: assets, binaries, catalog result. Rule sync is skipped (Phase 2).
func Run(opts Options, p Plan) (Result, error) {
	sourceRoot := p.SourceRoot
	var tempRoot string
	defer func() {
		if tempRoot != "" {
			_ = os.RemoveAll(tempRoot)
		}
	}()

	if p.AssetsAction != "skip" && p.SourceKind == "online" && sourceRoot == "" {
		tmp, root, err := fetchRemoteSourceRoot(opts, p.SourceCommit)
		if err != nil {
			return Result{}, err
		}
		tempRoot = tmp
		sourceRoot = root
		if err := validateSourceRoot(sourceRoot); err != nil {
			return Result{}, err
		}
	}
	if p.AssetsAction != "skip" && sourceRoot == "" {
		return Result{}, fmt.Errorf("asset install requires source root")
	}

	if err := installAssets(opts, sourceRoot, p.Mode, p.AssetsAction); err != nil {
		return Result{}, err
	}

	if p.BinariesAction == "install" {
		root := sourceRoot
		if root == "" && p.SourceKind == "online" {
			root = opts.binTarget()
		}
		if err := ensureBinaries(opts, p.SourceKind, root, p.Mode); err != nil {
			return Result{}, err
		}
	}

	res := Result{
		Version:     p.SourceVersion,
		Commit:      p.SourceCommit,
		Source:      p.SourceKind,
		Mode:        p.Mode,
		InstalledAt: time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Binaries:    map[string]string{},
	}
	for _, name := range managedBinaries {
		if v := binaryInstalledVersion(opts.binTarget(), name); v != "" {
			res.Binaries[name] = v
		}
	}

	if p.AssetsAction == "skip" && p.BinariesAction == "skip" {
		fmt.Fprintf(opts.out(), "ai-toolkit is up to date (%s).\n", p.SourceVersion)
	} else if p.UsedFallback {
		fmt.Fprintf(opts.out(), "Installed to %s/{commands,skills,agents}/%s using copy from online (fallback from --link).\n",
			opts.cursorDir(), repoName)
	} else {
		fmt.Fprintf(opts.out(), "Installed to %s/{commands,skills,agents}/%s using %s from %s.\n",
			opts.cursorDir(), repoName, p.Mode, p.SourceKind)
	}
	if p.AssetsAction != "skip" {
		fmt.Fprintf(opts.out(), "Installed bin directory at %s (from %s/).\n", opts.binTarget(), binSourceDir)
		fmt.Fprintf(opts.out(), "Installed rules source at %s (from %s/).\n", opts.rulesTarget(), rulesDir)
	}

	if p.SyncRules {
		fmt.Fprintln(opts.errOut(), "Warning: rule sync skipped until Phase 3 (toolkit rules); use scripts/install-rules.sh --sync-all.")
	}
	fmt.Fprintf(opts.out(), "\nTo run the bundled scripts from anywhere, add this to your shell config (e.g. ~/.zshrc or ~/.bashrc):\n")
	fmt.Fprintf(opts.out(), "  export PATH=\"${HOME}/.cursor/%s:${PATH}\"\n\n", repoName)
	_ = CheckAttribution(opts)
	checkGH(opts)
	return res, nil
}

func installAssets(opts Options, sourceRoot, mode, action string) error {
	switch action {
	case "skip":
		fmt.Fprintln(opts.out(), "Assets unchanged; skipping reinstall.")
		return nil
	case "repair":
		fmt.Fprintf(opts.out(), "Repairing missing or broken %s-mode assets...\n", mode)
		return repairAssets(opts, sourceRoot, mode)
	}
	for _, resource := range resourceTypes {
		if err := installResource(opts, resource, sourceRoot, mode); err != nil {
			return err
		}
	}
	if err := installBin(opts, sourceRoot, mode); err != nil {
		return err
	}
	return installRulesSource(opts, sourceRoot, mode)
}

func installResource(opts Options, resource, sourceRoot, mode string) error {
	target := filepath.Join(opts.cursorDir(), resource, repoName)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(target), err)
	}
	_ = os.RemoveAll(target)
	src := filepath.Join(sourceRoot, resource)
	if mode == "link" {
		return safeSymlink(src, target)
	}
	return copyPath(src, target)
}

func installRulesSource(opts Options, sourceRoot, mode string) error {
	target := opts.rulesTarget()
	_ = os.RemoveAll(target)
	src := filepath.Join(sourceRoot, rulesDir)
	if mode == "link" {
		return safeSymlink(src, target)
	}
	return copyPath(src, target)
}

func installBin(opts Options, sourceRoot, mode string) error {
	if err := migrateLegacyBinTarget(opts); err != nil {
		return err
	}
	binTarget := opts.binTarget()
	if err := os.MkdirAll(binTarget, 0o755); err != nil {
		return fmt.Errorf("mkdir bin target: %w", err)
	}
	srcDir := filepath.Join(sourceRoot, binSourceDir)
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return fmt.Errorf("read scripts: %w", err)
	}
	var sourceNames []string
	for _, e := range entries {
		base := e.Name()
		switch base {
		case "cuse", "db-query", "projects.registry", "install-manifest.json", "rules-source":
			continue
		}
		if base == ".env" && fileExists(filepath.Join(binTarget, ".env")) {
			continue
		}
		sourceNames = append(sourceNames, base)
		dest := filepath.Join(binTarget, base)
		_ = os.RemoveAll(dest)
		src := filepath.Join(srcDir, base)
		if mode == "link" {
			if err := safeSymlink(src, dest); err != nil {
				return err
			}
			continue
		}
		if e.IsDir() {
			if err := copyPath(src, dest); err != nil {
				return err
			}
		} else {
			if err := copyFile(src, dest); err != nil {
				return err
			}
			if strings.HasSuffix(base, ".sh") {
				_ = os.Chmod(dest, 0o755)
			}
		}
	}
	// Remove stale managed entries not in source.
	destEntries, err := os.ReadDir(binTarget)
	if err != nil {
		return err
	}
	preserve := map[string]bool{
		"projects.registry": true, ".env": true, "rules-source": true,
		"cuse": true, "db-query": true, "install-manifest.json": true,
		"catalog.json": true, "toolkit": true,
	}
	nameSet := map[string]bool{}
	for _, n := range sourceNames {
		nameSet[n] = true
	}
	for _, e := range destEntries {
		base := e.Name()
		if preserve[base] || nameSet[base] {
			continue
		}
		_ = os.RemoveAll(filepath.Join(binTarget, base))
	}
	return nil
}

func repairAssets(opts Options, sourceRoot, mode string) error {
	for _, resource := range resourceTypes {
		target := filepath.Join(opts.cursorDir(), resource, repoName)
		if mode == "link" {
			if !linkTargetMatches(target, filepath.Join(sourceRoot, resource)) {
				if err := installResource(opts, resource, sourceRoot, "link"); err != nil {
					return err
				}
			}
		} else if !copyTargetPresent(target) {
			if err := installResource(opts, resource, sourceRoot, "copy"); err != nil {
				return err
			}
		}
	}
	if mode == "link" {
		if !linkTargetMatches(opts.rulesTarget(), filepath.Join(sourceRoot, rulesDir)) {
			if err := installRulesSource(opts, sourceRoot, "link"); err != nil {
				return err
			}
		}
	} else if !copyTargetPresent(opts.rulesTarget()) {
		if err := installRulesSource(opts, sourceRoot, "copy"); err != nil {
			return err
		}
	}
	if err := installBin(opts, sourceRoot, mode); err != nil {
		return err
	}
	if mode == "link" {
		return repairManagedBinaries(opts, sourceRoot)
	}
	return nil
}

func repairManagedBinaries(opts Options, sourceRoot string) error {
	for _, name := range managedBinaries {
		src := filepath.Join(sourceRoot, binSourceDir, name)
		dest := filepath.Join(opts.binTarget(), name)
		if linkTargetMatches(dest, src) {
			continue
		}
		if !fileExists(src) && commandExists("go") && fileExists(filepath.Join(sourceRoot, "Makefile")) {
			ver, err := localBinarySourceVersion(sourceRoot)
			if err == nil {
				_ = exec.Command("make", "-C", sourceRoot, name, "VERSION="+ver).Run()
			}
		}
		if !fileExists(src) {
			continue
		}
		_ = os.RemoveAll(dest)
		if err := safeSymlink(src, dest); err != nil {
			return err
		}
	}
	return nil
}

func ensureBinaries(opts Options, kind, sourceRoot, mode string) error {
	if kind == "local" && commandExists("go") && fileExists(filepath.Join(sourceRoot, "Makefile")) {
		return installManagedBinaries(opts, sourceRoot, mode)
	}
	if kind == "local" {
		fmt.Fprintln(opts.errOut(), "Warning: Go not available; downloading release binaries instead.")
	}
	platform, err := DetectPlatform()
	if err != nil {
		return err
	}
	tag, _, err := resolveOnlineRelease(opts)
	if err != nil {
		return err
	}
	for _, name := range managedBinaries {
		installed := binaryInstalledVersion(opts.binTarget(), name)
		if opts.Force || !isExecutable(filepath.Join(opts.binTarget(), name)) || !VersionsMatch(installed, tag) {
			if err := downloadReleaseBinary(opts, name, tag, platform); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(opts.out(), "%s is up to date (%s)\n", name, tag)
		}
	}
	return nil
}

func installManagedBinaries(opts Options, sourceRoot, mode string) error {
	if !commandExists("go") {
		return fmt.Errorf("missing required command: go")
	}
	ver, err := localBinarySourceVersion(sourceRoot)
	if err != nil {
		return err
	}
	cmd := exec.Command("make", "-C", sourceRoot, "cuse", "db-query", "VERSION="+ver)
	cmd.Stdout = opts.out()
	cmd.Stderr = opts.errOut()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("make cuse db-query: %w", err)
	}
	for _, name := range managedBinaries {
		src := filepath.Join(sourceRoot, binSourceDir, name)
		dest := filepath.Join(opts.binTarget(), name)
		if !fileExists(src) {
			return fmt.Errorf("built binary missing: %s", src)
		}
		_ = os.RemoveAll(dest)
		if mode == "link" {
			if err := safeSymlink(src, dest); err != nil {
				return err
			}
		} else {
			if err := copyFile(src, dest); err != nil {
				return err
			}
			_ = os.Chmod(dest, 0o755)
		}
	}
	if mode == "link" {
		fmt.Fprintf(opts.out(), "Linked binaries from %s/%s into %s\n", sourceRoot, binSourceDir, opts.binTarget())
	} else {
		fmt.Fprintf(opts.out(), "Built binaries from local source into %s\n", opts.binTarget())
	}
	return nil
}

// Uninstall removes global toolkit paths. Purge project rules prints a Phase-2 warning.
func Uninstall(opts Options) error {
	if opts.SyncRules { // reused as PurgeProjectRules via caller wiring
		fmt.Fprintln(opts.errOut(), "Warning: --purge-project-rules skipped until Phase 3 (toolkit rules); use scripts/install-rules.sh --purge-all.")
	}
	for _, resource := range resourceTypes {
		target := filepath.Join(opts.cursorDir(), resource, repoName)
		_ = os.RemoveAll(target)
	}
	_ = os.RemoveAll(opts.binTarget())
	fmt.Fprintf(opts.out(), "Removed %s/{commands,skills,agents}/%s.\n", opts.cursorDir(), repoName)
	fmt.Fprintf(opts.out(), "Removed %s.\n", opts.binTarget())
	if !opts.SyncRules {
		fmt.Fprintln(opts.out(), "")
		fmt.Fprintln(opts.out(), "Project rules under .cursor/rules/ai-toolkit/ were not removed.")
		fmt.Fprintln(opts.out(), "Run toolkit uninstall --purge-project-rules for full cleanup.")
	}
	return nil
}

// UninstallOptions separates purge from install SyncRules flag.
type UninstallOptions struct {
	Home              string
	PurgeProjectRules bool
	Stdout            io.Writer
	Stderr            io.Writer
}

// RunUninstall removes global install paths.
func RunUninstall(u UninstallOptions) error {
	opts := Options{Home: u.Home, SyncRules: u.PurgeProjectRules, Stdout: u.Stdout, Stderr: u.Stderr}
	return Uninstall(opts)
}

func migrateLegacyBinTarget(opts Options) error {
	binTarget := opts.binTarget()
	if !isSymlink(binTarget) {
		return nil
	}
	legacyLink, err := os.Readlink(binTarget)
	if err != nil {
		return fmt.Errorf("read legacy link: %w", err)
	}
	if !filepath.IsAbs(legacyLink) {
		legacyLink = filepath.Join(filepath.Dir(binTarget), legacyLink)
	}
	fmt.Fprintf(opts.out(), "Migrating legacy install: %s pointed at scripts/; converting to a real directory.\n", binTarget)
	cleanupLegacySelfSymlinks(legacyLink)

	tmp, err := os.MkdirTemp("", "toolkit-migrate-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	for _, base := range []string{"projects.registry", "install-manifest.json", "rules-source", ".env"} {
		path := filepath.Join(legacyLink, base)
		if !exists(path) {
			continue
		}
		dest := filepath.Join(tmp, base)
		if err := moveOrCopy(path, dest); err != nil {
			return err
		}
		_ = os.RemoveAll(path)
	}
	if err := os.Remove(binTarget); err != nil {
		return fmt.Errorf("remove legacy link: %w", err)
	}
	if err := os.MkdirAll(binTarget, 0o755); err != nil {
		return err
	}
	for _, base := range []string{"projects.registry", "install-manifest.json", "rules-source", ".env"} {
		src := filepath.Join(tmp, base)
		if !exists(src) {
			continue
		}
		if err := moveOrCopy(src, filepath.Join(binTarget, base)); err != nil {
			return err
		}
	}
	return nil
}

func cleanupLegacySelfSymlinks(dir string) {
	for _, name := range []string{"cuse", "db-query", "projects.registry"} {
		path := filepath.Join(dir, name)
		if !isSymlink(path) {
			continue
		}
		target, err := os.Readlink(path)
		if err != nil {
			continue
		}
		if target == name || pathsSame(path, filepath.Join(dir, target)) {
			_ = os.Remove(path)
		}
	}
}

func moveOrCopy(src, dest string) error {
	if err := os.Rename(src, dest); err == nil {
		return nil
	}
	if err := copyPath(src, dest); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

// --- filesystem helpers ---

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	return st.Mode()&0o111 != 0
}

func isSymlink(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&os.ModeSymlink != 0
}

func copyTargetPresent(path string) bool {
	st, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeSymlink == 0
}

func canonicalPath(path string) (string, error) {
	path = strings.TrimRight(path, string(filepath.Separator))
	for {
		st, err := os.Lstat(path)
		if err != nil {
			// dest need not exist: resolve parent
			dir, base := filepath.Dir(path), filepath.Base(path)
			abs, err := filepath.Abs(dir)
			if err != nil {
				return "", err
			}
			resolved, err := filepath.EvalSymlinks(abs)
			if err != nil {
				resolved = abs
			}
			return filepath.Join(resolved, base), nil
		}
		if st.Mode()&os.ModeSymlink == 0 {
			break
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(target) {
			path = target
		} else {
			path = filepath.Join(filepath.Dir(path), target)
		}
	}
	return filepath.Abs(path)
}

func pathsSame(a, b string) bool {
	ca, err := canonicalPath(a)
	if err != nil {
		return false
	}
	cb, err := canonicalPath(b)
	if err != nil {
		return false
	}
	return ca == cb
}

func safeSymlink(src, dest string) error {
	if src == "" || dest == "" {
		return fmt.Errorf("safe_symlink: missing path")
	}
	if pathsSame(src, dest) {
		fmt.Fprintf(os.Stderr, "Warning: skipping self-symlink at %s\n", dest)
		return nil
	}
	return os.Symlink(src, dest)
}

func linkTargetMatches(path, expected string) bool {
	if !isSymlink(path) {
		return false
	}
	target, err := os.Readlink(path)
	if err != nil {
		return false
	}
	if target == expected {
		return true
	}
	linkPath := target
	if !filepath.IsAbs(target) {
		linkPath = filepath.Join(filepath.Dir(path), target)
	}
	return pathsSame(linkPath, expected)
}

func copyPath(src, dest string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return copyDir(src, dest)
	}
	return copyFile(src, dest)
}

func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	st, err := in.Stat()
	if err == nil {
		_ = out.Chmod(st.Mode())
	}
	return nil
}

func copyDir(src, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dest, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		return copyFile(path, target)
	})
}

// LayoutSummary returns a stable string describing the installed tree (for tests).
func LayoutSummary(home string) (string, error) {
	cursor := filepath.Join(home, ".cursor")
	var lines []string
	for _, resource := range resourceTypes {
		p := filepath.Join(cursor, resource, repoName)
		lines = append(lines, describePath(p, resource+"/ai-toolkit"))
	}
	bin := filepath.Join(cursor, repoName)
	if isSymlink(bin) {
		lines = append(lines, "ai-toolkit -> symlink")
	} else if st, err := os.Stat(bin); err == nil && st.IsDir() {
		lines = append(lines, "ai-toolkit/ dir")
		entries, _ := os.ReadDir(bin)
		for _, e := range entries {
			lines = append(lines, "  "+describePath(filepath.Join(bin, e.Name()), e.Name()))
		}
	} else {
		lines = append(lines, "ai-toolkit missing")
	}
	return strings.Join(lines, "\n"), nil
}

func describePath(path, label string) string {
	st, err := os.Lstat(path)
	if err != nil {
		return label + ": missing"
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return label + ": link"
	}
	if st.IsDir() {
		return label + ": dir"
	}
	return label + ": file"
}
