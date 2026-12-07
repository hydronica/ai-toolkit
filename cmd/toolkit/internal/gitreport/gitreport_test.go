package gitreport

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/trial"
)

func initFixtureRepo(t *testing.T, commits ...string) (Git, string) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "-c", "init.templateDir=", "init", "--initial-branch=main")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "checkout", "-b", "main")
	writeFile(t, filepath.Join(dir, "README"), "init\n")
	runGit(t, dir, "add", "README")
	runGit(t, dir, "commit", "-m", "chore: init")
	for _, msg := range commits {
		writeFile(t, filepath.Join(dir, "file.txt"), msg+"\n")
		runGit(t, dir, "add", "file.txt")
		runGit(t, dir, "commit", "-m", msg)
	}
	return Git{Root: dir}, dir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_PAGER=cat")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveBaseRef(t *testing.T) {
	fn := func(_ string) (string, error) {
		g, _ := initFixtureRepo(t)
		return ResolveBaseRef(g, "main", "", "")
	}
	cases := trial.Cases[string, string]{
		"explicit main": {Input: "", Expected: "main"},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestReview_sections(t *testing.T) {
	type input struct {
		Scope string
	}
	fn := func(in input) (bool, error) {
		g, _ := initFixtureRepo(t, "feat: add widget")
		runGit(t, g.Root, "checkout", "-b", "feature")
		writeFile(t, filepath.Join(g.Root, "feat.go"), "package p\n")
		runGit(t, g.Root, "add", "feat.go")
		runGit(t, g.Root, "commit", "-m", "feat: widget code")
		var buf bytes.Buffer
		p := Printer{Out: &buf, Err: &buf}
		opts := ReviewOpts{Scope: in.Scope, NoFetch: true, Base: "main"}
		if in.Scope == "" {
			opts.Scope = "branch"
		}
		if err := Review(p, g, opts); err != nil {
			return false, err
		}
		got := buf.String()
		switch in.Scope {
		case "uncommitted":
			return strings.Contains(got, "Review scope: uncommitted") &&
				strings.Contains(got, "working tree changes only"), nil
		default:
			return strings.Contains(got, "=== Repository ===") &&
				strings.Contains(got, "=== Scope ===") &&
				strings.Contains(got, "Review scope: branch") &&
				strings.Contains(got, "feat.go"), nil
		}
	}
	cases := trial.Cases[input, bool]{
		"branch scope includes Repository and Scope sections": {Input: input{Scope: "branch"}, Expected: true},
		"uncommitted scope lists working tree only message":   {Input: input{Scope: "uncommitted"}, Expected: true},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestIncrementVersion(t *testing.T) {
	fn := func(in struct{ ver, bump string }) (string, error) {
		return incrementVersion(in.ver, in.bump), nil
	}
	cases := trial.Cases[struct{ ver, bump string }, string]{
		"patch bumps patch":    {Input: struct{ ver, bump string }{"1.2.3", "patch"}, Expected: "1.2.4"},
		"minor bumps minor":    {Input: struct{ ver, bump string }{"1.2.3", "minor"}, Expected: "1.3.0"},
		"major bumps major":    {Input: struct{ ver, bump string }{"1.2.3", "major"}, Expected: "2.0.0"},
		"strips v prefix core": {Input: struct{ ver, bump string }{"v0.9.1", "patch"}, Expected: "0.9.2"},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestBranchJSON_keys(t *testing.T) {
	g, _ := initFixtureRepo(t)
	runGit(t, g.Root, "remote", "add", "origin", ".")
	runGit(t, g.Root, "checkout", "-b", "topic")
	runGit(t, g.Root, "commit", "--allow-empty", "-m", "feat: topic work")
	var buf bytes.Buffer
	p := Printer{Out: &buf, Err: ioDiscard{}}
	err := Branch(p, g, nil, BranchOpts{NoFetch: true, JSON: true, Scope: "both", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, key := range []string{
		`"repo"`, `"default_branch"`, `"remote_name"`, `"base"`, `"scope"`,
		`"fetch_status"`, `"gh_auth"`, `"has_pr_data"`, `"pr_truncated"`,
		`"remote"`, `"local"`, `"linkage"`, `"linkage_summary"`,
	} {
		if !strings.Contains(out, key) {
			t.Fatalf("missing JSON key %s in:\n%s", key, out)
		}
	}
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }

func TestGlobToRegex(t *testing.T) {
	fn := func(glob string) (bool, error) {
		re, err := globToRegex(glob)
		if err != nil {
			return false, err
		}
		return re.MatchString("pkg/foo_test.go") && re.MatchString("foo_test.go"), nil
	}
	cases := trial.Cases[string, bool]{
		"**/*_test.go matches nested and root": {Input: "**/*_test.go", Expected: true},
	}
	trial.New(fn, cases).SubTest(t)
}