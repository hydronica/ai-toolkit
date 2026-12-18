package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/gitreport"
)

func reportGitHubClient() *gitreport.Client {
	return gitreport.NewClient()
}

func runReport(name string, rest []string, help string) error {
	p := gitreport.Printer{Out: os.Stdout, Err: os.Stderr}
	g, err := gitreport.OpenRepo("")
	if err != nil {
		return err
	}
	switch name {
	case "review":
		return runReview(p, g, rest, help)
	case "pr":
		return runPR(p, g, rest, help)
	case "release":
		return runRelease(p, g, rest, help)
	case "branch":
		return runBranch(p, g, rest, help)
	default:
		return fmt.Errorf("unknown report: %s", name)
	}
}

func runReview(p gitreport.Printer, g gitreport.Git, rest []string, help string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	base := fs.String("base", "", "integration base ref")
	scope := fs.String("scope", "branch", "branch|uncommitted")
	var noFetch bool
	fs.BoolVar(&noFetch, "no-fetch", false, "skip git fetch")
	fs.Usage = func() { fmt.Fprint(os.Stderr, help) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return gitreport.Review(p, g, gitreport.ReviewOpts{
		Base:    *base,
		Scope:   *scope,
		NoFetch: noFetch,
	})
}

func runPR(p gitreport.Printer, g gitreport.Git, rest []string, help string) error {
	fs := flag.NewFlagSet("pr", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	base := fs.String("base", "", "integration base ref")
	var noFetch bool
	fs.BoolVar(&noFetch, "no-fetch", false, "skip git fetch")
	fs.Usage = func() { fmt.Fprint(os.Stderr, help) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return gitreport.PR(p, g, reportGitHubClient(), gitreport.PROpts{Base: *base, NoFetch: noFetch})
}

func runRelease(p gitreport.Printer, g gitreport.Git, rest []string, help string) error {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	pre := fs.String("pre-release", "", "pre-release suffix")
	var noFetch bool
	fs.BoolVar(&noFetch, "no-fetch", false, "skip git fetch")
	fs.Usage = func() { fmt.Fprint(os.Stderr, help) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return gitreport.Release(p, g, reportGitHubClient(), gitreport.ReleaseOpts{PreRelease: *pre, NoFetch: noFetch})
}

func runBranch(p gitreport.Printer, g gitreport.Git, rest []string, help string) error {
	fs := flag.NewFlagSet("branch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	remote := fs.String("remote", "", "remote to audit")
	repo := fs.String("repo", "", "owner/repo override")
	base := fs.String("base", "", "integration base")
	minScore := fs.Int("min-score", 0, "minimum review score")
	scope := fs.String("scope", "both", "remote|local|both")
	var jsonOut, noFetch bool
	fs.BoolVar(&jsonOut, "json", false, "JSON output")
	fs.BoolVar(&noFetch, "no-fetch", false, "skip git fetch")
	var keepPatterns multiString
	fs.Var(&keepPatterns, "keep-pattern", "glob to always keep (repeatable)")
	fs.Usage = func() { fmt.Fprint(os.Stderr, help) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	var out io.Writer = os.Stdout
	if jsonOut {
		p.Out = out
	}
	return gitreport.Branch(p, g, reportGitHubClient(), gitreport.BranchOpts{
		Remote:       *remote,
		Repo:         *repo,
		Base:         *base,
		KeepPatterns: keepPatterns,
		MinScore:     *minScore,
		Scope:        *scope,
		JSON:         jsonOut,
		NoFetch:      noFetch,
	})
}

type multiString []string

func (m *multiString) String() string { return fmt.Sprint([]string(*m)) }
func (m *multiString) Set(v string) error {
	*m = append(*m, v)
	return nil
}