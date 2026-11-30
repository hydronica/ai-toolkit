package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	goconfig "github.com/hydronica/go-config"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/install"
)

// Set at link time: -ldflags "-X main.version=…"
var version = "dev"

var rootHelp = `toolkit ` + version + ` — Cursor AI toolkit CLI

Usage:
  toolkit <command> [flags]

Commands:
  install       Install global Cursor assets and binaries
  uninstall     Remove global toolkit install
  check         Print install plan without changes (install --check)
  attribution   Print CLI/IDE attribution status
  rules         Project rules (install|sync|list|purge|unregister)
  review        Local review summary (review_sum.sh)
  pr            PR context summary (pr_sum.sh)
  release       Release / tag context (release_sum.sh)
  branch        Branch audit (branch_sum.sh)

Global:
  -h, -help     Show this help
  -v, -version  Print version and exit
`

const installHelp = `toolkit install — install global Cursor assets and binaries

Usage:
  toolkit install [--link|--copy] [--check] [--force]
                  [--sync-rules] [--no-sync-rules]
`

const uninstallHelp = `toolkit uninstall — remove global toolkit install

Usage:
  toolkit uninstall [--purge-project-rules]
`

const checkHelp = `toolkit check — print install plan without changes

Usage:
  toolkit check
`

const attributionHelp = `toolkit attribution — print CLI/IDE attribution status

Usage:
  toolkit attribution
`

const rulesHelp = `toolkit rules — project rule management

Usage:
  toolkit rules <install|sync|list|purge|unregister> [flags]
`

const reviewHelp = `toolkit review — local review summary

Usage:
  toolkit review [flags]
`

const prHelp = `toolkit pr — PR context summary

Usage:
  toolkit pr [flags]
`

const releaseHelp = `toolkit release — release / tag context

Usage:
  toolkit release [flags]
`

const branchHelp = `toolkit branch — branch audit

Usage:
  toolkit branch [flags]
`

type options struct{}

func main() {
	g := goconfig.New(&options{}).
		Version(version).
		Description(rootHelp).
		SetOptions(goconfig.OptFlag)
	g.LoadOrDie()
	if err := run(g.Args()); err != nil {
		log.Println(err)
		fmt.Println(rootHelp)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("unknown command")
	}
	subArgv := args[1:]
	switch args[0] {
	case "install":
		return runInstall(subArgv)
	case "uninstall":
		return runUninstall(subArgv)
	case "check":
		return runCheck(subArgv)
	case "attribution":
		return runAttribution(subArgv)
	case "rules":
		return runRules(subArgv)
	case "review":
		return runReport("review", subArgv, reviewHelp)
	case "pr":
		return runReport("pr", subArgv, prHelp)
	case "release":
		return runReport("release", subArgv, releaseHelp)
	case "branch":
		return runReport("branch", subArgv, branchHelp)
	default:
		return fmt.Errorf("%v", subArgv)
	}
}

func runInstall(rest []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	link := fs.Bool("link", false, "link from local ai-toolkit source")
	copyMode := fs.Bool("copy", false, "copy from local/online source")
	check := fs.Bool("check", false, "print install plan and exit")
	force := fs.Bool("force", false, "reinstall even when unchanged")
	syncRules := fs.Bool("sync-rules", false, "force project rule sync")
	noSyncRules := fs.Bool("no-sync-rules", false, "skip project rule sync")
	fs.Usage = func() { fmt.Fprint(os.Stderr, installHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	mode := ""
	switch {
	case *link && *copyMode:
		return fmt.Errorf("use only one of --link or --copy")
	case *link:
		mode = "link"
	case *copyMode:
		mode = "copy"
	}
	opts := install.Options{
		Mode:        mode,
		Force:       *force,
		Check:       *check,
		SyncRules:   *syncRules,
		NoSyncRules: *noSyncRules,
	}
	return doInstall(opts)
}

func runCheck(rest []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, checkHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	return doInstall(install.Options{Check: true})
}

func doInstall(opts install.Options) error {
	toolkitDir := DefaultToolkitDir()
	state, err := LoadState(toolkitDir)
	if err != nil {
		return err
	}
	prior := install.Prior{
		Version:  state.Version,
		Commit:   state.Commit,
		Source:   state.Source,
		Mode:     state.Mode,
		Binaries: state.Binaries,
	}
	plan, err := install.MakePlan(opts, prior)
	if err != nil {
		return err
	}
	if opts.Check {
		fmt.Print(install.FormatPlan(plan, plan.SourceRoot))
		return nil
	}
	result, err := install.Run(opts, plan)
	if err != nil {
		return err
	}
	state.Version = result.Version
	state.Commit = result.Commit
	state.Source = result.Source
	state.Mode = result.Mode
	state.InstalledAt = result.InstalledAt
	state.Binaries = result.Binaries
	return SaveState(toolkitDir, state)
}

func runUninstall(rest []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	purge := fs.Bool("purge-project-rules", false, "purge project rules before uninstall")
	fs.Usage = func() { fmt.Fprint(os.Stderr, uninstallHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	return install.RunUninstall(install.UninstallOptions{PurgeProjectRules: *purge})
}

func runAttribution(rest []string) error {
	fs := flag.NewFlagSet("attribution", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, attributionHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	return install.CheckAttribution(install.Options{})
}

func runRules(rest []string) error {
	return notImplemented
}

func runReport(name string, rest []string, description string) error {
	return notImplemented
}

var notImplemented = fmt.Errorf("Not implemented")
