package gitreport

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// BranchOpts configures toolkit branch.
type BranchOpts struct {
	Remote       string
	Repo         string
	Base         string
	KeepPatterns []string
	MinScore     int
	Scope        string // remote, local, both
	JSON         bool
	NoFetch      bool
}

type branchRow struct {
	Bucket     string
	Branch     string
	Score      int
	Reasons    string
	LastCommit string
	Ahead      int
	PRNumber   string
	PRState    string
	PRMerged   string
	MergedPR   string
	SHA        string
	DaysAgo    int
	Author     string
}

type prIndexEntry struct {
	Number    string
	State     string
	Merged    bool
	HeadSHA   string
	ClosedAt  string
	UpdatedAt string
	Author    string
}

// Branch audits branches like branch_sum.sh.
func Branch(p Printer, g Git, api *Client, opts BranchOpts) error {
	if opts.Scope == "" {
		opts.Scope = "both"
	}
	switch opts.Scope {
	case "remote", "local", "both":
	default:
		return fmt.Errorf("--scope must be remote, local, or both")
	}

	remoteName := opts.Remote
	if remoteName == "" {
		if remoteExists(g, "origin") {
			remoteName = "origin"
		} else if r := firstRemote(g); r != "" {
			remoteName = r
		}
	}
	if remoteName == "" {
		return fmt.Errorf("No git remote found. Pass --remote.")
	}
	if !remoteExists(g, remoteName) {
		return fmt.Errorf("Remote '%s' not found", remoteName)
	}

	suppressRemoteDelete := remoteName == "upstream"
	if suppressRemoteDelete {
		p.warnf("Warning: auditing 'upstream' remote; delete suggestions will be suppressed (fork parent).\n")
	}

	integrationRemote := remoteName
	if remoteExists(g, "upstream") {
		integrationRemote = "upstream"
	}

	fetchStatus := "skipped"
	if !opts.NoFetch {
		if tryFetchQuiet(p, g, remoteName) {
			fetchStatus = "ok"
		} else {
			fetchStatus = "failed"
		}
		if integrationRemote != remoteName {
			tryFetchQuiet(p, g, integrationRemote)
		}
	}

	repoSlug := opts.Repo
	if repoSlug == "" {
		repoSlug = remoteRepoSlug(g, remoteName)
	}

	if api == nil && repoSlug != "" {
		warnGitHubSkipped(p)
	}
	ctx := &branchContext{
		g:              g,
		api:            api,
		opts:           opts,
		remoteName:     remoteName,
		integration:    integrationRemote,
		repoSlug:       repoSlug,
		suppressRemote: suppressRemoteDelete,
		fetchStatus:    fetchStatus,
	}
	if err := ctx.resolveBase(); err != nil {
		return err
	}
	ctx.loadGHMetadata()
	ctx.collectBranches()
	ctx.classifyAll()
	ctx.buildLinkage()

	if opts.JSON {
		return ctx.emitJSON(p.Out)
	}

	if !opts.NoFetch && fetchStatus == "ok" {
		p.section("Fetch (" + remoteName + ")")
		p.println("✓ Fetched " + remoteName + " successfully")
	}

	p.section("Context")
	p.linef("Repository:     %s\n", g.Root)
	if repoSlug == "" {
		p.println(`Repo slug:      (unknown)`)
	} else {
		p.linef("Repo slug:      %s\n", repoSlug)
	}
	p.linef("Default branch: %s\n", ctx.defaultBranch)
	p.linef("Audit remote:   %s\n", remoteName)
	p.linef("Integration:    %s (%s)\n", ctx.baseDisplay, ctx.baseSHA[:min(12, len(ctx.baseSHA))])
	p.linef("Scope:          %s\n", opts.Scope)
	p.linef("Fetch:          %s\n", fetchStatus)
	printBranchGitHubContext(p, api, ctx.ghAuth, ctx.hasPRData, ctx.prTruncated, len(ctx.remoteHeads), len(ctx.localHeads))

	p.section("Summary")
	if opts.Scope == "remote" || opts.Scope == "both" {
		p.printf("Remote — Keep: %d | Safe remove: %d | Review: %d\n", ctx.remoteKeep, ctx.remoteSafe, ctx.remoteReview)
	}
	if opts.Scope == "local" || opts.Scope == "both" {
		p.printf("Local  — Keep: %d | Safe remove: %d | Review: %d\n", ctx.localKeep, ctx.localSafe, ctx.localReview)
	}
	p.printf("Linkage — paired: %d | local-only: %d | remote-only: %d | gone upstream: %d | diverged: %d\n",
		ctx.linkPaired, ctx.linkLocalOnly, ctx.linkRemoteOnly, ctx.linkGone, ctx.linkDiverged)

	if opts.Scope == "remote" || opts.Scope == "both" {
		printBranchBuckets(p, ctx.remoteRows, "Remote", opts.MinScore)
	}
	if opts.Scope == "local" || opts.Scope == "both" {
		printBranchBuckets(p, ctx.localRows, "Local", opts.MinScore)
	}
	printBranchSuggested(p, ctx, opts.Scope)
	return nil
}

type branchContext struct {
	g              Git
	api            *Client
	opts           BranchOpts
	remoteName     string
	integration    string
	repoSlug       string
	suppressRemote bool
	fetchStatus    string
	ghAuth         bool

	defaultBranch  string
	baseDisplay    string
	baseSHA        string
	currentBranch  string

	protected      map[string]struct{}
	prIndex        map[string]prIndexEntry
	openPRHeads    map[string]struct{}
	mergedPRByHead map[string]string
	hasPRData      bool
	prTruncated    bool
	ghUser         string
	protLookupOK   bool

	worktreeBranches map[string]struct{}
	remoteHeads      []branchHead
	localHeads       []branchHeadLocal

	remoteRows []branchRow
	localRows  []branchRow

	remoteKeep, remoteSafe, remoteReview int
	localKeep, localSafe, localReview     int

	linkage      []linkPair
	linkPaired   int
	linkLocalOnly int
	linkRemoteOnly int
	linkGone     int
	linkDiverged int
}

type branchHead struct {
	Name, SHA, Date, Author string
}

type branchHeadLocal struct {
	branchHead
	Upstream, Track string
}

type linkPair struct {
	Branch string
	Status string
}

func (c *branchContext) resolveDefaultBranch(g Git) error {
	if c.api != nil && c.repoSlug != "" {
		if name, err := c.api.DefaultBranch(c.repoSlug); err == nil && name != "" {
			c.defaultBranch = name
		}
	}
	if c.defaultBranch == "" {
		short := g.OutputOK("symbolic-ref", "-q", "--short", "refs/remotes/"+c.integration+"/HEAD")
		c.defaultBranch = strings.TrimPrefix(short, c.integration+"/")
	}
	if c.defaultBranch == "" {
		for _, candidate := range []string{"main", "master"} {
			ref := c.integration + "/" + candidate
			if g.RunOK("rev-parse", "--verify", ref+"^{commit}") {
				c.defaultBranch = candidate
				break
			}
		}
	}
	if c.defaultBranch == "" && c.opts.Base != "" {
		if parts := parseBaseRemoteBranch(g, c.opts.Base); parts.Branch != "" {
			c.defaultBranch = parts.Branch
		}
	}
	if c.defaultBranch == "" {
		return fmt.Errorf("Could not resolve default branch. Pass --base.")
	}
	return nil
}

func (c *branchContext) resolveBase() error {
	g := c.g
	c.currentBranch = g.OutputOK("rev-parse", "--abbrev-ref", "HEAD")
	if c.currentBranch == "HEAD" {
		c.currentBranch = ""
	}
	if err := c.resolveDefaultBranch(g); err != nil {
		return err
	}
	if c.opts.Base != "" {
		c.baseDisplay = c.opts.Base
		if !g.RunOK("rev-parse", "--verify", c.opts.Base+"^{commit}") {
			return fmt.Errorf("Could not resolve --base '%s'", c.opts.Base)
		}
		c.baseSHA = g.OutputOK("rev-parse", c.opts.Base+"^{commit}")
		return nil
	}
	c.baseDisplay = c.integration + "/" + c.defaultBranch
	if !g.RunOK("rev-parse", "--verify", c.baseDisplay+"^{commit}") {
		return fmt.Errorf("Could not resolve base '%s'. Pass --base or fetch remotes.", c.baseDisplay)
	}
	c.baseSHA = g.OutputOK("rev-parse", c.baseDisplay+"^{commit}")
	return nil
}

func (c *branchContext) loadGHMetadata() {
	c.protected = map[string]struct{}{}
	c.prIndex = map[string]prIndexEntry{}
	c.openPRHeads = map[string]struct{}{}
	c.mergedPRByHead = map[string]string{}
	c.protLookupOK = true
	if c.api == nil || c.repoSlug == "" {
		return
	}
	if login, err := c.api.CurrentUser(); err == nil {
		c.ghUser = login
		c.ghAuth = true
	}
	if names, err := c.api.ProtectedBranchNames(c.repoSlug); err == nil {
		for _, name := range names {
			c.protected[name] = struct{}{}
		}
	} else {
		c.protLookupOK = false
	}
	prs, truncated, err := c.api.ListPullRequests(c.repoSlug, 500)
	if err != nil || len(prs) == 0 {
		return
	}
	c.prTruncated = truncated
	sort.Slice(prs, func(i, j int) bool { return prs[i].UpdatedAt > prs[j].UpdatedAt })
	seen := map[string]struct{}{}
	for _, pr := range prs {
		head := pr.HeadRef
		if _, ok := seen[head]; ok {
			continue
		}
		seen[head] = struct{}{}
		merged := pr.MergedAt != "" || pr.State == "MERGED"
		entry := prIndexEntry{
			Number:    strconv.Itoa(pr.Number),
			State:     pr.State,
			Merged:    merged,
			HeadSHA:   pr.HeadSHA,
			UpdatedAt: pr.UpdatedAt,
			Author:    pr.AuthorLogin,
			ClosedAt:  pr.ClosedAt,
		}
		c.prIndex[head] = entry
		if pr.State == "OPEN" {
			c.openPRHeads[head] = struct{}{}
		}
		if merged {
			c.mergedPRByHead[head] = entry.Number
		}
	}
	c.hasPRData = len(c.prIndex) > 0
}

func (c *branchContext) collectBranches() {
	g := c.g
	c.worktreeBranches = map[string]struct{}{}
	out := g.OutputOK("worktree", "list", "--porcelain")
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "branch refs/heads/") {
			b := strings.TrimPrefix(line, "branch refs/heads/")
			c.worktreeBranches[b] = struct{}{}
		}
	}
	format := "%(refname:strip=3)\t%(objectname)\t%(committerdate:short)\t%(authorname)"
	for _, line := range strings.Split(g.OutputOK("for-each-ref", "--format="+format, "refs/remotes/"+c.remoteName+"/"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 4 || fields[0] == "" || fields[0] == "HEAD" {
			continue
		}
		c.remoteHeads = append(c.remoteHeads, branchHead{
			Name: fields[0], SHA: fields[1], Date: fields[2], Author: fields[3],
		})
	}
	formatLocal := "%(refname:short)\t%(objectname)\t%(committerdate:short)\t%(authorname)\t%(upstream:short)\t%(upstream:track,nobracket)"
	for _, line := range strings.Split(g.OutputOK("for-each-ref", "--format="+formatLocal, "refs/heads/"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 6 || fields[0] == "" {
			continue
		}
		c.localHeads = append(c.localHeads, branchHeadLocal{
			branchHead: branchHead{Name: fields[0], SHA: fields[1], Date: fields[2], Author: fields[3]},
			Upstream:   fields[4],
			Track:      fields[5],
		})
	}
}

func (c *branchContext) classifyAll() {
	if c.opts.Scope == "remote" || c.opts.Scope == "both" {
		for _, h := range c.remoteHeads {
			row := c.classify("remote", h.Name, h.SHA, h.Date, h.Author, "", "")
			c.remoteRows = append(c.remoteRows, row)
			switch row.Bucket {
			case "keep":
				c.remoteKeep++
			case "safe_remove":
				c.remoteSafe++
			case "review":
				c.remoteReview++
			}
		}
	}
	if c.opts.Scope == "local" || c.opts.Scope == "both" {
		for _, h := range c.localHeads {
			row := c.classify("local", h.Name, h.SHA, h.Date, h.Author, h.Upstream, h.Track)
			c.localRows = append(c.localRows, row)
			switch row.Bucket {
			case "keep":
				c.localKeep++
			case "safe_remove":
				c.localSafe++
			case "review":
				c.localReview++
			}
		}
	}
}

func (c *branchContext) classify(scope, branch, sha, cdate, author, upstream, track string) branchRow {
	g := c.g
	row := branchRow{Branch: branch, SHA: sha, LastCommit: cdate, Author: author}
	if author == "" {
		row.Author = "-"
	}
	if cdate == "" {
		row.LastCommit = "-"
	}
	epochStr := g.OutputOK("log", "-1", "--format=%ct", sha)
	if epochStr != "" {
		if epoch, err := strconv.ParseInt(epochStr, 10, 64); err == nil {
			row.DaysAgo = daysSinceEpoch(epoch)
		}
	}
	mergedIntoBase := g.RunOK("merge-base", "--is-ancestor", sha, c.baseSHA)
	aheadStr := g.OutputOK("rev-list", "--count", c.baseSHA+".."+sha)
	row.Ahead, _ = strconv.Atoi(aheadStr)

	pr := c.prIndex[branch]
	row.PRNumber = pr.Number
	row.PRState = pr.State
	if pr.Merged {
		row.PRMerged = "true"
	} else if pr.Number != "" {
		row.PRMerged = "false"
	}
	if mp := c.mergedPRByHead[branch]; mp != "" && (pr.HeadSHA == "" || pr.HeadSHA == sha) {
		row.MergedPR = mp
	}

	keepReason := c.keepBucket(scope, branch, upstream, track)
	if keepReason != "" {
		row.Bucket = "keep"
		row.Score = 0
		row.Reasons = keepReason
		return row
	}

	protectionUnknown := !c.protLookupOK && mergedIntoBase
	mergedPR := row.MergedPR
	prMergedAtTip := row.PRMerged == "true" && (pr.HeadSHA == "" || pr.HeadSHA == sha)
	if mergedPR == "" && prMergedAtTip {
		mergedPR = row.PRNumber
	}
	if (mergedPR != "" || prMergedAtTip) && prMergedAtTip {
		if protectionUnknown {
			row.Bucket = "review"
			row.Score, row.Reasons = scoreBranch(row.DaysAgo, row.Ahead, row.PRState, row.PRMerged == "true", pr.ClosedAt, c.hasPRData, c.ghUser == pr.Author, mergedIntoBase)
			row.Reasons += ",protection-unknown"
		} else {
			row.Bucket = "safe_remove"
			row.Score = 100
			row.Reasons = "merged-pr →100"
			if row.MergedPR == "" {
				row.MergedPR = mergedPR
			}
		}
		return row
	}
	if mergedIntoBase {
		if protectionUnknown {
			row.Bucket = "review"
			row.Score, row.Reasons = scoreBranch(row.DaysAgo, row.Ahead, row.PRState, false, pr.ClosedAt, c.hasPRData, c.ghUser == pr.Author, true)
			row.Reasons += ",protection-unknown"
		} else {
			row.Bucket = "safe_remove"
			row.Score = 100
			row.Reasons = "merged-into-base →100"
		}
		return row
	}
	row.Bucket = "review"
	row.Score, row.Reasons = scoreBranch(row.DaysAgo, row.Ahead, row.PRState, row.PRMerged == "true", pr.ClosedAt, c.hasPRData, c.ghUser == pr.Author, false)
	return row
}

func (c *branchContext) keepBucket(scope, branch, upstream, track string) string {
	if branch == c.defaultBranch {
		return "default"
	}
	if _, ok := c.protected[branch]; ok {
		return "protected"
	}
	if _, ok := c.openPRHeads[branch]; ok {
		return "open-pr"
	}
	for _, pat := range c.opts.KeepPatterns {
		if matchGlob(pat, branch) {
			return "keep-pattern"
		}
	}
	if scope == "local" && branch == c.currentBranch {
		return "current-checkout"
	}
	if scope == "local" {
		if _, ok := c.worktreeBranches[branch]; ok {
			return "worktree-checkout"
		}
	}
	if scope == "remote" && branch == c.currentBranch {
		return "current-checkout"
	}
	if scope == "local" && upstream != "" && upstream != "-" && strings.HasPrefix(upstream, c.remoteName+"/") {
		tracked := strings.TrimPrefix(upstream, c.remoteName+"/")
		if _, ok := c.protected[tracked]; ok {
			return "tracks-protected"
		}
		if _, ok := c.openPRHeads[tracked]; ok {
			return "tracks-open-pr"
		}
	}
	return ""
}

func matchGlob(pat, name string) bool {
	// shell-style case glob
	matched, _ := filepath.Match(pat, name)
	return matched
}

func daysSinceEpoch(epoch int64) int {
	now := time.Now().Unix()
	if now <= epoch {
		return 0
	}
	return int((now - epoch) / 86400)
}

func scoreBranch(daysAgo, ahead int, prState string, prMerged bool, closedAt string, hasPRData, authorIsUser, mergedIntoBase bool) (int, string) {
	if prState == "OPEN" {
		return 0, "open-pr →0"
	}
	if prMerged || prState == "MERGED" {
		return 100, "merged-pr →100"
	}
	score := 50
	var reasons []string
	if mergedIntoBase {
		score += 35
		reasons = append(reasons, "merged-into-base +35")
	}
	if daysAgo > 180 {
		score += 25
		reasons = append(reasons, fmt.Sprintf("age:%dd +25", daysAgo))
	} else if daysAgo > 90 {
		score += 15
		reasons = append(reasons, fmt.Sprintf("age:%dd +15", daysAgo))
	} else if daysAgo < 14 {
		score -= 25
		reasons = append(reasons, fmt.Sprintf("age:%dd -25", daysAgo))
	}
	if prState == "CLOSED" && !prMerged && closedAt != "" {
		if closedDays := daysSinceISO(closedAt); closedDays > 60 {
			score += 20
			reasons = append(reasons, fmt.Sprintf("closed-pr:%dd +20", closedDays))
		} else if closedDays < 14 {
			score -= 15
			reasons = append(reasons, fmt.Sprintf("closed-pr:%dd -15", closedDays))
		}
	}
	if ahead > 0 {
		delta := ahead
		if delta > 30 {
			delta = 30
		}
		score -= delta
		reasons = append(reasons, fmt.Sprintf("ahead:%d -%d", ahead, delta))
	}
	if hasPRData && prState == "" {
		score += 10
		reasons = append(reasons, "no-pr +10")
	}
	if authorIsUser && daysAgo < 30 {
		score -= 20
		reasons = append(reasons, "author-recent -20")
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	if len(reasons) == 0 {
		return score, "base:50"
	}
	return score, strings.Join(reasons, ", ")
}

func daysSinceISO(ts string) int {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return 0
	}
	return daysSinceEpoch(t.Unix())
}

func (c *branchContext) buildLinkage() {
	remoteByName := map[string]string{}
	for _, h := range c.remoteHeads {
		remoteByName[h.Name] = h.SHA
	}
	localNames := map[string]struct{}{}
	for _, h := range c.localHeads {
		localNames[h.Name] = struct{}{}
	}
	for _, h := range c.localHeads {
		status := classifyLinkage(c.g, h, remoteByName, c.remoteName)
		c.linkage = append(c.linkage, linkPair{Branch: h.Name, Status: status})
		switch status {
		case "paired":
			c.linkPaired++
		case "local-only":
			c.linkLocalOnly++
		case "gone":
			c.linkGone++
		case "diverged":
			c.linkDiverged++
		}
	}
	for _, h := range c.remoteHeads {
		if _, ok := localNames[h.Name]; !ok {
			c.linkage = append(c.linkage, linkPair{Branch: h.Name, Status: "remote-only"})
			c.linkRemoteOnly++
		}
	}
}

func classifyLinkage(g Git, h branchHeadLocal, remoteByName map[string]string, remoteName string) string {
	if strings.Contains(h.Track, "gone") {
		return "gone"
	}
	remoteSHA := remoteByName[h.Name]
	if h.Upstream != "" && h.Upstream != "-" && strings.HasPrefix(h.Upstream, remoteName+"/") {
		if remoteSHA == "" {
			return "gone"
		}
		return linkageCompare(g, h.SHA, remoteSHA)
	}
	if remoteSHA == "" {
		return "local-only"
	}
	return linkageCompare(g, h.SHA, remoteSHA)
}

func linkageCompare(g Git, localSHA, remoteSHA string) string {
	if localSHA == remoteSHA {
		return "paired"
	}
	if g.RunOK("merge-base", "--is-ancestor", localSHA, remoteSHA) ||
		g.RunOK("merge-base", "--is-ancestor", remoteSHA, localSHA) {
		return "paired"
	}
	return "diverged"
}

func printBranchBuckets(p Printer, rows []branchRow, prefix string, minScore int) {
	printKeepSection(p, rows, prefix+": Keep")
	printSafeSection(p, rows, prefix+": Safe to remove (merged)")
	printReviewSection(p, rows, prefix+": Review (rated)", minScore)
}

func printKeepSection(p Printer, rows []branchRow, title string) {
	p.section(title)
	found := false
	sort.Slice(rows, func(i, j int) bool { return rows[i].Branch < rows[j].Branch })
	for _, row := range rows {
		if row.Bucket != "keep" {
			continue
		}
		found = true
		p.printf("%-40s %s\n", row.Branch, row.Reasons)
	}
	if !found {
		p.println("(none)")
	}
}

func printSafeSection(p Printer, rows []branchRow, title string) {
	p.section(title)
	found := false
	p.printf("%-5s %-36s %-12s %s\n", "score", "branch", "merged PR", "last commit")
	sort.Slice(rows, func(i, j int) bool { return rows[i].Branch < rows[j].Branch })
	for _, row := range rows {
		if row.Bucket != "safe_remove" {
			continue
		}
		found = true
		prDisp := row.MergedPR
		if prDisp == "" {
			prDisp = row.PRNumber
		}
		if prDisp == "" {
			prDisp = "-"
		}
		p.printf("%-5d %-36s %-12s %s\n", row.Score, row.Branch, prDisp, dashEmpty(row.LastCommit))
	}
	if !found {
		p.println("(none)")
	}
}

func printReviewSection(p Printer, rows []branchRow, title string, minScore int) {
	p.section(title)
	found := false
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Score != rows[j].Score {
			return rows[i].Score > rows[j].Score
		}
		return rows[i].Branch < rows[j].Branch
	})
	p.printf("%-5s %-32s %-12s %-6s %-14s %s\n", "score", "branch", "last commit", "ahead", "PR", "reasons")
	for _, row := range rows {
		if row.Bucket != "review" || row.Score < minScore {
			continue
		}
		found = true
		prDisp := "-"
		if row.PRNumber != "" {
			prDisp = "#" + row.PRNumber + "/" + row.PRState
		}
		p.printf("%-5d %-32s %-12s %-6d %-14s %s\n",
			row.Score, row.Branch, dashEmpty(row.LastCommit), row.Ahead, prDisp, dashEmpty(row.Reasons))
	}
	if !found {
		p.println("(none)")
	}
}

func dashEmpty(s string) string {
	if s == "" || s == "-" {
		return ""
	}
	return s
}

func printBranchSuggested(p Printer, c *branchContext, scope string) {
	p.section("Suggested commands (dry-run)")
	p.println("# Not executed by this script.")
	if scope == "remote" || scope == "both" {
		if c.suppressRemote {
			p.println("# Remote deletes suppressed (upstream / fork parent).")
		} else {
			p.println("# Remote:")
			any := false
			for _, row := range c.remoteRows {
				if row.Bucket == "safe_remove" {
					p.printf("git push %s --delete %s\n", c.remoteName, row.Branch)
					any = true
				}
			}
			if !any {
				p.println("# (no remote safe-remove candidates)")
			}
		}
	}
	if scope == "local" || scope == "both" {
		p.println("# Local:")
		any := false
		for _, row := range c.localRows {
			if row.Bucket == "safe_remove" {
				p.printf("git branch -d %s\n", row.Branch)
				any = true
			}
		}
		if !any {
			p.println("# (no local safe-remove candidates)")
		}
	}
}

// JSON types matching branch_sum.sh emit_json_fixed keys.
type branchJSON struct {
	Repo            string                  `json:"repo"`
	DefaultBranch   string                  `json:"default_branch"`
	RemoteName      string                  `json:"remote_name"`
	Base            string                  `json:"base"`
	Scope           string                  `json:"scope"`
	FetchStatus     string                  `json:"fetch_status"`
	GHAuth          bool                    `json:"gh_auth"`
	HasPRData       bool                    `json:"has_pr_data"`
	PRTruncated     bool                    `json:"pr_truncated"`
	Remote          branchScopeJSON         `json:"remote"`
	Local           branchScopeJSON         `json:"local"`
	Linkage         []linkJSON              `json:"linkage"`
	LinkageSummary  linkageSummaryJSON      `json:"linkage_summary"`
}

type branchScopeJSON struct {
	Summary    bucketSummaryJSON `json:"summary"`
	Keep       []keepJSON        `json:"keep"`
	SafeRemove []safeJSON        `json:"safe_remove"`
	Review     []reviewJSON      `json:"review"`
}

type bucketSummaryJSON struct {
	Keep       int `json:"keep"`
	SafeRemove int `json:"safe_remove"`
	Review     int `json:"review"`
}

type keepJSON struct {
	Branch string `json:"branch"`
	Reason string `json:"reason"`
}

type safeJSON struct {
	Branch    string `json:"branch"`
	Score     int    `json:"score"`
	MergedPR  *int   `json:"merged_pr"`
	LastCommit string `json:"last_commit"`
	Reasons   string `json:"reasons"`
}

type reviewJSON struct {
	Branch     string  `json:"branch"`
	Score      int     `json:"score"`
	LastCommit string  `json:"last_commit"`
	Ahead      int     `json:"ahead"`
	PR         *prJSON `json:"pr"`
	Reasons    string  `json:"reasons"`
}

type prJSON struct {
	Number  string `json:"number"`
	State   string `json:"state"`
	Merged  bool   `json:"merged"`
}

type linkJSON struct {
	Branch string `json:"branch"`
	Status string `json:"status"`
}

type linkageSummaryJSON struct {
	Paired      int `json:"paired"`
	LocalOnly   int `json:"local-only"`
	RemoteOnly  int `json:"remote-only"`
	Gone        int `json:"gone"`
	Diverged    int `json:"diverged"`
}

func (c *branchContext) emitJSON(w io.Writer) error {
	doc := branchJSON{
		Repo:          c.repoSlug,
		DefaultBranch: c.defaultBranch,
		RemoteName:    c.remoteName,
		Base:          c.baseDisplay,
		Scope:         c.opts.Scope,
		FetchStatus:   c.fetchStatus,
		GHAuth:        c.ghAuth,
		HasPRData:     c.hasPRData,
		PRTruncated:   c.prTruncated,
		Remote:        rowsToScopeJSON(c.remoteRows, c.opts.MinScore),
		Local:         rowsToScopeJSON(c.localRows, c.opts.MinScore),
		LinkageSummary: linkageSummaryJSON{
			Paired: c.linkPaired, LocalOnly: c.linkLocalOnly, RemoteOnly: c.linkRemoteOnly,
			Gone: c.linkGone, Diverged: c.linkDiverged,
		},
	}
	for _, l := range c.linkage {
		doc.Linkage = append(doc.Linkage, linkJSON{Branch: l.Branch, Status: l.Status})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

func rowsToScopeJSON(rows []branchRow, minScore int) branchScopeJSON {
	var out branchScopeJSON
	for _, row := range rows {
		switch row.Bucket {
		case "keep":
			out.Summary.Keep++
			out.Keep = append(out.Keep, keepJSON{Branch: row.Branch, Reason: row.Reasons})
		case "safe_remove":
			out.Summary.SafeRemove++
			var mp *int
			if row.MergedPR != "" {
				if n, err := strconv.Atoi(row.MergedPR); err == nil {
					mp = &n
				}
			}
			out.SafeRemove = append(out.SafeRemove, safeJSON{
				Branch: row.Branch, Score: row.Score, MergedPR: mp,
				LastCommit: dashEmpty(row.LastCommit), Reasons: row.Reasons,
			})
		case "review":
			out.Summary.Review++
			if row.Score >= minScore {
				var pr *prJSON
				if row.PRNumber != "" {
					pr = &prJSON{Number: row.PRNumber, State: row.PRState, Merged: row.PRMerged == "true"}
				}
				out.Review = append(out.Review, reviewJSON{
					Branch: row.Branch, Score: row.Score, LastCommit: dashEmpty(row.LastCommit),
					Ahead: row.Ahead, PR: pr, Reasons: row.Reasons,
				})
			}
		}
	}
	return out
}
