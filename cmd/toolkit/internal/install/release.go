package install

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/remote"
)

func downloadReleaseBinary(gh remote.GitHubRemote, rel remote.Release, name, platform string) error {
	assetName := name + "_" + strings.TrimPrefix(rel.Tag, "v") + "_" + platform
	url := rel.Assets[assetName]
	if url == "" {
		return fmt.Errorf("no release asset %s for platform %s", assetName, platform)
	}
	dest := filepath.Join(binTarget(), name)
	if err := os.MkdirAll(binTarget(), 0o755); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "Downloading %s %s for %s...\n", name, rel.Tag, platform)
	resp, err := gh.HTTPClient.Get(url)
	if err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("no release found for %s on platform: %s", name, platform)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		return fmt.Errorf("download %s: %w", name, err)
	}
	fmt.Fprintf(os.Stdout, "Installed %s %s to %s\n", name, rel.Tag, dest)
	return nil
}
