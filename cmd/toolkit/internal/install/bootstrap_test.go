//go:build unix

package install

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hydronica/trial"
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

func TestInstallShChecksumSelection(t *testing.T) {
	// Regression: a release carries several checksum files (one per binary).
	// install.sh must select toolkit_checksums.txt specifically, and fail
	// closed when it has no entry for the toolkit asset, instead of picking
	// the first *checksums.txt and silently skipping verification.
	type input struct {
		ToolkitEntry bool
	}
	fn := func(in input) (string, error) {
		platform, err := detectPlatform()
		if err != nil {
			return "", err
		}
		stub := []byte("#!/bin/sh\necho TOOLKIT_RAN \"$@\"\n")
		sum := sha256.Sum256(stub)
		asset := "toolkit_1.2.3_" + platform
		cuseAsset := "cuse_1.2.3_" + platform

		root := t.TempDir()
		home := filepath.Join(root, "home")
		work := filepath.Join(root, "work")
		fakebin := filepath.Join(root, "fakebin")
		for _, dir := range []string{home, work, fakebin} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
		}
		stubPath := filepath.Join(fakebin, "stub-toolkit.bin")
		if err := os.WriteFile(stubPath, stub, 0o755); err != nil {
			return "", err
		}
		sumsName := "other_0.0.0_" + platform
		if in.ToolkitEntry {
			sumsName = asset
		}
		sumsPath := filepath.Join(root, "toolkit-sums.txt")
		if err := os.WriteFile(sumsPath, []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), sumsName)), 0o644); err != nil {
			return "", err
		}
		release := map[string]any{
			"tag_name": "v1.2.3",
			"assets": []map[string]string{
				{"name": "checksums.txt", "browser_download_url": "https://example.invalid/dl/checksums.txt"},
				{"name": "toolkit_checksums.txt", "browser_download_url": "https://example.invalid/dl/toolkit_checksums.txt"},
				{"name": asset, "browser_download_url": "https://example.invalid/dl/" + asset},
			},
		}
		releaseJSON, err := json.MarshalIndent(release, "", "  ")
		if err != nil {
			return "", err
		}
		releasePath := filepath.Join(root, "release.json")
		if err := os.WriteFile(releasePath, releaseJSON, 0o644); err != nil {
			return "", err
		}
		fakeCurl := `#!/bin/sh
out=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
case "$url" in
  *releases/latest) cat "$FAKE_RELEASE_JSON" ;;
  *toolkit_checksums.txt) printf '%s\n' "$url" >> "$FAKE_LOG"; cat "$FAKE_TOOLKIT_SUMS" ;;
  *checksums.txt) printf '%s\n' "$url" >> "$FAKE_LOG"; printf '%s  %s\n' "0000000000000000000000000000000000000000000000000000000000000000" "$FAKE_CUSE_ASSET" ;;
  *) cat "$FAKE_STUB" > "$out" ;;
esac
`
		if err := os.WriteFile(filepath.Join(fakebin, "curl"), []byte(fakeCurl), 0o755); err != nil {
			return "", err
		}
		script, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "install.sh"))
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(work, "install.sh"), script, 0o755); err != nil {
			return "", err
		}
		logPath := filepath.Join(root, "curl.log")
		cmd := exec.Command("bash", filepath.Join(work, "install.sh"))
		cmd.Env = []string{
			"HOME=" + home,
			"PATH=" + fakebin + ":/usr/bin:/bin",
			"FAKE_RELEASE_JSON=" + releasePath,
			"FAKE_TOOLKIT_SUMS=" + sumsPath,
			"FAKE_STUB=" + stubPath,
			"FAKE_LOG=" + logPath,
			"FAKE_CUSE_ASSET=" + cuseAsset,
		}
		out, runErr := cmd.CombinedOutput()
		sumsBase := "none"
		if logData, err := os.ReadFile(logPath); err == nil && len(logData) > 0 {
			first := strings.Split(strings.TrimSpace(string(logData)), "\n")[0]
			sumsBase = first[strings.LastIndex(first, "/")+1:]
		}
		return fmt.Sprintf("%s|ran=%t|failed=%t", sumsBase, strings.Contains(string(out), "TOOLKIT_RAN"), runErr != nil), nil
	}
	cases := trial.Cases[input, string]{
		"selects toolkit checksums when cuse checksums listed first": {
			Input:    input{ToolkitEntry: true},
			Expected: "toolkit_checksums.txt|ran=true|failed=false",
		},
		"missing toolkit checksum entry fails closed": {
			Input:    input{},
			Expected: "toolkit_checksums.txt|ran=false|failed=true",
		},
	}
	trial.New(fn, cases).Comparer(trial.Equal).SubTest(t)
}
