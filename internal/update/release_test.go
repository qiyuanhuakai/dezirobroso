package update

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseAndInstallerIntegrity(t *testing.T) {
	const installer = "expected binary"
	const assetName = "dezirobroso-0.2.10-windows-x64-setup.exe"
	asset := releaseAsset{
		Name: assetName, Size: int64(len(installer)), State: "uploaded",
		Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(installer))),
		URL:    "https://github.com/" + repository + "/releases/download/v0.2.10/" + assetName,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/installer" {
			fmt.Fprint(w, installer)
			return
		}
		if r.URL.Path == "/corrupt" {
			fmt.Fprint(w, "changed binary!")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.2.10", "assets": []releaseAsset{asset}})
	}))
	defer server.Close()
	ctx := t.Context()
	if release, err := check(ctx, server.Client(), server.URL, "0.3.0"); err != nil || release != nil {
		t.Fatalf("newer installed version: %v, %v", release, err)
	}
	release, err := check(ctx, server.Client(), server.URL, "0.2.9")
	if err != nil || release == nil || release.Version != "0.2.10" {
		t.Fatalf("available release: %v, %v", release, err)
	}
	release.asset.URL = server.URL + "/installer"
	dir := t.TempDir()
	path, err := release.download(ctx, server.Client(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := release.Verify(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed binary!"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := release.Verify(path); err == nil {
		t.Fatal("accepted installer modified after download")
	}
	release.asset.URL = server.URL + "/corrupt"
	other := t.TempDir()
	if _, err := release.download(ctx, server.Client(), other); err == nil {
		t.Fatal("accepted a corrupted download")
	}
	if _, err := os.Stat(filepath.Join(other, assetName)); !os.IsNotExist(err) {
		t.Fatalf("failed download was staged: %v", err)
	}
}
