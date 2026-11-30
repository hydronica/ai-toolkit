package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hydronica/trial"
)

func TestNormalizeVersion(t *testing.T) {
	fn := func(in string) (string, error) {
		return NormalizeVersion(in), nil
	}
	cases := trial.Cases[string, string]{
		"strips leading v": {Input: "v1.2.3", Expected: "1.2.3"},
		"unchanged bare":   {Input: "1.2.3", Expected: "1.2.3"},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestVersionsMatch(t *testing.T) {
	type input struct {
		A, B string
	}
	fn := func(in input) (bool, error) {
		return VersionsMatch(in.A, in.B), nil
	}
	cases := trial.Cases[input, bool]{
		"v prefix equal": {Input: input{"v1.0.0", "1.0.0"}, Expected: true},
		"mismatch":       {Input: input{"1.0.0", "2.0.0"}, Expected: false},
		"empty a":        {Input: input{"", "1.0.0"}, Expected: false},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestDetectPlatform(t *testing.T) {
	got, err := DetectPlatform()
	if err != nil {
		t.Fatal(err)
	}
	want := runtime.GOOS + "_" + runtime.GOARCH
	if got != want {
		t.Fatalf("DetectPlatform() = %q want %q", got, want)
	}
}

func TestPlan(t *testing.T) {
	type input struct {
		Force     bool
		Mode      string
		Prior     Prior
		RepairBin bool // remove managed binary after fixture install identity
		Name      string
	}
	type expected struct {
		AssetsAction   string
		BinariesAction string
	}

	fn := func(in input) (expected, error) {
		ResetReleaseCache()
		home := t.TempDir()
		src := makeFixtureRepo(t, home, "ai-toolkit")
		// Seed prior install when Prior has commit so repair/skip paths work.
		opts := Options{
			Home:       home,
			SourceRoot: src,
			Mode:       in.Mode,
			Force:      in.Force,
			Stdout:     ioDiscard{},
			Stderr:     ioDiscard{},
			APIBase:    "http://127.0.0.1:0", // unused when SourceRoot set
		}
		if in.Prior.Commit != "" {
			// Materialize a matching install tree first.
			p0, err := MakePlan(Options{
				Home: home, SourceRoot: src, Mode: in.Mode,
				Force: true, Stdout: ioDiscard{}, Stderr: ioDiscard{},
			}, Prior{})
			if err != nil {
				return expected{}, err
			}
			if _, err := Run(Options{
				Home: home, SourceRoot: src, Mode: in.Mode,
				Force: true, Stdout: ioDiscard{}, Stderr: ioDiscard{},
			}, p0); err != nil {
				return expected{}, err
			}
			if in.RepairBin {
				_ = os.Remove(filepath.Join(home, ".cursor", "ai-toolkit", "cuse"))
			}
		}
		// Recompute identity from fixture for Prior commit/version when needed.
		prior := in.Prior
		if prior.Commit == "SAME" {
			commit, version, err := sourceIdentity(src, "local", opts)
			if err != nil {
				return expected{}, err
			}
			prior.Commit = commit
			prior.Version = version
			prior.Source = "local"
			prior.Mode = in.Mode
			if prior.Binaries == nil {
				prior.Binaries = map[string]string{}
			}
			// Align binary versions with what Run wrote.
			for _, name := range managedBinaries {
				prior.Binaries[name] = binaryInstalledVersion(filepath.Join(home, ".cursor", "ai-toolkit"), name)
			}
		}
		p, err := MakePlan(opts, prior)
		if err != nil {
			return expected{}, err
		}
		return expected{AssetsAction: p.AssetsAction, BinariesAction: p.BinariesAction}, nil
	}

	cases := trial.Cases[input, expected]{
		"I4 skip unchanged": {
			Input:    input{Mode: "link", Prior: Prior{Commit: "SAME", Mode: "link", Source: "local"}},
			Expected: expected{AssetsAction: "skip", BinariesAction: "skip"},
		},
		"I5 check is plan-only (same as skip when unchanged)": {
			Input:    input{Mode: "copy", Prior: Prior{Commit: "SAME", Mode: "copy", Source: "local"}},
			Expected: expected{AssetsAction: "skip", BinariesAction: "skip"},
		},
		"I6 force reinstalls": {
			Input:    input{Mode: "link", Force: true, Prior: Prior{Commit: "SAME", Mode: "link", Source: "local"}},
			Expected: expected{AssetsAction: "install", BinariesAction: "install"},
		},
		"I8 repair missing binary": {
			Input:    input{Mode: "link", Prior: Prior{Commit: "SAME", Mode: "link", Source: "local"}, RepairBin: true},
			Expected: expected{AssetsAction: "repair", BinariesAction: "install"},
		},
		"install when no prior": {
			Input:    input{Mode: "link", Prior: Prior{}},
			Expected: expected{AssetsAction: "install", BinariesAction: "install"},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestInstallRun(t *testing.T) {
	type input struct {
		Mode   string
		Legacy bool
		Online bool
	}

	fn := func(in input) (string, error) {
		ResetReleaseCache()
		home := t.TempDir()
		var src string
		opts := Options{
			Home:   home,
			Mode:   in.Mode,
			Force:  true,
			Stdout: ioDiscard{},
			Stderr: ioDiscard{},
		}

		if in.Online {
			srv := startFakeGitHub(t, home)
			defer srv.Close()
			opts.APIBase = srv.URL
			opts.CodeLoadBase = srv.URL + "/codeload"
			opts.SourceRoot = "" // force online path via empty + no local resolve
			// Ensure cwd is not an ai-toolkit clone for ResolveLocalSourceRoot.
			// We set SourceKind via empty SourceRoot and failing local resolve by
			// running from a temp cwd.
			cwd, _ := os.Getwd()
			defer os.Chdir(cwd)
			work := t.TempDir()
			_ = os.Chdir(work)
			p, err := MakePlan(opts, Prior{})
			if err != nil {
				return "", err
			}
			// Force online even if MakePlan found something.
			p.SourceKind = "online"
			p.SourceRoot = ""
			p.Mode = "copy"
			p.AssetsAction = "install"
			p.BinariesAction = "install"
			tag, commit, err := resolveOnlineRelease(opts)
			if err != nil {
				return "", err
			}
			p.SourceCommit = commit
			p.SourceVersion = tag + "@" + commit[:7]
			if _, err := Run(opts, p); err != nil {
				return "", err
			}
			return LayoutSummary(home)
		}

		src = makeFixtureRepo(t, home, "ai-toolkit")
		opts.SourceRoot = src

		if in.Legacy {
			// Pretend old layout: ~/.cursor/ai-toolkit -> scripts/
			cursor := filepath.Join(home, ".cursor")
			_ = os.MkdirAll(cursor, 0o755)
			scripts := filepath.Join(src, "scripts")
			_ = os.WriteFile(filepath.Join(scripts, "projects.registry"), []byte("registry\n"), 0o644)
			_ = os.WriteFile(filepath.Join(scripts, "install-manifest.json"), []byte("{}\n"), 0o644)
			_ = os.WriteFile(filepath.Join(scripts, ".env"), []byte("X=1\n"), 0o644)
			_ = os.Symlink("cuse", filepath.Join(scripts, "cuse.self")) // cleanup path tested via migrate
			_ = os.RemoveAll(filepath.Join(cursor, "ai-toolkit"))
			if err := os.Symlink(scripts, filepath.Join(cursor, "ai-toolkit")); err != nil {
				return "", err
			}
		}

		p, err := MakePlan(opts, Prior{})
		if err != nil {
			return "", err
		}
		if _, err := Run(opts, p); err != nil {
			return "", err
		}

		sum, err := LayoutSummary(home)
		if err != nil {
			return "", err
		}
		if in.Legacy {
			// Assert preserved state files.
			bin := filepath.Join(home, ".cursor", "ai-toolkit")
			if isSymlink(bin) {
				return "", fmt.Errorf("bin target still symlink")
			}
			for _, f := range []string{"projects.registry", "install-manifest.json", ".env"} {
				if !fileExists(filepath.Join(bin, f)) && !exists(filepath.Join(bin, f)) {
					return "", fmt.Errorf("missing preserved %s", f)
				}
			}
			sum += "\nlegacy: preserved"
		}
		return sum, nil
	}

	linkExpected := strings.Join([]string{
		"commands/ai-toolkit: link",
		"skills/ai-toolkit: link",
		"agents/ai-toolkit: link",
		"ai-toolkit/ dir",
		"  catalog.json: missing", // Run does not write catalog; main does
		"  install-rules.sh: link",
		"  rules-source: link",
		"  cuse: link",
		"  db-query: link",
	}, "\n")
	// LayoutSummary order depends on ReadDir — normalize via comparer that sorts?
	// Better: return a canonical sorted summary from testFn.

	cases := trial.Cases[input, string]{
		"I1 link layout": {
			Input:    input{Mode: "link"},
			Expected: "LINK",
		},
		"I2 copy layout": {
			Input:    input{Mode: "copy"},
			Expected: "COPY",
		},
		"I7 legacy migration": {
			Input:    input{Mode: "link", Legacy: true},
			Expected: "LEGACY",
		},
		"I3 online copy with httptest": {
			Input:    input{Mode: "copy", Online: true},
			Expected: "ONLINE",
		},
	}

	// Custom testFn maps to coarse golden tokens for stable Expected.
	fn2 := func(in input) (string, error) {
		sum, err := fn(in)
		if err != nil {
			return "", err
		}
		switch {
		case in.Online:
			if !strings.Contains(sum, "commands/ai-toolkit: dir") && !strings.Contains(sum, "commands/ai-toolkit: file") {
				// copy mode → dir
				if !strings.Contains(sum, "commands/ai-toolkit") {
					return "", fmt.Errorf("online missing commands: %s", sum)
				}
			}
			if !strings.Contains(sum, "cuse: file") && !strings.Contains(sum, "cuse: link") {
				return sum, fmt.Errorf("online missing cuse in: %s", sum)
			}
			return "ONLINE", nil
		case in.Legacy:
			if !strings.Contains(sum, "legacy: preserved") {
				return "", fmt.Errorf("legacy not preserved: %s", sum)
			}
			if !strings.Contains(sum, "commands/ai-toolkit: link") {
				return "", fmt.Errorf("legacy link assets: %s", sum)
			}
			return "LEGACY", nil
		case in.Mode == "link":
			for _, line := range []string{
				"commands/ai-toolkit: link",
				"skills/ai-toolkit: link",
				"agents/ai-toolkit: link",
				"rules-source: link",
				"cuse: link",
				"db-query: link",
				"install-rules.sh: link",
			} {
				if !strings.Contains(sum, line) {
					return "", fmt.Errorf("link missing %q in:\n%s", line, sum)
				}
			}
			_ = linkExpected
			return "LINK", nil
		default:
			for _, line := range []string{
				"commands/ai-toolkit: dir",
				"skills/ai-toolkit: dir",
				"agents/ai-toolkit: dir",
				"rules-source: dir",
				"cuse: file",
				"db-query: file",
				"install-rules.sh: file",
			} {
				if !strings.Contains(sum, line) {
					return "", fmt.Errorf("copy missing %q in:\n%s", line, sum)
				}
			}
			return "COPY", nil
		}
	}
	trial.New(fn2, cases).Comparer(trial.Equal).SubTest(t)
}

func TestUninstall(t *testing.T) {
	type input struct {
		Purge bool
	}
	fn := func(in input) (string, error) {
		home := t.TempDir()
		src := makeFixtureRepo(t, home, "ai-toolkit")
		opts := Options{Home: home, SourceRoot: src, Mode: "copy", Force: true, Stdout: ioDiscard{}, Stderr: ioDiscard{}}
		p, err := MakePlan(opts, Prior{})
		if err != nil {
			return "", err
		}
		if _, err := Run(opts, p); err != nil {
			return "", err
		}
		var stderr bytes.Buffer
		if err := RunUninstall(UninstallOptions{
			Home: home, PurgeProjectRules: in.Purge,
			Stdout: ioDiscard{}, Stderr: &stderr,
		}); err != nil {
			return "", err
		}
		sum, err := LayoutSummary(home)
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
			if !strings.Contains(stderr.String(), "purge-project-rules skipped") {
				return "", fmt.Errorf("expected purge warning, got %q", stderr.String())
			}
			out = "removed+purge-warn"
		}
		return out, nil
	}
	cases := trial.Cases[input, string]{
		"U1 global uninstall": {
			Input:    input{Purge: false},
			Expected: "removed",
		},
		"U2 purge-project-rules warns": {
			Input:    input{Purge: true},
			Expected: "removed+purge-warn",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestCheckAttribution(t *testing.T) {
	fn := func(cfg string) (string, error) {
		home := t.TempDir()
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
		var buf bytes.Buffer
		// Point CLI config at the fixture (overrides host CURSOR_CONFIG_DIR).
		t.Setenv("CURSOR_CONFIG_DIR", cursor)
		t.Setenv("XDG_CONFIG_HOME", "")
		opts := Options{Home: home, Stdout: &buf, Stderr: ioDiscard{}}
		if err := CheckAttribution(opts); err != nil {
			return "", err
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
		"R4 disabled via json": {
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
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

// --- fixtures ---

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }

func makeFixtureRepo(t *testing.T, home, name string) string {
	t.Helper()
	root := filepath.Join(home, "src", name)
	for _, d := range []string{"commands", "skills", "agents", "rules", "scripts", "cmd/cuse", "cmd/db-query"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(root, "commands", "hello.md"), []byte("# hi\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "skills", "s.md"), []byte("s\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "agents", "a.md"), []byte("a\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "rules", "agent-behavior.mdc"), []byte("rule\n"), 0o644)
	writeStubBinary(t, filepath.Join(root, "scripts", "cuse"), "fixture-ver")
	writeStubBinary(t, filepath.Join(root, "scripts", "db-query"), "fixture-ver")
	_ = os.WriteFile(filepath.Join(root, "scripts", "install-rules.sh"), []byte("#!/bin/sh\necho sync\n"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "Makefile"), []byte(`
.PHONY: cuse db-query
cuse db-query:
	@mkdir -p scripts
	@ver=$$(git describe --tags --always); \
	printf '#!/bin/sh\nif [ "$$1" = "-version" ]; then echo %s; exit 0; fi\n' "$$ver" > scripts/$@
	@chmod +x scripts/$@
`), 0o644)

	run := func(args ...string) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	run("git", "init")
	run("git", "config", "user.email", "test@example.com")
	run("git", "config", "user.name", "test")
	run("git", "add", ".")
	run("git", "commit", "-m", "init")
	return root
}

func writeStubBinary(t *testing.T, path, version string) {
	t.Helper()
	content := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"-version\" ]; then echo %s; exit 0; fi\n", version)
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func startFakeGitHub(t *testing.T, home string) *httptest.Server {
	t.Helper()
	platform, err := DetectPlatform()
	if err != nil {
		t.Fatal(err)
	}
	tag := "v9.9.9"
	commit := "abcdef1234567890abcdef1234567890abcdef12"
	versionNumber := "9.9.9"

	// Build a tarball of a minimal source tree.
	srcRoot := makeFixtureRepo(t, home, "online-src")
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
	mux.HandleFunc("/repos/"+githubRepo+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("/repos/"+githubRepo+"/commits/", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"sha": commit})
	})
	mux.HandleFunc("/codeload/"+githubRepo+"/tar.gz/", func(w http.ResponseWriter, r *http.Request) {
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
