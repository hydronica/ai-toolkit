package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
	old := os.Getenv("HOME")
	if err := os.Setenv("HOME", home); err != nil {
		_ = os.RemoveAll(home)
		return "", nil, err
	}
	return home, func() {
		_ = os.Setenv("HOME", old)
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

func TestMakePlan(t *testing.T) {
	type input struct {
		Mode       string
		Prior      Snapshot
		RepairBin  bool
		Local      bool
		OffBranch  bool
		LeaveClone   bool // chdir to home so cwd is not the fixture clone
		ErrSubstring string
	}
	type expected struct {
		AssetsAction   string
		BinariesAction string
		SourceKind     string
		ErrSubstring   string
	}

	fn := func(in input) (expected, error) {
		home, restore, err := prepHome()
		if err != nil {
			return expected{}, err
		}
		defer restore()
		src, err := copyFixtureRepo(home, "ai-toolkit")
		if err != nil {
			return expected{}, err
		}
		if in.LeaveClone {
			restoreCwd := chdir(t, home)
			defer restoreCwd()
		} else {
			restoreCwd := chdir(t, src)
			defer restoreCwd()
		}
		silence := discardStdio(t)
		defer silence()

		if in.OffBranch {
			if err := runGitUpdate(src, "checkout", "-b", "feature"); err != nil {
				return expected{}, err
			}
		}

		if in.Prior.Commit != "" {
			if _, err := fabricateInstalledLayout(home, src, in.Mode, Snapshot{}); err != nil {
				return expected{}, err
			}
			if in.RepairBin {
				_ = os.Remove(filepath.Join(binTarget(), "cuse"))
			}
		}

		prior := in.Prior
		if prior.Commit == "SAME" {
			commit, version, err := sourceIdentity(src, "local", remote.Release{})
			if err != nil {
				return expected{}, err
			}
			prior.Commit = commit
			prior.Version = version
			prior.Source = "local"
			prior.SourceRoot = src
			if prior.Mode == "" {
				prior.Mode = in.Mode
			}
			if prior.Binaries == nil {
				prior.Binaries = map[string]string{}
				for _, name := range managedBinaries {
					prior.Binaries[name] = binaryInstalledVersion(binTarget(), name)
				}
			}
		}
		p, err := MakePlan(prior, offlineGitHub(), in.Local)
		if err != nil {
			if in.ErrSubstring != "" {
				if strings.Contains(err.Error(), in.ErrSubstring) {
					return expected{ErrSubstring: in.ErrSubstring}, nil
				}
				return expected{}, fmt.Errorf("got err %q want substring %q", err, in.ErrSubstring)
			}
			return expected{}, err
		}
		if in.ErrSubstring != "" {
			return expected{}, fmt.Errorf("expected error containing %q", in.ErrSubstring)
		}
		return expected{
			AssetsAction:   p.AssetsAction,
			BinariesAction: p.BinariesAction,
			SourceKind:     p.SourceKind,
		}, nil
	}

	cases := trial.Cases[input, expected]{
		"skip unchanged": {
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "link", Source: "local"}},
			Expected: expected{AssetsAction: "skip", BinariesAction: "skip", SourceKind: "local"},
		},
		"mode change in catalog reinstalls": {
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "copy", Source: "local"}},
			Expected: expected{AssetsAction: "repair", BinariesAction: "skip", SourceKind: "local"},
		},
		"repair missing binary": {
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "link", Source: "local"}, RepairBin: true},
			Expected: expected{AssetsAction: "repair", BinariesAction: "install", SourceKind: "local"},
		},
		"install when no prior": {
			Input:    input{Mode: "link", Prior: Snapshot{}},
			Expected: expected{AssetsAction: "install", BinariesAction: "install", SourceKind: "local"},
		},
		"local on feature branch": {
			Input:    input{Mode: "link", Prior: Snapshot{}, Local: true, OffBranch: true},
			Expected: expected{AssetsAction: "install", BinariesAction: "install", SourceKind: "local"},
		},
		"local requires clone": {
			Input:    input{Local: true, LeaveClone: true, ErrSubstring: "--local requires a local ai-toolkit clone"},
			Expected: expected{ErrSubstring: "--local requires a local ai-toolkit clone"},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

type runProfile struct {
	Kind       string
	StdoutLeak string
}

func TestRun(t *testing.T) {
	type input struct {
		Mode   string
		Legacy bool
		Online bool
	}
	linkLines := []string{
		"commands/ai-toolkit: link",
		"skills/ai-toolkit: link",
		"agents/ai-toolkit: link",
		"rules-source: link",
		"cuse: link",
		"db-query: link",
		"toolkit: link",
	}
	copyLines := []string{
		"commands/ai-toolkit: dir",
		"skills/ai-toolkit: dir",
		"agents/ai-toolkit: dir",
		"rules-source: dir",
		"cuse: file",
		"db-query: file",
		"toolkit: file",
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
			if !strings.Contains(sum, "cuse: file") && !strings.Contains(sum, "cuse: link") {
				return runProfile{}, fmt.Errorf("online missing cuse in: %s", sum)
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
			scripts := filepath.Join(src, "scripts")
			_ = os.WriteFile(filepath.Join(scripts, "projects.registry"), []byte("registry\n"), 0o644)
			_ = os.WriteFile(filepath.Join(scripts, "install-manifest.json"), []byte("{}\n"), 0o644)
			_ = os.WriteFile(filepath.Join(scripts, ".env"), []byte("X=1\n"), 0o644)
			_ = os.Symlink("cuse", filepath.Join(scripts, "cuse.self"))
			_ = os.RemoveAll(filepath.Join(cursor, "ai-toolkit"))
			if err := os.Symlink(scripts, filepath.Join(cursor, "ai-toolkit")); err != nil {
				return runProfile{}, err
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
		builtLine := "Built binaries from local source"
		if in.Mode == "link" {
			builtLine = "Linked binaries from"
		}
		if !strings.Contains(outBuf.String(), builtLine) {
			return runProfile{}, fmt.Errorf("run output missing %q in configured writer:\n%s", builtLine, outBuf.String())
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
			return runProfile{Kind: "LEGACY", StdoutLeak: leak}, nil
		}
		if in.Mode == "link" {
			for _, line := range linkLines {
				if !strings.Contains(sum, line) {
					return runProfile{}, fmt.Errorf("link missing %q in:\n%s", line, sum)
				}
			}
			return runProfile{Kind: "LINK", StdoutLeak: leak}, nil
		}
		for _, line := range copyLines {
			if !strings.Contains(sum, line) {
				return runProfile{}, fmt.Errorf("copy missing %q in:\n%s", line, sum)
			}
		}
		return runProfile{Kind: "COPY", StdoutLeak: leak}, nil
	}

	cases := trial.Cases[input, runProfile]{
		"link layout": {Input: input{Mode: "link"}, Expected: runProfile{Kind: "LINK"}},
		"copy layout": {Input: input{Mode: "copy"}, Expected: runProfile{Kind: "COPY"}},
		"legacy migration": {Input: input{Mode: "link", Legacy: true}, Expected: runProfile{Kind: "LEGACY"}},
		"online copy with httptest": {Input: input{Mode: "copy", Online: true}, Expected: runProfile{Kind: "ONLINE"}},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestEnsureCatalogJSON(t *testing.T) {
	// Regression: legacy users outside a repo checkout have no migration
	// script available and may have no jq. Migration runs inside the
	// toolkit binary, so it needs neither a checkout, a script, nor jq.
	type input struct {
		Manifest string
		Registry string
	}
	fn := func(in input) (string, error) {
		home, restore, err := prepHome()
		if err != nil {
			return "", err
		}
		defer restore()
		restoreCwd := chdir(t, home)
		defer restoreCwd()
		oldPath := os.Getenv("PATH")
		_ = os.Setenv("PATH", "")
		defer func() { _ = os.Setenv("PATH", oldPath) }()

		toolkitDir := filepath.Join(home, ".cursor", "ai-toolkit")
		if err := os.MkdirAll(toolkitDir, 0o755); err != nil {
			return "", err
		}
		if in.Manifest != "" {
			if err := os.WriteFile(filepath.Join(toolkitDir, "install-manifest.json"), []byte(in.Manifest), 0o644); err != nil {
				return "", err
			}
		}
		if in.Registry != "" {
			if err := os.WriteFile(filepath.Join(toolkitDir, "projects.registry"), []byte(in.Registry), 0o644); err != nil {
				return "", err
			}
		}
		if err := EnsureCatalogJSON(toolkitDir); err != nil {
			return "", err
		}
		data, err := os.ReadFile(filepath.Join(toolkitDir, catalog.CatalogFileName))
		if os.IsNotExist(err) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	cases := trial.Cases[input, string]{
		"no legacy files no-op": {
			Input:    input{},
			Expected: "",
		},
		"registry only migrates without jq or script": {
			Input: input{Registry: "/tmp/p|auto|link\n\n   # comment\n/bad|auto|bogus\n/only|two\n|auto|copy\n/tmp/q||copy\n/tmp/r|g|copy\n"},
			Expected: `{
  "version": "",
  "commit": "",
  "source": "",
  "mode": "",
  "installed_at": "",
  "auto_update": true,
  "projects": [
    {
      "path": "/tmp/p"
    },
    {
      "path": "/tmp/r"
    }
  ]
}
`,
		},
		"manifest and registry merge": {
			Input: input{
				Manifest: `{"version":"v1.2.3","commit":"abc123","source":"local","mode":"link","installed_at":"2024-01-02T03:04:05Z","binaries":{"cuse":"v1.2.3","db-query":"v1.2.3"}}`,
				Registry: "/tmp/p|auto|link\n",
			},
			Expected: `{
  "version": "v1.2.3",
  "commit": "abc123",
  "source": "local",
  "mode": "link",
  "installed_at": "2024-01-02T03:04:05Z",
  "auto_update": true,
  "binaries": {
    "cuse": "v1.2.3",
    "db-query": "v1.2.3"
  },
  "projects": [
    {
      "path": "/tmp/p"
    }
  ]
}
`,
		},
		"manifest auto_update false preserved": {
			Input:    input{Manifest: `{"version":"v2","auto_update":false}`},
			Expected: "{\n  \"version\": \"v2\",\n  \"commit\": \"\",\n  \"source\": \"\",\n  \"mode\": \"\",\n  \"installed_at\": \"\",\n  \"auto_update\": false\n}\n",
		},
		"non-object manifest errors": {
			Input:       input{Manifest: `[1,2,3]`},
			ExpectedErr: errors.New("install-manifest.json root must be an object"),
		},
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

func TestAttribution(t *testing.T) {
	fn := func(cfg string) (string, error) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		cursor := filepath.Join(home, ".cursor")
		if err := os.MkdirAll(cursor, 0o755); err != nil {
			return "", err
		}
		cfgPath := filepath.Join(cursor, "cli-config.json")
		if cfg != "" {
			if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
				return "", err
			}
		}
		oldCfg := os.Getenv("CURSOR_CONFIG_DIR")
		oldXDG := os.Getenv("XDG_CONFIG_HOME")
		_ = os.Setenv("CURSOR_CONFIG_DIR", cursor)
		_ = os.Setenv("XDG_CONFIG_HOME", "")
		defer func() {
			_ = os.Setenv("CURSOR_CONFIG_DIR", oldCfg)
			_ = os.Setenv("XDG_CONFIG_HOME", oldXDG)
		}()

		var buf bytes.Buffer
		if aerr := Attribution(&buf); aerr != nil {
			return "", aerr
		}
		lines := []string{}
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.HasPrefix(line, "  CLI ") {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n"), nil
	}
	cases := trial.Cases[string, string]{
		"disabled via json": {
			Input: `{
  "attribution": {
    "attributeCommitsToAgent": false,
    "attributePRsToAgent": false
  }
}`,
			Expected: "  CLI commits: disabled\n  CLI PRs: disabled",
		},
		"missing config defaults enabled": {
			Input:    "",
			Expected: "  CLI commits: enabled\n  CLI PRs: enabled",
		},
		"malformed json is unknown": {
			Input:    "{not json",
			Expected: "  CLI commits: unknown (could not read cli-config.json)\n  CLI PRs: unknown (could not read cli-config.json)",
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
	for _, d := range []string{"commands", "skills", "agents", "rules", "scripts", "cmd/cuse", "cmd/db-query", "cmd/toolkit"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			return err
		}
	}
	_ = os.WriteFile(filepath.Join(root, "commands", "hello.md"), []byte("# hi\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "skills", "s.md"), []byte("s\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "agents", "a.md"), []byte("a\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "rules", "agent-behavior.mdc"), []byte("rule\n"), 0o644)
	if err := writeStubBinary(filepath.Join(root, "scripts", "cuse"), "fixture-ver"); err != nil {
		return err
	}
	if err := writeStubBinary(filepath.Join(root, "scripts", "db-query"), "fixture-ver"); err != nil {
		return err
	}
	if err := writeStubBinary(filepath.Join(root, "scripts", "toolkit"), "fixture-ver"); err != nil {
		return err
	}
	_ = os.WriteFile(filepath.Join(root, "cmd/toolkit/main.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	return os.WriteFile(filepath.Join(root, "Makefile"), []byte(`
.PHONY: cuse db-query toolkit
cuse db-query toolkit:
	@mkdir -p scripts
	@printf '#!/bin/sh\nif [ "$$1" = "-version" ]; then echo %s; exit 0; fi\n' "$(VERSION)" > scripts/$@
	@chmod +x scripts/$@
`), 0o644)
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
	content := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"-version\" ]; then echo %s; exit 0; fi\n", version)
	return os.WriteFile(path, []byte(content), 0o755)
}

func writeGitDescribeStub(path, srcRoot string) error {
	content := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"-version\" ]; then exec git -C %q describe --tags --always; fi\n", srcRoot)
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
	for _, name := range managedBinaries {
		if err := writeGitDescribeStub(filepath.Join(src, binSourceDir, name), src); err != nil {
			return Snapshot{}, err
		}
	}
	if err := gitCommitAll(src, "test: versioned stubs"); err != nil {
		return Snapshot{}, err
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
	for _, name := range managedBinaries {
		dest := filepath.Join(binTarget(), name)
		srcBin := filepath.Join(src, binSourceDir, name)
		_ = os.RemoveAll(dest)
		if mode == "link" {
			if err := safeSymlink(srcBin, dest, os.Stderr); err != nil {
				return Snapshot{}, err
			}
		} else if err := copyFile(srcBin, dest); err != nil {
			return Snapshot{}, err
		} else {
			_ = os.Chmod(dest, 0o755)
		}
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
	versionNumber := "9.9.9"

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
			asset := name + "_" + versionNumber + "_" + platform
			assets = append(assets, map[string]string{
				"name":                 asset,
				"browser_download_url": "http://" + r.Host + "/download/" + asset,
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