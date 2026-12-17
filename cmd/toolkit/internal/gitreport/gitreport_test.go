package gitreport

import (
	"bytes"
	"encoding/json"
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

	"github.com/hydronica/trial"
)

var (
	templateOnce sync.Once
	templateRoot string
	templateErr  error
)

func gitTemplateRoot() (string, error) {
	templateOnce.Do(func() {
		dir, err := os.MkdirTemp("", "gitreport-template-*")
		if err != nil {
			templateErr = err
			return
		}
		if err := runGit(dir, "-c", "init.templateDir=", "init", "--initial-branch=main"); err != nil {
			templateErr = err
			return
		}
		if err := runGit(dir, "config", "user.email", "test@example.com"); err != nil {
			templateErr = err
			return
		}
		if err := runGit(dir, "config", "user.name", "Test"); err != nil {
			templateErr = err
			return
		}
		if err := writeFile(filepath.Join(dir, "README"), "init\n"); err != nil {
			templateErr = err
			return
		}
		if err := runGit(dir, "add", "README"); err != nil {
			templateErr = err
			return
		}
		if err := runGit(dir, "commit", "-m", "chore: init"); err != nil {
			templateErr = err
			return
		}
		templateRoot = dir
	})
	return templateRoot, templateErr
}

func copyTemplateRepo() (Git, string, error) {
	root, err := gitTemplateRoot()
	if err != nil {
		return Git{}, "", err
	}
	dest, err := os.MkdirTemp("", "gitreport-case-*")
	if err != nil {
		return Git{}, "", err
	}
	if err := os.CopyFS(dest, os.DirFS(root)); err != nil {
		_ = os.RemoveAll(dest)
		return Git{}, "", err
	}
	// CopyFS does not copy mode bits; git cares about file content only.
	return Git{Root: dest}, dest, nil
}

func initFixtureRepo(commits ...string) (Git, string, error) {
	g, dir, err := copyTemplateRepo()
	if err != nil {
		return Git{}, "", err
	}
	for _, msg := range commits {
		if err := writeFile(filepath.Join(dir, "file.txt"), msg+"\n"); err != nil {
			return Git{}, "", err
		}
		if err := runGit(dir, "add", "file.txt"); err != nil {
			return Git{}, "", err
		}
		if err := runGit(dir, "commit", "-m", msg); err != nil {
			return Git{}, "", err
		}
	}
	return g, dir, nil
}

func runGit(dir string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_PAGER=cat")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return nil
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}

// extractSections returns === title === headings in document order.
func extractSections(out string) []string {
	var titles []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "=== ") && strings.HasSuffix(line, " ===") {
			titles = append(titles, strings.TrimSuffix(strings.TrimPrefix(line, "=== "), " ==="))
		}
	}
	return titles
}

func reviewSnippets(scope string) []string {
	if scope == "uncommitted" {
		return []string{
			"Review scope: uncommitted",
			"working tree changes only",
			"feat.go",
		}
	}
	return []string{"Review scope: branch", "feat.go"}
}

func TestResolveBaseRef(t *testing.T) {
	t.Parallel()
	type input struct {
		override string
	}
	fn := func(in input) (string, error) {
		g, _, err := copyTemplateRepo()
		if err != nil {
			return "", err
		}
		return ResolveBaseRef(g, in.override, "", "")
	}
	cases := trial.Cases[input, string]{
		"explicit override main": {
			Input:    input{override: "main"},
			Expected: "main",
		},
		"override missing": {
			Input:       input{override: "no-such-ref"},
			ExpectedErr: fmt.Errorf("Base ref not found: no-such-ref"),
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestReview(t *testing.T) {
	t.Parallel()
	type input struct {
		Scope string
	}
	type result struct {
		Sections []string
	}
	fn := func(in input) (result, error) {
		g, dir, err := initFixtureRepo("feat: add widget")
		if err != nil {
			return result{}, err
		}
		if err := runGit(dir, "checkout", "-b", "feature"); err != nil {
			return result{}, err
		}
		if err := writeFile(filepath.Join(dir, "feat.go"), "package p\n"); err != nil {
			return result{}, err
		}
		if in.Scope != "uncommitted" {
			if err := runGit(dir, "add", "feat.go"); err != nil {
				return result{}, err
			}
			if err := runGit(dir, "commit", "-m", "feat: widget code"); err != nil {
				return result{}, err
			}
		}
		var buf bytes.Buffer
		p := Printer{Out: &buf, Err: &buf}
		opts := ReviewOpts{Scope: in.Scope, NoFetch: true, Base: "main"}
		if in.Scope == "" {
			opts.Scope = "branch"
		}
		if err := Review(p, g, opts); err != nil {
			return result{}, err
		}
		got := buf.String()
		for _, sub := range reviewSnippets(in.Scope) {
			if !strings.Contains(got, sub) {
				return result{}, fmt.Errorf("output missing %q", sub)
			}
		}
		return result{Sections: extractSections(got)}, nil
	}
	cases := trial.Cases[input, result]{
		"branch scope lists sections in order": {
			Input: input{Scope: "branch"},
			Expected: result{
				Sections: []string{
					"Repository", "Scope", "Commits (main..HEAD)", "Files changed",
					"Policy documents", "Applicable rules", "Review checklist seed",
				},
			},
		},
		"uncommitted scope omits Commits section": {
			Input: input{Scope: "uncommitted"},
			Expected: result{
				Sections: []string{
					"Repository", "Scope", "Files changed",
					"Policy documents", "Applicable rules", "Review checklist seed",
				},
			},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

type prResult struct {
	Sections   []string
	GitHubLine string
	TargetLine string
	ForkLine   string
}

func TestPR(t *testing.T) {
	t.Parallel()
	type input struct {
		WithAPI            bool
		Upstream           string
		ForkParent         string
		ForkParentArchived bool
	}
	prSections := []string{
		"Context", "PR Readiness", "Branch push status", "Commits (main..HEAD)",
		"Merge simulation", "Files changed (three-dot vs base)",
		"Pull request target", "PR template",
	}
	fn := func(in input) (prResult, error) {
		g, dir, err := initFixtureRepo("feat: widget")
		if err != nil {
			return prResult{}, err
		}
		if err := runGit(dir, "remote", "add", "origin", "https://github.com/o/r.git"); err != nil {
			return prResult{}, err
		}
		if in.Upstream != "" {
			if err := runGit(dir, "remote", "add", "upstream", "https://github.com/"+in.Upstream+".git"); err != nil {
				return prResult{}, err
			}
		}
		if err := runGit(dir, "checkout", "-b", "feature"); err != nil {
			return prResult{}, err
		}
		if err := writeFile(filepath.Join(dir, "x.go"), "package x\n"); err != nil {
			return prResult{}, err
		}
		if err := runGit(dir, "add", "x.go"); err != nil {
			return prResult{}, err
		}
		if err := runGit(dir, "commit", "-m", "feat: add x"); err != nil {
			return prResult{}, err
		}
		var buf bytes.Buffer
		p := Printer{Out: &buf, Err: &buf}
		var api *Client
		if in.WithAPI {
			srv := newReportAPIServer(t, reportAPIOpts{
				login:              "octo",
				forkParent:         in.ForkParent,
				forkParentArchived: in.ForkParentArchived,
			})
			defer srv.Close()
			api = NewClientForTest(srv.URL, "tok")
		}
		if err := PR(p, g, api, PROpts{NoFetch: true, Base: "main"}); err != nil {
			return prResult{}, err
		}
		got := buf.String()
		var ghLine, targetLine, forkLine string
		for _, line := range strings.Split(got, "\n") {
			line = strings.TrimSpace(line)
			if ghLine == "" && strings.Contains(line, "GitHub") &&
				(strings.HasPrefix(line, "○") || strings.HasPrefix(line, "✓") || strings.HasPrefix(line, "✗")) {
				ghLine = line
			}
			if targetLine == "" && strings.Contains(line, "PR target:") {
				targetLine = line
			}
			if forkLine == "" && strings.HasPrefix(line, "⚠") && strings.Contains(line, "fork") {
				forkLine = line
			}
		}
		if ghLine == "" {
			return prResult{}, fmt.Errorf("output missing GitHub status line")
		}
		out := prResult{GitHubLine: ghLine, TargetLine: targetLine, ForkLine: forkLine}
		if !in.WithAPI {
			out.Sections = extractSections(got)
		}
		return out, nil
	}
	// Regression: a GitHub fork parent (often archived/stale, e.g. a fork
	// promoted to canonical) must not override the local git remotes.
	// Expected: upstream > origin/push remote wins; parent is advisory only.
	cases := trial.Cases[input, prResult]{
		"no-fetch offline skips github metadata": {
			Input: input{WithAPI: false},
			Expected: prResult{
				Sections:   prSections,
				GitHubLine: "○ GitHub metadata skipped (no token)",
				TargetLine: "→ PR target: o/r (from local 'origin' remote)",
			},
		},
		"no-fetch with api prints authenticated": {
			Input: input{WithAPI: true},
			Expected: prResult{
				GitHubLine: "✓ GitHub API authenticated",
				TargetLine: "→ PR target: o/r (from local 'origin' remote)",
			},
		},
		"archived fork parent does not override origin": {
			Input: input{WithAPI: true, ForkParent: "parent/repo", ForkParentArchived: true},
			Expected: prResult{
				GitHubLine: "✓ GitHub API authenticated",
				TargetLine: "→ PR target: o/r (from local 'origin' remote)",
				ForkLine:   "⚠ GitHub fork parent parent/repo is archived/read-only and was not used as PR target; local 'origin' remote (o/r) wins",
			},
		},
		"active fork parent does not override origin": {
			Input: input{WithAPI: true, ForkParent: "parent/repo"},
			Expected: prResult{
				GitHubLine: "✓ GitHub API authenticated",
				TargetLine: "→ PR target: o/r (from local 'origin' remote)",
				ForkLine:   "⚠ GitHub fork parent parent/repo differs from PR target o/r; local 'origin' remote wins",
			},
		},
		"upstream remote wins over archived fork parent": {
			Input: input{WithAPI: true, Upstream: "upstream/r", ForkParent: "parent/repo", ForkParentArchived: true},
			Expected: prResult{
				GitHubLine: "✓ GitHub API authenticated",
				TargetLine: "→ PR target: upstream/r (from local 'upstream' remote)",
				ForkLine:   "⚠ GitHub fork parent parent/repo is archived/read-only and was not used as PR target; local 'upstream' remote (upstream/r) wins",
			},
		},
	}
	trial.New(fn, cases).Comparer(prResultComparer).SubTest(t)
}

func prResultComparer(actual, expected interface{}) (bool, string) {
	a, ok := actual.(prResult)
	if !ok {
		return false, "actual is not prResult"
	}
	e, ok := expected.(prResult)
	if !ok {
		return false, "expected is not result"
	}
	if len(e.Sections) > 0 {
		eq, diff := trial.Equal(a.Sections, e.Sections)
		if !eq {
			return false, diff
		}
	}
	if e.GitHubLine != "" && a.GitHubLine != e.GitHubLine {
		return false, fmt.Sprintf("GitHubLine: got %q want %q", a.GitHubLine, e.GitHubLine)
	}
	if e.TargetLine != "" && a.TargetLine != e.TargetLine {
		return false, fmt.Sprintf("TargetLine: got %q want %q", a.TargetLine, e.TargetLine)
	}
	if e.ForkLine != "" && a.ForkLine != e.ForkLine {
		return false, fmt.Sprintf("ForkLine: got %q want %q", a.ForkLine, e.ForkLine)
	}
	return true, ""
}

// result is used by prResultComparer; alias for type name in comparer
type result = struct {
	Sections   []string
	GitHubLine string
}

func TestRelease(t *testing.T) {
	t.Parallel()
	g, dir, err := initFixtureRepo("fix: bug")
	if err != nil {
		t.Fatal(err)
	}
	if err := runGit(dir, "tag", "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(dir, "file.txt"), "after tag\n"); err != nil {
		t.Fatal(err)
	}
	if err := runGit(dir, "add", "file.txt"); err != nil {
		t.Fatal(err)
	}
	if err := runGit(dir, "commit", "-m", "feat: after tag"); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	p := Printer{Out: &buf, Err: &buf}
	if err := Release(p, g, nil, ReleaseOpts{NoFetch: true}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Context", "Release Readiness", "Bump Analysis", "Breaking Changes",
		"Commit Type Counts", "Commits since v1.0.0",
	}
	got := extractSections(buf.String())
	eq, diff := trial.Equal(got, want)
	if !eq {
		t.Fatal(diff)
	}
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

func TestBranch(t *testing.T) {
	t.Parallel()
	type input struct {
		API *Client
	}
	type branchExpect struct {
		Repo          string
		DefaultBranch string
		HasPRData     bool
		GHAuth        bool
	}
	fn := func(in input) (branchExpect, error) {
		g, dir, err := copyTemplateRepo()
		if err != nil {
			return branchExpect{}, err
		}
		if err := runGit(dir, "remote", "add", "origin", "https://github.com/o/r.git"); err != nil {
			return branchExpect{}, err
		}
		if err := runGit(dir, "checkout", "-b", "topic"); err != nil {
			return branchExpect{}, err
		}
		if err := runGit(dir, "commit", "--allow-empty", "-m", "feat: topic work"); err != nil {
			return branchExpect{}, err
		}
		var buf bytes.Buffer
		p := Printer{Out: &buf, Err: io.Discard}
		opts := BranchOpts{
			NoFetch: true, JSON: true, Scope: "both", Base: "main", Repo: "o/r",
		}
		if err := Branch(p, g, in.API, opts); err != nil {
			return branchExpect{}, err
		}
		out := buf.String()
		var doc branchJSON
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			return branchExpect{}, err
		}
		return branchExpect{
			Repo:          doc.Repo,
			DefaultBranch: doc.DefaultBranch,
			HasPRData:     doc.HasPRData,
			GHAuth:        doc.GHAuth,
		}, nil
	}
	srv := newReportAPIServer(t, reportAPIOpts{login: "octo", prPerPage: 2, prPages: 1})
	defer srv.Close()
	apiClient := NewClientForTest(srv.URL, "tok")

	cases := trial.Cases[input, branchExpect]{
		"json without api": {
			Input: input{},
			Expected: branchExpect{
				Repo: "o/r", DefaultBranch: "topic",
				HasPRData: false, GHAuth: false,
			},
		},
		"json sets has_pr_data when api present": {
			Input: input{API: apiClient},
			Expected: branchExpect{
				Repo: "o/r", DefaultBranch: "topic",
				HasPRData: true, GHAuth: true,
			},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestGlobToRegex(t *testing.T) {
	type input struct {
		glob string
		path string
	}
	fn := func(in input) (bool, error) {
		re, err := globToRegex(in.glob)
		if err != nil {
			return false, err
		}
		return re.MatchString(in.path), nil
	}
	cases := trial.Cases[input, bool]{
		"**/*_test.go matches nested test file": {Input: input{glob: "**/*_test.go", path: "pkg/foo_test.go"}, Expected: true},
		"**/*_test.go matches root test file":   {Input: input{glob: "**/*_test.go", path: "foo_test.go"}, Expected: true},
		"**/*_test.go rejects non-test go file": {Input: input{glob: "**/*_test.go", path: "pkg/foo.go"}, Expected: false},
	}
	trial.New(fn, cases).SubTest(t)
}

type reportAPIOpts struct {
	login              string
	prPerPage          int
	prPages            int
	forkParent         string
	forkParentArchived bool
}

func newReportAPIServer(t *testing.T, opts reportAPIOpts) *httptest.Server {
	t.Helper()
	if opts.login == "" {
		opts.login = "user"
	}
	if opts.prPerPage <= 0 {
		opts.prPerPage = 1
	}
	if opts.prPages <= 0 {
		opts.prPages = 1
	}
	prPage := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user":
			_ = json.NewEncoder(w).Encode(map[string]string{"login": opts.login})
		case r.URL.Path == "/repos/o/r":
			if opts.forkParent != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"default_branch": "main",
					"fork":           true,
					"parent": map[string]any{
						"full_name": opts.forkParent,
						"archived":  opts.forkParentArchived,
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
		case r.URL.Path == "/repos/o/r/branches":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "main", "protected": false}})
		case strings.HasPrefix(r.URL.Path, "/repos/o/r/pulls"):
			prPage++
			if prPage > opts.prPages {
				_ = json.NewEncoder(w).Encode([]any{})
				return
			}
			var batch []map[string]any
			for i := 0; i < opts.prPerPage; i++ {
				n := (prPage-1)*opts.prPerPage + i + 1
				batch = append(batch, map[string]any{
					"number": n, "state": "open", "updated_at": "2020-01-01T00:00:00Z",
					"head": map[string]string{"ref": fmt.Sprintf("branch-%d", n)},
					"user": map[string]string{"login": opts.login},
				})
			}
			_ = json.NewEncoder(w).Encode(batch)
		default:
			http.NotFound(w, r)
		}
	}))
}
