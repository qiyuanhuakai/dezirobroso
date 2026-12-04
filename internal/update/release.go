// Package update checks and downloads Windows installers from Dezirobroso's
// official GitHub releases.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	repository       = "qiyuanhuakai/dezirobroso"
	latestURL        = "https://api.github.com/repos/" + repository + "/releases/latest"
	maxInstallerSize = 512 << 20
)

type Release struct {
	Version string
	asset   releaseAsset
}

type releaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
	State  string `json:"state"`
}

func versionParts(version string) ([3]uint32, error) {
	var value [3]uint32
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != len(value) {
		return value, fmt.Errorf("无效版本号 %q", version)
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return value, fmt.Errorf("无效版本号 %q", version)
		}
		value[i] = uint32(n)
	}
	return value, nil
}

func newer(latest, installed string) (bool, error) {
	target, err := versionParts(latest)
	if err != nil {
		return false, err
	}
	current, err := versionParts(installed)
	if err != nil {
		return false, err
	}
	for i := range target {
		if target[i] != current[i] {
			return target[i] > current[i], nil
		}
	}
	return false, nil
}

func Check(ctx context.Context, current string) (*Release, error) {
	return check(ctx, http.DefaultClient, latestURL, current)
}

func check(ctx context.Context, client *http.Client, endpoint, current string) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub 返回 HTTP %d", res.StatusCode)
	}
	var info struct {
		Tag        string         `json:"tag_name"`
		Draft      bool           `json:"draft"`
		Prerelease bool           `json:"prerelease"`
		Assets     []releaseAsset `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&info); err != nil {
		return nil, err
	}
	if info.Draft || info.Prerelease {
		return nil, nil
	}
	available, err := newer(info.Tag, current)
	if !available || err != nil {
		return nil, err
	}
	version := strings.TrimPrefix(info.Tag, "v")
	name := "dezirobroso-" + version + "-windows-x64-setup.exe"
	url := "https://github.com/" + repository + "/releases/download/v" + version + "/" + name
	for _, asset := range info.Assets {
		if asset.Name != name || asset.URL != url || asset.State != "uploaded" {
			continue
		}
		hash, err := hex.DecodeString(strings.TrimPrefix(asset.Digest, "sha256:"))
		if err != nil || !strings.HasPrefix(asset.Digest, "sha256:") || len(hash) != sha256.Size {
			break
		}
		if asset.Size > 0 && asset.Size <= maxInstallerSize {
			return &Release{Version: version, asset: asset}, nil
		}
	}
	return nil, errors.New("新版本缺少可校验的 Windows x64 安装包")
}

func (r *Release) Download(ctx context.Context, dir string) (string, error) {
	path := filepath.Join(dir, r.asset.Name)
	if r.Verify(path) == nil {
		return path, nil
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" {
			return errors.New("安装包下载重定向无效")
		}
		switch req.URL.Host {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		default:
			return errors.New("安装包下载地址不属于 GitHub")
		}
	}}
	return r.download(ctx, client, dir)
}

func (r *Release) download(ctx context.Context, client *http.Client, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.asset.URL, nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载返回 HTTP %d", res.StatusCode)
	}
	temp, err := os.CreateTemp(dir, ".installer-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	err = r.verify(io.TeeReader(res.Body, temp))
	closeErr := temp.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	path := filepath.Join(dir, r.asset.Name)
	if err := os.Rename(temp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

func (r *Release) Verify(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return r.verify(file)
}

func (r *Release) verify(input io.Reader) error {
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(input, r.asset.Size+1))
	if err != nil {
		return err
	}
	digest := "sha256:" + hex.EncodeToString(hash.Sum(nil))
	if size != r.asset.Size || !strings.EqualFold(digest, r.asset.Digest) {
		return errors.New("安装包大小或 SHA-256 校验失败")
	}
	return nil
}
