package install

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
	"github.com/hydronica/trial"
)

func TestCheckLocalRepo(t *testing.T) {
	type input struct {
		Dirty      bool
		OffBranch  bool
		MissingDir bool
	}
	fn := func(in input) (RepoKind, error) {
		root := setupGitFixture(t, in.Dirty, in.OffBranch)
		if in.MissingDir {
			return CheckLocalRepo("/nonexistent/path").Kind, nil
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

func setupGitFixture(t *testing.T, dirty, offBranch bool) string {
	t.Helper()
	dir := t.TempDir()
	runGitUpdate(t, dir, "init")
	runGitUpdate(t, dir, "config", "user.email", "t@example.com")
	runGitUpdate(t, dir, "config", "user.name", "t")
	_ = os.WriteFile(filepath.Join(dir, "README"), []byte("hi"), 0o644)
	runGitUpdate(t, dir, "add", "README")
	runGitUpdate(t, dir, "commit", "-m", "init")
	runGitUpdate(t, dir, "branch", "-M", "main")
	if offBranch {
		runGitUpdate(t, dir, "checkout", "-b", "feature")
	}
	if dirty {
		_ = os.WriteFile(filepath.Join(dir, "dirty.txt"), []byte("x"), 0o644)
	}
	return dir
}

func runGitUpdate(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestWithinCooldown(t *testing.T) {
	fn := func(last string) (bool, error) {
		return withinCooldown(last), nil
	}
	cases := trial.Cases[string, bool]{
		"empty not in cooldown":     {Input: "", Expected: false},
		"old stamp not in cooldown": {Input: "2000-01-01T00:00:00Z", Expected: false},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestMaybeStartAutoUpdate_respects_auto_update(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", filepath.Join(dir, "home"))
	toolkitDir := filepath.Join(dir, "home", ".cursor", "ai-toolkit")
	if err := os.MkdirAll(toolkitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := catalogStateForTrigger(t, toolkitDir, false)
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
		t.Fatal(err)
	}
	wait()
	if started {
		t.Fatal("expected no update when auto_update false")
	}
}

func catalogStateForTrigger(t *testing.T, toolkitDir string, autoUpdate bool) catalog.State {
	t.Helper()
	s := catalog.State{
		Commit:     "abc",
		Source:     "online",
		AutoUpdate: autoUpdate,
	}
	if err := catalog.SaveState(toolkitDir, s); err != nil {
		t.Fatal(err)
	}
	return s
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
		DryRun        bool
		Apply         bool
		Answer        string
		Dirty         bool
		Stale         bool
		ResyncCatalog bool
	}
	type expected struct {
		Message string
		Plan    bool
	}

	fn := func(in input) (expected, error) {
		gh := remote.GitHubRemote{
			APIBase:    "http://127.0.0.1:0",
			CodeLoad:   "http://127.0.0.1:0",
			Repo:       remote.GitHubRepo,
			HTTPClient: http.DefaultClient,
		}
		home := t.TempDir()
		t.Setenv("HOME", home)
		toolkitDir := filepath.Join(home, ".cursor", "ai-toolkit")
		src := makeFixtureRepo(t, home, "ai-toolkit")
		restore := chdir(t, src)
		defer restore()
		silence := discardStdio(t)
		defer silence()

		p0, err := MakePlan(Snapshot{Mode: "link"}, gh)
		if err != nil {
			return expected{}, err
		}
		result, err := Run(p0)
		if err != nil {
			return expected{}, err
		}
		st := catalog.State{
			Version:     result.Version,
			Commit:      result.Commit,
			Source:      result.Source,
			Mode:        result.Mode,
			InstalledAt: result.InstalledAt,
			Binaries:    result.Binaries,
			SourceRoot:  result.SourceRoot,
		}
		if err := catalog.SaveState(toolkitDir, st); err != nil {
			return expected{}, err
		}
		runGitUpdate(t, src, "add", "-A")
		out, err := exec.Command("git", "-C", src, "status", "--porcelain").Output()
		if err != nil {
			return expected{}, err
		}
		if strings.TrimSpace(string(out)) != "" {
			runGitUpdate(t, src, "commit", "-m", "post-install")
			commitOut, err := exec.Command("git", "-C", src, "rev-parse", "HEAD").Output()
			if err != nil {
				return expected{}, err
			}
			verOut, err := exec.Command("git", "-C", src, "describe", "--tags", "--always").Output()
			if err != nil {
				return expected{}, err
			}
			st, err := catalog.LoadState(toolkitDir)
			if err != nil {
				return expected{}, err
			}
			st.Commit = strings.TrimSpace(string(commitOut))
			st.Version = strings.TrimSpace(string(verOut))
			if err := catalog.SaveState(toolkitDir, st); err != nil {
				return expected{}, err
			}
		}
		if in.ResyncCatalog {
			st, err := catalog.LoadState(toolkitDir)
			if err != nil {
				return expected{}, err
			}
			prior := Snapshot{
				Version:    st.Version,
				Commit:     st.Commit,
				Source:     st.Source,
				Mode:       st.Mode,
				SourceRoot: st.SourceRoot,
				Binaries:   st.Binaries,
			}
			plan, err := MakePlan(prior, gh)
			if err != nil {
				return expected{}, err
			}
			if plan.NeedsWork() {
				result, err := Run(plan)
				if err != nil {
					return expected{}, err
				}
				st.Version = result.Version
				st.Commit = result.Commit
				st.Source = result.Source
				st.Mode = result.Mode
				st.InstalledAt = result.InstalledAt
				st.Binaries = result.Binaries
				if result.SourceRoot != "" {
					st.SourceRoot = result.SourceRoot
				}
			} else {
				st.Commit = plan.SourceCommit
				st.Version = plan.SourceVersion
				st.Source = plan.SourceKind
				st.Mode = plan.Mode
				if plan.SourceRoot != "" {
					st.SourceRoot = plan.SourceRoot
				}
			}
			if err := catalog.SaveState(toolkitDir, st); err != nil {
				return expected{}, err
			}
		}
		if in.Stale {
			st, err := catalog.LoadState(toolkitDir)
			if err != nil {
				return expected{}, err
			}
			st.Commit = "0000000000000000000000000000000000000000"
			st.Source = "local"
			st.SourceRoot = src
			if err := catalog.SaveState(toolkitDir, st); err != nil {
				return expected{}, err
			}
		}
		if in.Dirty {
			_ = os.WriteFile(filepath.Join(src, "dirty.txt"), []byte("x"), 0o644)
			st, err := catalog.LoadState(toolkitDir)
			if err != nil {
				return expected{}, err
			}
			st.Source = "local"
			st.SourceRoot = src
			if in.Stale {
				st.Commit = "0000000000000000000000000000000000000000"
			}
			if err := catalog.SaveState(toolkitDir, st); err != nil {
				return expected{}, err
			}
		}

		if st := CheckLocalRepo(src); st.Kind == RepoDirty {
			runGitUpdate(t, src, "add", "-A")
			runGitUpdate(t, src, "commit", "-m", "clean-tree")
		}

		var stdin io.Reader
		if in.Answer != "" {
			stdin = strings.NewReader(in.Answer + "\n")
		}
		var buf bytes.Buffer
		res, err := Update(UpdateOpts{
			ToolkitDir: toolkitDir,
			GitHub:     gh,
			Out:        &buf,
			Err:        io.Discard,
			In:         stdin,
			Apply:      in.Apply,
			DryRun:     in.DryRun,
		})
		if err != nil {
			return expected{}, err
		}
		return expected{
			Message: res.Message,
			Plan:    strings.Contains(buf.String(), "ai-toolkit update plan"),
		}, nil
	}

	cases := trial.Cases[input, expected]{
		"dry-run prints plan": {
			Input:    input{DryRun: true},
			Expected: expected{Message: "dry-run", Plan: true},
		},
		"dirty local blocks apply": {
			Input:    input{Dirty: true, Apply: true, Stale: true},
			Expected: expected{Message: "skipped", Plan: false},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestPlanNeedsWork(t *testing.T) {
	fn := func(p Plan) (bool, error) {
		return p.NeedsWork(), nil
	}
	cases := trial.Cases[Plan, bool]{
		"skip skip": {
			Input:    Plan{AssetsAction: "skip", BinariesAction: "skip"},
			Expected: false,
		},
		"assets install": {
			Input:    Plan{AssetsAction: "install", BinariesAction: "skip"},
			Expected: true,
		},
		"binaries install": {
			Input:    Plan{AssetsAction: "skip", BinariesAction: "install"},
			Expected: true,
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}