// Package install implements toolkit update/uninstall and global Cursor asset layout.
package install

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/rules"
)

// RunOpts configures stdout/stderr and toolkit dir for Run.
type RunOpts struct {
	Out        io.Writer
	Err        io.Writer
	ToolkitDir string
}

func runWriters(opts RunOpts) (io.Writer, io.Writer) {
	out, errW := opts.Out, opts.Err
	if out == nil {
		out = os.Stdout
	}
	if errW == nil {
		errW = os.Stderr
	}
	return out, errW
}

// Run executes the plan: assets, binaries, catalog snapshot, then optional rule sync.
func Run(p Plan, opts RunOpts) (Snapshot, error) {
	out, errW := runWriters(opts)
	toolkitDir := opts.ToolkitDir
	if toolkitDir == "" {
		toolkitDir = catalog.DefaultToolkitDir()
	}

	sourceRoot := p.SourceRoot
	var tempRoot string
	defer func() {
		if tempRoot != "" {
			_ = os.RemoveAll(tempRoot)
		}
	}()

	if p.AssetsAction != "skip" && p.SourceKind == "online" && sourceRoot == "" {
		tmp, root, err := p.Remote.FetchSource(p.SourceCommit)
		if err != nil {
			return Snapshot{}, err
		}
		tempRoot = tmp
		sourceRoot = root
		if err := validateSourceRoot(sourceRoot); err != nil {
			return Snapshot{}, err
		}
	}
	if p.AssetsAction != "skip" && sourceRoot == "" {
		return Snapshot{}, fmt.Errorf("asset install requires source root")
	}

	if err := installAssets(sourceRoot, p.Mode, p.AssetsAction, out, errW); err != nil {
		return Snapshot{}, err
	}

	if p.BinariesAction == "install" {
		root := sourceRoot
		if root == "" && p.SourceKind == "online" {
			root = binTarget()
		}
		if err := ensureBinaries(p, root, out, errW); err != nil {
			return Snapshot{}, err
		}
	}

	res := Snapshot{
		Version:     p.SourceVersion,
		Commit:      p.SourceCommit,
		Source:      p.SourceKind,
		Mode:        p.Mode,
		InstalledAt: time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Binaries:    map[string]string{},
	}
	if p.SourceKind == "local" && p.SourceRoot != "" {
		res.SourceRoot = p.SourceRoot
	}
	for _, name := range managedBinaries {
		if v := binaryInstalledVersion(binTarget(), name); v != "" {
			res.Binaries[name] = v
		}
	}

	if err := mergeInstallIntoCatalog(toolkitDir, res); err != nil {
		return Snapshot{}, err
	}

	if p.SyncRules {
		if err := rules.SyncAll(p.Remote, toolkitDir, false, out, errW); err != nil {
			return res, fmt.Errorf("rule sync: %w", err)
		}
	}

	if p.AssetsAction == "skip" && p.BinariesAction == "skip" {
		fmt.Fprintf(out, "ai-toolkit is up to date (%s).\n", p.SourceVersion)
	} else if p.UsedFallback {
		fmt.Fprintf(out, "Installed to %s/{commands,skills,agents}/%s using copy from online (fallback from link mode).\n",
			cursorDir(), repoName)
	} else {
		fmt.Fprintf(out, "Installed to %s/{commands,skills,agents}/%s using %s from %s.\n",
			cursorDir(), repoName, p.Mode, p.SourceKind)
	}
	if p.AssetsAction != "skip" {
		fmt.Fprintf(out, "Installed bin directory at %s (from %s/).\n", binTarget(), binSourceDir)
		fmt.Fprintf(out, "Installed rules source at %s (from %s/).\n", rulesTarget(), rulesDir)
	}
	fmt.Fprintf(out, "\nTo run the bundled scripts from anywhere, add this to your shell config (e.g. ~/.zshrc or ~/.bashrc):\n")
	fmt.Fprintf(out, "  export PATH=\"${HOME}/.cursor/%s:${PATH}\"\n\n", repoName)
	// Attribution is best-effort after install (matches bash); ignore read errors.
	_ = Attribution(out)
	checkGH(out)
	return res, nil
}

func installAssets(sourceRoot, mode, action string, out, errW io.Writer) error {
	switch action {
	case "skip":
		fmt.Fprintln(out, "Assets unchanged; skipping reinstall.")
		return nil
	case "repair":
		fmt.Fprintf(out, "Repairing missing or broken %s-mode assets...\n", mode)
		return repairAssets(sourceRoot, mode, out, errW)
	}
	for _, resource := range resourceTypes {
		if err := installResource(resource, sourceRoot, mode, errW); err != nil {
			return err
		}
	}
	if err := installBin(sourceRoot, mode, out, errW); err != nil {
		return err
	}
	return installRulesSource(sourceRoot, mode, errW)
}

func installResource(resource, sourceRoot, mode string, errW io.Writer) error {
	target := filepath.Join(cursorDir(), resource, repoName)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(target), err)
	}
	src := filepath.Join(sourceRoot, resource)
	return swapInstallTarget(target, func(dest string) error {
		if mode == "link" {
			return safeSymlink(src, dest, errW)
		}
		return copyPath(src, dest)
	})
}

func installRulesSource(sourceRoot, mode string, errW io.Writer) error {
	target := rulesTarget()
	src := filepath.Join(sourceRoot, rulesDir)
	return swapInstallTarget(target, func(dest string) error {
		if mode == "link" {
			return safeSymlink(src, dest, errW)
		}
		return copyPath(src, dest)
	})
}

func swapInstallTarget(target string, install func(dest string) error) error {
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	stagedFile, err := os.CreateTemp(parent, "."+filepath.Base(target)+".staging-*")
	if err != nil {
		return err
	}
	stagedPath := stagedFile.Name()
	_ = stagedFile.Close()
	_ = os.Remove(stagedPath)
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stagedPath)
		}
	}()
	if err := install(stagedPath); err != nil {
		return err
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.Rename(stagedPath, target); err != nil {
		return err
	}
	committed = true
	return nil
}

func installBin(sourceRoot, mode string, out, errW io.Writer) error {
	if err := migrateLegacyBinTarget(out); err != nil {
		return err
	}
	target := binTarget()
	if err := os.MkdirAll(target, 0o755); err != nil {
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
		case "cuse", "db-query", "toolkit", "projects.registry", "install-manifest.json", "rules-source":
			continue
		}
		if base == ".env" && fileExists(filepath.Join(target, ".env")) {
			continue
		}
		sourceNames = append(sourceNames, base)
		dest := filepath.Join(target, base)
		_ = os.RemoveAll(dest)
		src := filepath.Join(srcDir, base)
		if mode == "link" {
			if err := safeSymlink(src, dest, errW); err != nil {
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
	destEntries, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	preserve := map[string]bool{
		"projects.registry": true, ".env": true, "rules-source": true,
		"cuse": true, "db-query": true, "install-manifest.json": true,
		"catalog.json": true, "toolkit": true, ".update.lock": true,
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
		_ = os.RemoveAll(filepath.Join(target, base))
	}
	return nil
}

func repairAssets(sourceRoot, mode string, out, errW io.Writer) error {
	for _, resource := range resourceTypes {
		target := filepath.Join(cursorDir(), resource, repoName)
		if mode == "link" {
			if !linkTargetMatches(target, filepath.Join(sourceRoot, resource)) {
				if err := installResource(resource, sourceRoot, "link", errW); err != nil {
					return err
				}
			}
		} else if !copyTargetPresent(target) {
			if err := installResource(resource, sourceRoot, "copy", errW); err != nil {
				return err
			}
		}
	}
	if mode == "link" {
		if !linkTargetMatches(rulesTarget(), filepath.Join(sourceRoot, rulesDir)) {
			if err := installRulesSource(sourceRoot, "link", errW); err != nil {
				return err
			}
		}
	} else if !copyTargetPresent(rulesTarget()) {
		if err := installRulesSource(sourceRoot, "copy", errW); err != nil {
			return err
		}
	}
	if err := installBin(sourceRoot, mode, out, errW); err != nil {
		return err
	}
	if mode == "link" {
		return repairManagedBinaries(sourceRoot, errW)
	}
	return nil
}

func repairManagedBinaries(sourceRoot string, errW io.Writer) error {
	for _, name := range managedBinaries {
		src := filepath.Join(sourceRoot, binSourceDir, name)
		dest := filepath.Join(binTarget(), name)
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
		if err := safeSymlink(src, dest, errW); err != nil {
			return err
		}
	}
	return nil
}

func releaseAssetName(binName, tag, platform string) string {
	return binName + "_" + strings.TrimPrefix(tag, "v") + "_" + platform
}

func managedBinaryPath(binDir, name string) string {
	dest := filepath.Join(binDir, name)
	if runtime.GOOS == "windows" {
		dest += ".exe"
	}
	return dest
}

func downloadReleaseBinary(gh remote.GitHubRemote, rel remote.Release, name, platform string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	assetName := releaseAssetName(name, rel.Tag, platform)
	url := rel.Assets[assetName]
	if url == "" {
		return fmt.Errorf("no release asset %s for platform %s", assetName, platform)
	}
	dest := managedBinaryPath(binTarget(), name)
	if err := os.MkdirAll(binTarget(), 0o755); err != nil {
		return err
	}
	fmt.Fprintf(out, "Downloading %s %s for %s...\n", name, rel.Tag, platform)
	resp, err := gh.HTTPClient.Get(url)
	if err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("no release found for %s on platform: %s", name, platform)
	}
	tmp, err := os.CreateTemp(binTarget(), name+".download-*")
	if err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	tmpPath := tmp.Name()
	installed := false
	defer func() {
		if !installed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	if runtime.GOOS == "windows" && fileExists(dest) {
		old := dest + ".old"
		_ = os.Remove(old)
		if err := os.Rename(dest, old); err != nil {
			return fmt.Errorf("download %s: %w", name, err)
		}
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	installed = true
	fmt.Fprintf(out, "Installed %s %s to %s\n", name, rel.Tag, dest)
	return nil
}

func ensureBinaries(p Plan, sourceRoot string, out, errW io.Writer) error {
	if p.SourceKind == "local" && commandExists("go") && fileExists(filepath.Join(sourceRoot, "Makefile")) {
		return installManagedBinaries(sourceRoot, p.Mode, out, errW)
	}
	if p.LocalForced && p.BinariesAction == "install" {
		return fmt.Errorf("--local requires Go and a Makefile in the clone to build binaries")
	}
	if p.SourceKind == "local" {
		fmt.Fprintln(errW, "Warning: Go not available; downloading release binaries instead.")
	}
	platform, err := detectPlatform()
	if err != nil {
		return err
	}
	rel, err := p.release()
	if err != nil {
		return err
	}
	for _, name := range managedBinaries {
		installed := binaryInstalledVersion(binTarget(), name)
		if !isExecutable(managedBinaryPath(binTarget(), name)) || !versionsMatch(installed, rel.Tag) {
			if err := downloadReleaseBinary(p.Remote, rel, name, platform, out); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(out, "%s is up to date (%s)\n", name, rel.Tag)
		}
	}
	return nil
}

func installManagedBinaries(sourceRoot, mode string, out, errW io.Writer) error {
	if !commandExists("go") {
		return fmt.Errorf("missing required command: go")
	}
	ver, err := localBinarySourceVersion(sourceRoot)
	if err != nil {
		return err
	}
	cmd := exec.Command("make", "-C", sourceRoot, "cuse", "db-query", "toolkit", "VERSION="+ver)
	cmd.Stdout = out
	cmd.Stderr = errW
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("make cuse db-query: %w", err)
	}
	for _, name := range managedBinaries {
		src := filepath.Join(sourceRoot, binSourceDir, name)
		dest := filepath.Join(binTarget(), name)
		if !fileExists(src) {
			return fmt.Errorf("built binary missing: %s", src)
		}
		_ = os.RemoveAll(dest)
		if mode == "link" {
			if err := safeSymlink(src, dest, errW); err != nil {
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
		fmt.Fprintf(out, "Linked binaries from %s/%s into %s\n", sourceRoot, binSourceDir, binTarget())
	} else {
		fmt.Fprintf(out, "Built binaries from local source into %s\n", binTarget())
	}
	return nil
}

// Uninstall removes global toolkit paths. Purge project rules prints a Phase-2 warning.
func Uninstall(purgeProjectRules bool) error {
	if purgeProjectRules {
		if err := rules.PurgeAll(catalog.DefaultToolkitDir()); err != nil {
			return fmt.Errorf("purge project rules: %w", err)
		}
	}
	for _, resource := range resourceTypes {
		target := filepath.Join(cursorDir(), resource, repoName)
		_ = os.RemoveAll(target)
	}
	_ = os.RemoveAll(binTarget())
	fmt.Fprintf(os.Stdout, "Removed %s/{commands,skills,agents}/%s.\n", cursorDir(), repoName)
	fmt.Fprintf(os.Stdout, "Removed %s.\n", binTarget())
	if !purgeProjectRules {
		fmt.Fprintln(os.Stdout, "")
		fmt.Fprintln(os.Stdout, "Project rules under .cursor/rules/ai-toolkit/ were not removed.")
		fmt.Fprintln(os.Stdout, "Run toolkit uninstall --purge-project-rules for full cleanup.")
	}
	return nil
}

func migrateLegacyBinTarget(out io.Writer) error {
	target := binTarget()
	if !isSymlink(target) {
		return nil
	}
	legacyLink, err := os.Readlink(target)
	if err != nil {
		return fmt.Errorf("read legacy link: %w", err)
	}
	if !filepath.IsAbs(legacyLink) {
		legacyLink = filepath.Join(filepath.Dir(target), legacyLink)
	}
	fmt.Fprintf(out, "Migrating legacy install: %s pointed at scripts/; converting to a real directory.\n", target)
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
	if err := os.Remove(target); err != nil {
		return fmt.Errorf("remove legacy link: %w", err)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	for _, base := range []string{"projects.registry", "install-manifest.json", "rules-source", ".env"} {
		src := filepath.Join(tmp, base)
		if !exists(src) {
			continue
		}
		if err := moveOrCopy(src, filepath.Join(target, base)); err != nil {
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

func safeSymlink(src, dest string, errW io.Writer) error {
	if src == "" || dest == "" {
		return fmt.Errorf("safe_symlink: missing path")
	}
	if pathsSame(src, dest) {
		if errW == nil {
			errW = io.Discard
		}
		fmt.Fprintf(errW, "Warning: skipping self-symlink at %s\n", dest)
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

// layoutSummary returns a stable string describing the installed tree (tests).
func layoutSummary() (string, error) {
	cursor := cursorDir()
	var lines []string
	for _, resource := range resourceTypes {
		p := filepath.Join(cursor, resource, repoName)
		lines = append(lines, describePath(p, resource+"/ai-toolkit"))
	}
	bin := binTarget()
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
