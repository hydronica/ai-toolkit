package gitreport

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ReviewOpts configures toolkit review.
type ReviewOpts struct {
	Base    string
	Scope   string // branch | uncommitted
	NoFetch bool
}

// Review writes a local review summary like review_sum.sh.
func Review(p Printer, g Git, opts ReviewOpts) error {
	if opts.Scope == "" {
		opts.Scope = "branch"
	}
	switch opts.Scope {
	case "branch", "uncommitted":
	default:
		return fmt.Errorf("Invalid --scope: %s (use branch or uncommitted)", opts.Scope)
	}

	if isShallow(g.Root) {
		p.warnf("Warning: shallow clone (.git/shallow). Merge-base may be incomplete until history is deep enough.\n")
	}

	defaultRemote, integrationRemote := configuredRemotes(g)
	if !opts.NoFetch {
		if defaultRemote != "" {
			tryFetch(p, g, defaultRemote, true, false)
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
	currentBranch := g.OutputOK("rev-parse", "--abbrev-ref", "HEAD")
	if currentBranch == "" {
		currentBranch = "HEAD"
	}
	mb := g.OutputOK("merge-base", "HEAD", base)

	parts := parseBaseRemoteBranch(g, base)
	if parts.Remote != "" && parts.Remote != defaultRemote && !opts.NoFetch {
		tryFetch(p, g, parts.Remote, true, false)
	}

	changed := collectChangedFiles(g, opts.Scope, base)
	policyDocs := discoverPolicyDocs(g.Root, changed)
	rules := discoverApplicableRules(g.Root, changed)

	p.section("Repository")
	p.linef("Repository: %s\n", g.Root)
	p.linef("Branch:     %s\n", currentBranch)
	p.linef("HEAD:       %s\n", headSHA)
	p.linef("Base:       %s (%s)\n", base, baseSHA)
	if mb != "" {
		p.linef("Merge-base: %s\n", mb)
	}

	p.section("Scope")
	p.printf("Review scope: %s\n", opts.Scope)
	if opts.Scope == "branch" {
		p.println("Includes committed changes (" + base + "...HEAD) plus staged, unstaged, and untracked working tree changes.")
	} else {
		p.println("Includes staged, unstaged, and untracked working tree changes only.")
	}
	p.printf("Changed file count: %d\n", len(changed))

	if opts.Scope == "branch" {
		p.section(fmt.Sprintf("Commits (%s..HEAD)", base))
		count := g.OutputOK("rev-list", "--count", base+"..HEAD")
		if count != "" && count != "0" {
			logOut := g.OutputOK("log", "--oneline", "--no-decorate", base+"..HEAD")
			if logOut != "" {
				p.println(logOut)
			}
		} else {
			p.printf("(no commits in range %s..HEAD)\n", base)
		}
	}

	p.section("Files changed")
	if len(changed) == 0 {
		p.printf("No changed files for scope '%s'.\n", opts.Scope)
	} else {
		if opts.Scope == "branch" {
			if st := g.OutputOK("diff", "--shortstat", base+"...HEAD"); st != "" {
				p.printf("Committed range (%s...HEAD): %s\n\n", base, st)
			}
		}
		if st := g.OutputOK("diff", "--shortstat"); st != "" {
			p.printf("Unstaged: %s\n", st)
		}
		if st := g.OutputOK("diff", "--cached", "--shortstat"); st != "" {
			p.printf("Staged: %s\n", st)
		}
		untracked := strings.Split(strings.TrimSpace(g.OutputOK("ls-files", "--others", "--exclude-standard")), "\n")
		untrackedCount := 0
		for _, u := range untracked {
			if u != "" {
				untrackedCount++
			}
		}
		if untrackedCount > 0 {
			p.printf("Untracked: %d file(s)\n", untrackedCount)
		}
		p.println("")
		p.println("paths:")
		for _, path := range changed {
			p.printf("  %s\n", path)
		}
	}

	p.section("Policy documents")
	if _, err := os.Stat(filepath.Join(g.Root, "CONTRIBUTING.md")); err == nil {
		p.println("✓ CONTRIBUTING.md")
	} else {
		p.println("○ CONTRIBUTING.md (not found at repo root)")
	}
	agentsFound := false
	for _, doc := range policyDocs {
		if strings.HasSuffix(doc, "/AGENTS.md") || strings.HasSuffix(doc, "AGENTS.md") {
			agentsFound = true
			rel := strings.TrimPrefix(doc, g.Root+"/")
			p.printf("✓ %s\n", rel)
		}
	}
	if !agentsFound {
		p.println("○ AGENTS.md (not found at repo root or along changed paths)")
	}

	p.section("Applicable rules")
	if rules.hasProjectRules {
		p.printf("Project rules root: %s\n", rules.rulesRoot)
	} else {
		p.println("○ No project .mdc rules found under .cursor/rules/")
		home, _ := os.UserHomeDir()
		rulesSource := filepath.Join(home, ".cursor", "ai-toolkit", "rules-source")
		if st, err := os.Stat(rulesSource); err == nil && st.IsDir() {
			p.printf("  Fallback source: %s\n", rulesSource)
			p.println("  Suggestion: run install_rules to install project rules.")
		} else {
			p.printf("  Fallback source not found at %s\n", rulesSource)
			p.println("  Suggestion: run install.sh from ai-toolkit, then install_rules in this project.")
		}
	}

	if len(rules.alwaysApply) > 0 {
		p.println("")
		p.println("alwaysApply:")
		for _, rule := range rules.alwaysApply {
			p.printf("  %s\n", relRule(g.Root, rule))
		}
	}
	if len(rules.globMatched) > 0 {
		p.println("")
		p.println("glob-matched:")
		for _, entry := range rules.globMatched {
			parts := strings.SplitN(entry, "::", 2)
			rule, glob := parts[0], ""
			if len(parts) > 1 {
				glob = parts[1]
			}
			p.printf("  %s (globs: %s)\n", relRule(g.Root, rule), glob)
		}
	}
	if len(rules.descriptionOnly) > 0 {
		p.println("")
		p.println("description-only (agent may include when task matches):")
		for _, rule := range rules.descriptionOnly {
			p.printf("  %s\n", relRule(g.Root, rule))
		}
	}
	if len(rules.readForReview) > 0 {
		p.println("")
		p.println("read for review:")
		for _, rule := range rules.readForReview {
			if strings.HasPrefix(rule, g.Root+"/") {
				p.printf("  %s\n", relRule(g.Root, rule))
			} else {
				p.printf("  %s\n", rule)
			}
		}
	} else {
		p.println("")
		p.println("(no applicable rules matched changed files)")
	}

	p.section("Review checklist seed")
	p.println(reviewChecklistSeed)
	return nil
}

const reviewChecklistSeed = `# PR Ready

## Summary
<fill: 1-3 sentences on what changed and overall readiness>

## Compliance
| Check | Status | Notes |
|-------|--------|-------|
| CONTRIBUTING.md | pass/fail/n-a | |
| AGENTS.md | pass/fail/n-a | |
| Rules applied | pass/fail/n-a | |

## Findings
| Severity | Location | Source | Finding |
|----------|----------|--------|---------|
| | | | |

## Test plan
<fill: commands or manual checks>

## Verdict
<Approve / Approve with nits / Request changes — include blocker count>`

func relRule(root, path string) string {
	return strings.TrimPrefix(path, root+"/")
}

func collectChangedFiles(g Git, scope, base string) []string {
	var files []string
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		for _, existing := range files {
			if existing == path {
				return
			}
		}
		files = append(files, path)
	}
	if scope == "uncommitted" {
		for _, line := range strings.Split(g.OutputOK("diff", "--name-only"), "\n") {
			add(line)
		}
		for _, line := range strings.Split(g.OutputOK("diff", "--cached", "--name-only"), "\n") {
			add(line)
		}
	} else {
		for _, line := range strings.Split(g.OutputOK("diff", "--name-only", base+"...HEAD"), "\n") {
			add(line)
		}
		for _, line := range strings.Split(g.OutputOK("diff", "--name-only"), "\n") {
			add(line)
		}
		for _, line := range strings.Split(g.OutputOK("diff", "--cached", "--name-only"), "\n") {
			add(line)
		}
	}
	for _, line := range strings.Split(g.OutputOK("ls-files", "--others", "--exclude-standard"), "\n") {
		add(line)
	}
	return files
}

func discoverPolicyDocs(root string, changed []string) []string {
	var docs []string
	add := func(doc string) {
		if st, err := os.Stat(doc); err != nil || st.IsDir() {
			return
		}
		for _, d := range docs {
			if d == doc {
				return
			}
		}
		docs = append(docs, doc)
	}
	add(filepath.Join(root, "CONTRIBUTING.md"))
	if len(changed) == 0 {
		add(filepath.Join(root, "AGENTS.md"))
		return docs
	}
	for _, path := range changed {
		dir := root
		if i := strings.LastIndex(path, "/"); i >= 0 {
			dir = filepath.Join(root, path[:i])
		}
		for strings.HasPrefix(dir, root) {
			add(filepath.Join(dir, "AGENTS.md"))
			if dir == root {
				break
			}
			dir = filepath.Dir(dir)
		}
	}
	return docs
}

type rulesDiscovery struct {
	rulesRoot       string
	hasProjectRules bool
	alwaysApply     []string
	globMatched     []string
	descriptionOnly []string
	readForReview   []string
}

func discoverApplicableRules(root string, changed []string) rulesDiscovery {
	var d rulesDiscovery
	d.rulesRoot = filepath.Join(root, ".cursor", "rules")
	home, _ := os.UserHomeDir()
	rulesSource := filepath.Join(home, ".cursor", "ai-toolkit", "rules-source")

	ruleSet := map[string]struct{}{}
	addRule := func(r string) {
		if st, err := os.Stat(r); err != nil || st.IsDir() {
			return
		}
		if _, ok := ruleSet[r]; ok {
			return
		}
		ruleSet[r] = struct{}{}
		d.readForReview = append(d.readForReview, r)
	}

	hasGo, hasGoTest := false, false
	for _, path := range changed {
		switch {
		case strings.HasSuffix(path, "_test.go"):
			hasGoTest, hasGo = true, true
		case strings.HasSuffix(path, ".go"):
			hasGo = true
		case strings.Contains(path, "go-standards.mdc"), strings.Contains(path, "go-testing.mdc"),
			strings.Contains(path, "go-project-structure.md"):
			hasGo = true
			if strings.Contains(path, "go-testing") {
				hasGoTest = true
			}
		}
		switch {
		case strings.HasSuffix(path, ".mdc") && !strings.Contains(path, "/"):
			addRule(filepath.Join(root, path))
		case strings.HasPrefix(path, "rules/"):
			addRule(filepath.Join(root, path))
		case strings.Contains(path, ".cursor/rules/") && strings.HasSuffix(path, ".mdc"):
			addRule(filepath.Join(root, path))
		}
	}

	var mdcFiles []string
	_ = filepath.WalkDir(d.rulesRoot, func(path string, de os.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".mdc") {
			mdcFiles = append(mdcFiles, path)
		}
		return nil
	})
	sort.Strings(mdcFiles)
	for _, rule := range mdcFiles {
		always := frontmatterValue(rule, "alwaysApply")
		if always == "true" {
			addRule(rule)
			d.alwaysApply = appendUnique(d.alwaysApply, rule)
		}
		glob := frontmatterValue(rule, "globs")
		if glob != "" {
			for _, path := range changed {
				if pathMatchesGlob(path, glob) {
					addRule(rule)
					entry := rule + "::" + glob
					d.globMatched = appendUnique(d.globMatched, entry)
					break
				}
			}
		}
		desc := frontmatterValue(rule, "description")
		if desc != "" && always != "true" && glob == "" {
			d.descriptionOnly = appendUnique(d.descriptionOnly, rule)
		}
	}
	d.hasProjectRules = len(mdcFiles) > 0

	if hasGo || hasGoTest {
		basenamePresent := func(base string) bool {
			for _, r := range d.readForReview {
				if filepath.Base(r) == base {
					return true
				}
			}
			return false
		}
		for _, candidate := range []string{
			filepath.Join(d.rulesRoot, "ai-toolkit", "go-standards.mdc"),
			filepath.Join(d.rulesRoot, "ai-toolkit", "go-testing.mdc"),
			filepath.Join(rulesSource, "go-standards.mdc"),
			filepath.Join(rulesSource, "go-testing.mdc"),
		} {
			if st, err := os.Stat(candidate); err != nil || st.IsDir() {
				continue
			}
			if strings.Contains(candidate, "go-standards") && hasGo && !basenamePresent("go-standards.mdc") {
				addRule(candidate)
			}
			if strings.Contains(candidate, "go-testing") && hasGoTest && !basenamePresent("go-testing.mdc") {
				addRule(candidate)
			}
		}
		for _, companion := range []string{
			filepath.Join(d.rulesRoot, "ai-toolkit", "go-project-structure.md"),
			filepath.Join(rulesSource, "go-project-structure.md"),
		} {
			if st, err := os.Stat(companion); err == nil && !st.IsDir() && hasGo && !basenamePresent("go-project-structure.md") {
				addRule(companion)
			}
		}
	}
	return d
}

func appendUnique(slice []string, s string) []string {
	for _, x := range slice {
		if x == s {
			return slice
		}
	}
	return append(slice, s)
}

func frontmatterValue(file, key string) string {
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return ""
	}
	inFM := true
	prefix := key + ":"
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			break
		}
		if !inFM {
			continue
		}
		line := lines[i]
		if strings.HasPrefix(line, prefix) {
			val := strings.TrimSpace(strings.TrimPrefix(line, prefix))
			val = strings.Trim(val, `"'`)
			return val
		}
	}
	return ""
}

func pathMatchesGlob(path, glob string) bool {
	re, err := globToRegex(glob)
	if err != nil {
		return false
	}
	return re.MatchString(path)
}

func globToRegex(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for len(glob) > 0 {
		ch := glob[0]
		glob = glob[1:]
		switch ch {
		case '*':
			if strings.HasPrefix(glob, "*/") {
				b.WriteString("(.*/)?")
				glob = glob[2:]
			} else if strings.HasPrefix(glob, "*") {
				b.WriteString(".*")
				glob = glob[1:]
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString(".")
		case '.', '/', '[', ']', '(', ')', '+', '^', '$', '|', '\\':
			b.WriteByte('\\')
			b.WriteByte(ch)
		default:
			b.WriteByte(ch)
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}