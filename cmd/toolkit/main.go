package main

import (
	"fmt"
	"log"
	"os"

	goconfig "github.com/hydronica/go-config"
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
	return notImplemented
}

func runUninstall(rest []string) error {
	return notImplemented
}

func runCheck(rest []string) error {
	return notImplemented
}

func runAttribution(rest []string) error {
	return notImplemented
}

func runRules(rest []string) error {
	return notImplemented
}

func runReport(name string, rest []string, description string) error {
	return notImplemented
}

var notImplemented = fmt.Errorf("Not implemented")
