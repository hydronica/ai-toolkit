package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	goconfig "github.com/hydronica/go-config"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/install"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/rules"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/update"
)

// Set at link time: -ldflags "-X main.version=…"
var version = "dev"

var githubRemote = remote.GitHubRemote{
	APIBase:    remote.GitHubAPIBase,
	CodeLoad:   remote.CodeLoadBase,
	Repo:       remote.GitHubRepo,
	HTTPClient: http.DefaultClient,
}

var rootHelp = `toolkit ` + version + ` — Cursor AI toolkit CLI

Usage:
  toolkit <command> [flags]

Commands:
  install       Install global Cursor assets and binaries
  uninstall     Remove global toolkit install
  check         Print install plan without changes
  update        Check for and apply updates (auto-update uses the same path)
  attribution   Print CLI/IDE attribution status
  rules         Project rules (install|sync|list|purge|unregister)
  review        Local review summary
  pr            PR context summary
  release       Release / tag context
  branch        Branch audit

Global:
  -h, -help     Show this help
  -v, -version  Print version and exit
`

const installHelp = `toolkit install — install global Cursor assets and binaries

Usage:
  toolkit install

Mode and install snapshot come from ~/.cursor/ai-toolkit/catalog.json
(created by install.sh when missing). Local clones default to link mode;
online installs use copy. Edit catalog.json "mode" to override.
`

const uninstallHelp = `toolkit uninstall — remove global toolkit install

Usage:
  toolkit uninstall [--purge-project-rules]
`

const checkHelp = `toolkit check — print install plan without changes

Usage:
  toolkit check
`

const updateHelp = `toolkit update — check for and apply toolkit updates

Usage:
  toolkit update

Local installs fast-forward pull the ai-toolkit clone when the working tree is
clean on the default branch. Online installs refresh from GitHub releases.
Auto-update on other commands is controlled by "auto_update" in catalog.json
(default true). Set AI_TOOLKIT_NO_AUTO_UPDATE=1 to skip for one process.
`

const attributionHelp = `toolkit attribution — print CLI/IDE attribution status

Usage:
  toolkit attribution
`

const rulesHelp = `toolkit rules — project rule management

Usage:
  toolkit rules install [--dry-run] [project-dir]
  toolkit rules sync
  toolkit rules list
  toolkit rules unregister <project-dir>
  toolkit rules purge <project-dir>
  toolkit rules purge --purge-all

Rule selection is automatic: org rules plus every stack detected in the project.
Link or copy comes from the global "mode" in catalog.json.
`

const reviewHelp = `toolkit review — local review summary

Usage:
  toolkit review [--base <ref>] [--scope branch|uncommitted] [--no-fetch]
`

const prHelp = `toolkit pr — PR context summary

Usage:
  toolkit pr [--base <ref>] [--no-fetch]
`

const releaseHelp = `toolkit release — release / tag context

Usage:
  toolkit release [--pre-release <suffix>] [--no-fetch]
`

const branchHelp = `toolkit branch — branch audit

Usage:
  toolkit branch [--remote <name>] [--repo <owner/repo>] [--base <ref>]
                 [--keep-pattern <glob>]... [--min-score N] [--scope remote|local|both]
                 [--json] [--no-fetch]
`

type options struct{}

func main() {
	args := os.Args[1:]
	for _, a := range args {
		switch a {
		case "-v", "-version":
			fmt.Println(version)
			return
		case "-h", "-help":
			fmt.Fprint(os.Stderr, rootHelp)
			return
		}
	}
	if len(args) > 0 && commandHasSubFlags(args[0]) {
		if err := run(args); err != nil {
			log.Println(err)
			fmt.Println(rootHelp)
			os.Exit(1)
		}
		return
	}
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

// commandHasSubFlags lists commands whose flags must not be parsed by the root go-config FlagSet.
func commandHasSubFlags(cmd string) bool {
	switch cmd {
	case "review", "pr", "release", "branch", "rules", "uninstall", "update":
		return true
	default:
		return false
	}
}

func run(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("unknown command")
	}
	waitAutoUpdate, err := beginAutoUpdate(args[0])
	if err != nil {
		return err
	}
	defer waitAutoUpdate()
	subArgv := args[1:]
	switch args[0] {
	case "install":
		return runInstall(subArgv)
	case "uninstall":
		return runUninstall(subArgv)
	case "check":
		return runCheck(subArgv)
	case "update":
		return runUpdate(subArgv)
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
	fs.Usage = func() { fmt.Fprint(os.Stderr, installHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return doInstall(false)
}

func runCheck(rest []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, checkHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	return doInstall(true)
}

func doInstall(checkOnly bool) error {
	toolkitDir := catalog.DefaultToolkitDir()
	if err := install.EnsureCatalogJSON(toolkitDir); err != nil {
		return err
	}
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	prior := install.Snapshot{
		Version:    state.Version,
		Commit:     state.Commit,
		Source:     state.Source,
		Mode:       state.Mode,
		SourceRoot: state.SourceRoot,
		Binaries:   state.Binaries,
	}
	plan, err := install.MakePlan(prior, githubRemote)
	if err != nil {
		return err
	}
	if checkOnly {
		fmt.Print(install.FormatPlan(plan))
		return nil
	}
	result, err := install.Run(plan)
	if err != nil {
		return err
	}
	state.Version = result.Version
	state.Commit = result.Commit
	state.Source = result.Source
	state.Mode = result.Mode
	state.InstalledAt = result.InstalledAt
	state.Binaries = result.Binaries
	if result.SourceRoot != "" {
		state.SourceRoot = result.SourceRoot
	}
	return catalog.SaveState(toolkitDir, state)
}

func beginAutoUpdate(cmd string) (func(), error) {
	noop := func() {}
	switch cmd {
	case "install", "uninstall", "update":
		return noop, nil
	}
	toolkitDir := catalog.DefaultToolkitDir()
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return noop, nil
	}
	return update.MaybeStartAutoUpdate(update.TriggerOpts{
		ToolkitDir: toolkitDir,
		State:      state,
		GitHub:     githubRemote,
		Err:        os.Stderr,
	})
}

func runUpdate(rest []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, updateHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	_, err := update.Run(update.RunOpts{
		ToolkitDir: catalog.DefaultToolkitDir(),
		GitHub:     githubRemote,
		Out:        os.Stdout,
		Err:        os.Stderr,
	})
	return err
}

func runUninstall(rest []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	purge := fs.Bool("purge-project-rules", false, "purge project rules before uninstall")
	fs.Usage = func() { fmt.Fprint(os.Stderr, uninstallHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	return install.Uninstall(*purge)
}

func runAttribution(rest []string) error {
	fs := flag.NewFlagSet("attribution", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, attributionHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	return install.Attribution()
}

func runRules(rest []string) error {
	if len(rest) < 1 {
		return fmt.Errorf("rules: expected subcommand (install|sync|list|purge|unregister)")
	}
	toolkitDir := catalog.DefaultToolkitDir()
	switch rest[0] {
	case "install":
		return runRulesInstall(rest[1:], toolkitDir)
	case "sync":
		return runRulesSync(rest[1:], toolkitDir)
	case "list":
		return runRulesList(rest[1:], toolkitDir)
	case "unregister":
		return runRulesUnregister(rest[1:], toolkitDir)
	case "purge":
		return runRulesPurge(rest[1:], toolkitDir)
	case "-h", "-help", "help":
		fmt.Fprint(os.Stderr, rulesHelp)
		return nil
	default:
		return fmt.Errorf("unknown rules subcommand: %s", rest[0])
	}
}

func runRulesInstall(rest []string, toolkitDir string) error {
	fs := flag.NewFlagSet("rules install", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dryRun := fs.Bool("dry-run", false, "print plan without installing")
	fs.Usage = func() { fmt.Fprint(os.Stderr, rulesHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	projectArg := ""
	if fs.NArg() == 1 {
		projectArg = fs.Arg(0)
	}
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return err
	}
	err = rules.InstallProject(rules.InstallOpts{
		ProjectRoot: projectArg,
		Mode:        state.Mode,
		DryRun:      *dryRun,
		ToolkitDir:  toolkitDir,
		Manifest:    catalog.DefaultManifest,
		Remote:      githubRemote,
	})
	if err != nil {
		return err
	}
	if *dryRun {
		fmt.Fprintln(os.Stdout, "Dry run — no files written.")
	}
	return nil
}

func runRulesSync(rest []string, toolkitDir string) error {
	fs := flag.NewFlagSet("rules sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return rules.SyncAll(githubRemote, toolkitDir, false)
}

func runRulesList(rest []string, toolkitDir string) error {
	fs := flag.NewFlagSet("rules list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	return rules.List(toolkitDir)
}

func runRulesUnregister(rest []string, toolkitDir string) error {
	fs := flag.NewFlagSet("rules unregister", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: toolkit rules unregister <project-dir>")
	}
	return rules.Unregister(toolkitDir, fs.Arg(0))
}

func runRulesPurge(rest []string, toolkitDir string) error {
	fs := flag.NewFlagSet("rules purge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	purgeAll := fs.Bool("purge-all", false, "purge all registered projects")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *purgeAll {
		if fs.NArg() > 0 {
			return fmt.Errorf("unexpected arguments with --purge-all: %v", fs.Args())
		}
		return rules.PurgeAll(toolkitDir)
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: toolkit rules purge <project-dir>  or  toolkit rules purge --purge-all")
	}
	return rules.Purge(toolkitDir, fs.Arg(0))
}

