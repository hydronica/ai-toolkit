package gitreport

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ReleaseOpts configures toolkit release.
type ReleaseOpts struct {
	PreRelease string
	NoFetch    bool
}

// Release writes release context like release_sum.sh.
func Release(p Printer, g Git, api *Client, opts ReleaseOpts) error {
	defaultRemote, _ := configuredRemotes(g)
	if !opts.NoFetch {
		if defaultRemote != "" {
			tryFetch(p, g, defaultRemote, true, true)
		} else {
			p.warnf("Warning: no 'origin' remote; skipping fetch.\n")
		}
	}

	headSHA := g.OutputOK("rev-parse", "HEAD")
	currentBranch := g.OutputOK("rev-parse", "--abbrev-ref", "HEAD")
	if currentBranch == "" {
		currentBranch = "HEAD"
	}

	lastTag := ""
	if tag, err := g.Output("describe", "--tags", "--abbrev=0"); err == nil {
		lastTag = tag
	}
	lastTagSHA := ""
	if lastTag != "" {
		lastTagSHA = g.OutputOK("rev-parse", lastTag+"^{commit}")
	}

	if lastTag != "" && headSHA == lastTagSHA {
		p.section("Release Readiness")
		p.printf("✗ HEAD is already tagged as %s — nothing to release\n", lastTag)
		return nil
	}

	var bumpLevel, bumpReason, baseVersion, suggestedTag string
	if lastTag == "" {
		bumpLevel = "none"
		bumpReason = "no previous tags; defaulting to initial release"
		suggestedTag = "v0.1.0"
		baseVersion = "0.1.0"
	} else {
		commitRange := lastTag + "..HEAD"
		bumpLevel = determineBump(g, commitRange)
		switch bumpLevel {
		case "major":
			bumpReason = "breaking change found in commit history"
		case "minor":
			bumpReason = "feat commit(s) found, no breaking changes"
		default:
			bumpReason = "no feat or breaking changes found"
			bumpLevel = "patch"
		}
		stripped := semverCore(lastTag)
		baseVersion = incrementVersion(stripped, bumpLevel)
		suggestedTag = "v" + baseVersion
	}
	if opts.PreRelease != "" {
		suggestedTag += "-" + opts.PreRelease
	}

	commitRangeLog := "HEAD"
	if lastTag != "" {
		commitRangeLog = lastTag + "..HEAD"
	}
	subjects := splitLines(g.OutputOK("log", commitRangeLog, "--pretty=tformat:%s"))
	bodies := splitLines(g.OutputOK("log", commitRangeLog, "--pretty=tformat:%b"))

	mergeCount, commitCount := 0, 0
	var typeLines []string
	var breakingList []string
	breakingType := regexp.MustCompile(`^[a-z]+(\([^)]+\))?!:`)
	mergeRE := regexp.MustCompile(`^Merge (pull request|branch)`)
	typeRE := regexp.MustCompile(`^([a-z]+)(\([^)]+\))?(!)?: `)

	for _, subject := range subjects {
		if subject == "" {
			continue
		}
		commitCount++
		if mergeRE.MatchString(subject) {
			mergeCount++
			continue
		}
		if m := typeRE.FindStringSubmatch(subject); len(m) > 0 {
			baseType := strings.TrimSuffix(m[1]+m[3], "!")
			typeLines = append(typeLines, baseType)
			if breakingType.MatchString(subject) {
				breakingList = append(breakingList, subject)
			}
		}
	}
	for _, line := range bodies {
		if breakingFooter.MatchString(line) {
			breakingList = append(breakingList, line)
		}
	}
	p.section("Context")
	p.linef("Repository:     %s\n", g.Root)
	p.linef("HEAD:           %s (%s)\n", currentBranch, headSHA)
	if lastTag == "" {
		p.println("Last tag:       none")
	} else {
		p.linef("Last tag:       %s\n", lastTag)
	}
	p.linef("Suggested tag:  %s\n", suggestedTag)

	p.section("Release Readiness")
	var userErr error
	if api != nil {
		_, userErr = api.CurrentUser()
	}
	printGitHubAuthStatus(p, api, userErr)
	p.println("✓ HEAD is not tagged (clear to release)")
	if lastTag == "" {
		p.printf("✓ %d commit(s) since beginning\n", commitCount)
	} else {
		p.printf("✓ %d commit(s) since %s\n", commitCount, lastTag)
	}

	p.section("Bump Analysis")
	p.printf("Bump level: %s\n", bumpLevel)
	p.printf("Reason:     %s\n", bumpReason)

	p.section("Breaking Changes")
	if len(breakingList) == 0 {
		p.println("(none)")
	} else {
		for _, item := range breakingList {
			p.printf("  %s\n", item)
		}
	}

	p.section("Commit Type Counts")
	if len(typeLines) == 0 {
		p.println("(no conventional commits found)")
	} else {
		counts := map[string]int{}
		for _, t := range typeLines {
			counts[t]++
		}
		type typeCount struct {
			t string
			n int
		}
		var sorted []typeCount
		for t, n := range counts {
			sorted = append(sorted, typeCount{t, n})
		}
		// sort by count desc
		for i := 0; i < len(sorted); i++ {
			for j := i + 1; j < len(sorted); j++ {
				if sorted[j].n > sorted[i].n {
					sorted[i], sorted[j] = sorted[j], sorted[i]
				}
			}
		}
		for _, tc := range sorted {
			p.printf("  %-12s %d\n", tc.t+":", tc.n)
		}
	}
	if mergeCount > 0 {
		p.printf("  %-12s %d  (excluded from bump analysis)\n", "merge:", mergeCount)
	}

	lastLabel := lastTag
	if lastLabel == "" {
		lastLabel = "beginning"
	}
	p.section("Commits since " + lastLabel)
	fullHashes := splitLines(g.OutputOK("log", commitRangeLog, "--pretty=tformat:%H"))
	for _, hash := range fullHashes {
		if hash == "" {
			continue
		}
		shortHash := g.OutputOK("log", "-1", "--pretty=tformat:%h", hash)
		subject := g.OutputOK("log", "-1", "--pretty=tformat:%s", hash)
		body := g.OutputOK("log", "-1", "--pretty=tformat:%b", hash)
		if mergeRE.MatchString(subject) {
			p.printf("  [merge] %s %s\n", shortHash, subject)
			continue
		}
		p.printf("  %s %s\n", shortHash, subject)
		for _, bline := range strings.Split(body, "\n") {
			bline = strings.TrimSpace(bline)
			if bline == "" {
				continue
			}
			p.printf("    %s\n", bline)
		}
	}
	return nil
}

var breakingFooter = regexp.MustCompile(`(?i)^BREAKING[- ]CHANGE:`)

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func determineBump(g Git, commitRange string) string {
	subjects := splitLines(g.OutputOK("log", commitRange, "--pretty=tformat:%s"))
	breakingRE := regexp.MustCompile(`^[a-z]+(\([^)]+\))?!:`)
	featRE := regexp.MustCompile(`^feat(\([^)]+\))?:`)
	mergeRE := regexp.MustCompile(`^Merge (pull request|branch)`)
	for _, subject := range subjects {
		if mergeRE.MatchString(subject) {
			continue
		}
		if breakingRE.MatchString(subject) {
			return "major"
		}
	}
	if breakingFooter.MatchString(strings.Join(splitLines(g.OutputOK("log", commitRange, "--pretty=tformat:%b")), "\n")) {
		// scan bodies line by line
		for _, line := range splitLines(g.OutputOK("log", commitRange, "--pretty=tformat:%b")) {
			if breakingFooter.MatchString(line) {
				return "major"
			}
		}
	}
	hasFeat := false
	for _, subject := range subjects {
		if mergeRE.MatchString(subject) {
			continue
		}
		if featRE.MatchString(subject) {
			hasFeat = true
			break
		}
	}
	if hasFeat {
		return "minor"
	}
	return "patch"
}

func semverCore(raw string) string {
	raw = strings.TrimPrefix(raw, "v")
	if i := strings.IndexAny(raw, "-+"); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

func semverNumericPart(part string) int {
	re := regexp.MustCompile(`^([0-9]+)`)
	if m := re.FindStringSubmatch(part); len(m) > 1 {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func incrementVersion(version, bump string) string {
	core := semverCore(version)
	parts := strings.Split(core, ".")
	major, minor, patch := 0, 0, 0
	if len(parts) > 0 {
		major = semverNumericPart(parts[0])
	}
	if len(parts) > 1 {
		minor = semverNumericPart(parts[1])
	}
	if len(parts) > 2 {
		patch = semverNumericPart(parts[2])
	}
	switch bump {
	case "major":
		major++
		minor, patch = 0, 0
	case "minor":
		minor++
		patch = 0
	default:
		patch++
	}
	return fmt.Sprintf("%d.%d.%d", major, minor, patch)
}