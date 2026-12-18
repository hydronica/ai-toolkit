//go:build unix

package install

import (
	"os/exec"
	"strings"
	"testing"
)

func TestInstallShDownloadCapture(t *testing.T) {
	cmd := exec.Command("bash", "-c", `
download_toolkit_binary() {
  echo "Downloading toolkit v0.0.0 (asset)" >&2
  printf '%s' "/tmp/fake-toolkit"
}
toolkit_bin="$(download_toolkit_binary)"
printf '%s' "$toolkit_bin"
`)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	if strings.Contains(got, "\n") || got != "/tmp/fake-toolkit" {
		t.Fatalf("captured %q, want single path /tmp/fake-toolkit", got)
	}
}