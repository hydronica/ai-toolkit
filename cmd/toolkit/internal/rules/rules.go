// Package rules installs ai-toolkit Cursor rules into projects.
//
// Stacks are always detected from the project and link vs copy comes from
// catalog.json, so callers have no per-install knobs beyond dry-run.
package rules

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
)

const (
	repoName       = "ai-toolkit"
	rulesDirName   = "rules"
	remoteRulesRef = "refs/heads/main"
)

// ErrNoRulesSelected is returned when auto-detection selects no rule files.
var ErrNoRulesSelected = errors.New("no rules selected")

var errSkipProject = errors.New("skip project")

// Selection is the outcome of SelectAuto.
type Selection struct {
	Rules  []string
	Stacks []string
}

// RulesSource is a resolved rules directory on disk.
type RulesSource struct {
	Dir  string
	Kind string // canonical|local|online
}

// InstallOpts configures a single-project install.
type InstallOpts struct {
	ProjectRoot string
	Mode        string // link|copy from catalog.json; empty picks link for local sources, copy for remote
	DryRun      bool
	ToolkitDir  string
	Manifest    catalog.Manifest
	Source      RulesSource // resolved by InstallProject
	Remote      remote.GitHubRemote
	Out         io.Writer // nil uses os.Stdout
	Err         io.Writer // nil uses os.Stderr
}

func (o InstallOpts) outWriter() io.Writer {
	if o.Out == nil {
		return os.Stdout
	}
	return o.Out
}

func (o InstallOpts) errWriter() io.Writer {
	if o.Err == nil {
		return os.Stderr
	}
	return o.Err
}

// SyncAll reinstalls rules for every project registered in catalog.json.
func SyncAll(gh remote.GitHubRemote, toolkitDir string, dryRun bool, out, errW io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errW == nil {
		errW = os.Stderr
	}
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	if len(state.Projects) == 0 {
		fmt.Fprintln(out, "No registered projects; nothing to sync.")
		return nil
	}
	src, cleanup, err := ResolveRulesSource(gh, toolkitDir, "")
	if err != nil {
		return err
	}
	defer cleanup()
	fmt.Fprintf(out, "Syncing %d registered project(s) from %s\n\n", len(state.Projects), src.Dir)
	var updated, skipped, failed int
	var issues []string
	var failErrs []error
	for _, p := range state.Projects {
		if st, err := os.Stat(p.Path); err != nil || !st.IsDir() {
			fmt.Fprintf(errW, "Warning: skipping missing project: %s\n", p.Path)
			skipped++
			issues = append(issues, p.Path+" (skipped)")
			continue
		}
		err := Install(InstallOpts{
			ProjectRoot: p.Path,
			Mode:        state.Mode,
			DryRun:      dryRun,
			ToolkitDir:  toolkitDir,
			Manifest:    catalog.DefaultManifest,
			Source:      src,
			Out:         out,
			Err:         errW,
		})
		switch {
		case err == nil:
			updated++
		case errors.Is(err, errSkipProject):
			skipped++
			issues = append(issues, p.Path+" (skipped)")
		default:
			failed++
			failErrs = append(failErrs, fmt.Errorf("%s: %w", p.Path, err))
			issues = append(issues, p.Path+" (failed)")
		}
	}
	fmt.Fprintf(out, "Sync summary: updated=%d skipped=%d failed=%d\n", updated, skipped, failed)
	if len(issues) > 0 {
		fmt.Fprintln(out, "Issues:")
		for _, issue := range issues {
			fmt.Fprintf(out, "  - %s\n", issue)
		}
	}
	if dryRun {
		fmt.Fprintln(out, "\nDry run — no files written.")
		return nil
	}
	if failed > 0 {
		return fmt.Errorf("sync had %d failure(s): %w", failed, errors.Join(failErrs...))
	}
	return nil
}

// List prints the projects registered in catalog.json.
func List(toolkitDir string) error {
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "REGISTERED PROJECTS (%d)\n", len(state.Projects))
	for _, p := range state.Projects {
		fmt.Fprintf(os.Stdout, "  %s\n", p.Path)
	}
	return nil
}

// Unregister removes a project from catalog.json without touching on-disk rules.
func Unregister(toolkitDir, project string) error {
	root, err := ResolveProjectRoot(project)
	if err != nil {
		return err
	}
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	if !state.UnregisterProject(root) {
		return fmt.Errorf("project not in registry: %s", root)
	}
	if err := catalog.SaveState(toolkitDir, state); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "Unregistered %s\n", root)
	return nil
}

// Purge removes a project's rules and unregisters it when registered.
func Purge(toolkitDir, project string) error {
	root, err := ResolveProjectRoot(project)
	if err != nil {
		return err
	}
	if err := PurgeProjectRules(root); err != nil {
		return err
	}
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	state.UnregisterProject(root)
	return catalog.SaveState(toolkitDir, state)
}

// PurgeAll removes rules from every registered project and clears the registry.
func PurgeAll(toolkitDir string) error {
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	if len(state.Projects) == 0 {
		fmt.Fprintln(os.Stdout, "No registered projects; nothing to purge.")
		return nil
	}
	for _, p := range state.Projects {
		if st, err := os.Stat(p.Path); err != nil || !st.IsDir() {
			fmt.Fprintf(os.Stderr, "Warning: skipping missing project: %s\n", p.Path)
			continue
		}
		if err := PurgeProjectRules(p.Path); err != nil {
			return err
		}
	}
	state.Projects = nil
	if err := catalog.SaveState(toolkitDir, state); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "Cleared project registry in %s\n", filepath.Join(toolkitDir, catalog.CatalogFileName))
	return nil
}

// SelectAuto selects org rules plus the rules of every stack detected in the project.
func SelectAuto(projectRoot string, m catalog.Manifest) Selection {
	sel := Selection{Rules: slices.Clone(m.OrgRules)}
	for _, name := range slices.Sorted(maps.Keys(m.Stacks)) {
		stack := m.Stacks[name]
		if !slices.ContainsFunc(stack.Detect, func(marker string) bool {
			return projectHasMarker(projectRoot, marker)
		}) {
			continue
		}
		sel.Stacks = append(sel.Stacks, name)
		for _, rule := range stack.Rules {
			if !slices.Contains(sel.Rules, rule) {
				sel.Rules = append(sel.Rules, rule)
			}
		}
	}
	return sel
}

func projectHasMarker(projectRoot, marker string) bool {
	if _, err := os.Stat(filepath.Join(projectRoot, marker)); err == nil {
		return true
	}
	found := false
	_ = filepath.WalkDir(projectRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		base := d.Name()
		if d.IsDir() && (base == ".git" || base == "node_modules" || base == "vendor") {
			return filepath.SkipDir
		}
		if !d.IsDir() && base == marker {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// ResolveProjectRoot returns the canonical project path: explicit, else the git root of cwd, else cwd.
func ResolveProjectRoot(explicit string) (string, error) {
	if explicit != "" {
		if st, err := os.Stat(explicit); err != nil || !st.IsDir() {
			return "", fmt.Errorf("project directory not found: %s", explicit)
		}
		return filepath.EvalSymlinks(explicit)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if top, err := gitTopLevel(cwd); err == nil {
		return filepath.EvalSymlinks(top)
	}
	return filepath.EvalSymlinks(cwd)
}

func gitTopLevel(dir string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ResolveRulesSource finds the rules directory: canonical rules-source, adjacent repo,
// cwd clone, then remote tarball. The returned func removes any temporary download.
func ResolveRulesSource(gh remote.GitHubRemote, toolkitDir, cwd string) (RulesSource, func(), error) {
	noop := func() {}
	if canonical := filepath.Join(toolkitDir, "rules-source"); rulesSourceValid(canonical) {
		return RulesSource{Dir: canonical, Kind: "canonical"}, noop, nil
	}
	if exe, err := os.Executable(); err == nil {
		adjacent := filepath.Join(filepath.Dir(exe), "..", rulesDirName)
		if rulesSourceValid(adjacent) {
			return RulesSource{Dir: filepath.Clean(adjacent), Kind: "local"}, noop, nil
		}
	}
	if root, ok := localToolkitRoot(cwd); ok {
		if dir := filepath.Join(root, rulesDirName); rulesSourceValid(dir) {
			return RulesSource{Dir: dir, Kind: "local"}, noop, nil
		}
	}
	tmpdir, root, err := gh.FetchSource(remoteRulesRef)
	if err != nil {
		return RulesSource{}, noop, err
	}
	dir := filepath.Join(root, rulesDirName)
	if !rulesSourceValid(dir) {
		_ = os.RemoveAll(tmpdir)
		return RulesSource{}, noop, fmt.Errorf("remote source missing directory: %s", rulesDirName)
	}
	return RulesSource{Dir: dir, Kind: "online"}, func() { _ = os.RemoveAll(tmpdir) }, nil
}

func rulesSourceValid(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	return fileExists(filepath.Join(dir, "agent-behavior.mdc"))
}

func localToolkitRoot(cwd string) (string, bool) {
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			return "", false
		}
	}
	top, err := gitTopLevel(cwd)
	if err != nil || !strings.EqualFold(filepath.Base(top), repoName) {
		return "", false
	}
	return top, true
}

// InstallProject resolves the rules source and installs into one project.
// An empty auto selection is an error.
func InstallProject(opts InstallOpts) error {
	src, cleanup, err := ResolveRulesSource(opts.Remote, opts.ToolkitDir, opts.ProjectRoot)
	if err != nil {
		return err
	}
	defer cleanup()
	opts.Source = src
	err = Install(opts)
	if errors.Is(err, errSkipProject) {
		return fmt.Errorf("%w: no org rules and no stacks detected in the project", ErrNoRulesSelected)
	}
	if err != nil || opts.DryRun {
		return err
	}
	fmt.Fprintln(opts.outWriter(), "Reload the workspace in Cursor if rules do not appear immediately.")
	return nil
}

// Install writes the auto-selected rules under <project>/.cursor/rules/ai-toolkit/
// and registers the project. It returns errSkipProject when nothing is selected.
func Install(opts InstallOpts) error {
	root, err := ResolveProjectRoot(opts.ProjectRoot)
	if err != nil {
		return err
	}
	mode, usedFallback := opts.Mode, false
	switch {
	case opts.Source.Kind == "online" && mode != "copy":
		mode, usedFallback = "copy", mode == "link"
	case mode == "":
		mode = "link"
	}
	sel := SelectAuto(root, opts.Manifest)
	if len(sel.Rules) == 0 {
		return errSkipProject
	}
	for _, file := range sel.Rules {
		if !fileExists(filepath.Join(opts.Source.Dir, file)) {
			return fmt.Errorf("rule file missing in source: %s", file)
		}
	}
	fmt.Fprint(opts.outWriter(), previewText(root, mode, sel))
	if opts.DryRun {
		return nil
	}
	state, err := catalog.LoadState(opts.ToolkitDir)
	if err != nil {
		return err
	}
	state.RegisterProject(root)
	if err := catalog.SaveState(opts.ToolkitDir, state); err != nil {
		return err
	}
	installed, err := installFiles(opts.Source.Dir, mode, root, sel.Rules, opts.errWriter())
	if err != nil {
		state.UnregisterProject(root)
		_ = catalog.SaveState(opts.ToolkitDir, state)
		return err
	}
	fmt.Fprintf(opts.outWriter(), "Installed to %s/.cursor/rules/%s/ (%s)\n\n", root, repoName, installed)
	if usedFallback {
		fmt.Fprintln(opts.outWriter(), "Installed using copy from online (link mode unavailable for remote rules source).")
	}
	return nil
}

func previewText(root, mode string, sel Selection) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Project: %s\n", root)
	if len(sel.Stacks) > 0 {
		fmt.Fprintf(&b, "Stacks:  %s\n", strings.Join(sel.Stacks, " "))
	} else {
		b.WriteString("Stacks:  (none detected — org rules only)\n")
	}
	fmt.Fprintf(&b, "Mode:    %s\n", mode)
	b.WriteString("Rules:\n")
	for _, file := range sel.Rules {
		fmt.Fprintf(&b, "  - %s\n", file)
	}
	b.WriteString("\n")
	return b.String()
}

// installFiles links or copies files into the project and returns the mode used.
// A failed symlink falls back to copying every file.
func installFiles(sourceDir, mode, projectRoot string, files []string, errW io.Writer) (string, error) {
	target := filepath.Join(projectRoot, ".cursor", "rules", repoName)
	if err := os.RemoveAll(target); err != nil {
		return "", err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	if mode == "link" {
		var linkErr error
		for _, file := range files {
			if linkErr = os.Symlink(filepath.Join(sourceDir, file), filepath.Join(target, file)); linkErr != nil {
				break
			}
		}
		if linkErr == nil {
			return "link", nil
		}
		fmt.Fprintf(errW, "Warning: symlink failed (%v); falling back to copy for this project.\n", linkErr)
		if err := os.RemoveAll(target); err != nil {
			return "", err
		}
		if err := os.MkdirAll(target, 0o755); err != nil {
			return "", err
		}
	}
	for _, file := range files {
		if err := copyFile(filepath.Join(sourceDir, file), filepath.Join(target, file)); err != nil {
			return "", err
		}
	}
	return "copy", nil
}

// PurgeProjectRules removes .cursor/rules/ai-toolkit from a project and prunes empty parents.
func PurgeProjectRules(projectRoot string) error {
	target := filepath.Join(projectRoot, ".cursor", "rules", repoName)
	if st, err := os.Stat(target); err != nil || !st.IsDir() {
		fmt.Fprintf(os.Stderr, "Warning: no rules directory at %s\n", target)
		return nil
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	for _, dir := range []string{filepath.Join(projectRoot, ".cursor", "rules"), filepath.Join(projectRoot, ".cursor")} {
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			_ = os.Remove(dir)
		}
	}
	fmt.Fprintf(os.Stdout, "Purged %s\n", target)
	return nil
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
