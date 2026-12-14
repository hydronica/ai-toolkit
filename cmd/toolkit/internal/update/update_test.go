package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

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
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "t@example.com")
	runGit(t, dir, "config", "user.name", "t")
	_ = os.WriteFile(filepath.Join(dir, "README"), []byte("hi"), 0o644)
	runGit(t, dir, "add", "README")
	runGit(t, dir, "commit", "-m", "init")
	runGit(t, dir, "branch", "-M", "main")
	if offBranch {
		runGit(t, dir, "checkout", "-b", "feature")
	}
	if dirty {
		_ = os.WriteFile(filepath.Join(dir, "dirty.txt"), []byte("x"), 0o644)
	}
	return dir
}

func runGit(t *testing.T, dir string, args ...string) {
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
		"empty not in cooldown":      {Input: "", Expected: false},
		"old stamp not in cooldown":  {Input: "2000-01-01T00:00:00Z", Expected: false},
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
	wait, err := MaybeStartAutoUpdate(TriggerOpts{
		ToolkitDir: toolkitDir,
		State:      state,
		Run: func(RunOpts) (Result, error) {
			started = true
			return Result{}, nil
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