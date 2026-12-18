package update

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func newTestSource(webServer, apiServer *httptest.Server) releaseSource {
	noRedirect := &http.Client{
		Transport: webServer.Client().Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return releaseSource{
		webBase:          webServer.URL,
		apiBase:          apiServer.URL,
		noRedirectClient: noRedirect,
		downloadClient:   webServer.Client(),
		apiClient:        apiServer.Client(),
	}
}

func TestCheckPrimaryPathWithoutAPI(t *testing.T) {
	const version = "0.4.0"
	const installer = "expected-installer-payload"
	assetName := installerAssetName(version)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(installer)))

	var apiCalls atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		http.Error(w, "API rate limit exceeded", http.StatusForbidden)
	}))
	defer apiServer.Close()

	var headSeen atomic.Bool
	webServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != userAgent {
			t.Errorf("User-Agent = %q, want %q", got, userAgent)
		}
		switch r.URL.Path {
		case "/" + repository + "/releases/latest":
			if r.Method != http.MethodHead {
				t.Errorf("expected HEAD for /releases/latest, got %s", r.Method)
			}
			headSeen.Store(true)
			w.Header().Set("Location", "/"+repository+"/releases/tag/v"+version)
			w.WriteHeader(http.StatusFound)
		case "/" + repository + "/releases/download/v" + version + "/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  %s\n", strings.ToUpper(digest), assetName)
		case "/" + repository + "/releases/download/v" + version + "/" + assetName:
			if r.Method == http.MethodHead {
				w.Header().Set("Content-Length", fmt.Sprintf("%d", len(installer)))
				w.WriteHeader(http.StatusOK)
				return
			}
			fmt.Fprint(w, installer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer webServer.Close()

	src := newTestSource(webServer, apiServer)
	ctx := t.Context()

	// Already up-to-date -> nil, nil and zero API calls.
	rel, err := src.check(ctx, "0.4.0")
	if err != nil || rel != nil {
		t.Fatalf("same version: got (%v, %v), want (nil, nil)", rel, err)
	}
	rel, err = src.check(ctx, "0.5.0")
	if err != nil || rel != nil {
		t.Fatalf("newer installed version: got (%v, %v), want (nil, nil)", rel, err)
	}

	// Older installed version -> resolves via redirect + SHA256SUMS.txt, zero API calls even though API returns 403.
	rel, err = src.check(ctx, "0.3.9")
	if err != nil {
		t.Fatalf("check failed: %v", err)
	}
	if rel == nil {
		t.Fatal("expected release, got nil")
	}
	if !headSeen.Load() {
		t.Fatal("expected HEAD request on /releases/latest")
	}
	if apiCalls.Load() != 0 {
		t.Fatalf("expected 0 api.github.com calls on primary path, got %d", apiCalls.Load())
	}
	if rel.Version != version {
		t.Fatalf("Version = %q, want %q", rel.Version, version)
	}
	if rel.AssetName() != assetName {
		t.Fatalf("AssetName = %q, want %q", rel.AssetName(), assetName)
	}
	if rel.SHA256() != digest {
		t.Fatalf("SHA256 = %q, want %q", rel.SHA256(), digest)
	}
	wantPage := "https://github.com/" + repository + "/releases/tag/v" + version
	if rel.ReleasePageURL() != wantPage {
		t.Fatalf("ReleasePageURL = %q, want %q", rel.ReleasePageURL(), wantPage)
	}
	if rel.asset.Size != int64(len(installer)) {
		t.Fatalf("Size = %d, want %d", rel.asset.Size, len(installer))
	}

	// Download and verify.
	dir := t.TempDir()
	path, err := rel.download(ctx, webServer.Client(), dir)
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}
	if err := rel.Verify(path); err != nil {
		t.Fatalf("verify failed: %v", err)
	}
}

func TestCheckHeadFallbackToGetOn405(t *testing.T) {
	const version = "0.4.1"
	const installer = "installer-bytes"
	assetName := installerAssetName(version)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(installer)))

	var sawHead, sawGet bool
	var webServer *httptest.Server
	webServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + repository + "/releases/latest":
			if r.Method == http.MethodHead {
				sawHead = true
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if r.Method == http.MethodGet {
				sawGet = true
				w.Header().Set("Location", webServer.URL+"/"+repository+"/releases/tag/v"+version)
				w.WriteHeader(http.StatusFound)
				return
			}
		case "/" + repository + "/releases/download/v" + version + "/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s *%s\n", digest, assetName)
		case "/" + repository + "/releases/download/v" + version + "/" + assetName:
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			fmt.Fprint(w, installer)
		default:
			http.NotFound(w, r)
		}
	}))
	defer webServer.Close()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected API call: %s", r.URL.Path)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer apiServer.Close()

	src := newTestSource(webServer, apiServer)
	rel, err := src.check(t.Context(), "0.4.0")
	if err != nil {
		t.Fatalf("check failed: %v", err)
	}
	if !sawHead || !sawGet {
		t.Fatalf("expected HEAD then GET fallback, sawHead=%v sawGet=%v", sawHead, sawGet)
	}
	if rel == nil || rel.Version != version {
		t.Fatalf("got release %v, want %s", rel, version)
	}
	if rel.asset.Size != 0 {
		t.Fatalf("expected Size=0 when HEAD returns 405, got %d", rel.asset.Size)
	}
}

func TestParseSHA256Sums(t *testing.T) {
	const name = "dezirobroso-0.4.0-windows-x64-setup.exe"
	const upperHex = "0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF"
	lowerHex := strings.ToLower(upperHex)

	tests := []struct {
		name    string
		content string
		want    string
		wantErr bool
	}{
		{
			name:    "two spaces",
			content: upperHex + "  " + name + "\n",
			want:    lowerHex,
		},
		{
			name:    "binary asterisk",
			content: lowerHex + " *" + name + "\r\n",
			want:    lowerHex,
		},
		{
			name:    "single space with other files and comments",
			content: "\xef\xbb\xbf# checksums\n" + strings.Repeat("a", 64) + "  other.zip\n" + lowerHex + " " + name + "\n",
			want:    lowerHex,
		},
		{
			name:    "missing entry",
			content: lowerHex + "  dezirobroso-0.3.0-windows-x64-setup.exe\n",
			wantErr: true,
		},
		{
			name:    "short hash",
			content: "deadbeef  " + name + "\n",
			wantErr: true,
		},
		{
			name:    "invalid hex",
			content: strings.Repeat("z", 64) + "  " + name + "\n",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSHA256Sums([]byte(tc.content), name)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveSpecsAndRejectUntrusted(t *testing.T) {
	const latestVer = "0.5.0"
	const targetVer = "0.4.0"
	latestHash := fmt.Sprintf("%x", sha256.Sum256([]byte("latest-installer")))
	targetHash := fmt.Sprintf("%x", sha256.Sum256([]byte("target-installer")))

	webServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + repository + "/releases/latest":
			w.Header().Set("Location", "/"+repository+"/releases/tag/v"+latestVer)
			w.WriteHeader(http.StatusFound)
		case "/" + repository + "/releases/download/v" + latestVer + "/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  %s\n", latestHash, installerAssetName(latestVer))
		case "/" + repository + "/releases/download/v" + targetVer + "/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  %s\n", targetHash, installerAssetName(targetVer))
		default:
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer webServer.Close()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected API call: %s", r.URL.Path)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer apiServer.Close()

	src := newTestSource(webServer, apiServer)
	ctx := t.Context()

	validCases := []struct {
		spec    string
		wantVer string
		wantSHA string
	}{
		{"", latestVer, latestHash},
		{"latest", latestVer, latestHash},
		{"LATEST", latestVer, latestHash},
		{LatestReleasePageURL, latestVer, latestHash},
		{LatestReleasePageURL + "/", latestVer, latestHash},
		{"0.4.0", targetVer, targetHash},
		{"v0.4.0", targetVer, targetHash},
		{"https://github.com/" + repository + "/releases/tag/v0.4.0", targetVer, targetHash},
		{"https://github.com/" + repository + "/releases/download/v0.4.0/" + installerAssetName(targetVer), targetVer, targetHash},
	}

	for _, tc := range validCases {
		t.Run("valid/"+tc.spec, func(t *testing.T) {
			rel, err := src.resolve(ctx, tc.spec)
			if err != nil {
				t.Fatalf("resolve(%q) error: %v", tc.spec, err)
			}
			if rel.Version != tc.wantVer || rel.SHA256() != tc.wantSHA {
				t.Fatalf("resolve(%q) = (%q, %q), want (%q, %q)", tc.spec, rel.Version, rel.SHA256(), tc.wantVer, tc.wantSHA)
			}
		})
	}

	invalidSpecs := []string{
		"http://github.com/" + repository + "/releases/tag/v0.4.0",
		"https://evil.com/" + repository + "/releases/tag/v0.4.0",
		"https://github.com.evil.com/" + repository + "/releases/tag/v0.4.0",
		"https://github.com/other/dezirobroso/releases/tag/v0.4.0",
		"https://github.com/qiyuanhuakai/other/releases/tag/v0.4.0",
		"https://github.com/" + repository + "/releases/download/v0.4.0/evil.exe",
		"https://github.com/" + repository + "/releases/download/v0.4.0/" + installerAssetName("0.3.0"),
		"https://user@github.com/" + repository + "/releases/tag/v0.4.0",
		"https://github.com/" + repository + "/releases/tag/v0.4.0?foo=bar",
		"https://github.com/" + repository + "/releases/tag/0.4.0",
		"https://github.com/" + repository + "/releases/tag/v0.4.0/extra",
		"not-a-version",
	}

	for _, spec := range invalidSpecs {
		t.Run("reject/"+spec, func(t *testing.T) {
			if rel, err := src.resolve(ctx, spec); err == nil {
				t.Fatalf("resolve(%q) unexpectedly succeeded: %+v", spec, rel)
			}
		})
	}
}

func TestDownloadAndVerifyWithZeroAndExplicitSize(t *testing.T) {
	const installer = "expected binary payload"
	const assetName = "dezirobroso-0.4.2-windows-x64-setup.exe"
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(installer)))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			fmt.Fprint(w, installer)
		case "/empty":
			w.WriteHeader(http.StatusOK)
		case "/corrupt":
			fmt.Fprint(w, "corrupted binary payload")
		case "/extra":
			fmt.Fprint(w, installer+"EXTRA")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ctx := t.Context()

	t.Run("size zero still verifies sha256 and non-empty", func(t *testing.T) {
		rel := &Release{
			Version: "0.4.2",
			asset: releaseAsset{
				Name:   assetName,
				URL:    server.URL + "/ok",
				Size:   0,
				Digest: digest,
			},
		}
		dir := t.TempDir()
		path, err := rel.download(ctx, server.Client(), dir)
		if err != nil {
			t.Fatalf("download with size=0 failed: %v", err)
		}
		if err := rel.Verify(path); err != nil {
			t.Fatalf("verify with size=0 failed: %v", err)
		}

		// Tampered file fails Verify.
		if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := rel.Verify(path); err == nil {
			t.Fatal("accepted tampered file with size=0")
		}

		// Empty file fails Verify even if digest were empty-file SHA-256.
		emptyRel := &Release{
			Version: "0.4.2",
			asset: releaseAsset{
				Name:   assetName,
				URL:    server.URL + "/empty",
				Size:   0,
				Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(nil)),
			},
		}
		if err := emptyRel.verify(bytes.NewReader(nil)); err == nil {
			t.Fatal("accepted empty installer with size=0")
		}
	})

	t.Run("explicit size verifies exact length and sha256", func(t *testing.T) {
		rel := &Release{
			Version: "0.4.2",
			asset: releaseAsset{
				Name:   assetName,
				URL:    server.URL + "/ok",
				Size:   int64(len(installer)),
				Digest: digest,
			},
		}
		dir := t.TempDir()
		path, err := rel.download(ctx, server.Client(), dir)
		if err != nil {
			t.Fatalf("download failed: %v", err)
		}
		if err := rel.Verify(path); err != nil {
			t.Fatalf("verify failed: %v", err)
		}

		// Corrupt download fails and does not stage file.
		rel.asset.URL = server.URL + "/corrupt"
		other := t.TempDir()
		if _, err := rel.download(ctx, server.Client(), other); err == nil {
			t.Fatal("accepted corrupted download")
		}
		if _, err := os.Stat(filepath.Join(other, assetName)); !os.IsNotExist(err) {
			t.Fatalf("failed download should not be staged: %v", err)
		}

		// Extra bytes fail exact size check.
		rel.asset.URL = server.URL + "/extra"
		if _, err := rel.download(ctx, server.Client(), t.TempDir()); err == nil {
			t.Fatal("accepted oversized download")
		}
	})
}

func TestFallbackToAPIOnlyWhenChecksums404(t *testing.T) {
	const version = "0.2.10"
	const installer = "legacy-installer-bytes"
	assetName := installerAssetName(version)
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(installer)))

	t.Setenv("GITHUB_TOKEN", "test-secret-token")

	var webServer *httptest.Server
	webServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + repository + "/releases/latest":
			w.Header().Set("Location", "/"+repository+"/releases/tag/v"+version)
			w.WriteHeader(http.StatusFound)
		case "/" + repository + "/releases/download/v" + version + "/SHA256SUMS.txt":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer webServer.Close()

	var apiCalled bool
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalled = true
		wantPath := "/repos/" + repository + "/releases/tags/v" + version
		if r.URL.Path != wantPath {
			t.Errorf("API path = %q, want %q", r.URL.Path, wantPath)
		}
		if got := r.Header.Get("User-Agent"); got != userAgent {
			t.Errorf("API User-Agent = %q, want %q", got, userAgent)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-secret-token" {
			t.Errorf("API Authorization = %q, want Bearer token", got)
		}
		asset := releaseAsset{
			Name:   assetName,
			URL:    "https://github.com/" + repository + "/releases/download/v" + version + "/" + assetName,
			Size:   int64(len(installer)),
			Digest: digest,
			State:  "uploaded",
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v" + version,
			"assets":   []releaseAsset{asset},
		})
	}))
	defer apiServer.Close()

	src := newTestSource(webServer, apiServer)
	rel, err := src.check(t.Context(), "0.2.9")
	if err != nil {
		t.Fatalf("fallback check failed: %v", err)
	}
	if !apiCalled {
		t.Fatal("expected legacy API fallback when SHA256SUMS.txt returned 404")
	}
	if rel == nil || rel.Version != version {
		t.Fatalf("got release %v, want %s", rel, version)
	}
	if rel.SHA256() != strings.TrimPrefix(digest, "sha256:") {
		t.Fatalf("SHA256 = %q, want %q", rel.SHA256(), strings.TrimPrefix(digest, "sha256:"))
	}
	if rel.asset.Size != int64(len(installer)) {
		t.Fatalf("Size = %d, want %d", rel.asset.Size, len(installer))
	}
}

func TestCheckGitHubRedirectPolicy(t *testing.T) {
	allowed := []string{
		"https://github.com/qiyuanhuakai/dezirobroso/releases/download/v0.4.0/SHA256SUMS.txt",
		"https://release-assets.githubusercontent.com/github-production-release-asset/123",
		"https://objects.githubusercontent.com/github-production-release-asset-2e65be/456",
		"https://objects-origin.githubusercontent.com/github-production-release-asset-2e65be/789",
	}
	for _, raw := range allowed {
		u, _ := url.Parse(raw)
		if err := checkGitHubRedirect(&http.Request{URL: u}, []*http.Request{{}}); err != nil {
			t.Errorf("checkGitHubRedirect(%q) rejected trusted URL: %v", raw, err)
		}
	}

	rejected := []string{
		"http://github.com/qiyuanhuakai/dezirobroso/releases/latest",
		"https://evil.example.com/file.exe",
		"https://github.com.evil.com/file.exe",
		"https://user@github.com/file.exe",
	}
	for _, raw := range rejected {
		u, _ := url.Parse(raw)
		if err := checkGitHubRedirect(&http.Request{URL: u}, []*http.Request{{}}); err == nil {
			t.Errorf("checkGitHubRedirect(%q) accepted untrusted URL", raw)
		}
	}

	// Too many redirects rejected.
	u, _ := url.Parse(allowed[0])
	if err := checkGitHubRedirect(&http.Request{URL: u}, make([]*http.Request, 5)); err == nil {
		t.Error("expected error when redirect chain reaches limit")
	}
}
