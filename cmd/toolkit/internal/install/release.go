package install

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// --- HTTP / release ---

type releaseInfo struct {
	Tag    string
	Commit string
	Assets map[string]string // name -> download URL
}

var cachedRelease *releaseInfo

func resolveOnlineRelease() (tag, commit string, err error) {
	if cachedRelease != nil {
		return cachedRelease.Tag, cachedRelease.Commit, nil
	}
	info, err := fetchLatestRelease()
	if err != nil {
		return "", "", err
	}
	cachedRelease = info
	return info.Tag, info.Commit, nil
}

func fetchLatestRelease() (*releaseInfo, error) {
	url := strings.TrimRight(gitHubAPIBase, "/") + "/repos/" + githubRepo + "/releases/latest"
	body, err := httpGet(url)
	if err != nil {
		return nil, fmt.Errorf("fetch release info: %w", err)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, fmt.Errorf("parse release info: %w", err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("failed to parse latest release tag")
	}
	sha, err := fetchCommitForRef(rel.TagName)
	if err != nil {
		return nil, err
	}
	assets := map[string]string{}
	for _, a := range rel.Assets {
		assets[a.Name] = a.BrowserDownloadURL
	}
	return &releaseInfo{Tag: rel.TagName, Commit: sha, Assets: assets}, nil
}

func fetchCommitForRef(ref string) (string, error) {
	url := strings.TrimRight(gitHubAPIBase, "/") + "/repos/" + githubRepo + "/commits/" + ref
	body, err := httpGet(url)
	if err != nil {
		return "", fmt.Errorf("resolve commit for ref %s: %w", ref, err)
	}
	var c struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(body, &c); err != nil || c.SHA == "" {
		return "", fmt.Errorf("failed to resolve commit for ref: %s", ref)
	}
	return c.SHA, nil
}

func httpGet(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func fetchRemoteSourceRoot(commit string) (tmpdir, root string, err error) {
	if commit == "" {
		return "", "", fmt.Errorf("remote fetch requires commit SHA")
	}
	tmpdir, err = os.MkdirTemp("", "toolkit-src-*")
	if err != nil {
		return "", "", err
	}
	archive := filepath.Join(tmpdir, "repo.tar.gz")
	url := fmt.Sprintf("%s/%s/tar.gz/%s", strings.TrimRight(codeLoadBase, "/"), githubRepo, commit)
	resp, err := http.Get(url)
	if err != nil {
		_ = os.RemoveAll(tmpdir)
		return "", "", fmt.Errorf("download remote archive: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = os.RemoveAll(tmpdir)
		return "", "", fmt.Errorf("download remote archive: %s", resp.Status)
	}
	f, err := os.Create(archive)
	if err != nil {
		_ = os.RemoveAll(tmpdir)
		return "", "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		_ = os.RemoveAll(tmpdir)
		return "", "", err
	}
	f.Close()
	if err := extractTarGz(archive, tmpdir); err != nil {
		_ = os.RemoveAll(tmpdir)
		return "", "", fmt.Errorf("extract remote archive: %w", err)
	}
	entries, err := os.ReadDir(tmpdir)
	if err != nil {
		_ = os.RemoveAll(tmpdir)
		return "", "", err
	}
	for _, e := range entries {
		if e.IsDir() {
			return tmpdir, filepath.Join(tmpdir, e.Name()), nil
		}
	}
	_ = os.RemoveAll(tmpdir)
	return "", "", fmt.Errorf("could not locate extracted remote source directory")
}

func extractTarGz(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, hdr.Name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, os.FileMode(hdr.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			out.Close()
		}
	}
}

func downloadReleaseBinary(name, latestTag, platform string) error {
	versionNumber := strings.TrimPrefix(latestTag, "v")
	assetName := name + "_" + versionNumber + "_" + platform
	info, err := fetchLatestRelease()
	if err != nil {
		return err
	}
	url := info.Assets[assetName]
	if url == "" {
		return fmt.Errorf("no release asset %s for platform %s", assetName, platform)
	}
	dest := filepath.Join(binTarget(), name)
	if err := os.MkdirAll(binTarget(), 0o755); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "Downloading %s %s for %s...\n", name, latestTag, platform)
	resp, err := http.Get(url)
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
	fmt.Fprintf(os.Stdout, "Installed %s %s to %s\n", name, latestTag, dest)
	return nil
}
