package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	goconfig "github.com/hydronica/go-config"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/catalog"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/hooks"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/install"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/rules"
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
  uninstall      Remove toolkit and depedencies
  update|install Verify and update assets and binaries
  rules          Project rules (install|sync|list|purge|unregister)
  hooks          Cursor hooks (install|uninstall|status)
  hook           Cursor hook handler (stdin JSON; used by hooks.json)
  review         Local review summary
  pr             PR context summary
  release        Release / tag context
  branch         Branch audit
  dashboard      Usage dashboard from cuse.db (local server)

Global:
  -h, -help     Show this help
  -v, -version  Print version and exit
`

const uninstallHelp = `toolkit uninstall — remove global toolkit install

Usage:
  toolkit uninstall [--purge-project-rules]
`

const updateHelp = `toolkit update|install — install or refresh global Cursor assets and binaries

Usage:
  toolkit update|install [--dry-run|-d] [--yes|-y] [--local]

Prints an update plan and Cursor CLI/IDE attribution status. With no flags on a
TTY, prompts before applying when the plan requires changes. --dry-run prints
the plan and attribution only. --yes applies without a prompt (used by
install.sh and background auto-update). Attribution is also printed after a
successful apply.

--local installs from the current ai-toolkit clone HEAD on any branch (no git
pull, no GitHub release fetch). Uncommitted changes in the clone are allowed.
Use it to test a feature branch without merging to main. One-shot only;
auto-update never uses --local.

Mode and install snapshot come from ~/.cursor/ai-toolkit/catalog.json. Local
clones default to link mode; online installs use copy. Edit catalog.json "mode"
to override.

Local installs fast-forward pull the ai-toolkit clone when the working tree is
clean on the default branch. Online installs refresh from GitHub releases.
Auto-update on other commands is controlled by "auto_update" in catalog.json
(default true). Set AI_TOOLKIT_NO_AUTO_UPDATE=1 to skip for one process.
`

const hooksHelp = `toolkit hooks — Cursor hook registration

Usage:
  toolkit hooks install
  toolkit hooks uninstall
  toolkit hooks status

toolkit update installs hooks into ~/.cursor/hooks.json. Cursor invokes
"toolkit hook" with JSON on stdin; the handler writes chat telemetry to
~/.cursor/ai-toolkit/cuse.db and prints JSON on stdout.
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
	if len(args) > 0 && args[0] == "hook" {
		// Fail-open for Cursor: never print help or run auto-update.
		runHook()
		return
	}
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
	case "review", "pr", "release", "branch", "rules", "uninstall", "update", "install", "hooks", "dashboard":
		return true
	default:
		return false
	}
}

func run(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("unknown command")
	}
	var waitAutoUpdate func()
	if skipAutoUpdate(args) {
		waitAutoUpdate = func() {}
	} else {
		wait, err := beginAutoUpdate(args[0])
		if err != nil {
			return err
		}
		waitAutoUpdate = wait
	}
	defer waitAutoUpdate()
	subArgv := args[1:]
	switch args[0] {
	case "uninstall":
		return runUninstall(subArgv)
	case "update", "install":
		return runUpdate(args[0], subArgv)
	case "hooks":
		return runHooks(subArgv)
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
	case "dashboard":
		return runDashboard(subArgv)
	default:
		return fmt.Errorf("invalid command: %v", args[0])
	}
}

func skipAutoUpdate(args []string) bool {
	switch args[0] {
	case "uninstall", "update", "install", "hooks", "hook", "dashboard":
		return true
	case "rules":
		if len(args) < 2 {
			return false
		}
		switch args[1] {
		case "install", "sync", "purge", "unregister":
			return true
		}
	}
	return false
}

func beginAutoUpdate(cmd string) (func(), error) {
	noop := func() {}
	switch cmd {
	case "uninstall", "update", "install":
		return noop, nil
	}
	toolkitDir := catalog.DefaultToolkitDir()
	state, err := catalog.LoadState(toolkitDir)
	if err != nil {
		return noop, nil
	}
	return install.MaybeStartAutoUpdate(install.AutoUpdateTriggerOpts{
		ToolkitDir: toolkitDir,
		State:      state,
		GitHub:     githubRemote,
		Err:        os.Stderr,
	})
}

func runUpdate(command string, rest []string) error {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var dryRun, yes, local bool
	fs.BoolVar(&dryRun, "dry-run", false, "print plan without changes")
	fs.BoolVar(&dryRun, "d", false, "alias for --dry-run")
	fs.BoolVar(&yes, "yes", false, "apply without prompt")
	fs.BoolVar(&yes, "y", false, "alias for --yes")
	fs.BoolVar(&local, "local", false, "install from local clone HEAD (any branch)")
	fs.Usage = func() { fmt.Fprint(os.Stderr, updateHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if dryRun && yes {
		return fmt.Errorf("cannot use --dry-run and --yes together")
	}
	_, err := install.Update(install.UpdateOpts{
		ToolkitDir: catalog.DefaultToolkitDir(),
		GitHub:     githubRemote,
		Out:        os.Stdout,
		Err:        os.Stderr,
		In:         os.Stdin,
		Apply:      yes,
		DryRun:     dryRun,
		Local:      local,
	})
	return err
}

func runUninstall(rest []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var purge bool
	fs.BoolVar(&purge, "purge-project-rules", false, "purge project rules before uninstall")
	fs.Usage = func() { fmt.Fprint(os.Stderr, uninstallHelp) }
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return install.Uninstall(purge)
}

func runHook() {
	fmt.Print(string(runHookStdin(os.Stdin)))
}

func runHookStdin(r io.Reader) []byte {
	st, err := hooks.Open(hooks.DefaultDBPath())
	if err != nil {
		return []byte(`{}`)
	}
	defer st.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		return []byte(`{}`)
	}
	h := &hooks.Handler{Store: st}
	out, _ := h.Run(data)
	return out
}

func runHooks(rest []string) error {
	if len(rest) < 1 {
		fmt.Fprint(os.Stderr, hooksHelp)
		return fmt.Errorf("hooks: expected subcommand (install|uninstall|status)")
	}
	path := hooks.DefaultHooksPath()
	cmdPath, err := hooks.ResolveHookCommand()
	if err != nil {
		return err
	}
	switch rest[0] {
	case "install":
		if err := hooks.InstallHooks(path, cmdPath); err != nil {
			return err
		}
		fmt.Printf("Installed toolkit hooks in %s\n", path)
		return nil
	case "uninstall":
		if err := hooks.UninstallHooks(path); err != nil {
			return err
		}
		fmt.Printf("Removed toolkit hooks from %s\n", path)
		return nil
	case "status":
		ok, err := hooks.HooksStatus(path)
		if err != nil {
			return err
		}
		if ok {
			fmt.Println("toolkit hooks: installed")
		} else {
			fmt.Println("toolkit hooks: not fully installed (run: toolkit hooks install)")
		}
		return nil
	case "-h", "-help", "help":
		fmt.Fprint(os.Stderr, hooksHelp)
		return nil
	default:
		return fmt.Errorf("unknown hooks subcommand: %s", rest[0])
	}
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
	var dryRun bool
	fs.BoolVar(&dryRun, "dry-run", false, "print plan without installing")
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
		DryRun:      dryRun,
		ToolkitDir:  toolkitDir,
		Manifest:    catalog.DefaultManifest,
		Remote:      githubRemote,
	})
	if err != nil {
		return err
	}
	if dryRun {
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
	return rules.SyncAll(githubRemote, toolkitDir, false, os.Stdout, os.Stderr)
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
	var purgeAll bool
	fs.BoolVar(&purgeAll, "purge-all", false, "purge all registered projects")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if purgeAll {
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
