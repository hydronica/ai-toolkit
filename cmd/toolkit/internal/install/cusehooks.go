package install

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const cuseHookCommandMarker = " cuse hook"

var cuseManagedHookEvents = []string{
	"sessionStart",
	"beforeSubmitPrompt",
	"afterAgentResponse",
	"stop",
	"sessionEnd",
	"subagentStart",
	"subagentStop",
}

func ensureCuseHooks(errW io.Writer) {
	if errW == nil {
		errW = io.Discard
	}
	cuse := filepath.Join(binTarget(), "cuse")
	if !isExecutable(cuse) {
		return
	}
	cmd := exec.Command(cuse, "hooks", "install")
	cmd.Stderr = errW
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(errW, "warning: cuse hooks install: %v\n", err)
	}
}

func removeCuseHooks() {
	cuse := filepath.Join(binTarget(), "cuse")
	if !isExecutable(cuse) {
		return
	}
	_ = exec.Command(cuse, "hooks", "uninstall").Run()
}

func cuseHooksStatusWord() string {
	ok, err := cuseHooksInstalled(cursorHooksJSONPath())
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

func cursorHooksJSONPath() string {
	return filepath.Join(homeDir(), ".cursor", "hooks.json")
}

func cuseHooksInstalled(hooksPath string) (bool, error) {
	cfg, err := loadCursorHooksConfig(hooksPath)
	if err != nil {
		return false, err
	}
	for _, name := range cuseManagedHookEvents {
		if !hooksListHasCuse(cfg.Hooks[name]) {
			return false, nil
		}
	}
	return true, nil
}

type cursorHooksConfig struct {
	Hooks map[string][]cursorHookDef `json:"hooks"`
}

type cursorHookDef struct {
	Command string `json:"command"`
}

func loadCursorHooksConfig(path string) (cursorHooksConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cursorHooksConfig{Hooks: map[string][]cursorHookDef{}}, nil
		}
		return cursorHooksConfig{}, err
	}
	var cfg cursorHooksConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cursorHooksConfig{}, err
	}
	if cfg.Hooks == nil {
		cfg.Hooks = map[string][]cursorHookDef{}
	}
	return cfg, nil
}

func hooksListHasCuse(list []cursorHookDef) bool {
	for _, d := range list {
		if isCuseHookCommand(d.Command) {
			return true
		}
	}
	return false
}

func isCuseHookCommand(cmd string) bool {
	return strings.Contains(cmd, cuseHookCommandMarker) ||
		strings.HasSuffix(strings.TrimSpace(cmd), "cuse hook")
}