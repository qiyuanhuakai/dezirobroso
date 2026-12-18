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
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	repository           = "qiyuanhuakai/dezirobroso"
	LatestReleasePageURL = "https://github.com/" + repository + "/releases/latest"
	userAgent            = "Dezirobroso-Updater"
	maxInstallerSize     = 512 << 20
	maxChecksumsSize     = 1 << 20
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

type releaseSource struct {
	webBase          string
	apiBase          string
	noRedirectClient *http.Client
	downloadClient   *http.Client
	apiClient        *http.Client
}

func defaultSource() releaseSource {
	return releaseSource{
		webBase: "https://github.com",
		apiBase: "https://api.github.com",
		noRedirectClient: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		downloadClient: &http.Client{
			CheckRedirect: checkGitHubRedirect,
		},
		apiClient: http.DefaultClient,
	}
}

func installerAssetName(version string) string {
	return "dezirobroso-" + version + "-windows-x64-setup.exe"
}

func isTrustedGitHubHost(host string) bool {
	switch strings.ToLower(host) {
	case "github.com",
		"release-assets.githubusercontent.com",
		"objects.githubusercontent.com",
		"objects-origin.githubusercontent.com":
		return true
	default:
		return false
	}
}

func checkGitHubRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil {
		return errors.New("安装包下载重定向无效")
	}
	if !isTrustedGitHubHost(req.URL.Host) {
		return errors.New("安装包下载地址不属于 GitHub")
	}
	return nil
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

// Check checks GitHub Releases for a version newer than current without calling
// api.github.com unless SHA256SUMS.txt is absent (HTTP 404) on a legacy release.
func Check(ctx context.Context, current string) (*Release, error) {
	return defaultSource().check(ctx, current)
}

// Resolve resolves a specific release (or latest) directly from GitHub Releases
// without comparing against a currently installed version.
func Resolve(ctx context.Context, spec string) (*Release, error) {
	return defaultSource().resolve(ctx, spec)
}

func (r *Release) AssetName() string {
	if r == nil {
		return ""
	}
	return r.asset.Name
}

func (r *Release) DownloadURL() string {
	if r == nil {
		return ""
	}
	return r.asset.URL
}

func (r *Release) ReleasePageURL() string {
	if r == nil || r.Version == "" {
		return ""
	}
	return "https://github.com/" + repository + "/releases/tag/v" + r.Version
}

func (r *Release) SHA256() string {
	if r == nil {
		return ""
	}
	raw := strings.TrimSpace(r.asset.Digest)
	if len(raw) > len("sha256:") && strings.EqualFold(raw[:len("sha256:")], "sha256:") {
		raw = raw[len("sha256:"):]
	}
	if len(raw) != sha256.Size*2 {
		return ""
	}
	if _, err := hex.DecodeString(raw); err != nil {
		return ""
	}
	return strings.ToLower(raw)
}

func (s releaseSource) check(ctx context.Context, current string) (*Release, error) {
	if _, err := versionParts(current); err != nil {
		return nil, err
	}
	version, err := s.latestVersion(ctx)
	if err != nil {
		return nil, err
	}
	available, err := newer(version, current)
	if !available || err != nil {
		return nil, err
	}
	return s.fetchRelease(ctx, version, true)
}

func (s releaseSource) resolve(ctx context.Context, spec string) (*Release, error) {
	version, isLatest, err := parseReleaseSpec(spec)
	if err != nil {
		return nil, err
	}
	if isLatest {
		version, err = s.latestVersion(ctx)
		if err != nil {
			return nil, err
		}
	}
	return s.fetchRelease(ctx, version, isLatest)
}

func parseReleaseSpec(spec string) (version string, latest bool, err error) {
	spec = strings.TrimSpace(spec)
	if spec == "" || strings.EqualFold(spec, "latest") {
		return "", true, nil
	}
	if strings.Contains(spec, "://") {
		u, err := url.Parse(spec)
		if err != nil {
			return "", false, fmt.Errorf("无效的发布地址 %q: %w", spec, err)
		}
		if u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.User != nil || u.RawQuery != "" {
			return "", false, fmt.Errorf("不受信任的发布地址 %q", spec)
		}
		cleanPath := strings.TrimSuffix(u.Path, "/")
		if cleanPath == "/"+repository+"/releases/latest" {
			return "", true, nil
		}
		tagPrefix := "/" + repository + "/releases/tag/"
		if strings.HasPrefix(cleanPath, tagPrefix) {
			tag := strings.TrimPrefix(cleanPath, tagPrefix)
			if strings.Contains(tag, "/") || !strings.HasPrefix(tag, "v") {
				return "", false, fmt.Errorf("无效的发布地址 %q", spec)
			}
			if _, err := versionParts(tag); err != nil {
				return "", false, err
			}
			return strings.TrimPrefix(tag, "v"), false, nil
		}
		dlPrefix := "/" + repository + "/releases/download/"
		if strings.HasPrefix(cleanPath, dlPrefix) {
			rest := strings.TrimPrefix(cleanPath, dlPrefix)
			parts := strings.Split(rest, "/")
			if len(parts) != 2 || !strings.HasPrefix(parts[0], "v") {
				return "", false, fmt.Errorf("无效的发布地址 %q", spec)
			}
			if _, err := versionParts(parts[0]); err != nil {
				return "", false, err
			}
			ver := strings.TrimPrefix(parts[0], "v")
			if parts[1] != installerAssetName(ver) {
				return "", false, fmt.Errorf("发布地址安装包文件名不匹配 %q", spec)
			}
			return ver, false, nil
		}
		return "", false, fmt.Errorf("不受信任或无效的发布地址 %q", spec)
	}
	if _, err := versionParts(spec); err != nil {
		return "", false, err
	}
	return strings.TrimPrefix(spec, "v"), false, nil
}

func (s releaseSource) latestVersion(ctx context.Context) (string, error) {
	endpoint := strings.TrimRight(s.webBase, "/") + "/" + repository + "/releases/latest"
	baseURL, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	res, err := s.doNoRedirect(ctx, http.MethodHead, endpoint)
	if err != nil {
		return "", err
	}
	if res.StatusCode == http.StatusMethodNotAllowed {
		res.Body.Close()
		res, err = s.doNoRedirect(ctx, http.MethodGet, endpoint)
		if err != nil {
			return "", err
		}
	}
	defer res.Body.Close()

	if res.StatusCode < 300 || res.StatusCode >= 400 {
		return "", fmt.Errorf("GitHub Releases 返回 HTTP %d", res.StatusCode)
	}
	location := strings.TrimSpace(res.Header.Get("Location"))
	if location == "" {
		return "", errors.New("GitHub Releases 未返回版本重定向地址")
	}
	target, err := baseURL.Parse(location)
	if err != nil {
		return "", fmt.Errorf("无效的重定向地址 %q: %w", location, err)
	}
	if target.Scheme != baseURL.Scheme || !strings.EqualFold(target.Host, baseURL.Host) || target.User != nil {
		return "", fmt.Errorf("不受信任的重定向地址 %q", location)
	}
	cleanPath := strings.TrimSuffix(target.Path, "/")
	tagPrefix := "/" + repository + "/releases/tag/"
	if !strings.HasPrefix(cleanPath, tagPrefix) {
		return "", fmt.Errorf("无法从重定向地址解析版本号: %q", target.Path)
	}
	tag := strings.TrimPrefix(cleanPath, tagPrefix)
	if strings.Contains(tag, "/") || !strings.HasPrefix(tag, "v") {
		return "", fmt.Errorf("无效的发布标签 %q", tag)
	}
	if _, err := versionParts(tag); err != nil {
		return "", err
	}
	return strings.TrimPrefix(tag, "v"), nil
}

func (s releaseSource) doNoRedirect(ctx context.Context, method, endpoint string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return s.noRedirectClient.Do(req)
}

func (s releaseSource) fetchRelease(ctx context.Context, version string, rejectPrerelease bool) (*Release, error) {
	name := installerAssetName(version)
	webBase := strings.TrimRight(s.webBase, "/")
	sumsURL := webBase + "/" + repository + "/releases/download/v" + version + "/SHA256SUMS.txt"
	dlURL := webBase + "/" + repository + "/releases/download/v" + version + "/" + name

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := s.downloadClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusNotFound {
		return s.fetchReleaseFromAPI(ctx, version, name, dlURL, rejectPrerelease)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取 SHA256SUMS.txt 返回 HTTP %d", res.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxChecksumsSize))
	if err != nil {
		return nil, err
	}
	digestHex, err := parseSHA256Sums(body, name)
	if err != nil {
		return nil, err
	}

	size := s.probeSize(ctx, dlURL)
	return &Release{
		Version: version,
		asset: releaseAsset{
			Name:   name,
			URL:    dlURL,
			Size:   size,
			Digest: "sha256:" + digestHex,
			State:  "uploaded",
		},
	}, nil
}

func (s releaseSource) probeSize(ctx context.Context, dlURL string) int64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, dlURL, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := s.downloadClient.Do(req)
	if err != nil {
		return 0
	}
	res.Body.Close()
	if res.StatusCode == http.StatusOK && res.ContentLength > 0 && res.ContentLength <= maxInstallerSize {
		return res.ContentLength
	}
	return 0
}

func (s releaseSource) fetchReleaseFromAPI(ctx context.Context, version, name, dlURL string, rejectPrerelease bool) (*Release, error) {
	endpoint := strings.TrimRight(s.apiBase, "/") + "/repos/" + repository + "/releases/tags/v" + version
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := s.apiClient.Do(req)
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
	if info.Draft || (rejectPrerelease && info.Prerelease) {
		return nil, errors.New("目标版本不可用")
	}
	canonicalURL := "https://github.com/" + repository + "/releases/download/v" + version + "/" + name
	for _, asset := range info.Assets {
		if asset.Name != name || (asset.URL != dlURL && asset.URL != canonicalURL) || asset.State != "uploaded" {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(asset.Digest), "sha256:") {
			break
		}
		hexPart := asset.Digest[len("sha256:"):]
		hash, err := hex.DecodeString(hexPart)
		if err != nil || len(hash) != sha256.Size {
			break
		}
		if asset.Size > 0 && asset.Size <= maxInstallerSize {
			asset.Digest = "sha256:" + strings.ToLower(hexPart)
			return &Release{Version: version, asset: asset}, nil
		}
	}
	return nil, errors.New("新版本缺少可校验的 Windows x64 安装包")
}

func parseSHA256Sums(content []byte, assetName string) (string, error) {
	text := strings.TrimPrefix(string(content), "\xef\xbb\xbf")
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sep := strings.IndexAny(line, " \t")
		if sep <= 0 {
			continue
		}
		digest := line[:sep]
		name := strings.TrimSpace(line[sep+1:])
		name = strings.TrimPrefix(name, "*")
		name = strings.TrimPrefix(name, "./")
		if name != assetName {
			continue
		}
		if len(digest) != sha256.Size*2 {
			return "", errors.New("新版本缺少可校验的 Windows x64 安装包")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return "", errors.New("新版本缺少可校验的 Windows x64 安装包")
		}
		return strings.ToLower(digest), nil
	}
	return "", errors.New("新版本缺少可校验的 Windows x64 安装包")
}

func (r *Release) Download(ctx context.Context, dir string) (string, error) {
	if r == nil || r.asset.Name == "" || r.asset.URL == "" {
		return "", errors.New("版本信息不完整")
	}
	u, err := url.Parse(r.asset.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || !isTrustedGitHubHost(u.Host) {
		return "", errors.New("安装包下载地址不属于 GitHub")
	}
	path := filepath.Join(dir, r.asset.Name)
	if r.Verify(path) == nil {
		return path, nil
	}
	client := &http.Client{CheckRedirect: checkGitHubRedirect}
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
	req.Header.Set("User-Agent", userAgent)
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
	if r == nil {
		return errors.New("版本信息为空")
	}
	expected := r.SHA256()
	if expected == "" {
		return errors.New("安装包缺少 SHA-256 校验值")
	}
	limit := int64(maxInstallerSize)
	if r.asset.Size > 0 {
		if r.asset.Size > maxInstallerSize {
			return errors.New("安装包大小超出限制")
		}
		limit = r.asset.Size
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(input, limit+1))
	if err != nil {
		return err
	}
	if size <= 0 || size > maxInstallerSize {
		return errors.New("安装包大小或 SHA-256 校验失败")
	}
	if r.asset.Size > 0 && size != r.asset.Size {
		return errors.New("安装包大小或 SHA-256 校验失败")
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(digest, expected) {
		return errors.New("安装包大小或 SHA-256 校验失败")
	}
	return nil
}
