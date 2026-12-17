package gitreport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hydronica/trial"
)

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

func TestResolveToken(t *testing.T) {
	type env struct {
		GHPAT       string
		GHToken     string
		GithubToken string
	}
	fn := func(in env) (string, error) {
		t.Setenv("GH_PAT", in.GHPAT)
		t.Setenv("GH_TOKEN", in.GHToken)
		t.Setenv("GITHUB_TOKEN", in.GithubToken)
		t.Setenv("PATH", "/usr/bin:/bin")
		return ResolveToken(), nil
	}
	cases := trial.Cases[env, string]{
		"GH_PAT wins over other env": {
			Input:    env{GHPAT: "pat-env", GHToken: "gh-tok", GithubToken: "github-tok"},
			Expected: "pat-env",
		},
		"GH_TOKEN over GITHUB_TOKEN": {
			Input:    env{GHToken: "from-gh-token", GithubToken: "from-github-token"},
			Expected: "from-gh-token",
		},
		"GITHUB_TOKEN alone": {
			Input:    env{GithubToken: "from-github-token"},
			Expected: "from-github-token",
		},
		"none found": {
			Input:    env{},
			Expected: "",
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestDefaultBranch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"default_branch": "main"})
	}))
	defer srv.Close()
	c := NewClientForTest(srv.URL, "tok")
	got, err := c.DefaultBranch("o/r")
	if err != nil || got != "main" {
		t.Fatalf("DefaultBranch: %q %v", got, err)
	}
}

func TestListPullRequests(t *testing.T) {
	type input struct {
		limit int
		pages int
	}
	type result struct {
		count     int
		truncated bool
	}
	fn := func(in input) (result, error) {
		page := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/repos/o/r/pulls") {
				http.NotFound(w, r)
				return
			}
			page++
			perPage := 100
			if p := r.URL.Query().Get("per_page"); p == "50" {
				perPage = 50
			}
			if page > in.pages {
				_ = json.NewEncoder(w).Encode([]any{})
				return
			}
			n := perPage
			if page == 1 && in.limit == 50 {
				n = 40 // partial page: not truncated
			}
			var batch []map[string]any
			for i := 0; i < n; i++ {
				batch = append(batch, map[string]any{
					"number": page*perPage + i, "state": "open", "updated_at": "2020-01-01T00:00:00Z",
					"head": map[string]string{"ref": "b"}, "user": map[string]string{"login": "u"},
				})
			}
			_ = json.NewEncoder(w).Encode(batch)
		}))
		defer srv.Close()
		c := NewClientForTest(srv.URL, "tok")
		prs, truncated, err := c.ListPullRequests("o/r", in.limit)
		if err != nil {
			return result{}, err
		}
		return result{count: len(prs), truncated: truncated}, nil
	}
	cases := trial.Cases[input, result]{
		"partial page below limit not truncated": {
			Input:    input{limit: 50, pages: 2},
			Expected: result{count: 40, truncated: false},
		},
		"truncated when limit hit on full page": {
			Input:    input{limit: 500, pages: 6},
			Expected: result{count: 500, truncated: true},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestForkInfo(t *testing.T) {
	fn := func(repo string) (ForkInfo, error) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/fork/repo":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"fork":   true,
					"parent": map[string]any{"full_name": "parent/repo", "archived": false},
				})
			case "/repos/fork/archived-repo":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"fork":   true,
					"parent": map[string]any{"full_name": "parent/repo", "archived": true},
				})
			case "/repos/plain/repo":
				_ = json.NewEncoder(w).Encode(map[string]any{"fork": false})
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		return NewClientForTest(srv.URL, "tok").ForkInfo(repo)
	}
	cases := trial.Cases[string, ForkInfo]{
		"active fork parent": {
			Input:    "fork/repo",
			Expected: ForkInfo{Parent: "parent/repo"},
		},
		"archived fork parent": {
			Input:    "fork/archived-repo",
			Expected: ForkInfo{Parent: "parent/repo", ParentArchived: true},
		},
		"non-fork repo has no parent": {
			Input:    "plain/repo",
			Expected: ForkInfo{},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestPullRequestTemplateFilename(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"repository": map[string]any{
					"pullRequestTemplates": []map[string]string{{"filename": "pull_request_template.md"}},
				},
			},
		})
	}))
	defer srv.Close()
	c := NewClientForTest(srv.URL, "tok")
	got, err := c.PullRequestTemplateFilename("o", "r")
	if err != nil || got != "pull_request_template.md" {
		t.Fatalf("PullRequestTemplateFilename: %q %v", got, err)
	}
}
