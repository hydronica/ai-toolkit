// Package remote talks to the GitHub API and codeload for toolkit releases and sources.
package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/hydronica/ai-toolkit/cmd/toolkit/internal/archive"
)

const (
	GitHubAPIBase = "https://api.github.com"
	CodeLoadBase  = "https://codeload.github.com"
	GitHubRepo    = "hydronica/ai-toolkit"
)

// GitHubRemote locates the toolkit repository. Tests point the bases at an httptest server.
type GitHubRemote struct {
	APIBase    string
	CodeLoad   string
	Repo       string
	HTTPClient *http.Client
}

// Release is the latest published release.
type Release struct {
	Tag    string
	Commit string
	Assets map[string]string // name -> download URL
}

// LatestRelease fetches the latest release and the commit its tag points at.
func (g GitHubRemote) LatestRelease() (Release, error) {
	body, err := g.get(strings.TrimRight(g.APIBase, "/") + "/repos/" + g.Repo + "/releases/latest")
	if err != nil {
		return Release{}, fmt.Errorf("fetch release info: %w", err)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return Release{}, fmt.Errorf("parse release info: %w", err)
	}
	if rel.TagName == "" {
		return Release{}, errors.New("failed to parse latest release tag")
	}
	sha, err := g.commitForRef(rel.TagName)
	if err != nil {
		return Release{}, err
	}
	assets := make(map[string]string, len(rel.Assets))
	for _, a := range rel.Assets {
		assets[a.Name] = a.BrowserDownloadURL
	}
	return Release{Tag: rel.TagName, Commit: sha, Assets: assets}, nil
}

func (g GitHubRemote) commitForRef(ref string) (string, error) {
	body, err := g.get(strings.TrimRight(g.APIBase, "/") + "/repos/" + g.Repo + "/commits/" + ref)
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

func (g GitHubRemote) get(url string) ([]byte, error) {
	resp, err := g.HTTPClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// FetchSource downloads the repository tarball for ref (a commit SHA or refs/heads/main)
// and extracts it. Callers remove tmpdir when finished.
func (g GitHubRemote) FetchSource(ref string) (tmpdir, root string, err error) {
	if ref == "" {
		return "", "", errors.New("remote fetch requires a ref")
	}
	tmpdir, err = os.MkdirTemp("", "toolkit-src-*")
	if err != nil {
		return "", "", err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(tmpdir)
		}
	}()

	resp, err := g.HTTPClient.Get(fmt.Sprintf("%s/%s/tar.gz/%s", strings.TrimRight(g.CodeLoad, "/"), g.Repo, ref))
	if err != nil {
		return "", "", fmt.Errorf("download remote archive: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("download remote archive: %s", resp.Status)
	}
	tarball := filepath.Join(tmpdir, "repo.tar.gz")
	f, err := os.Create(tarball)
	if err != nil {
		return "", "", err
	}
	_, err = io.Copy(f, resp.Body)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", "", err
	}
	if err = archive.ExtractTarGz(tarball, tmpdir); err != nil {
		return "", "", fmt.Errorf("extract remote archive: %w", err)
	}
	entries, err := os.ReadDir(tmpdir)
	if err != nil {
		return "", "", err
	}
	for _, e := range entries {
		if e.IsDir() {
			return tmpdir, filepath.Join(tmpdir, e.Name()), nil
		}
	}
	err = errors.New("could not locate extracted remote source directory")
	return "", "", err
}
