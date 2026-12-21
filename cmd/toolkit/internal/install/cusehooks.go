package install

import (
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
)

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