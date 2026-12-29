package main

import (
	"flag"
	"os"
)

// globalFlags are parsed from arguments that appear before the subcommand.
type globalFlags struct {
	Version bool
	Debug   bool
	Browser string
}

func isSubcommand(arg string) bool {
	switch arg {
	case "sync", "import", "hook", "hooks", "models", "chats", "chat":
		return true
	default:
		return false
	}
}

// parseGlobalFlags splits leading global flags from the subcommand and its args.
func parseGlobalFlags(args []string) (globalFlags, []string, error) {
	split := len(args)
	for i, a := range args {
		if isSubcommand(a) {
			split = i
			break
		}
	}
	prefix := args[:split]
	rest := args[split:]
	var g globalFlags
	if len(prefix) == 0 {
		return g, rest, nil
	}
	fs := flag.NewFlagSet("cuse", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.BoolVar(&g.Version, "version", false, "print version and exit")
	fs.BoolVar(&g.Debug, "debug", false, "print raw API responses")
	fs.StringVar(&g.Browser, "browser", "", "browser for login: firefox or chromium")
	if err := fs.Parse(prefix); err != nil {
		return g, args, err
	}
	return g, rest, nil
}