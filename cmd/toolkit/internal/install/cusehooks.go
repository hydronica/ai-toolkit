package install

import (
	"fmt"
	"io"
	"strings"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/hooks"
)

func ensureCuseHooks(errW io.Writer) {
	if errW == nil {
		errW = io.Discard
	}
	exe, err := hooks.ResolveHookCommand()
	if err != nil {
		fmt.Fprintf(errW, "warning: toolkit hooks install: %v\n", err)
		return
	}
	if err := hooks.InstallHooks(hooks.DefaultHooksPath(), exe); err != nil {
		fmt.Fprintf(errW, "warning: toolkit hooks install: %v\n", err)
	}
}

func removeCuseHooks() {
	_ = hooks.UninstallHooks(hooks.DefaultHooksPath())
}

func cuseHooksStatusWord() string {
	ok, err := hooks.HooksStatus(hooks.DefaultHooksPath())
	switch {
	case err != nil:
		return "unknown (could not read hooks.json)"
	case ok:
		return "enabled"
	default:
		return "disabled"
	}
}

func writeHooksLine(w io.Writer, pal palette) {
	word := cuseHooksStatusWord()
	status, _, _ := strings.Cut(word, " ")
	warn := status != "enabled"
	colored := pal.colorStatusPrefix(word, warn)
	fmt.Fprintf(w, "  %-10s %s\n", "Hooks:", colored)
}
