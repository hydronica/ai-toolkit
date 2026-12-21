package install

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
)

func releaseAssetName(binName, tag, platform string) string {
	return binName + "_" + strings.TrimPrefix(tag, "v") + "_" + platform
}

func managedBinaryPath(binDir, name string) string {
	dest := filepath.Join(binDir, name)
	if runtime.GOOS == "windows" {
		dest += ".exe"
	}
	return dest
}

func downloadReleaseBinary(gh remote.GitHubRemote, rel remote.Release, name, platform string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	assetName := releaseAssetName(name, rel.Tag, platform)
	url := rel.Assets[assetName]
	if url == "" {
		return fmt.Errorf("no release asset %s for platform %s", assetName, platform)
	}
	dest := managedBinaryPath(binTarget(), name)
	if err := os.MkdirAll(binTarget(), 0o755); err != nil {
		return err
	}
	fmt.Fprintf(out, "Downloading %s %s for %s...\n", name, rel.Tag, platform)
	resp, err := gh.HTTPClient.Get(url)
	if err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("no release found for %s on platform: %s", name, platform)
	}
	tmp, err := os.CreateTemp(binTarget(), name+".download-*")
	if err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	tmpPath := tmp.Name()
	installed := false
	defer func() {
		if !installed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	if runtime.GOOS == "windows" && fileExists(dest) {
		old := dest + ".old"
		_ = os.Remove(old)
		if err := os.Rename(dest, old); err != nil {
			return fmt.Errorf("download %s: %w", name, err)
		}
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	installed = true
	fmt.Fprintf(out, "Installed %s %s to %s\n", name, rel.Tag, dest)
	return nil
}