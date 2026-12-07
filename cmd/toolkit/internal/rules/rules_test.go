package rules

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
	"github.com/hydronica/trial"
)

func TestSelectAuto(t *testing.T) {
	type input struct {
		GoMod       bool
		NestedGoMod bool
	}
	fn := func(in input) (Selection, error) {
		dir := t.TempDir()
		if in.GoMod {
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/p\n"), 0o644); err != nil {
				return Selection{}, err
			}
		}
		if in.NestedGoMod {
			nested := filepath.Join(dir, "services", "api")
			if err := os.MkdirAll(nested, 0o755); err != nil {
				return Selection{}, err
			}
			if err := os.WriteFile(filepath.Join(nested, "go.mod"), []byte("module example.com/api\n"), 0o644); err != nil {
				return Selection{}, err
			}
		}
		return SelectAuto(dir, catalog.DefaultManifest), nil
	}
	goSelection := Selection{
		Rules: []string{
			"agent-behavior.mdc", "docs.mdc", "drawio.mdc",
			"go-standards.mdc", "go-testing.mdc", "go-project-structure.md",
		},
		Stacks: []string{"go"},
	}
	cases := trial.Cases[input, Selection]{
		"Go project selects org and go rules": {
			Input:    input{GoMod: true},
			Expected: goSelection,
		},
		"nested go.mod is detected": {
			Input:    input{NestedGoMod: true},
			Expected: goSelection,
		},
		"empty project selects org rules only": {
			Input:    input{},
			Expected: Selection{Rules: []string{"agent-behavior.mdc", "docs.mdc", "drawio.mdc"}},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestInstall(t *testing.T) {
	type input struct {
		Mode       string
		DryRun     bool
		GoProject  bool
		NoOrgRules bool
	}
	fn := func(in input) (string, error) {
		home, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			return "", err
		}
		toolkitDir := filepath.Join(home, ".cursor", "ai-toolkit")
		sourceDir := filepath.Join(toolkitDir, "rules-source")
		if err := os.MkdirAll(sourceDir, 0o755); err != nil {
			return "", err
		}
		for _, name := range []string{
			"agent-behavior.mdc", "docs.mdc", "drawio.mdc",
			"go-standards.mdc", "go-testing.mdc", "go-project-structure.md", "manifest.sh",
		} {
			if err := os.WriteFile(filepath.Join(sourceDir, name), []byte("x\n"), 0o644); err != nil {
				return "", err
			}
		}
		project := filepath.Join(home, "proj")
		if err := os.MkdirAll(project, 0o755); err != nil {
			return "", err
		}
		if in.GoProject {
			if err := os.WriteFile(filepath.Join(project, "go.mod"), []byte("module example.com/p\n"), 0o644); err != nil {
				return "", err
			}
		}
		manifest := catalog.DefaultManifest
		if in.NoOrgRules {
			manifest.OrgRules = nil
		}
		out, err := captureStdout(func() error {
			return InstallProject(InstallOpts{
				ProjectRoot: project,
				Mode:        in.Mode,
				DryRun:      in.DryRun,
				ToolkitDir:  toolkitDir,
				Manifest:    manifest,
			})
		})
		if err != nil {
			return "", err
		}
		if in.DryRun {
			return strings.ReplaceAll(strings.TrimSpace(out), project, "<project>"), nil
		}
		entries, err := os.ReadDir(filepath.Join(project, ".cursor", "rules", "ai-toolkit"))
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for _, e := range entries {
			kind := "file"
			if e.Type()&os.ModeSymlink != 0 {
				kind = "link"
			}
			fmt.Fprintf(&b, "%s: %s\n", e.Name(), kind)
		}
		state, err := catalog.LoadState(toolkitDir)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "registered=%d", len(state.Projects))
		return b.String(), nil
	}
	cases := trial.Cases[input, string]{
		"dry-run on Go project lists org and go rules": {
			Input: input{DryRun: true, GoProject: true},
			Expected: `Project: <project>
Stacks:  go
Mode:    link
Rules:
  - agent-behavior.mdc
  - docs.mdc
  - drawio.mdc
  - go-standards.mdc
  - go-testing.mdc
  - go-project-structure.md`,
		},
		"dry-run on empty project lists org rules only": {
			Input: input{DryRun: true, Mode: "copy"},
			Expected: `Project: <project>
Stacks:  (none detected — org rules only)
Mode:    copy
Rules:
  - agent-behavior.mdc
  - docs.mdc
  - drawio.mdc`,
		},
		"copy install on Go project": {
			Input: input{Mode: "copy", GoProject: true},
			Expected: `agent-behavior.mdc: file
docs.mdc: file
drawio.mdc: file
go-project-structure.md: file
go-standards.mdc: file
go-testing.mdc: file
registered=1`,
		},
		"empty mode links local sources": {
			Input: input{GoProject: true},
			Expected: `agent-behavior.mdc: link
docs.mdc: link
drawio.mdc: link
go-project-structure.md: link
go-standards.mdc: link
go-testing.mdc: link
registered=1`,
		},
		"empty project without org rules errors": {
			Input:       input{NoOrgRules: true},
			ExpectedErr: ErrNoRulesSelected,
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestSyncAll(t *testing.T) {
	type input struct {
		MissingProject bool
	}
	fn := func(in input) (string, error) {
		home, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			return "", err
		}
		toolkitDir := filepath.Join(home, ".cursor", "ai-toolkit")
		sourceDir := filepath.Join(toolkitDir, "rules-source")
		if err := os.MkdirAll(sourceDir, 0o755); err != nil {
			return "", err
		}
		for _, name := range []string{"agent-behavior.mdc", "docs.mdc", "drawio.mdc", "manifest.sh"} {
			if err := os.WriteFile(filepath.Join(sourceDir, name), []byte("x\n"), 0o644); err != nil {
				return "", err
			}
		}
		project := filepath.Join(home, "app")
		if !in.MissingProject {
			if err := os.MkdirAll(project, 0o755); err != nil {
				return "", err
			}
		}
		state := catalog.State{Mode: "copy", Projects: []catalog.Project{{Path: project}}}
		if err := catalog.SaveState(toolkitDir, state); err != nil {
			return "", err
		}
		out, err := captureStdout(func() error {
			return SyncAll(remote.GitHubRemote{}, toolkitDir, false)
		})
		if err != nil {
			return "", err
		}
		var summary string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "Sync summary:") {
				summary = line
			}
		}
		installed, err := os.ReadDir(filepath.Join(project, ".cursor", "rules", "ai-toolkit"))
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		return fmt.Sprintf("%s rules=%d", summary, len(installed)), nil
	}
	cases := trial.Cases[input, string]{
		"reinstalls registered project": {
			Input:    input{},
			Expected: "Sync summary: updated=1 skipped=0 failed=0 rules=3",
		},
		"skips missing project": {
			Input:    input{MissingProject: true},
			Expected: "Sync summary: updated=0 skipped=1 failed=0 rules=0",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestPurge(t *testing.T) {
	type input struct {
		PurgeAll bool
	}
	fn := func(in input) (catalog.State, error) {
		home, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			return catalog.State{}, err
		}
		toolkitDir := filepath.Join(home, ".cursor", "ai-toolkit")
		project := filepath.Join(home, "app")
		target := filepath.Join(project, ".cursor", "rules", "ai-toolkit")
		if err := os.MkdirAll(target, 0o755); err != nil {
			return catalog.State{}, err
		}
		if err := os.WriteFile(filepath.Join(target, "agent-behavior.mdc"), []byte("x"), 0o644); err != nil {
			return catalog.State{}, err
		}
		if err := catalog.SaveState(toolkitDir, catalog.State{Projects: []catalog.Project{{Path: project}}}); err != nil {
			return catalog.State{}, err
		}
		if in.PurgeAll {
			err = PurgeAll(toolkitDir)
		} else {
			err = Purge(toolkitDir, project)
		}
		if err != nil {
			return catalog.State{}, err
		}
		if _, err := os.Stat(filepath.Join(project, ".cursor")); err == nil {
			return catalog.State{}, errors.New(".cursor should be pruned after purge")
		}
		return catalog.LoadState(toolkitDir)
	}
	cases := trial.Cases[input, catalog.State]{
		"purge one project unregisters it": {
			Input:    input{},
			Expected: catalog.State{},
		},
		"purge-all clears the registry": {
			Input:    input{PurgeAll: true},
			Expected: catalog.State{},
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

func TestUnregister(t *testing.T) {
	type input struct {
		Registered bool
	}
	fn := func(in input) (catalog.State, error) {
		home, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			return catalog.State{}, err
		}
		toolkitDir := filepath.Join(home, ".cursor", "ai-toolkit")
		project := filepath.Join(home, "app")
		if err := os.MkdirAll(project, 0o755); err != nil {
			return catalog.State{}, err
		}
		var state catalog.State
		if in.Registered {
			state.Projects = []catalog.Project{{Path: project}}
		}
		if err := catalog.SaveState(toolkitDir, state); err != nil {
			return catalog.State{}, err
		}
		if _, err := captureStdout(func() error { return Unregister(toolkitDir, project) }); err != nil {
			return catalog.State{}, err
		}
		return catalog.LoadState(toolkitDir)
	}
	cases := trial.Cases[input, catalog.State]{
		"removes registered project": {
			Input:    input{Registered: true},
			Expected: catalog.State{},
		},
		"unregistered project errors": {
			Input:       input{},
			ExpectedErr: errors.New("project not in registry"),
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}

// captureStdout returns what f wrote to os.Stdout.
func captureStdout(f func() error) (string, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	prev := os.Stdout
	os.Stdout = w
	ferr := f()
	os.Stdout = prev
	_ = w.Close()
	out, err := io.ReadAll(r)
	_ = r.Close()
	if ferr != nil {
		return "", ferr
	}
	return string(out), err
}
