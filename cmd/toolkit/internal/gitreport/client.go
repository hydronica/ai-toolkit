package gitreport

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v2"
)

const DefaultAPIBase = "https://api.github.com"

var errNoToken = errors.New("no github token")

// Client calls the GitHub API with a bearer token.
type Client struct {
	APIBase    string
	HTTPClient *http.Client
	Token      string

	login     string
	loginDone bool
	loginErr  error
}

// NewClient returns a client when ResolveToken finds a token, else nil.
func NewClient() *Client {
	tok, err := ResolveToken()
	if err != nil || tok == "" {
		return nil
	}
	c := &Client{
		APIBase:    DefaultAPIBase,
		HTTPClient: http.DefaultClient,
		Token:      tok,
	}
	return c
}

// NewClientForTest builds a client against apiBase (e.g. httptest server URL).
func NewClientForTest(apiBase, token string) *Client {
	return &Client{
		APIBase:    strings.TrimRight(apiBase, "/"),
		HTTPClient: http.DefaultClient,
		Token:      token,
	}
}

// ResolveToken picks a token: GH_PAT, GH_TOKEN, GITHUB_TOKEN, gh hosts.yml, gh auth token.
func ResolveToken() (string, error) {
	for _, key := range []string{"GH_PAT", "GH_TOKEN", "GITHUB_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v, nil
		}
	}
	if t, err := tokenFromHostsYAML(); err == nil && t != "" {
		return t, nil
	}
	if t := tokenFromGhCLI(); t != "" {
		return t, nil
	}
	return "", errNoToken
}

func tokenFromGhCLI() string {
	if _, err := exec.LookPath("gh"); err != nil {
		return ""
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func tokenFromHostsYAML() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, ".config", "gh", "hosts.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var root map[string]any
	if err := yaml.Unmarshal(data, &root); err != nil {
		return "", err
	}
	host := root["github.com"]
	return findOAuthToken(host), nil
}

func findOAuthToken(v any) string {
	switch m := v.(type) {
	case map[any]any:
		if t, ok := m["oauth_token"].(string); ok && t != "" {
			return t
		}
		if users, ok := m["users"]; ok {
			if t := findOAuthToken(users); t != "" {
				return t
			}
		}
		for _, val := range m {
			if t := findOAuthToken(val); t != "" {
				return t
			}
		}
	case map[string]any:
		if t, ok := m["oauth_token"].(string); ok && t != "" {
			return t
		}
		if users, ok := m["users"]; ok {
			if t := findOAuthToken(users); t != "" {
				return t
			}
		}
		for _, val := range m {
			if t := findOAuthToken(val); t != "" {
				return t
			}
		}
	}
	return ""
}

// Ping checks GET /user. OK means the token works.
func (c *Client) Ping() error {
	if c == nil || c.Token == "" {
		return errNoToken
	}
	_, err := c.CurrentUser()
	return err
}

// CurrentUser returns the authenticated login.
func (c *Client) CurrentUser() (string, error) {
	if c == nil || c.Token == "" {
		return "", errNoToken
	}
	if c.loginDone {
		return c.login, c.loginErr
	}
	c.loginDone = true
	body, err := c.get("/user")
	if err != nil {
		c.loginErr = err
		return "", err
	}
	var u struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(body, &u); err != nil {
		c.loginErr = err
		return "", err
	}
	if u.Login == "" {
		c.loginErr = errors.New("empty login")
		return "", c.loginErr
	}
	c.login = u.Login
	return c.login, nil
}

// DefaultBranch returns the repository default branch name.
func (c *Client) DefaultBranch(repo string) (string, error) {
	if c == nil || c.Token == "" {
		return "", errNoToken
	}
	body, err := c.get("/repos/" + repo)
	if err != nil {
		return "", err
	}
	var r struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	return r.DefaultBranch, nil
}

// ForkParent returns parent.full_name for forks, or empty.
func (c *Client) ForkParent(repo string) (string, error) {
	if c == nil || c.Token == "" {
		return "", errNoToken
	}
	body, err := c.get("/repos/" + repo)
	if err != nil {
		return "", err
	}
	var r struct {
		Fork   bool `json:"fork"`
		Parent *struct {
			FullName string `json:"full_name"`
		} `json:"parent"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", err
	}
	if r.Fork && r.Parent != nil {
		return r.Parent.FullName, nil
	}
	return "", nil
}

// ProtectedBranchNames lists protected branch names (paginated).
func (c *Client) ProtectedBranchNames(repo string) ([]string, error) {
	if c == nil || c.Token == "" {
		return nil, errNoToken
	}
	var names []string
	err := c.paginate("/repos/"+repo+"/branches", 100, func(page []byte) error {
		var branches []struct {
			Name      string `json:"name"`
			Protected bool `json:"protected"`
		}
		if err := json.Unmarshal(page, &branches); err != nil {
			return err
		}
		for _, b := range branches {
			if b.Protected {
				names = append(names, b.Name)
			}
		}
		return nil
	})
	return names, err
}

// PullRequest is metadata for branch audit.
type PullRequest struct {
	Number      int
	State       string // OPEN, CLOSED, MERGED
	HeadRef     string
	MergedAt    string
	ClosedAt    string
	UpdatedAt   string
	AuthorLogin string
}

// ListPullRequests fetches up to limit PRs (newest pages first). truncated is true when limit hit.
func (c *Client) ListPullRequests(repo string, limit int) ([]PullRequest, bool, error) {
	if c == nil || c.Token == "" {
		return nil, false, errNoToken
	}
	if limit <= 0 {
		limit = 500
	}
	var all []PullRequest
	truncated := false
	page := 1
	for len(all) < limit {
		perPage := 100
		if limit-len(all) < perPage {
			perPage = limit - len(all)
		}
		path := fmt.Sprintf("/repos/%s/pulls?state=all&per_page=%d&page=%d&sort=updated&direction=desc", repo, perPage, page)
		body, err := c.get(path)
		if err != nil {
			return all, truncated, err
		}
		var pulls []struct {
			Number    int    `json:"number"`
			State     string `json:"state"`
			MergedAt  *string `json:"merged_at"`
			ClosedAt  *string `json:"closed_at"`
			UpdatedAt string `json:"updated_at"`
			Head      struct {
				Ref string `json:"ref"`
			} `json:"head"`
			User struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if err := json.Unmarshal(body, &pulls); err != nil {
			return all, truncated, err
		}
		if len(pulls) == 0 {
			break
		}
		for _, p := range pulls {
			st := strings.ToUpper(p.State)
			if p.MergedAt != nil && *p.MergedAt != "" {
				st = "MERGED"
			}
			pr := PullRequest{
				Number: p.Number, State: st, HeadRef: p.Head.Ref,
				UpdatedAt: p.UpdatedAt, AuthorLogin: p.User.Login,
			}
			if p.MergedAt != nil {
				pr.MergedAt = *p.MergedAt
			}
			if p.ClosedAt != nil {
				pr.ClosedAt = *p.ClosedAt
			}
			all = append(all, pr)
			if len(all) >= limit {
				truncated = len(pulls) == perPage || page > 1
				break
			}
		}
		if len(all) >= limit {
			if len(pulls) >= perPage {
				truncated = true
			}
			break
		}
		if len(pulls) < perPage {
			break
		}
		page++
	}
	return all, truncated, nil
}

// PullRequestTemplateFilename returns the first template filename from GraphQL, if any.
func (c *Client) PullRequestTemplateFilename(owner, name string) (string, error) {
	if c == nil || c.Token == "" {
		return "", errNoToken
	}
	query := `query($owner:String!,$name:String!){repository(owner:$owner,name:$name){pullRequestTemplates{filename}}}`
	var body struct {
		Query string `json:"query"`
		Variables map[string]string `json:"variables"`
	}
	body.Query = query
	body.Variables = map[string]string{"owner": owner, "name": name}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, c.APIBase+"/graphql", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	c.setHeaders(req)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("graphql: %s", resp.Status)
	}
	var out struct {
		Data struct {
			Repository struct {
				Templates []struct {
					Filename string `json:"filename"`
				} `json:"pullRequestTemplates"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	if len(out.Data.Repository.Templates) > 0 {
		return out.Data.Repository.Templates[0].Filename, nil
	}
	return "", nil
}

// FileContents decodes default-branch file content at repo path.
func (c *Client) FileContents(repo, path string) (string, error) {
	if c == nil || c.Token == "" {
		return "", errNoToken
	}
	body, err := c.get("/repos/" + repo + "/contents/" + path)
	if err != nil {
		return "", err
	}
	var f struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.Unmarshal(body, &f); err != nil {
		return "", err
	}
	if f.Encoding != "base64" {
		return "", errors.New("unexpected encoding")
	}
	dec, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil {
		return "", err
	}
	return string(dec), nil
}

func (c *Client) get(path string) ([]byte, error) {
	if c == nil || c.Token == "" {
		return nil, errNoToken
	}
	req, err := http.NewRequest(http.MethodGet, c.APIBase+path, nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return data, fmt.Errorf("%s %s: %s", req.Method, path, resp.Status)
	}
	return data, nil
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
}

var linkNext = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func (c *Client) paginate(pathPrefix string, perPage int, fn func([]byte) error) error {
	if c == nil || c.Token == "" {
		return errNoToken
	}
	if perPage <= 0 {
		perPage = 100
	}
	sep := "?"
	if strings.Contains(pathPrefix, "?") {
		sep = "&"
	}
	nextURL := c.APIBase + pathPrefix + sep + fmt.Sprintf("per_page=%d", perPage)
	for nextURL != "" {
		req, err := http.NewRequest(http.MethodGet, nextURL, nil)
		if err != nil {
			return err
		}
		c.setHeaders(req)
		resp, err := c.HTTPClient.Do(req)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("GET %s: %s", nextURL, resp.Status)
		}
		if err := fn(data); err != nil {
			return err
		}
		nextURL = ""
		if link := resp.Header.Get("Link"); link != "" {
			if m := linkNext.FindStringSubmatch(link); len(m) > 1 {
				u, err := url.Parse(m[1])
				if err == nil {
					if strings.HasPrefix(u.Path, "/") {
						nextURL = c.APIBase + u.Path
					} else {
						nextURL = m[1]
					}
					if u.RawQuery != "" {
						nextURL += "?" + u.RawQuery
					}
				}
			}
		}
	}
	return nil
}