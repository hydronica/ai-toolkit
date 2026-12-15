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

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
	"github.com/hydronica/trial"
)

func TestMakePlan(t *testing.T) {
	type input struct {
		Mode      string
		Prior     Snapshot
		RepairBin bool
		Name      string
	}
	type expected struct {
		AssetsAction   string
		BinariesAction string
	}

	fn := func(in input) (expected, error) {
		// Offline API so a fixture clone is preferred as local (not behind latest release).
		gh := remote.GitHubRemote{
			APIBase:    "http://127.0.0.1:0",
			CodeLoad:   "http://127.0.0.1:0",
			Repo:       remote.GitHubRepo,
			HTTPClient: http.DefaultClient,
		}

		home := t.TempDir()
		t.Setenv("HOME", home)
		src := makeFixtureRepo(t, home, "ai-toolkit")
		restore := chdir(t, src)
		defer restore()
		silence := discardStdio(t)
		defer silence()

		if in.Prior.Commit != "" {
			seed := Snapshot{Mode: in.Mode}
			p0, err := MakePlan(seed, gh)
			if err != nil {
				return expected{}, err
			}
			if _, err := Run(p0); err != nil {
				return expected{}, err
			}
			if in.RepairBin {
				_ = os.Remove(filepath.Join(home, ".cursor", "ai-toolkit", "cuse"))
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
			if prior.Mode == "" {
				prior.Mode = in.Mode
			}
			if prior.Binaries == nil {
				prior.Binaries = map[string]string{}
			}
			for _, name := range managedBinaries {
				prior.Binaries[name] = binaryInstalledVersion(binTarget(), name)
			}
		}
		p, err := MakePlan(prior, gh)
		if err != nil {
			return expected{}, err
		}
		return expected{AssetsAction: p.AssetsAction, BinariesAction: p.BinariesAction}, nil
	}

	cases := trial.Cases[input, expected]{
		"I4 skip unchanged": {
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "link", Source: "local"}},
			Expected: expected{AssetsAction: "skip", BinariesAction: "skip"},
		},
		"I5 dry-run is plan-only (same as skip when unchanged)": {
			Input:    input{Mode: "copy", Prior: Snapshot{Commit: "SAME", Mode: "copy", Source: "local"}},
			Expected: expected{AssetsAction: "skip", BinariesAction: "skip"},
		},
		"mode change in catalog reinstalls": {
			// Seed link, then plan with Mode=copy + same commit → repair (links are not copies).
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "copy", Source: "local"}},
			Expected: expected{AssetsAction: "repair", BinariesAction: "skip"},
		},
		"I8 repair missing binary": {
			Input:    input{Mode: "link", Prior: Snapshot{Commit: "SAME", Mode: "link", Source: "local"}, RepairBin: true},
			Expected: expected{AssetsAction: "repair", BinariesAction: "install"},
		},
		"install when no prior": {
			Input:    input{Mode: "link", Prior: Snapshot{}},
			Expected: expected{AssetsAction: "install", BinariesAction: "install"},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestRun(t *testing.T) {
	type input struct {
		Mode   string
		Legacy bool
		Online bool
	}

	fn := func(in input) (string, error) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		silence := discardStdio(t)
		defer silence()

		if in.Online {
			srv := startFakeGitHub(t, home)
			defer srv.Close()
			gh := remote.GitHubRemote{
				APIBase:    srv.URL,
				CodeLoad:   srv.URL + "/codeload",
				Repo:       remote.GitHubRepo,
				HTTPClient: srv.Client(),
			}
			work := t.TempDir()
			restore := chdir(t, work)
			defer restore()
			p, err := MakePlan(Snapshot{}, gh)
			if err != nil {
				return "", err
			}
			p.SourceKind = "online"
			p.SourceRoot = ""
			p.Mode = "copy"
			p.AssetsAction = "install"
			p.BinariesAction = "install"
			p.SourceCommit = p.Release.Commit
			p.SourceVersion = p.Release.Tag + "@" + p.Release.Commit[:7]
			if _, err := Run(p); err != nil {
				return "", err
			}
			return layoutSummary()
		}

		gh := remote.GitHubRemote{
			APIBase:    "http://127.0.0.1:0",
			CodeLoad:   "http://127.0.0.1:0",
			Repo:       remote.GitHubRepo,
			HTTPClient: http.DefaultClient,
		}
		src := makeFixtureRepo(t, home, "ai-toolkit")
		restore := chdir(t, src)
		defer restore()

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
				return "", err
			}
		}

		p, err := MakePlan(Snapshot{Mode: in.Mode}, gh)
		if err != nil {
			return "", err
		}
		if _, err := Run(p); err != nil {
			return "", err
		}

		sum, err := layoutSummary()
		if err != nil {
			return "", err
		}
		if in.Legacy {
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

	fn2 := func(in input) (string, error) {
		sum, err := fn(in)
		if err != nil {
			return "", err
		}
		switch {
		case in.Online:
			if !strings.Contains(sum, "commands/ai-toolkit") {
				return "", fmt.Errorf("online missing commands: %s", sum)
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
				"toolkit: link",
			} {
				if !strings.Contains(sum, line) {
					return "", fmt.Errorf("link missing %q in:\n%s", line, sum)
				}
			}
			return "LINK", nil
		default:
			for _, line := range []string{
				"commands/ai-toolkit: dir",
				"skills/ai-toolkit: dir",
				"agents/ai-toolkit: dir",
				"rules-source: dir",
				"cuse: file",
				"db-query: file",
				"toolkit: file",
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

func TestEnsureCatalogJSON(t *testing.T) {
	type input struct {
		Registry bool
		JQOnPath bool
	}
	fn := func(in input) (string, error) {
		dir, err := os.MkdirTemp("", "toolkit-ensure-catalog-*")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)

		catalogPath := filepath.Join(dir, catalog.CatalogFileName)
		if in.Registry {
			if err := os.WriteFile(filepath.Join(dir, "projects.registry"), []byte("/tmp/p|auto|link\n"), 0o644); err != nil {
				return "", err
			}
		}
		if in.JQOnPath {
			jqDir := filepath.Join(dir, "fakebin")
			if err := os.MkdirAll(jqDir, 0o755); err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(jqDir, "jq"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				return "", err
			}
			t.Setenv("PATH", jqDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		} else if in.Registry {
			t.Setenv("PATH", "")
		}

		if err := EnsureCatalogJSON(dir); err != nil {
			return "", err
		}
		if !fileExists(catalogPath) {
			return "missing", nil
		}
		return "created", nil
	}
	cases := trial.Cases[input, string]{
		"no legacy files no-op": {
			Input:    input{},
			Expected: "missing",
		},
		"registry without jq errors": {
			Input: input{Registry: true},
			ExpectedErr: errors.New(
				"catalog.json missing and legacy install files need migration; install jq (https://jqlang.org/download/) then re-run toolkit update --yes",
			),
		},
		"registry with jq creates catalog": {
			Input:    input{Registry: true, JQOnPath: true},
			Expected: "created",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestUninstall(t *testing.T) {
	type input struct {
		Purge bool
	}
	fn := func(in input) (string, error) {
		gh := remote.GitHubRemote{
			APIBase:    "http://127.0.0.1:0",
			CodeLoad:   "http://127.0.0.1:0",
			Repo:       remote.GitHubRepo,
			HTTPClient: http.DefaultClient,
		}

		home := t.TempDir()
		t.Setenv("HOME", home)
		src := makeFixtureRepo(t, home, "ai-toolkit")
		restore := chdir(t, src)
		defer restore()
		silence := discardStdio(t)
		defer silence()

		p, err := MakePlan(Snapshot{Mode: "copy"}, gh)
		if err != nil {
			return "", err
		}
		if _, err := Run(p); err != nil {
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
		"U1 global uninstall": {
			Input:    input{Purge: false},
			Expected: "removed",
		},
		"U2 purge-project-rules purges registered projects": {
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
		t.Setenv("CURSOR_CONFIG_DIR", cursor)
		t.Setenv("XDG_CONFIG_HOME", "")

		var buf bytes.Buffer
		oldOut := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			return "", err
		}
		os.Stdout = w
		aerr := Attribution()
		_ = w.Close()
		os.Stdout = oldOut
		_, _ = io.Copy(&buf, r)
		_ = r.Close()
		if aerr != nil {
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

func makeFixtureRepo(t *testing.T, home, name string) string {
	t.Helper()
	root := filepath.Join(home, "src", name)
	for _, d := range []string{"commands", "skills", "agents", "rules", "scripts", "cmd/cuse", "cmd/db-query", "cmd/toolkit"} {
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
	writeStubBinary(t, filepath.Join(root, "scripts", "toolkit"), "fixture-ver")
	_ = os.WriteFile(filepath.Join(root, "cmd/toolkit/main.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "Makefile"), []byte(`
.PHONY: cuse db-query toolkit
cuse db-query toolkit:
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
	platform, err := detectPlatform()
	if err != nil {
		t.Fatal(err)
	}
	tag := "v9.9.9"
	commit := "abcdef1234567890abcdef1234567890abcdef12"
	versionNumber := "9.9.9"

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
