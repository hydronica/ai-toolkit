package gitreport

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// PROpts configures toolkit pr.
type PROpts struct {
	Base    string
	NoFetch bool
}

var prTemplateFiles = []string{
	".github/pull_request_template.md",
	".github/PULL_REQUEST_TEMPLATE.md",
	"pull_request_template.md",
	"PULL_REQUEST_TEMPLATE.md",
	"docs/pull_request_template.md",
	"docs/PULL_REQUEST_TEMPLATE.md",
}

var prTemplateDirs = []string{
	".github/PULL_REQUEST_TEMPLATE",
	".github/pull_request_template",
	"PULL_REQUEST_TEMPLATE",
	"pull_request_template",
	"docs/PULL_REQUEST_TEMPLATE",
	"docs/pull_request_template",
}

type prTemplateInfo struct {
	source    string
	path      string
	scope     string
	extra     string
	ghFlag    string
	useBuiltin bool
}

const defaultPRTemplateBody = `### Quality check

- [ ] Documentation included
- [ ] Test coverage

### Summary

<fill from commit messages and changed paths>
`

// PR writes PR context like pr_sum.sh.
func PR(p Printer, g Git, api *Client, opts PROpts) error {
	if api == nil {
		warnGitHubSkipped(p)
	}

	if isShallow(g.Root) {
		p.warnf("Warning: shallow clone (.git/shallow). Merge-base and conflict simulation may be incomplete until history is deep enough (e.g. git fetch --unshallow).\n")
	}
	if g.OutputOK("status", "--porcelain") != "" {
		p.warnf("Warning: working tree has uncommitted changes; commit list and diff stats describe committed history only.\n")
	}

	defaultRemote, integrationRemote := configuredRemotes(g)
	if !opts.NoFetch {
		if defaultRemote != "" {
			tryFetch(p, g, defaultRemote, true, false)
		} else {
			p.warnf("Warning: no 'origin' remote; skipping origin fetch.\n")
		}
		if integrationRemote != "" && integrationRemote != defaultRemote {
			tryFetch(p, g, integrationRemote, true, false)
		}
	}

	base, err := ResolveBaseRef(g, opts.Base, EnvPRBase(), integrationRemote)
	if err != nil {
		return err
	}
	baseSHA := g.OutputOK("rev-parse", base+"^{commit}")
	headSHA := g.OutputOK("rev-parse", "HEAD")

	parts := parseBaseRemoteBranch(g, base)
	if parts.Remote != "" && parts.Remote != defaultRemote && !opts.NoFetch {
		tryFetch(p, g, parts.Remote, true, false)
	}

	currentBranch := g.OutputOK("rev-parse", "--abbrev-ref", "HEAD")
	if currentBranch == "" {
		currentBranch = "HEAD"
	}

	st := resolveBranchPush(g, currentBranch, headSHA)
	if st.remote != "" && st.remote != defaultRemote && st.remote != integrationRemote &&
		st.remote != parts.Remote && !opts.NoFetch {
		tryFetch(p, g, st.remote, true, false)
	}

	p.section("Context")
	p.linef("Repository: %s\n", g.Root)
	p.linef("HEAD:       %s (%s)\n", currentBranch, headSHA)
	p.linef("Base:       %s (%s)\n", base, baseSHA)
	mb := g.OutputOK("merge-base", "HEAD", base)
	if mb != "" {
		p.linef("Merge-base: %s\n", mb)
	}
	staleOriginNote(p, g, base, defaultRemote, integrationRemote)

	mergeOK, mergeOut := mergeTreeOK(g, base, "HEAD")

	target := detectPRTarget(g, api, st)
	targetRepo := target.slug
	tmpl := detectPRTemplate(g.Root, targetRepo, api)

	var userErr error
	if api != nil {
		_, userErr = api.CurrentUser()
	}

	p.section("PR Readiness")
	printGitHubAuthStatus(p, api, userErr)
	switch st.status {
	case "up-to-date":
		p.printf("✓ Branch '%s' is pushed and up-to-date with %s\n", currentBranch, st.remote)
	case "detached":
		p.println("✗ Detached HEAD state")
	case "missing":
		p.printf("✗ Branch '%s' not pushed to any remote\n", currentBranch)
	case "ahead":
		p.printf("✗ Branch '%s' has unpushed commits (%s)\n", currentBranch, st.remote)
	case "behind":
		p.printf("✗ Branch '%s' is behind %s/%s\n", currentBranch, st.remote, currentBranch)
	case "diverged":
		p.printf("✗ Branch '%s' has diverged from %s/%s\n", currentBranch, st.remote, currentBranch)
	default:
		if st.remote != "" {
			p.printf("✗ Branch '%s' differs from %s/%s\n", currentBranch, st.remote, currentBranch)
		}
	}
	if mergeOK {
		p.println("✓ No merge conflicts detected")
	} else {
		p.println("⚠ Potential merge conflicts (see Merge simulation section)")
	}
	if strings.Contains(targetRepo, "/") {
		if target.remote != "" {
			p.printf("→ PR target: %s (from local '%s' remote)\n", targetRepo, target.remote)
		} else {
			p.printf("→ PR target: %s\n", targetRepo)
		}
		if advisory := forkAdvisory(target); advisory != "" {
			p.println(advisory)
		}
	} else {
		p.println("⚠ Could not determine PR target repository")
	}

	p.section("Branch push status")
	printBranchPushStatus(p, g, currentBranch, headSHA, st)

	p.section(fmt.Sprintf("Commits (%s..HEAD)", base))
	if !g.RunOK("merge-base", "--is-ancestor", base, "HEAD") && !g.RunOK("merge-base", "--is-ancestor", "HEAD", base) {
		p.printf("Warning: %s and HEAD diverged.\n", base)
	}
	count := g.OutputOK("rev-list", "--count", base+"..HEAD")
	if count != "" && count != "0" {
		p.println(g.OutputOK("log", "--oneline", "--no-decorate", base+"..HEAD"))
	} else {
		p.printf("(no commits in range %s..HEAD)\n", base)
	}

	p.section("Merge simulation")
	if mergeOK {
		p.println("No conflicts.")
	} else if mergeOut != "" {
		p.println("Potential conflicts — rebase likely.")
		p.println(mergeOut)
	} else {
		p.println("Merge check skipped (git merge-tree --write-tree failed; need Git 2.38+ and full objects).")
	}

	p.section("Files changed (three-dot vs base)")
	shortstat := g.OutputOK("diff", "--shortstat", base+"...HEAD")
	if shortstat == "" {
		p.println("No diff (no changes vs merge-base range).")
	} else {
		p.println(shortstat)
		p.println("")
		p.println("added   removed  path")
		p.println(g.OutputOK("diff", "--numstat", base+"...HEAD"))
		p.println("")
		p.println("(Note: '-\t-' indicates binary files)")
	}

	p.section("Pull request target")
	if strings.Contains(targetRepo, "/") {
		p.printf("Target repository: %s\n", targetRepo)
		if target.remote != "" {
			p.printf("Source: local git remote '%s' (GitHub fork status is advisory only)\n", target.remote)
		}
		if target.pushSlug != "" && targetRepo != target.pushSlug {
			p.println("Fork workflow detected:")
			p.printf("  Push to: %s:%s\n", target.pushSlug, currentBranch)
			p.printf("  PR to: %s\n", targetRepo)
		} else {
			p.printf("Direct workflow: PR within %s\n", targetRepo)
		}
		if advisory := forkAdvisory(target); advisory != "" {
			p.println(advisory)
			if target.fork.Parent != "" && target.fork.Parent != targetRepo &&
				!target.fork.ParentArchived && !target.fork.ParentDisabled {
				p.printf("  To contribute to %s instead, point the 'upstream' remote at it or create the PR with --repo %s.\n", target.fork.Parent, target.fork.Parent)
			}
		}
	} else {
		p.println("Could not determine PR target (GitHub token may be missing, or no GitHub remote)")
	}

	p.section("PR template")
	printPRTemplateSection(p, g, tmpl, targetRepo, api)
	return nil
}

func detectPRTemplate(root, targetRepo string, api *Client) prTemplateInfo {
	var t prTemplateInfo
	t.useBuiltin = true
	t.ghFlag = "--body-file <filled-template-file>"
	if local := findLocalPRTemplate(root); local != "" {
		t.source = "local"
		t.scope = "repository"
		t.path = local
		t.useBuiltin = false
		t.ghFlag = "--template " + local
		return t
	}
	if api != nil && strings.Contains(targetRepo, "/") {
		if name := firstRemotePRTemplate(api, targetRepo); name != "" {
			t.source = "remote"
			t.path = name
			t.scope = "repository"
			t.useBuiltin = false
			t.ghFlag = "--template " + name
			return t
		}
	}
	return t
}

func findLocalPRTemplate(root string) string {
	for _, candidate := range prTemplateFiles {
		path := filepath.Join(root, candidate)
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return candidate
		}
	}
	for _, dir := range prTemplateDirs {
		dirPath := filepath.Join(root, dir)
		st, err := os.Stat(dirPath)
		if err != nil || !st.IsDir() {
			continue
		}
		entries, err := os.ReadDir(dirPath)
		if err != nil {
			continue
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			lower := strings.ToLower(e.Name())
			if strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown") {
				names = append(names, e.Name())
			}
		}
		if len(names) == 0 {
			continue
		}
		// sort names
		for i := 0; i < len(names); i++ {
			for j := i + 1; j < len(names); j++ {
				if names[j] < names[i] {
					names[i], names[j] = names[j], names[i]
				}
			}
		}
		return dir + "/" + names[0]
	}
	return ""
}

func firstRemotePRTemplate(api *Client, slug string) string {
	parts := strings.SplitN(slug, "/", 2)
	if len(parts) != 2 {
		return ""
	}
	name, err := api.PullRequestTemplateFilename(parts[0], parts[1])
	if err != nil {
		return ""
	}
	return name
}

func printPRTemplateSection(p Printer, g Git, t prTemplateInfo, targetRepo string, api *Client) {
	if !t.useBuiltin {
		switch t.source {
		case "local":
			p.printf("✓ Repository template: %s\n", t.path)
		case "remote":
			p.printf("✓ Template on default branch: %s (%s)\n", t.path, t.scope)
			if _, err := os.Stat(filepath.Join(g.Root, t.path)); err != nil {
				p.println("  (fetched from GitHub below)")
			}
		case "org-default":
			org := strings.Split(targetRepo, "/")[0]
			p.printf("✓ Organization default template: %s/.github/%s\n", org, t.path)
			p.println("  (fetched from GitHub below)")
		}
		if t.extra != "" {
			p.println(t.extra)
		}
		p.printf("Use with: gh pr create --title \"<title>\" %s\n", t.ghFlag)
	} else {
		p.println("○ No repository or organization PR template found")
		p.println("Use the default ai-toolkit pull_request template below.")
	}
	p.println("")
	body := loadPRTemplateBody(g.Root, t, targetRepo, api)
	if body != "" {
		p.println(body)
	}
}

func loadPRTemplateBody(root string, t prTemplateInfo, targetRepo string, api *Client) string {
	if t.useBuiltin {
		return defaultPRTemplateBody
	}
	if _, err := os.Stat(filepath.Join(root, t.path)); err == nil {
		data, err := os.ReadFile(filepath.Join(root, t.path))
		if err == nil {
			return string(data)
		}
	}
	if api == nil || !strings.Contains(targetRepo, "/") {
		p := Printer{Err: os.Stderr}
		p.warnf("Warning: could not load template content for %s (GitHub token or target repo required).\n", t.path)
		return ""
	}
	if body, err := api.FileContents(targetRepo, t.path); err == nil {
		return body
	}
	return ""
}

type pushState struct {
	remote     string
	remoteSHA  string
	status     string // up-to-date, ahead, behind, diverged, differ, missing, detached
	ahead      string
	behind     string
	matches    []pushMatch
	hintRemote string
	pushOK     bool
}

type pushMatch struct {
	remote string
	sha    string
}

func configuredPushRemote(g Git, branch string) string {
	if remote := g.OutputOK("config", "--get", "branch."+branch+".pushRemote"); remote != "" {
		return remote
	}
	if remote := g.OutputOK("config", "--get", "remote.pushDefault"); remote != "" {
		return remote
	}
	pushRef := g.OutputOK("rev-parse", "--symbolic-full-name", "@{push}")
	if strings.HasPrefix(pushRef, "refs/remotes/") {
		rest := strings.TrimPrefix(pushRef, "refs/remotes/")
		if i := strings.Index(rest, "/"); i >= 0 {
			return rest[:i]
		}
	}
	if remote := g.OutputOK("config", "--get", "branch."+branch+".remote"); remote != "" {
		return remote
	}
	return ""
}

func remoteBranchSHA(g Git, remote, branch string) string {
	out := g.OutputOK("ls-remote", "--heads", remote, "refs/heads/"+branch)
	ref := "refs/heads/" + branch
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == ref {
			return fields[0]
		}
	}
	return ""
}

func compareHeadToRemoteSHA(g Git, remoteSHA, headSHA string) string {
	if remoteSHA == "" {
		return "missing"
	}
	if remoteSHA == headSHA {
		return "up-to-date"
	}
	if g.RunOK("cat-file", "-e", remoteSHA+"^{commit}") {
		if g.RunOK("merge-base", "--is-ancestor", remoteSHA, headSHA) {
			return "ahead"
		}
		if g.RunOK("merge-base", "--is-ancestor", headSHA, remoteSHA) {
			return "behind"
		}
		return "diverged"
	}
	return "differ"
}

func resolveBranchPush(g Git, branch, headSHA string) pushState {
	var st pushState
	st.status = "missing"
	if branch == "" || branch == "HEAD" {
		st.status = "detached"
		return st
	}
	configured := configuredPushRemote(g, branch)
	if configured != "" {
		st.hintRemote = configured
	} else if remoteExists(g, "origin") {
		st.hintRemote = "origin"
	} else if r := firstRemote(g); r != "" {
		st.hintRemote = r
	}
	for _, remote := range strings.Split(g.OutputOK("remote"), "\n") {
		remote = strings.TrimSpace(remote)
		if remote == "" {
			continue
		}
		if sha := remoteBranchSHA(g, remote, branch); sha != "" {
			st.matches = append(st.matches, pushMatch{remote: remote, sha: sha})
		}
	}
	st.remote = pickPushRemote(st.matches, configured, headSHA, true)
	if st.remote == "" {
		st.remote = pickPushRemote(st.matches, configured, headSHA, false)
	}
	if st.remote == "" {
		return st
	}
	for _, m := range st.matches {
		if m.remote == st.remote {
			st.remoteSHA = m.sha
			break
		}
	}
	st.status = compareHeadToRemoteSHA(g, st.remoteSHA, headSHA)
	switch st.status {
	case "up-to-date":
		st.pushOK = true
	case "ahead":
		st.ahead = g.OutputOK("rev-list", "--count", st.remoteSHA+".."+headSHA)
		if st.ahead == "" {
			st.ahead = "?"
		}
	case "behind":
		st.behind = g.OutputOK("rev-list", "--count", headSHA+".."+st.remoteSHA)
		if st.behind == "" {
			st.behind = "?"
		}
	}
	return st
}

func pickPushRemote(matches []pushMatch, configured, headSHA string, uptodateOnly bool) string {
	order := pushPickOrder(matches, configured)
	for _, remote := range order {
		var sha string
		for _, m := range matches {
			if m.remote == remote {
				sha = m.sha
				break
			}
		}
		if sha == "" {
			continue
		}
		if uptodateOnly && sha != headSHA {
			continue
		}
		return remote
	}
	return ""
}

func pushPickOrder(matches []pushMatch, configured string) []string {
	seen := map[string]struct{}{}
	var order []string
	add := func(r string) {
		if r == "" {
			return
		}
		if _, ok := seen[r]; ok {
			return
		}
		seen[r] = struct{}{}
		order = append(order, r)
	}
	add(configured)
	add("origin")
	for _, m := range matches {
		add(m.remote)
	}
	return order
}

func printBranchPushStatus(p Printer, g Git, branch, headSHA string, st pushState) {
	if st.status == "detached" {
		p.println("Detached HEAD state - cannot check push status")
		return
	}
	switch st.status {
	case "up-to-date":
		p.printf("✓ Branch '%s' is pushed and up-to-date with %s/%s\n", branch, st.remote, branch)
	case "missing":
		p.printf("✗ Branch '%s' not found on any remote\n", branch)
		if st.hintRemote != "" {
			p.printf("Run: git push -u %s %s\n", st.hintRemote, branch)
		} else {
			p.println("No git remotes configured.")
		}
	case "ahead":
		p.printf("✗ Branch '%s' exists on %s but local is ahead\n", branch, st.remote)
		p.printf("Unpushed commits: %s\n", st.ahead)
		p.printf("Run: git push %s %s\n", st.remote, branch)
	case "behind":
		p.printf("✗ Branch '%s' exists on %s but local is behind\n", branch, st.remote)
		p.printf("Remote is %s commit(s) ahead of local\n", st.behind)
		p.printf("Run: git fetch %s && git status\n", st.remote)
	case "diverged":
		p.printf("✗ Branch '%s' exists on %s but local has diverged\n", branch, st.remote)
		p.printf("Run: git fetch %s && git status\n", st.remote)
	default:
		p.printf("✗ Branch '%s' exists on %s but local differs from remote\n", branch, st.remote)
		p.printf("Run: git fetch %s && git status\n", st.remote)
	}
	extra := false
	for _, m := range st.matches {
		if m.remote == st.remote {
			continue
		}
		if !extra {
			p.println("Also found on:")
			extra = true
		}
		p.printf("  %s\n", describeRemoteBranchStatus(g, m.remote, branch, headSHA, m.sha))
	}
}

func describeRemoteBranchStatus(g Git, remote, branch, headSHA, sha string) string {
	status := compareHeadToRemoteSHA(g, sha, headSHA)
	switch status {
	case "up-to-date":
		return fmt.Sprintf("%s/%s (up to date)", remote, branch)
	case "ahead":
		n := g.OutputOK("rev-list", "--count", sha+".."+headSHA)
		if n == "" {
			n = "?"
		}
		return fmt.Sprintf("%s/%s (%s unpushed commit(s))", remote, branch, n)
	case "behind":
		n := g.OutputOK("rev-list", "--count", headSHA+".."+sha)
		if n == "" {
			n = "?"
		}
		return fmt.Sprintf("%s/%s (%s commit(s) behind remote)", remote, branch, n)
	case "diverged":
		return fmt.Sprintf("%s/%s (diverged from local)", remote, branch)
	default:
		return fmt.Sprintf("%s/%s (differs from local)", remote, branch)
	}
}

// prTargetInfo is the resolved PR target. Local git remotes are
// authoritative: slug comes from the 'upstream' remote when present,
// otherwise from the push/origin remote. GitHub fork status (fork) is
// advisory only and never overrides the local remotes — fork parents are
// often archived, stale, or unrelated to where the user is working.
type prTargetInfo struct {
	slug     string
	remote   string
	pushSlug string
	fork     ForkInfo
}

func detectPRTarget(g Git, api *Client, st pushState) prTargetInfo {
	pushSlug, pushRemote := pushRemoteSlug(g, st)
	slug, remote := pushSlug, pushRemote
	if remoteExists(g, "upstream") {
		if upstreamSlug := remoteRepoSlug(g, "upstream"); strings.Contains(upstreamSlug, "/") {
			slug, remote = upstreamSlug, "upstream"
		}
	}
	target := prTargetInfo{slug: slug, remote: remote, pushSlug: pushSlug}
	if api != nil && strings.Contains(pushSlug, "/") {
		if fork, err := api.ForkInfo(pushSlug); err == nil {
			target.fork = fork
		}
	}
	return target
}

// pushRemoteSlug returns the slug of the first candidate remote with a
// GitHub URL, in push, hint, origin, then any-remote order.
func pushRemoteSlug(g Git, st pushState) (string, string) {
	candidates := []string{st.remote, st.hintRemote, "origin", firstRemote(g)}
	seen := map[string]bool{}
	for _, remote := range candidates {
		if remote == "" || seen[remote] {
			continue
		}
		seen[remote] = true
		if slug := remoteRepoSlug(g, remote); strings.Contains(slug, "/") {
			return slug, remote
		}
	}
	return "", ""
}

// forkAdvisory returns a warning when GitHub fork status disagrees with
// the local-remote PR target, or when the target/parent is read-only.
// Empty means GitHub status agrees (or is unavailable).
func forkAdvisory(target prTargetInfo) string {
	parent := target.fork.Parent
	if parent != "" && parent != target.slug {
		if target.fork.ParentArchived {
			return fmt.Sprintf("⚠ GitHub fork parent %s is archived/read-only and was not used as PR target; local '%s' remote (%s) wins", parent, target.remote, target.slug)
		}
		if target.fork.ParentDisabled {
			return fmt.Sprintf("⚠ GitHub fork parent %s is disabled/read-only and was not used as PR target; local '%s' remote (%s) wins", parent, target.remote, target.slug)
		}
		return fmt.Sprintf("⚠ GitHub fork parent %s differs from PR target %s; local '%s' remote wins", parent, target.slug, target.remote)
	}
	archived, disabled := target.fork.Archived, target.fork.Disabled
	if parent == target.slug {
		archived, disabled = target.fork.ParentArchived, target.fork.ParentDisabled
	}
	if archived {
		return fmt.Sprintf("⚠ PR target %s is archived/read-only on GitHub", target.slug)
	}
	if disabled {
		return fmt.Sprintf("⚠ PR target %s is disabled/read-only on GitHub", target.slug)
	}
	return ""
}

func mergeTreeOK(g Git, base, head string) (bool, string) {
	out, err := g.Output("merge-tree", "--write-tree", base, head)
	if err != nil {
		return false, out
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 1 && len(lines[0]) == 40 {
		return isHex40(lines[0]), out
	}
	return false, out
}

func isHex40(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func staleOriginNote(p Printer, g Git, base, defaultRemote, integrationRemote string) {
	if integrationRemote != "upstream" || defaultRemote == "" {
		return
	}
	for _, stale := range []string{"origin/main", "origin/master"} {
		if !g.RunOK("rev-parse", "--verify", stale+"^{commit}") {
			continue
		}
		if stale != base {
			behind := g.OutputOK("rev-list", "--count", stale+".."+base)
			n, _ := strconv.Atoi(behind)
			if n > 0 {
				p.printf("Note: %s is %s commit(s) behind %s; using %s as integration base.\n", stale, behind, base, base)
			}
		}
		break
	}
}
