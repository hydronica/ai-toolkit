package gitreport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

func TestResolveBaseRef(t *testing.T) {
	g, _ := initFixtureRepo(t)
	got, err := ResolveBaseRef(g, "main", "", "")
	if err != nil || got != "main" {
		t.Fatalf("ResolveBaseRef(main) = %q, %v; want main, nil", got, err)
	}
}

func TestReview(t *testing.T) {
	type input struct {
		Scope string
	}
	type result struct {
		Sections []string
		Contains []string
	}
	mustContain := func(scope string) []string {
		switch scope {
		case "uncommitted":
			return []string{
				"Review scope: uncommitted",
				"working tree changes only",
				"feat.go",
			}
		default:
			return []string{"Review scope: branch", "feat.go"}
		}
	}
	fn := func(in input) (result, error) {
		g, _ := initFixtureRepo(t, "feat: add widget")
		runGit(t, g.Root, "checkout", "-b", "feature")
		writeFile(t, filepath.Join(g.Root, "feat.go"), "package p\n")
		if in.Scope != "uncommitted" {
			runGit(t, g.Root, "add", "feat.go")
			runGit(t, g.Root, "commit", "-m", "feat: widget code")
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
		snippets := mustContain(in.Scope)
		for _, sub := range snippets {
			if !strings.Contains(got, sub) {
				return result{}, fmt.Errorf("output missing %q", sub)
			}
		}
		return result{Sections: extractSections(got), Contains: snippets}, nil
	}
	cases := trial.Cases[input, result]{
		"branch scope lists sections in order": {
			Input: input{Scope: "branch"},
			Expected: result{
				Sections: []string{
					"Repository", "Scope", "Commits (main..HEAD)", "Files changed",
					"Policy documents", "Applicable rules", "Review checklist seed",
				},
				Contains: mustContain("branch"),
			},
		},
		"uncommitted scope omits Commits section": {
			Input: input{Scope: "uncommitted"},
			Expected: result{
				Sections: []string{
					"Repository", "Scope", "Files changed",
					"Policy documents", "Applicable rules", "Review checklist seed",
				},
				Contains: mustContain("uncommitted"),
			},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestPR(t *testing.T) {
	type input struct {
		WithAPI bool
	}
	type result struct {
		Sections   []string
		GitHubLine string
	}
	prSections := []string{
		"Context", "PR Readiness", "Branch push status", "Commits (main..HEAD)",
		"Merge simulation", "Files changed (three-dot vs base)",
		"Pull request target", "PR template",
	}
	fn := func(in input) (result, error) {
		g, _ := initFixtureRepo(t, "feat: widget")
		runGit(t, g.Root, "remote", "add", "origin", "https://github.com/o/r.git")
		runGit(t, g.Root, "checkout", "-b", "feature")
		writeFile(t, filepath.Join(g.Root, "x.go"), "package x\n")
		runGit(t, g.Root, "add", "x.go")
		runGit(t, g.Root, "commit", "-m", "feat: add x")
		var buf bytes.Buffer
		p := Printer{Out: &buf, Err: &buf}
		var api *Client
		if in.WithAPI {
			srv := newReportAPIServer(t, reportAPIOpts{login: "octo"})
			defer srv.Close()
			api = NewClientForTest(srv.URL, "tok")
		}
		if err := PR(p, g, api, PROpts{NoFetch: true, Base: "main"}); err != nil {
			return result{}, err
		}
		got := buf.String()
		var ghLine string
		for _, line := range strings.Split(got, "\n") {
			line = strings.TrimSpace(line)
			if strings.Contains(line, "GitHub") &&
				(strings.HasPrefix(line, "○") || strings.HasPrefix(line, "✓") || strings.HasPrefix(line, "✗")) {
				ghLine = line
				break
			}
		}
		if ghLine == "" {
			return result{}, fmt.Errorf("output missing GitHub status line")
		}
		return result{Sections: extractSections(got), GitHubLine: ghLine}, nil
	}
	cases := trial.Cases[input, result]{
		"no-fetch offline skips github metadata": {
			Input: input{WithAPI: false},
			Expected: result{
				Sections:   prSections,
				GitHubLine: "○ GitHub metadata skipped (no token)",
			},
		},
		"no-fetch with api prints authenticated": {
			Input: input{WithAPI: true},
			Expected: result{
				Sections:   prSections,
				GitHubLine: "✓ GitHub API authenticated",
			},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestRelease(t *testing.T) {
	fn := func(_ string) ([]string, error) {
		g, _ := initFixtureRepo(t, "fix: bug")
		runGit(t, g.Root, "tag", "v1.0.0")
		writeFile(t, filepath.Join(g.Root, "file.txt"), "after tag\n")
		runGit(t, g.Root, "add", "file.txt")
		runGit(t, g.Root, "commit", "-m", "feat: after tag")
		var buf bytes.Buffer
		p := Printer{Out: &buf, Err: &buf}
		if err := Release(p, g, nil, ReleaseOpts{NoFetch: true}); err != nil {
			return nil, err
		}
		return extractSections(buf.String()), nil
	}
	cases := trial.Cases[string, []string]{
		"tagged repo lists release sections in order": {
			Input: "",
			Expected: []string{
				"Context", "Release Readiness", "Bump Analysis", "Breaking Changes",
				"Commit Type Counts", "Commits since v1.0.0",
			},
		},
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

func TestBranch(t *testing.T) {
	type input struct {
		API *Client
	}
	type branchExpect struct {
		Repo          string
		DefaultBranch string
		HasPRData     bool
		PRTruncated   bool
		GHAuth        bool
	}
	fn := func(in input) (branchExpect, error) {
		g, _ := initFixtureRepo(t)
		runGit(t, g.Root, "remote", "add", "origin", "https://github.com/o/r.git")
		runGit(t, g.Root, "checkout", "-b", "topic")
		runGit(t, g.Root, "commit", "--allow-empty", "-m", "feat: topic work")
		var buf bytes.Buffer
		p := Printer{Out: &buf, Err: ioDiscard{}}
		opts := BranchOpts{
			NoFetch: true, JSON: true, Scope: "both", Base: "main", Repo: "o/r",
		}
		if err := Branch(p, g, in.API, opts); err != nil {
			return branchExpect{}, err
		}
		out := buf.String()
		if !json.Valid([]byte(out)) {
			return branchExpect{}, fmt.Errorf("invalid JSON output")
		}
		var doc branchJSON
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			return branchExpect{}, err
		}
		if doc.LinkageSummary.Paired < 0 {
			return branchExpect{}, fmt.Errorf("linkage_summary missing paired count")
		}
		return branchExpect{
			Repo:          doc.Repo,
			DefaultBranch: doc.DefaultBranch,
			HasPRData:     doc.HasPRData,
			PRTruncated:   doc.PRTruncated,
			GHAuth:        doc.GHAuth,
		}, nil
	}
	srv := newReportAPIServer(t, reportAPIOpts{login: "octo", prPerPage: 2, prPages: 1})
	defer srv.Close()
	apiClient := NewClientForTest(srv.URL, "tok")

	truncSrv := newReportAPIServer(t, reportAPIOpts{login: "octo", prPerPage: 100, prPages: 6})
	defer truncSrv.Close()
	truncClient := NewClientForTest(truncSrv.URL, "tok")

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
		"json sets pr_truncated at limit": {
			Input: input{API: truncClient},
			Expected: branchExpect{
				Repo: "o/r", DefaultBranch: "topic",
				HasPRData: true, PRTruncated: true, GHAuth: true,
			},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }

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
	login     string
	prPerPage int
	prPages   int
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

func TestNewClient(t *testing.T) {
	type expected struct {
		Nil   bool
		Token string
	}
	fn := func(usePAT bool) (expected, error) {
		t.Setenv("GH_PAT", "")
		t.Setenv("GH_TOKEN", "")
		t.Setenv("GITHUB_TOKEN", "")
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("PATH", "/usr/bin:/bin")
		if usePAT {
			t.Setenv("GH_PAT", "pat-only")
		}
		c := NewClient()
		if c == nil {
			return expected{Nil: true}, nil
		}
		return expected{Token: c.Token}, nil
	}
	cases := trial.Cases[bool, expected]{
		"GH_PAT without gh binary": {Input: true, Expected: expected{Token: "pat-only"}},
		"no token returns nil client": {Input: false, Expected: expected{Nil: true}},
	}
	trial.New(fn, cases).SubTest(t)
}