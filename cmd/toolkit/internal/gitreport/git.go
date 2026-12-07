package gitreport

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Git runs git -C root with GIT_PAGER=cat.
type Git struct {
	Root string
}

func (g Git) run(args ...string) (stdout string, stderr string, err error) {
	cmd := exec.Command("git", append([]string{"-C", g.Root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_PAGER=cat")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return strings.TrimSpace(outBuf.String()), strings.TrimSuffix(errBuf.String(), "\n"), err
}

// Output returns combined stdout on success; on failure returns stdout, stderr, and err.
func (g Git) Output(args ...string) (string, error) {
	stdout, stderr, err := g.run(args...)
	if err != nil {
		if stderr != "" {
			return stdout, fmt.Errorf("%s: %w", stderr, err)
		}
		return stdout, err
	}
	return stdout, nil
}

// OutputOK ignores errors and returns stdout only.
func (g Git) OutputOK(args ...string) string {
	out, _ := g.Output(args...)
	return out
}

// Run runs git and returns only the error.
func (g Git) Run(args ...string) error {
	_, _, err := g.run(args...)
	return err
}

// RunOK returns true when git succeeds.
func (g Git) RunOK(args ...string) bool {
	return g.Run(args...) == nil
}

// OpenRepo returns Git for the work tree containing startDir (or startDir if empty).
func OpenRepo(startDir string) (Git, error) {
	if startDir == "" {
		var err error
		startDir, err = os.Getwd()
		if err != nil {
			return Git{}, err
		}
	}
	top, err := exec.Command("git", "-C", startDir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return Git{}, fmt.Errorf("Not inside a Git repository")
	}
	return Git{Root: strings.TrimSpace(string(top))}, nil
}

var slugRE = regexp.MustCompile(`github\.com[:/]([^/]+/[^/]+?)(?:\.git)?$`)

// ParseRepoSlug extracts owner/repo from a GitHub remote URL.
func ParseRepoSlug(url string) string {
	if m := slugRE.FindStringSubmatch(url); len(m) > 1 {
		return m[1]
	}
	return ""
}

// RemoteHostName returns the hostname from a remote URL.
func RemoteHostName(g Git, remote string) (string, bool) {
	url, err := g.Output("remote", "get-url", remote)
	if err != nil || url == "" {
		return "", false
	}
	var authority string
	if strings.Contains(url, "://") {
		rest := url[strings.Index(url, "://")+3:]
		if i := strings.Index(rest, "/"); i >= 0 {
			authority = rest[:i]
		} else {
			authority = rest
		}
	} else if i := strings.Index(url, ":"); i >= 0 {
		authority = url[:i]
	} else {
		authority = url
	}
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		authority = authority[at+1:]
	}
	if colon := strings.Index(authority, ":"); colon >= 0 {
		authority = authority[:colon]
	}
	hostRE := regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	if !hostRE.MatchString(authority) {
		return "", false
	}
	return authority, true
}

func firstRemote(g Git) string {
	lines := strings.Split(g.OutputOK("remote"), "\n")
	for _, r := range lines {
		r = strings.TrimSpace(r)
		if r != "" {
			return r
		}
	}
	return ""
}

func remoteRepoSlug(g Git, remote string) string {
	url := g.OutputOK("remote", "get-url", remote)
	if url == "" {
		return ""
	}
	return ParseRepoSlug(url)
}

func remoteExists(g Git, name string) bool {
	return g.RunOK("remote", "get-url", name)
}

func configuredRemotes(g Git) (defaultRemote, integrationRemote string) {
	if remoteExists(g, "origin") {
		defaultRemote = "origin"
	}
	if remoteExists(g, "upstream") {
		integrationRemote = "upstream"
	} else if defaultRemote != "" {
		integrationRemote = defaultRemote
	}
	return defaultRemote, integrationRemote
}

type baseParts struct {
	Remote string
	Branch string
}

func parseBaseRemoteBranch(g Git, base string) baseParts {
	var p baseParts
	sym := g.OutputOK("rev-parse", "--verify", "--symbolic-full-name", base)
	switch {
	case strings.HasPrefix(sym, "refs/remotes/"):
		rest := strings.TrimPrefix(sym, "refs/remotes/")
		if i := strings.Index(rest, "/"); i >= 0 {
			p.Remote = rest[:i]
			p.Branch = rest[i+1:]
		}
	case strings.HasPrefix(sym, "refs/heads/"):
		p.Branch = strings.TrimPrefix(sym, "refs/heads/")
	}
	return p
}

// ResolveBaseRef picks integration base per pr_sum/review_sum rules.
func ResolveBaseRef(g Git, override, envPRBase, integrationRemote string) (string, error) {
	if override != "" {
		if !g.RunOK("rev-parse", "--verify", override+"^{commit}") {
			return "", fmt.Errorf("Base ref not found: %s", override)
		}
		return override, nil
	}
	if envPRBase != "" {
		if !g.RunOK("rev-parse", "--verify", envPRBase+"^{commit}") {
			return "", fmt.Errorf("PR_BASE not found: %s", envPRBase)
		}
		return envPRBase, nil
	}
	if integrationRemote == "" {
		return "", fmt.Errorf("Could not resolve base ref. Set PR_BASE, pass --base, or add an origin/upstream remote.")
	}
	sym := g.OutputOK("symbolic-ref", "-q", "refs/remotes/"+integrationRemote+"/HEAD")
	if sym != "" {
		candidate := strings.TrimPrefix(sym, "refs/remotes/")
		if g.RunOK("rev-parse", "--verify", candidate+"^{commit}") {
			return candidate, nil
		}
	}
	for _, candidate := range []string{integrationRemote + "/main", integrationRemote + "/master"} {
		if g.RunOK("rev-parse", "--verify", candidate+"^{commit}") {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("Could not resolve base ref. Set PR_BASE, pass --base, or ensure %s/main (or %s/master / %s/HEAD) exists after fetch.", integrationRemote, integrationRemote, integrationRemote)
}

func tryFetch(p Printer, g Git, remote string, doFetch, tags bool) {
	if !doFetch {
		return
	}
	fetchRemote(p, g, remote, fetchOpts{section: true, tags: tags})
}

func tryFetchQuiet(p Printer, g Git, remote string) bool {
	return fetchRemote(p, g, remote, fetchOpts{quiet: true})
}

type fetchOpts struct {
	section bool
	tags    bool
	quiet   bool
}

func fetchRemote(p Printer, g Git, remote string, opt fetchOpts) bool {
	if remote == "" || !remoteExists(g, remote) {
		return false
	}
	args := []string{"fetch", "--prune"}
	if opt.tags {
		args = append(args, "--tags")
	}
	args = append(args, remote)
	ok := g.RunOK(args...)
	if opt.quiet {
		if !ok {
			p.warnf("Warning: git fetch %s failed. Continuing with local refs.\n", remote)
		}
		return ok
	}
	if opt.section {
		p.section("Fetch (" + remote + ")")
	}
	if ok {
		msg := "✓ Fetched " + remote + " successfully"
		if opt.tags {
			msg = "✓ Fetched " + remote + " and updated tags"
		}
		p.println(msg)
	} else {
		p.warnf("Warning: git fetch %s failed. Continuing with local refs.\n", remote)
	}
	return ok
}

func isShallow(repoRoot string) bool {
	_, err := os.Stat(repoRoot + "/.git/shallow")
	return err == nil
}