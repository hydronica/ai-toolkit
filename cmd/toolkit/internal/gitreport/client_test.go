package gitreport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/trial"
)

func TestResolveToken(t *testing.T) {
	type env struct {
		GHPAT       string
		GHToken     string
		GithubToken string
		HostsYAML   string
	}
	fn := func(in env) (string, error) {
		t.Setenv("GH_PAT", in.GHPAT)
		t.Setenv("GH_TOKEN", in.GHToken)
		t.Setenv("GITHUB_TOKEN", in.GithubToken)
		home := t.TempDir()
		t.Setenv("HOME", home)
		if in.HostsYAML != "" {
			dir := filepath.Join(home, ".config", "gh")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(in.HostsYAML), 0o600); err != nil {
				return "", err
			}
		}
		return ResolveToken()
	}
	cases := trial.Cases[env, string]{
		"GH_PAT wins": {
			Input:    env{GHPAT: "pat-env", HostsYAML: "github.com:\n  oauth_token: filetok\n"},
			Expected: "pat-env",
		},
		"GH_TOKEN over GITHUB_TOKEN": {
			Input:    env{GHToken: "from-gh-token", GithubToken: "from-github-token"},
			Expected: "from-gh-token",
		},
		"hosts.yml when env empty": {
			Input:    env{HostsYAML: "github.com:\n  oauth_token: filetok\n"},
			Expected: "filetok",
		},
		"none found": {
			Input:       env{},
			ExpectedErr: errNoToken,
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

func TestListPullRequests_limit(t *testing.T) {
	call := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/repos/o/r/pulls") {
			http.NotFound(w, r)
			return
		}
		call++
		perPage := 100
		if p := r.URL.Query().Get("per_page"); p == "50" {
			perPage = 50
		}
		var batch []map[string]any
		for i := 0; i < perPage; i++ {
			batch = append(batch, map[string]any{
				"number": call*perPage + i, "state": "open", "updated_at": "2020-01-01T00:00:00Z",
				"head": map[string]string{"ref": "b"}, "user": map[string]string{"login": "u"},
			})
		}
		_ = json.NewEncoder(w).Encode(batch)
	}))
	defer srv.Close()
	c := NewClientForTest(srv.URL, "tok")
	prs, _, err := c.ListPullRequests("o/r", 50)
	if err != nil || len(prs) != 50 {
		t.Fatalf("ListPullRequests: %d %v", len(prs), err)
	}
}

func TestForkParent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"fork": true,
			"parent": map[string]string{"full_name": "parent/repo"},
		})
	}))
	defer srv.Close()
	c := NewClientForTest(srv.URL, "tok")
	parent, err := c.ForkParent("fork/repo")
	if err != nil || parent != "parent/repo" {
		t.Fatalf("ForkParent: %q %v", parent, err)
	}
}