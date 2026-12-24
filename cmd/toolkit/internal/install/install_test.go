package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
	"github.com/hydronica/trial"
)

func prepHome() (home string, restore func(), err error) {
	home, err = os.MkdirTemp("", "toolkit-home-*")
	if err != nil {
		return "", nil, err
	}
	oldHome := os.Getenv("HOME")
	oldProfile := os.Getenv("USERPROFILE")
	if err := os.Setenv("HOME", home); err != nil {
		_ = os.RemoveAll(home)
		return "", nil, err
	}
	if err := os.Setenv("USERPROFILE", home); err != nil {
		_ = os.Setenv("HOME", oldHome)
		_ = os.RemoveAll(home)
		return "", nil, err
	}
	return home, func() {
		_ = os.Setenv("HOME", oldHome)
		_ = os.Setenv("USERPROFILE", oldProfile)
		_ = os.RemoveAll(home)
	}, nil
}

func offlineGitHub() remote.GitHubRemote {
	return remote.GitHubRemote{
		APIBase:    "http://127.0.0.1:0",
		CodeLoad:   "http://127.0.0.1:0",
		Repo:       remote.GitHubRepo,
		HTTPClient: http.DefaultClient,
	}
}

type runProfile struct {
	Kind       string
	StdoutLeak string
	AutoUpdate bool
	Projects   int
}

func TestRun(t *testing.T) {
	type input struct {
		Mode          string
		Legacy        bool
		LegacyCatalog bool
		Online        bool
	}
	// Binaries are always real files in ~/.cursor/ai-toolkit; link mode applies to Cursor assets only.
	binaryLayoutLines := []string{
		"cuse: file",
		"db-query: file",
		"toolkit: file",
	}
	linkAssetLines := []string{
		"commands/ai-toolkit: link",
		"skills/ai-toolkit: link",
		"agents/ai-toolkit: link",
		"rules-source: link",
	}
	copyAssetLines := []string{
		"commands/ai-toolkit: dir",
		"skills/ai-toolkit: dir",
		"agents/ai-toolkit: dir",
		"rules-source: dir",
	}

	fn := func(in input) (runProfile, error) {
		home, restore, err := prepHome()
		if err != nil {
			return runProfile{}, err
		}
		defer restore()
		silence := discardStdio(t)
		defer silence()

		// Regression: auto-update passes io.Discard as Out, so nothing in Run
		// may write to the real os.Stdout (it corrupts e.g. `branch --json`).
		var outBuf, errBuf bytes.Buffer
		runCaptured := func(p Plan) (string, error) {
			r, w, err := os.Pipe()
			if err != nil {
				return "", err
			}
			oldOut := os.Stdout
			os.Stdout = w
			_, runErr := Run(p, RunOpts{Out: &outBuf, Err: &errBuf})
			_ = w.Close()
			os.Stdout = oldOut
			leaked, err := io.ReadAll(r)
			_ = r.Close()
			if err != nil {
				return "", err
			}
			return string(leaked), runErr
		}

		if in.Online {
			srv := startFakeGitHub(t, home)
			defer srv.Close()
			gh := remote.GitHubRemote{
				APIBase:    srv.URL,
				CodeLoad:   srv.URL + "/codeload",
				Repo:       remote.GitHubRepo,
				HTTPClient: srv.Client(),
			}
			work, err := os.MkdirTemp("", "toolkit-work-*")
			if err != nil {
				return runProfile{}, err
			}
			defer os.RemoveAll(work)
			restoreWork := chdir(t, work)
			defer restoreWork()
			p, err := MakePlan(Snapshot{}, gh, false)
			if err != nil {
				return runProfile{}, err
			}
			p.SourceKind = "online"
			p.SourceRoot = ""
			p.Mode = "copy"
			p.AssetsAction = "install"
			p.BinariesAction = "install"
			p.SourceCommit = p.Release.Commit
			p.SourceVersion = p.Release.Tag + "@" + p.Release.Commit[:7]
			leak, err := runCaptured(p)
			if err != nil {
				return runProfile{}, err
			}
			if !strings.Contains(outBuf.String(), "Downloading cuse") || !strings.Contains(outBuf.String(), "Cursor attribution:") {
				return runProfile{}, fmt.Errorf("run output missing download/attribution in configured writer:\n%s", outBuf.String())
			}
			sum, err := layoutSummary()
			if err != nil {
				return runProfile{}, err
			}
			if !strings.Contains(sum, "commands/ai-toolkit") {
				return runProfile{}, fmt.Errorf("online missing commands: %s", sum)
			}
			if !strings.Contains(sum, "cuse: file") {
				return runProfile{}, fmt.Errorf("online missing cuse binary file in: %s", sum)
			}
			return runProfile{Kind: "ONLINE", StdoutLeak: leak}, nil
		}

		src, err := copyFixtureRepo(home, "ai-toolkit")
		if err != nil {
			return runProfile{}, err
		}
		restoreCwd := chdir(t, src)
		defer restoreCwd()

		if in.Legacy {
			cursor := filepath.Join(home, ".cursor")
			_ = os.MkdirAll(cursor, 0o755)
			legacyDir := filepath.Join(src, "legacy-install-dir")
			_ = os.MkdirAll(legacyDir, 0o755)
			registry, manifest := "registry\n", "{}\n"
			if in.LegacyCatalog {
				registry = "/tmp/legacy-project|auto|link\n"
				manifest = "{\"auto_update\":false}\n"
			}
			_ = os.WriteFile(filepath.Join(legacyDir, "projects.registry"), []byte(registry), 0o644)
			_ = os.WriteFile(filepath.Join(legacyDir, "install-manifest.json"), []byte(manifest), 0o644)
			_ = os.WriteFile(filepath.Join(legacyDir, ".env"), []byte("X=1\n"), 0o644)
			_ = os.Symlink("cuse", filepath.Join(legacyDir, "cuse.self"))
			_ = os.RemoveAll(filepath.Join(cursor, "ai-toolkit"))
			if err := os.Symlink(legacyDir, filepath.Join(cursor, "ai-toolkit")); err != nil {
				return runProfile{}, err
			}
			if in.LegacyCatalog {
				// Mirror Update: catalog migration writes catalog.json
				// through the legacy symlink before Run converts it.
				if err := EnsureCatalogJSON(filepath.Join(home, ".cursor", "ai-toolkit")); err != nil {
					return runProfile{}, err
				}
			}
		}

		p, err := MakePlan(Snapshot{Mode: in.Mode}, offlineGitHub(), false)
		if err != nil {
			return runProfile{}, err
		}
		leak, err := runCaptured(p)
		if err != nil {
			return runProfile{}, err
		}
		if !strings.Contains(outBuf.String(), "Built binaries from local source") {
			return runProfile{}, fmt.Errorf("run output missing build line in configured writer:\n%s", outBuf.String())
		}

		sum, err := layoutSummary()
		if err != nil {
			return runProfile{}, err
		}
		if in.Legacy {
			bin := filepath.Join(home, ".cursor", "ai-toolkit")
			if isSymlink(bin) {
				return runProfile{}, fmt.Errorf("bin target still symlink")
			}
			for _, f := range []string{"projects.registry", "install-manifest.json", ".env"} {
				if !fileExists(filepath.Join(bin, f)) && !exists(filepath.Join(bin, f)) {
					return runProfile{}, fmt.Errorf("missing preserved %s", f)
				}
			}
			if !strings.Contains(sum, "commands/ai-toolkit: link") {
				return runProfile{}, fmt.Errorf("legacy link assets: %s", sum)
			}
			if in.LegacyCatalog {
				state, err := catalog.LoadState(bin)
				if err != nil {
					return runProfile{}, err
				}
				return runProfile{Kind: "LEGACY_CATALOG", StdoutLeak: leak, AutoUpdate: state.AutoUpdate, Projects: len(state.Projects)}, nil
			}
			return runProfile{Kind: "LEGACY", StdoutLeak: leak}, nil
		}
		bin := binTarget()
		for _, shim := range legacyShims {
			if !fileExists(filepath.Join(bin, shim.file)) {
				return runProfile{}, fmt.Errorf("missing legacy shim %s", shim.file)
			}
		}
		prBody, err := os.ReadFile(filepath.Join(bin, "pr_sum.sh"))
		if err != nil || !strings.Contains(string(prBody), "exec toolkit pr") {
			return runProfile{}, fmt.Errorf("pr_sum.sh missing forward: %v", err)
		}
		for _, line := range binaryLayoutLines {
			if !strings.Contains(sum, line) {
				return runProfile{}, fmt.Errorf("bin layout missing %q in:\n%s", line, sum)
			}
		}
		if in.Mode == "link" {
			for _, line := range linkAssetLines {
				if !strings.Contains(sum, line) {
					return runProfile{}, fmt.Errorf("link assets missing %q in:\n%s", line, sum)
				}
			}
			return runProfile{Kind: "LINK", StdoutLeak: leak}, nil
		}
		for _, line := range copyAssetLines {
			if !strings.Contains(sum, line) {
				return runProfile{}, fmt.Errorf("copy assets missing %q in:\n%s", line, sum)
			}
		}
		return runProfile{Kind: "COPY", StdoutLeak: leak}, nil
	}

	// Regression: EnsureCatalogJSON creates catalog.json in the legacy
	// symlink target, then Run converts that symlink to a real directory.
	// Conversion must preserve catalog.json so registered projects and
	// auto_update survive the update.
	cases := trial.Cases[input, runProfile]{
		"link layout":      {Input: input{Mode: "link"}, Expected: runProfile{Kind: "LINK"}},
		"copy layout":      {Input: input{Mode: "copy"}, Expected: runProfile{Kind: "COPY"}},
		"legacy migration": {Input: input{Mode: "link", Legacy: true}, Expected: runProfile{Kind: "LEGACY"}},
		"legacy migration preserves catalog": {
			Input:    input{Mode: "link", Legacy: true, LegacyCatalog: true},
			Expected: runProfile{Kind: "LEGACY_CATALOG", Projects: 1},
		},
		"online copy with httptest": {Input: input{Mode: "copy", Online: true}, Expected: runProfile{Kind: "ONLINE"}},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestUninstall(t *testing.T) {
	type input struct {
		Purge bool
	}
	fn := func(in input) (string, error) {
		home, restore, err := prepHome()
		if err != nil {
			return "", err
		}
		defer restore()
		src, err := copyFixtureRepo(home, "ai-toolkit")
		if err != nil {
			return "", err
		}
		restoreCwd := chdir(t, src)
		defer restoreCwd()
		silence := discardStdio(t)
		defer silence()

		if _, err := fabricateInstalledLayout(home, src, "copy", Snapshot{}); err != nil {
			return "", err
		}

		if in.Purge {
			proj := filepath.Join(home, "myapp")
			if err := os.MkdirAll(filepath.Join(proj, ".cursor", "rules", "ai-toolkit"), 0o755); err != nil {
				return "", err
			}
			state := catalog.State{
				Projects: []catalog.Project{{Path: proj}},
			}
			if err := catalog.SaveState(catalog.DefaultToolkitDir(), state); err != nil {
				return "", err
			}
		}

		if err := Uninstall(in.Purge); err != nil {
			return "", err
		}

		sum, err := layoutSummary()
		if err != nil {
			return "", err
		}
		out := "removed"
		if !strings.Contains(sum, "commands/ai-toolkit: missing") {
			return "", fmt.Errorf("commands not removed: %s", sum)
		}
		if !strings.Contains(sum, "ai-toolkit missing") {
			return "", fmt.Errorf("bin target not removed: %s", sum)
		}
		if in.Purge {
			target := filepath.Join(home, "myapp", ".cursor", "rules", "ai-toolkit")
			if _, err := os.Stat(target); err == nil {
				return "", fmt.Errorf("project rules not purged: %s", target)
			}
			out = "removed+purged"
		}
		return out, nil
	}
	cases := trial.Cases[input, string]{
		"global uninstall": {
			Input:    input{Purge: false},
			Expected: "removed",
		},
		"purge-project-rules purges registered projects": {
			Input:    input{Purge: true},
			Expected: "removed+purged",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestInstallLegacyShims(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("legacy shell shims require a Unix shell")
	}
	type input struct {
		Now              time.Time
		RunPRHelp        bool
		BrokenLink       bool
		StaleScripts     bool
		StaleScriptLinks bool
	}
	type expected struct {
		ShimCount int
		PRHelpOK  bool
	}

	fn := func(in input) (expected, error) {
		home, restore, err := prepHome()
		if err != nil {
			return expected{}, err
		}
		defer restore()

		bin := filepath.Join(home, ".cursor", "ai-toolkit")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			return expected{}, err
		}
		_ = os.WriteFile(filepath.Join(bin, "catalog.json"), []byte("{}\n"), 0o644)
		_ = os.WriteFile(filepath.Join(bin, ".env"), []byte("X=1\n"), 0o644)
		if in.BrokenLink {
			for _, shim := range legacyShims {
				if err := os.Symlink(filepath.Join(bin, "missing", shim.file), filepath.Join(bin, shim.file)); err != nil {
					return expected{}, err
				}
			}
		}
		if in.StaleScripts {
			for _, name := range staleBinInstallFiles {
				_ = os.WriteFile(filepath.Join(bin, name), []byte("# stale\n"), 0o644)
			}
		}
		if in.StaleScriptLinks {
			for _, name := range staleBinInstallFiles {
				if err := os.Symlink(filepath.Join(bin, "missing-scripts", name), filepath.Join(bin, name)); err != nil {
					return expected{}, err
				}
			}
		}
		if err := installLegacyShims(bin, in.Now, io.Discard); err != nil {
			return expected{}, err
		}
		count := 0
		for _, shim := range legacyShims {
			if fileExists(filepath.Join(bin, shim.file)) {
				count++
			}
		}
		if !fileExists(filepath.Join(bin, "catalog.json")) || !fileExists(filepath.Join(bin, ".env")) {
			return expected{}, fmt.Errorf("preserved files missing")
		}
		if in.StaleScripts || in.StaleScriptLinks {
			for _, name := range staleBinInstallFiles {
				if exists(filepath.Join(bin, name)) {
					return expected{}, fmt.Errorf("stale file still present: %s", name)
				}
			}
		}
		out := expected{ShimCount: count}
		if !in.RunPRHelp {
			return out, nil
		}
		toolkitStub := filepath.Join(bin, "toolkit")
		if err := writeStubBinary(toolkitStub, "test-ver"); err != nil {
			return expected{}, err
		}
		cmd := exec.Command(filepath.Join(bin, "pr_sum.sh"), "-help")
		cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		stderr, err := cmd.CombinedOutput()
		if err != nil {
			return expected{}, fmt.Errorf("pr_sum.sh: %w\n%s", err, stderr)
		}
		if !strings.Contains(string(stderr), "Deprecated") || !strings.Contains(string(stderr), "toolkit pr") {
			return expected{}, fmt.Errorf("pr_sum stderr missing deprecation: %s", stderr)
		}
		out.PRHelpOK = true
		return out, nil
	}

	before := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	atCutoff := legacyShimCutoff

	cases := trial.Cases[input, expected]{
		"before cutoff writes shims": {
			Input:    input{Now: before},
			Expected: expected{ShimCount: len(legacyShims)},
		},
		"at cutoff removes shims": {
			Input:    input{Now: atCutoff},
			Expected: expected{ShimCount: 0},
		},
		"pr_sum forwards to toolkit": {
			Input:    input{Now: before, RunPRHelp: true},
			Expected: expected{ShimCount: len(legacyShims), PRHelpOK: true},
		},
		"replaces broken shim symlinks": {
			Input:    input{Now: before, BrokenLink: true},
			Expected: expected{ShimCount: len(legacyShims)},
		},
		"removes stale install helper scripts": {
			Input:    input{Now: before, StaleScripts: true},
			Expected: expected{ShimCount: len(legacyShims)},
		},
		"removes stale install helper symlinks": {
			Input:    input{Now: before, StaleScriptLinks: true},
			Expected: expected{ShimCount: len(legacyShims)},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestReleaseAssetName(t *testing.T) {
	fn := func(in struct{ bin, tag, plat string }) (string, error) {
		return releaseAssetName(in.bin, in.tag, in.plat), nil
	}
	cases := trial.Cases[struct{ bin, tag, plat string }, string]{
		"cuse online asset": {
			Input:    struct{ bin, tag, plat string }{"cuse", "v1.2.3", "darwin_arm64"},
			Expected: "cuse_1.2.3_darwin_arm64",
		},
		"toolkit windows asset": {
			Input:    struct{ bin, tag, plat string }{"toolkit", "v1.2.3", "windows_amd64"},
			Expected: "toolkit_1.2.3_windows_amd64.exe",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestDownloadReleaseBinary(t *testing.T) {
	// Regression: the Go downloader installed release binaries without
	// verifying the per-binary checksum file that GoReleaser publishes
	// (cuse_checksums.txt, db-query_checksums.txt, toolkit_checksums.txt).
	// Missing or mismatched checksums must fail closed and leave the
	// installed binary untouched.
	type input struct {
		Name string
		Sums string // ok|missing-asset|missing-entry|mismatch
	}
	type expected struct {
		Content string
		Failed  bool
	}
	stub := []byte("#!/bin/sh\necho stub\n")
	const sentinel = "sentinel\n"

	fn := func(in input) (expected, error) {
		_, restore, err := prepHome()
		if err != nil {
			return expected{}, err
		}
		defer restore()

		platform, err := detectPlatform()
		if err != nil {
			return expected{}, err
		}
		asset := releaseAssetName(in.Name, "v1.2.3", platform)
		sum := sha256.Sum256(stub)
		wantSum := hex.EncodeToString(sum[:])
		entryName := asset
		switch in.Sums {
		case "mismatch":
			wantSum = strings.Repeat("0", 64)
		case "missing-entry":
			entryName = "other_1.2.3_" + platform
		}

		mux := http.NewServeMux()
		mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "_checksums.txt") {
				_, _ = fmt.Fprintf(w, "%s  %s\n", wantSum, entryName)
				return
			}
			_, _ = w.Write(stub)
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()

		assets := map[string]string{asset: srv.URL + "/download/" + asset}
		if in.Sums != "missing-asset" {
			sumsName := in.Name + "_checksums.txt"
			assets[sumsName] = srv.URL + "/download/" + sumsName
		}

		dest := managedBinaryPath(binTarget(), in.Name)
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return expected{}, err
		}
		if err := os.WriteFile(dest, []byte(sentinel), 0o755); err != nil {
			return expected{}, err
		}

		gh := remote.GitHubRemote{HTTPClient: srv.Client()}
		rel := remote.Release{Tag: "v1.2.3", Assets: assets}
		dlErr := downloadReleaseBinary(gh, rel, in.Name, platform, io.Discard)
		data, err := os.ReadFile(dest)
		if err != nil {
			return expected{}, err
		}
		return expected{Content: string(data), Failed: dlErr != nil}, nil
	}

	cases := trial.Cases[input, expected]{
		"cuse installs with correct checksum": {
			Input:    input{Name: "cuse", Sums: "ok"},
			Expected: expected{Content: string(stub)},
		},
		"db-query installs with correct checksum": {
			Input:    input{Name: "db-query", Sums: "ok"},
			Expected: expected{Content: string(stub)},
		},
		"toolkit installs with correct checksum": {
			Input:    input{Name: "toolkit", Sums: "ok"},
			Expected: expected{Content: string(stub)},
		},
		"missing checksum asset fails closed": {
			Input:    input{Name: "toolkit", Sums: "missing-asset"},
			Expected: expected{Content: sentinel, Failed: true},
		},
		"missing checksum entry fails closed": {
			Input:    input{Name: "cuse", Sums: "missing-entry"},
			Expected: expected{Content: sentinel, Failed: true},
		},
		"checksum mismatch fails closed": {
			Input:    input{Name: "toolkit", Sums: "mismatch"},
			Expected: expected{Content: sentinel, Failed: true},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

// --- fixtures ---

var (
	installTemplateOnce sync.Once
	installTemplateRoot string
	installTemplateErr  error
)

func installTemplate() (string, error) {
	installTemplateOnce.Do(func() {
		dir, err := os.MkdirTemp("", "install-template-*")
		if err != nil {
			installTemplateErr = err
			return
		}
		if err := populateFixtureTree(dir); err != nil {
			installTemplateErr = err
			return
		}
		cmd := exec.Command("git", "-c", "init.templateDir=", "init", "--initial-branch=main")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			installTemplateErr = fmt.Errorf("git init: %w\n%s", err, out)
			return
		}
		for _, args := range [][]string{
			{"config", "user.email", "test@example.com"},
			{"config", "user.name", "test"},
			{"add", "."},
			{"commit", "-m", "init"},
		} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				installTemplateErr = fmt.Errorf("git %v: %w\n%s", args, err, out)
				return
			}
		}
		installTemplateRoot = dir
	})
	return installTemplateRoot, installTemplateErr
}

func populateFixtureTree(root string) error {
	for _, d := range []string{"commands", "skills", "agents", "rules", "cmd/cuse", "cmd/db-query", "cmd/toolkit"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			return err
		}
	}
	_ = os.WriteFile(filepath.Join(root, "commands", "hello.md"), []byte("# hi\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "skills", "s.md"), []byte("s\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "agents", "a.md"), []byte("a\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "rules", "agent-behavior.mdc"), []byte("rule\n"), 0o644)
	mainSrc := `package main

import (
	"fmt"
	"os"
)

var version = "dev"

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "-version" {
		fmt.Println(version)
	}
}
`
	for _, name := range managedBinaries {
		cmdDir := filepath.Join(root, "cmd", name)
		if err := os.WriteFile(filepath.Join(cmdDir, "main.go"), []byte(mainSrc), 0o644); err != nil {
			return err
		}
		modPath := "fixture/" + strings.ReplaceAll(name, "-", "")
		mod := "module " + modPath + "\n\ngo 1.22\n"
		if err := os.WriteFile(filepath.Join(cmdDir, "go.mod"), []byte(mod), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func gitCommitAll(src, msg string) error {
	if err := runGitIn(src, "add", "-A"); err != nil {
		return err
	}
	out, err := exec.Command("git", "-C", src, "status", "--porcelain").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(out)) == "" {
		return nil
	}
	return runGitIn(src, "commit", "-m", msg)
}

func gitTopLevel(src string) (string, error) {
	out, err := exec.Command("git", "-C", src, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func runGitIn(src string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", src}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return nil
}

func copyFixtureRepo(home, name string) (string, error) {
	tpl, err := installTemplate()
	if err != nil {
		return "", err
	}
	root := filepath.Join(home, "src", name)
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
		return "", err
	}
	if err := os.CopyFS(root, os.DirFS(tpl)); err != nil {
		return "", err
	}
	return root, nil
}

func writeStubBinary(path, version string) error {
	content := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"-version\" ]; then echo %s; exit 0; fi\nexit 0\n", version)
	return os.WriteFile(path, []byte(content), 0o755)
}

func fabricateInstalledLayout(home, src, mode string, seed Snapshot) (Snapshot, error) {
	srcRoot, err := gitTopLevel(src)
	if err != nil {
		return Snapshot{}, err
	}
	src = srcRoot
	commit, version, err := sourceIdentity(src, "local", remote.Release{})
	if err != nil {
		return Snapshot{}, err
	}
	if seed.Commit != "" && seed.Commit != commit {
		commit = seed.Commit
	}
	if seed.Mode != "" {
		mode = seed.Mode
	}
	commit, version, err = sourceIdentity(src, "local", remote.Release{})
	if err != nil {
		return Snapshot{}, err
	}
	binVer, err := localBinarySourceVersion(src)
	if err != nil {
		return Snapshot{}, err
	}
	binaries := map[string]string{}
	for _, name := range managedBinaries {
		binaries[name] = binVer
	}
	snap := Snapshot{
		Version:     version,
		Commit:      commit,
		Source:      "local",
		Mode:        mode,
		SourceRoot:  src,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
		Binaries:    binaries,
	}
	if seed.Source != "" {
		snap.Source = seed.Source
	}

	cursor := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(filepath.Join(cursor, "ai-toolkit"), 0o755); err != nil {
		return Snapshot{}, err
	}
	installResource := func(resource string) error {
		target := filepath.Join(cursor, resource, repoName)
		_ = os.RemoveAll(target)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		srcRes := filepath.Join(src, resource)
		if mode == "link" {
			return safeSymlink(srcRes, target, os.Stderr)
		}
		return copyDir(srcRes, target)
	}
	for _, resource := range resourceTypes {
		if err := installResource(resource); err != nil {
			return Snapshot{}, err
		}
	}
	_ = os.RemoveAll(rulesTarget())
	rulesSrc := filepath.Join(src, rulesDir)
	if mode == "link" {
		if err := safeSymlink(rulesSrc, rulesTarget(), os.Stderr); err != nil {
			return Snapshot{}, err
		}
	} else if err := copyDir(rulesSrc, rulesTarget()); err != nil {
		return Snapshot{}, err
	}
	if err := buildManagedBinaries(src, binTarget(), binVer, io.Discard, io.Discard); err != nil {
		return Snapshot{}, err
	}

	if err := installLegacyShims(binTarget(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), io.Discard); err != nil {
		return Snapshot{}, err
	}

	st := catalog.State{
		Version:     snap.Version,
		Commit:      snap.Commit,
		Source:      snap.Source,
		Mode:        snap.Mode,
		InstalledAt: snap.InstalledAt,
		Binaries:    snap.Binaries,
		SourceRoot:  snap.SourceRoot,
	}
	if err := catalog.SaveState(binTarget(), st); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

var testChdirMu sync.Mutex

func chdir(t *testing.T, dir string) func() {
	t.Helper()
	testChdirMu.Lock()
	cwd, err := os.Getwd()
	if err != nil {
		testChdirMu.Unlock()
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		testChdirMu.Unlock()
		t.Fatal(err)
	}
	return func() {
		_ = os.Chdir(cwd)
		testChdirMu.Unlock()
	}
}

func discardStdio(t *testing.T) func() {
	t.Helper()
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = devNull, devNull
	return func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		_ = devNull.Close()
	}
}

func startFakeGitHub(t *testing.T, home string) *httptest.Server {
	t.Helper()
	platform, err := detectPlatform()
	if err != nil {
		t.Fatal(err)
	}
	tag := "v9.9.9"
	commit := "abcdef1234567890abcdef1234567890abcdef12"

	srcRoot, err := copyFixtureRepo(home, "online-src")
	if err != nil {
		t.Fatal(err)
	}
	tarPath := filepath.Join(home, "repo.tar.gz")
	if err := writeTarGz(tarPath, "ai-toolkit-"+commit[:7], srcRoot); err != nil {
		t.Fatal(err)
	}
	tarBytes, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatal(err)
	}

	stubBin := []byte("#!/bin/sh\nif [ \"$1\" = \"-version\" ]; then echo " + tag + "; exit 0; fi\n")

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/"+remote.GitHubRepo+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		assets := []map[string]string{}
		for _, name := range managedBinaries {
			asset := releaseAssetName(name, tag, platform)
			assets = append(assets, map[string]string{
				"name":                 asset,
				"browser_download_url": "http://" + r.Host + "/download/" + asset,
			})
			sumsName := name + "_checksums.txt"
			assets = append(assets, map[string]string{
				"name":                 sumsName,
				"browser_download_url": "http://" + r.Host + "/download/" + sumsName,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": tag,
			"assets":   assets,
		})
	})
	mux.HandleFunc("/repos/"+remote.GitHubRepo+"/commits/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"sha": commit})
	})
	mux.HandleFunc("/codeload/"+remote.GitHubRepo+"/tar.gz/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarBytes)
	})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		if strings.HasSuffix(r.URL.Path, "_checksums.txt") {
			base := path.Base(r.URL.Path)
			binName := strings.TrimSuffix(base, "_checksums.txt")
			sum := sha256.Sum256(stubBin)
			_, _ = fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(sum[:]), releaseAssetName(binName, tag, platform))
			return
		}
		_, _ = w.Write(stubBin)
	})
	return httptest.NewServer(mux)
}

func writeTarGz(outPath, topName, srcRoot string) error {
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	return filepath.Walk(srcRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		name := filepath.Join(topName, rel)
		if info.IsDir() {
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			hdr.Name = name + "/"
			return tw.WriteHeader(hdr)
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = name
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = tw.Write(data)
		return err
	})
}
