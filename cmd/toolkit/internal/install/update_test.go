package install

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/trial"
)

func TestCheckLocalRepo(t *testing.T) {
	type input struct {
		Dirty      bool
		OffBranch  bool
		MissingDir bool
	}
	fn := func(in input) (RepoKind, error) {
		if in.MissingDir {
			return CheckLocalRepo("/nonexistent/path").Kind, nil
		}
		home, restore, err := prepHome()
		if err != nil {
			return 0, err
		}
		defer restore()
		root, err := copyFixtureRepo(home, "ai-toolkit")
		if err != nil {
			return 0, err
		}
		if in.OffBranch {
			if err := runGitUpdate(root, "checkout", "-b", "feature"); err != nil {
				return 0, err
			}
		}
		if in.Dirty {
			if err := os.WriteFile(filepath.Join(root, "dirty.txt"), []byte("x"), 0o644); err != nil {
				return 0, err
			}
		}
		return CheckLocalRepo(root).Kind, nil
	}
	cases := trial.Cases[input, RepoKind]{
		"clean on main": {
			Input:    input{},
			Expected: RepoOK,
		},
		"dirty working tree": {
			Input:    input{Dirty: true},
			Expected: RepoDirty,
		},
		"off default branch": {
			Input:    input{OffBranch: true},
			Expected: RepoWrongBranch,
		},
		"missing directory": {
			Input:    input{MissingDir: true},
			Expected: RepoMissing,
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func runGitUpdate(root string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return nil
}

func TestWithinCooldown(t *testing.T) {
	recent := time.Now().UTC().Add(-1 * time.Hour).Format(time.RFC3339)
	fn := func(last string) (bool, error) {
		return withinCooldown(last), nil
	}
	cases := trial.Cases[string, bool]{
		"empty not in cooldown":     {Input: "", Expected: false},
		"old stamp not in cooldown": {Input: "2000-01-01T00:00:00Z", Expected: false},
		"recent stamp in cooldown":  {Input: recent, Expected: true},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestMaybeStartAutoUpdate(t *testing.T) {
	type input struct {
		AutoUpdate bool
		Cooldown   bool
		Start      bool
	}
	type result struct {
		Started bool
	}
	fn := func(in input) (result, error) {
		home, restore, err := prepHome()
		if err != nil {
			return result{}, err
		}
		defer restore()
		toolkitDir := filepath.Join(home, ".cursor", "ai-toolkit")
		if err := os.MkdirAll(toolkitDir, 0o755); err != nil {
			return result{}, err
		}
		state := catalog.State{
			Commit:     "abc",
			Source:     "online",
			AutoUpdate: in.AutoUpdate,
		}
		if in.Cooldown {
			state.LastUpdateCheck = time.Now().UTC().Format(time.RFC3339)
		}
		if err := catalog.SaveState(toolkitDir, state); err != nil {
			return result{}, err
		}
		started := false
		wait, err := MaybeStartAutoUpdate(AutoUpdateTriggerOpts{
			ToolkitDir: toolkitDir,
			State:      state,
			Update: func(UpdateOpts) (UpdateResult, error) {
				started = true
				return UpdateResult{}, nil
			},
		})
		if err != nil {
			return result{}, err
		}
		wait()
		return result{Started: started}, nil
	}
	cases := trial.Cases[input, result]{
		"auto_update false skips": {
			Input:    input{AutoUpdate: false},
			Expected: result{Started: false},
		},
		"auto_update enabled runs update": {
			Input:    input{AutoUpdate: true, Start: true},
			Expected: result{Started: true},
		},
		"in cooldown skips": {
			Input:    input{AutoUpdate: true, Cooldown: true},
			Expected: result{Started: false},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestConfirmProceed(t *testing.T) {
	fn := func(line string) (bool, error) {
		return confirmProceed(strings.NewReader(line+"\n"), io.Discard), nil
	}
	cases := trial.Cases[string, bool]{
		"y accepts":    {Input: "y", Expected: true},
		"Y accepts":    {Input: "Y", Expected: true},
		"empty denies": {Input: "", Expected: false},
		"n denies":     {Input: "n", Expected: false},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestUpdate(t *testing.T) {
	type input struct {
		DryRun         bool
		Apply          bool
		PromptNo       bool
		Dirty          bool
		Stale          bool
		UpToDate       bool
		Local          bool
		OffBranch      bool
		LegacyRegistry bool
		StaleHelpers   bool
	}
	type expected struct {
		Message     string
		Plan        bool
		Attribution bool
	}

	fn := func(in input) (expected, error) {
		home, restore, err := prepHome()
		if err != nil {
			return expected{}, err
		}
		defer restore()
		toolkitDir := filepath.Join(home, ".cursor", "ai-toolkit")
		src, err := copyFixtureRepo(home, "ai-toolkit")
		if err != nil {
			return expected{}, err
		}
		restoreCwd := chdir(t, src)
		defer restoreCwd()
		silence := discardStdio(t)
		defer silence()

		if in.OffBranch {
			if err := runGitUpdate(src, "checkout", "-b", "feature"); err != nil {
				return expected{}, err
			}
		}

		snap, err := fabricateInstalledLayout(home, src, "link", Snapshot{})
		if err != nil {
			return expected{}, err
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
		if in.Stale {
			st.Commit = "0000000000000000000000000000000000000000"
		}
		if in.UpToDate {
			// commit already matches fabricate snapshot
		}
		if in.LegacyRegistry {
			_ = os.Remove(filepath.Join(toolkitDir, catalog.CatalogFileName))
			_ = os.WriteFile(filepath.Join(toolkitDir, "projects.registry"), []byte("/tmp/p|auto|copy\n"), 0o644)
		} else if err := catalog.SaveState(toolkitDir, st); err != nil {
			return expected{}, err
		}
		if in.StaleHelpers {
			bin := filepath.Join(home, ".cursor", "ai-toolkit")
			for _, name := range staleBinInstallFiles {
				_ = os.Symlink(filepath.Join(bin, "old-scripts", name), filepath.Join(bin, name))
			}
		}
		if in.Dirty {
			_ = os.WriteFile(filepath.Join(src, "dirty.txt"), []byte("x"), 0o644)
			st.Source = "local"
			st.SourceRoot = src
			if in.Stale {
				st.Commit = "0000000000000000000000000000000000000000"
			}
			if err := catalog.SaveState(toolkitDir, st); err != nil {
				return expected{}, err
			}
		}

		var stdin io.Reader
		if in.PromptNo {
			stdin = strings.NewReader("n\n")
		}
		var buf bytes.Buffer
		res, err := Update(UpdateOpts{
			ToolkitDir: toolkitDir,
			GitHub:     offlineGitHub(),
			Out:        &buf,
			Err:        io.Discard,
			In:         stdin,
			Apply:      in.Apply,
			DryRun:     in.DryRun,
			Local:      in.Local,
		})
		if err != nil {
			return expected{}, err
		}
		if in.LegacyRegistry && fileExists(filepath.Join(toolkitDir, catalog.CatalogFileName)) {
			return expected{}, fmt.Errorf("catalog.json created during dry-run")
		}
		out := buf.String()
		return expected{
			Message:     res.Message,
			Plan:        strings.Contains(out, "ai-toolkit update plan"),
			Attribution: strings.Contains(out, "  Attribution CLI:"),
		}, nil
	}

	cases := trial.Cases[input, expected]{
		"dry-run prints plan": {
			Input:    input{DryRun: true},
			Expected: expected{Message: "dry-run", Plan: true, Attribution: true},
		},
		"dirty local blocks apply": {
			Input:    input{Dirty: true, Apply: true, Stale: true},
			Expected: expected{Message: "skipped", Plan: false},
		},
		"dirty clone allowed with --local": {
			Input:    input{Dirty: true, Apply: true, Stale: true, Local: true},
			Expected: expected{Message: "updated", Plan: false, Attribution: true},
		},
		"local removes stale helpers with --local apply": {
			Input:    input{Apply: true, UpToDate: true, Local: true, StaleHelpers: true},
			Expected: expected{Message: "updated", Plan: false, Attribution: true},
		},
		"prompt declined": {
			Input:    input{Stale: true, PromptNo: true},
			Expected: expected{Message: "cancelled", Plan: true, Attribution: true},
		},
		"up to date": {
			Input:    input{Apply: true, UpToDate: true},
			Expected: expected{Message: "up to date", Plan: false},
		},
		"off branch blocks default apply": {
			Input:    input{Apply: true, Stale: true, OffBranch: true},
			Expected: expected{Message: "skipped", Plan: false},
		},
		"local on feature branch dry-run shows branch": {
			Input:    input{DryRun: true, Stale: true, OffBranch: true, Local: true},
			Expected: expected{Message: "dry-run", Plan: true, Attribution: true},
		},
		"dry-run skips legacy catalog migration": {
			Input:    input{DryRun: true, LegacyRegistry: true, Stale: true},
			Expected: expected{Message: "dry-run", Plan: true, Attribution: true},
		},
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
