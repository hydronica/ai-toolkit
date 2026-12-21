package install

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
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

// AutoUpdateTriggerOpts configures MaybeStartAutoUpdate on ordinary toolkit commands.
type AutoUpdateTriggerOpts struct {
	ToolkitDir string
	State      catalog.State
	GitHub     remote.GitHubRemote
	Err        io.Writer
	// Update, when set, replaces Update (tests only).
	Update func(opts UpdateOpts) (UpdateResult, error)
}

// UpdateOpts configures toolkit update.
type UpdateOpts struct {
	ToolkitDir string
	GitHub     remote.GitHubRemote
	Out        io.Writer
	Err        io.Writer
	In         io.Reader // stdin for confirm; nil uses os.Stdin
	Apply      bool      // --yes / -y: apply without prompt
	DryRun     bool      // --dry-run / -d: print plan only (no apply)
	Local      bool      // --local: install from clone HEAD on any branch
}

// UpdateResult summarizes an update run.
type UpdateResult struct {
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

// MaybeStartAutoUpdate runs fast guards and may start Update in a goroutine.
// The returned wait function blocks until that check finishes (no-op when skipped).
func MaybeStartAutoUpdate(opts AutoUpdateTriggerOpts) (wait func(), err error) {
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
			_ = stampLastCheck(toolkitDir)
			return noop, nil
		}
	}
	updateOpts := UpdateOpts{
		ToolkitDir: toolkitDir,
		GitHub:     opts.GitHub,
		Out:        io.Discard,
		Err:        opts.Err,
		Apply:      true,
	}
	updateFn := opts.Update
	if updateFn == nil {
		updateFn = Update
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := updateFn(updateOpts); err != nil {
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
		fmt.Fprintf(w, "ai-toolkit auto-update skipped: local source not found; run toolkit update --yes from your clone or set source_root in catalog.json.\n")
	}
}

func repoAllowsUpdate(st RepoStatus, local bool) bool {
	if st.Kind == RepoOK {
		return true
	}
	if st.Kind == RepoMissing {
		return false
	}
	return local
}

func localRepoGate(state catalog.State, plan Plan, toolkitDir string, local bool) (root string, st RepoStatus) {
	if plan.SourceKind == "local" || local {
		root = plan.SourceRoot
		if root == "" {
			root = ResolveSourceRoot(state, toolkitDir)
		}
		if root == "" && local {
			root = resolveLocalSourceRoot("")
		}
		return root, CheckLocalRepo(root)
	}
	if state.Source == "local" {
		root = ResolveSourceRoot(state, toolkitDir)
		return root, CheckLocalRepo(root)
	}
	return "", RepoStatus{Kind: RepoOK}
}

func confirmProceed(in io.Reader, out io.Writer) bool {
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	fmt.Fprint(out, "Proceed with update? [y/N] ")
	sc := bufio.NewScanner(in)
	if !sc.Scan() {
		return false
	}
	line := strings.TrimSpace(sc.Text())
	return line == "y" || line == "Y"
}

func stdinIsTTY(opts UpdateOpts) bool {
	if opts.In != nil && opts.In != os.Stdin {
		return false
	}
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func snapshotFromState(state catalog.State, toolkitDir string) Snapshot {
	return Snapshot{
		Version:    state.Version,
		Commit:     state.Commit,
		Source:     state.Source,
		Mode:       state.Mode,
		SourceRoot: ResolveSourceRoot(state, toolkitDir),
		Binaries:   state.Binaries,
	}
}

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

// Update prints the install plan and optionally applies it (toolkit update).
func Update(opts UpdateOpts) (UpdateResult, error) {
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

	if !opts.DryRun {
		if err := EnsureCatalogJSON(toolkitDir); err != nil {
			return UpdateResult{}, err
		}
	}
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return UpdateResult{}, err
	}

	prior := snapshotFromState(state, toolkitDir)
	plan, err := MakePlan(prior, opts.GitHub, opts.Local)
	if err != nil {
		return UpdateResult{}, err
	}

	if opts.DryRun || !opts.Apply {
		fmt.Fprint(out, FormatPlan(plan))
	}

	if opts.DryRun {
		return UpdateResult{Message: "dry-run"}, nil
	}

	localRoot, repoSt := localRepoGate(state, plan, toolkitDir, opts.Local)
	if localRoot != "" && !repoAllowsUpdate(repoSt, opts.Local) {
		writeCleanupPrompt(errW, repoSt, localRoot)
		_ = stampLastCheck(toolkitDir)
		return UpdateResult{Message: "skipped"}, nil
	}

	if !plan.NeedsWork() {
		if opts.Local && opts.Apply {
			bin := binTarget()
			if staleBinInstallFilesPresent(bin) || legacyShimsNeedRepair(time.Now()) {
				if err := installLegacyShims(bin, time.Now(), out); err != nil {
					return UpdateResult{}, err
				}
				fmt.Fprintln(out, "Refreshed legacy scripts in ~/.cursor/ai-toolkit.")
				if err := stampLastCheck(toolkitDir); err != nil {
					return UpdateResult{}, err
				}
				return UpdateResult{Applied: true, Message: "refreshed"}, nil
			}
		}
		if state.Commit != "" {
			fmt.Fprintln(out, "ai-toolkit is up to date.")
		}
		if err := stampLastCheck(toolkitDir); err != nil {
			return UpdateResult{}, err
		}
		return UpdateResult{Message: "up to date"}, nil
	}

	apply := opts.Apply
	if !apply {
		prompt := stdinIsTTY(opts) || (opts.In != nil && opts.In != os.Stdin)
		if prompt {
			in := opts.In
			if in == nil {
				in = os.Stdin
			}
			if !confirmProceed(in, out) {
				return UpdateResult{Message: "cancelled"}, nil
			}
			apply = true
		} else {
			return UpdateResult{Message: "dry-run"}, nil
		}
	}

	return applyUpdate(opts, toolkitDir, out, errW)
}

func applyUpdate(opts UpdateOpts, toolkitDir string, out, errW io.Writer) (UpdateResult, error) {
	checkStart := time.Now()
	fmt.Fprintf(errW, "ai-toolkit: checking for updates...\n")
	defer func() {
		fmt.Fprintf(errW, "ai-toolkit: update check finished in %s\n", time.Since(checkStart).Round(time.Millisecond))
	}()

	release, acquired, err := acquireLock(toolkitDir)
	if err != nil {
		return UpdateResult{}, err
	}
	if !acquired {
		fmt.Fprintln(errW, "ai-toolkit: update check skipped (already in progress).")
		return UpdateResult{Message: "skipped"}, nil
	}
	defer release()

	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return UpdateResult{}, err
	}

	if state.Source == "local" && !opts.Local {
		root := ResolveSourceRoot(state, toolkitDir)
		st := CheckLocalRepo(root)
		if !repoAllowsUpdate(st, false) {
			writeCleanupPrompt(errW, st, root)
			_ = stampLastCheck(toolkitDir)
			return UpdateResult{Message: "skipped"}, nil
		}
		cmd := exec.Command("git", "-C", root, "pull", "--ff-only")
		cmd.Stdout = out
		cmd.Stderr = errW
		if err := cmd.Run(); err != nil {
			return UpdateResult{}, fmt.Errorf("git pull --ff-only: %w", err)
		}
	}

	prior := snapshotFromState(state, toolkitDir)
	plan, err := MakePlan(prior, opts.GitHub, opts.Local)
	if err != nil {
		return UpdateResult{}, err
	}
	if opts.Local {
		st := CheckLocalRepo(plan.SourceRoot)
		if !repoAllowsUpdate(st, true) {
			writeCleanupPrompt(errW, st, plan.SourceRoot)
			_ = stampLastCheck(toolkitDir)
			return UpdateResult{Message: "skipped"}, nil
		}
	}
	if !plan.NeedsWork() {
		fmt.Fprintln(out, "ai-toolkit is up to date.")
		if err := stampLastCheck(toolkitDir); err != nil {
			return UpdateResult{}, err
		}
		return UpdateResult{Message: "up to date"}, nil
	}

	result, err := Run(plan, RunOpts{Out: out, Err: errW, ToolkitDir: toolkitDir})
	if err != nil {
		return UpdateResult{}, err
	}
	_ = result
	ensureCuseHooks(errW)
	fmt.Fprintln(out, "ai-toolkit update complete.")
	return UpdateResult{Applied: true, Message: "updated"}, nil
}

func mergeInstallIntoCatalog(toolkitDir string, result Snapshot) error {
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
		return releaseLock(toolkitDir), true, nil
	}
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) > lockStale {
		_ = os.Remove(path)
		if tryCreateLock(path) {
			return releaseLock(toolkitDir), true, nil
		}
	}
	return func() {}, false, nil
}

func releaseLock(toolkitDir string) func() {
	path := filepath.Join(toolkitDir, lockFileName)
	return func() { _ = os.Remove(path) }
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
