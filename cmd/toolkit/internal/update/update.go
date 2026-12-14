// Package update runs optional concurrent toolkit self-updates.
package update

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/install"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
)

const (
	// DefaultCheckInterval throttles how often invocations run update checks.
	DefaultCheckInterval = 6 * time.Hour
	lockFileName         = ".update.lock"
	lockStale            = 15 * time.Minute
	envNoAutoUpdate      = "AI_TOOLKIT_NO_AUTO_UPDATE"
)

// RepoKind classifies a local ai-toolkit clone for update safety.
type RepoKind int

const (
	RepoOK RepoKind = iota
	RepoDirty
	RepoWrongBranch
	RepoMissing
)

// RepoStatus is the outcome of CheckLocalRepo.
type RepoStatus struct {
	Kind          RepoKind
	Branch        string
	DefaultBranch string
}

// TriggerOpts configures MaybeStartAutoUpdate on ordinary toolkit commands.
type TriggerOpts struct {
	ToolkitDir string
	State      catalog.State
	GitHub     remote.GitHubRemote
	Err        io.Writer
	// Run, when set, replaces update.Run (tests only).
	Run func(opts RunOpts) (Result, error)
}

// RunOpts configures toolkit update.
type RunOpts struct {
	ToolkitDir string
	GitHub     remote.GitHubRemote
	Out        io.Writer
	Err        io.Writer
}

// Result summarizes an update run.
type Result struct {
	Applied bool
	Message string
}

// CheckLocalRepo inspects the clone without network I/O.
func CheckLocalRepo(root string) RepoStatus {
	if root == "" {
		return RepoStatus{Kind: RepoMissing}
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return RepoStatus{Kind: RepoMissing}
	}
	out, err := exec.Command("git", "-C", root, "status", "--porcelain").Output()
	if err != nil {
		return RepoStatus{Kind: RepoMissing}
	}
	if strings.TrimSpace(string(out)) != "" {
		return RepoStatus{Kind: RepoDirty, Branch: gitBranch(root), DefaultBranch: defaultBranch(root)}
	}
	branch := gitBranch(root)
	def := defaultBranch(root)
	if branch == "" || (def != "" && branch != def) {
		return RepoStatus{Kind: RepoWrongBranch, Branch: branch, DefaultBranch: def}
	}
	return RepoStatus{Kind: RepoOK, Branch: branch, DefaultBranch: def}
}

func gitBranch(root string) string {
	out, err := exec.Command("git", "-C", root, "symbolic-ref", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func defaultBranch(root string) string {
	out, err := exec.Command("git", "-C", root, "symbolic-ref", "--short", "refs/remotes/origin/HEAD").Output()
	if err == nil {
		ref := strings.TrimSpace(string(out))
		if strings.HasPrefix(ref, "origin/") {
			return strings.TrimPrefix(ref, "origin/")
		}
		return ref
	}
	return "main"
}

// ResolveSourceRoot returns the local ai-toolkit clone path for update checks.
func ResolveSourceRoot(state catalog.State, toolkitDir string) string {
	if state.SourceRoot != "" {
		return state.SourceRoot
	}
	link := filepath.Join(toolkitDir, "rules-source")
	if isSymlink(link) {
		target, err := os.Readlink(link)
		if err != nil {
			return ""
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(link), target)
		}
		return filepath.Clean(filepath.Join(target, ".."))
	}
	return ""
}

// MaybeStartAutoUpdate runs fast guards and may start Run in a goroutine.
// The returned wait function blocks until that check finishes (no-op when skipped).
func MaybeStartAutoUpdate(opts TriggerOpts) (wait func(), err error) {
	noop := func() {}
	if os.Getenv(envNoAutoUpdate) == "1" {
		return noop, nil
	}
	if !opts.State.AutoUpdate || opts.State.Commit == "" {
		return noop, nil
	}
	if withinCooldown(opts.State.LastUpdateCheck) {
		return noop, nil
	}
	toolkitDir := opts.ToolkitDir
	if toolkitDir == "" {
		toolkitDir = catalog.DefaultToolkitDir()
	}
	if opts.State.Source == "local" {
		root := ResolveSourceRoot(opts.State, toolkitDir)
		st := CheckLocalRepo(root)
		if st.Kind != RepoOK {
			writeCleanupPrompt(opts.Err, st, root)
			return noop, stampLastCheck(toolkitDir)
		}
	}
	runOpts := RunOpts{
		ToolkitDir: toolkitDir,
		GitHub:     opts.GitHub,
		Out:        os.Stdout,
		Err:        opts.Err,
	}
	runFn := opts.Run
	if runFn == nil {
		runFn = Run
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := runFn(runOpts); err != nil {
			w := opts.Err
			if w == nil {
				w = os.Stderr
			}
			fmt.Fprintf(w, "ai-toolkit: update check failed: %v\n", err)
		}
	}()
	return wg.Wait, nil
}

func withinCooldown(last string) bool {
	if last == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, last)
	if err != nil {
		return false
	}
	return time.Since(t) < DefaultCheckInterval
}

func writeCleanupPrompt(w io.Writer, st RepoStatus, root string) {
	if w == nil {
		w = os.Stderr
	}
	switch st.Kind {
	case RepoDirty:
		fmt.Fprintf(w, "ai-toolkit auto-update skipped: commit or stash local changes in %s, then run toolkit update.\n", root)
	case RepoWrongBranch:
		fmt.Fprintf(w, "ai-toolkit auto-update skipped: checkout branch %q in %s (current: %q), then run toolkit update.\n",
			st.DefaultBranch, root, st.Branch)
	case RepoMissing:
		fmt.Fprintf(w, "ai-toolkit auto-update skipped: local source not found; run toolkit install from your clone or set source_root in catalog.json.\n")
	}
}

// Run checks for updates and applies them when needed.
func Run(opts RunOpts) (Result, error) {
	toolkitDir := opts.ToolkitDir
	if toolkitDir == "" {
		toolkitDir = catalog.DefaultToolkitDir()
	}
	out, errW := opts.Out, opts.Err
	if out == nil {
		out = os.Stdout
	}
	if errW == nil {
		errW = os.Stderr
	}

	checkStart := time.Now()
	fmt.Fprintf(errW, "ai-toolkit: checking for updates...\n")
	defer func() {
		fmt.Fprintf(errW, "ai-toolkit: update check finished in %s\n", time.Since(checkStart).Round(time.Millisecond))
	}()

	release, acquired, err := acquireLock(toolkitDir)
	if err != nil {
		return Result{}, err
	}
	if !acquired {
		fmt.Fprintln(errW, "ai-toolkit: update check skipped (already in progress).")
		return Result{Message: "skipped"}, nil
	}
	defer release()

	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return Result{}, err
	}
	if state.Commit == "" {
		return Result{}, fmt.Errorf("toolkit is not installed; run toolkit install first")
	}

	if state.Source == "local" {
		root := ResolveSourceRoot(state, toolkitDir)
		st := CheckLocalRepo(root)
		if st.Kind != RepoOK {
			writeCleanupPrompt(errW, st, root)
			_ = stampLastCheck(toolkitDir)
			return Result{Message: "skipped"}, nil
		}
		cmd := exec.Command("git", "-C", root, "pull", "--ff-only")
		cmd.Stdout = out
		cmd.Stderr = errW
		if err := cmd.Run(); err != nil {
			return Result{}, fmt.Errorf("git pull --ff-only: %w", err)
		}
	}

	prior := install.Snapshot{
		Version:    state.Version,
		Commit:     state.Commit,
		Source:     state.Source,
		Mode:       state.Mode,
		SourceRoot: ResolveSourceRoot(state, toolkitDir),
		Binaries:   state.Binaries,
	}
	plan, err := install.MakePlan(prior, opts.GitHub)
	if err != nil {
		return Result{}, err
	}
	if plan.AssetsAction == "skip" && plan.BinariesAction == "skip" {
		fmt.Fprintln(out, "ai-toolkit is up to date.")
		if err := stampLastCheck(toolkitDir); err != nil {
			return Result{}, err
		}
		return Result{Message: "up to date"}, nil
	}

	result, err := install.Run(plan)
	if err != nil {
		return Result{}, err
	}
	if err := mergeInstallIntoCatalog(toolkitDir, result); err != nil {
		return Result{}, err
	}
	fmt.Fprintln(out, "ai-toolkit update complete.")
	return Result{Applied: true, Message: "updated"}, nil
}

func mergeInstallIntoCatalog(toolkitDir string, result install.Snapshot) error {
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	state.Version = result.Version
	state.Commit = result.Commit
	state.Source = result.Source
	state.Mode = result.Mode
	state.InstalledAt = result.InstalledAt
	state.Binaries = result.Binaries
	if result.SourceRoot != "" {
		state.SourceRoot = result.SourceRoot
	}
	state.LastUpdateCheck = time.Now().UTC().Format(time.RFC3339)
	return catalog.SaveState(toolkitDir, state)
}

func stampLastCheck(toolkitDir string) error {
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	state.LastUpdateCheck = time.Now().UTC().Format(time.RFC3339)
	return catalog.SaveState(toolkitDir, state)
}

func acquireLock(toolkitDir string) (release func(), acquired bool, err error) {
	if err := os.MkdirAll(toolkitDir, 0o755); err != nil {
		return nil, false, err
	}
	path := filepath.Join(toolkitDir, lockFileName)
	if tryCreateLock(path) {
		return func() { _ = os.Remove(path) }, true, nil
	}
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) > lockStale {
		_ = os.Remove(path)
		if tryCreateLock(path) {
			return func() { _ = os.Remove(path) }, true, nil
		}
	}
	return func() {}, false, nil
}

func tryCreateLock(path string) bool {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return false
	}
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	_ = f.Close()
	return true
}

func isSymlink(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&os.ModeSymlink != 0
}