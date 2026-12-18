package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"dezirobroso/internal/update"
)

func TestRunUpdateCheckAndDownload(t *testing.T) {
	t.Run("check only with available update", func(t *testing.T) {
		var buf bytes.Buffer
		var checkedVersion string
		downloaded := false

		deps := updateDeps{
			goos:            "windows",
			pid:             4242,
			stdout:          &buf,
			versionOverride: "0.3.0",
			check: func(_ context.Context, current string) (*update.Release, error) {
				checkedVersion = current
				return &update.Release{Version: "0.4.0"}, nil
			},
			download: func(_ context.Context, _ *update.Release, _ string) (string, error) {
				downloaded = true
				return "", nil
			},
		}

		if err := runUpdateWithDeps([]string{"-check"}, deps); err != nil {
			t.Fatalf("runUpdate -check failed: %v", err)
		}
		if checkedVersion != "0.3.0" {
			t.Fatalf("checkedVersion = %q, want 0.3.0", checkedVersion)
		}
		if downloaded {
			t.Fatal("should not download when -check is set")
		}

		var got updateSummary
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatalf("invalid JSON output: %v\n%s", err, buf.String())
		}
		if got.CurrentVersion != "0.3.0" || got.LatestVersion != "0.4.0" || !got.UpdateAvailable {
			t.Fatalf("unexpected summary: %+v", got)
		}
		if got.ReleaseURL != "https://github.com/qiyuanhuakai/dezirobroso/releases/tag/v0.4.0" {
			t.Fatalf("ReleaseURL = %q", got.ReleaseURL)
		}
		if got.InstallerPath != "" || got.Applied {
			t.Fatalf("expected empty installer_path and applied=false, got %+v", got)
		}
	})

	t.Run("check when up to date", func(t *testing.T) {
		var buf bytes.Buffer
		deps := updateDeps{
			goos:            "windows",
			pid:             4242,
			stdout:          &buf,
			versionOverride: "0.4.0",
			check: func(_ context.Context, _ string) (*update.Release, error) {
				return nil, nil
			},
		}
		if err := runUpdateWithDeps([]string{"-check"}, deps); err != nil {
			t.Fatalf("runUpdate -check failed: %v", err)
		}
		var got updateSummary
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.UpdateAvailable || got.LatestVersion != "" || got.ReleaseURL != update.LatestReleasePageURL {
			t.Fatalf("unexpected up-to-date summary: %+v", got)
		}
	})

	t.Run("release download and apply with restart", func(t *testing.T) {
		var buf bytes.Buffer
		outDir := t.TempDir()
		installDir := t.TempDir()
		installerFile := filepath.Join(outDir, "dezirobroso-0.4.0-windows-x64-setup.exe")
		payload := []byte("setup-exe-bytes")
		if err := os.WriteFile(installerFile, payload, 0600); err != nil {
			t.Fatal(err)
		}

		var resolvedSpec string
		var verifiedPath string
		var launchedPath, launchedDir string
		var launchedArgs []string

		deps := updateDeps{
			goos:            "windows",
			pid:             9876,
			stdout:          &buf,
			versionOverride: "0.3.1",
			resolve: func(_ context.Context, spec string) (*update.Release, error) {
				resolvedSpec = spec
				return &update.Release{Version: "0.4.0"}, nil
			},
			download: func(_ context.Context, rel *update.Release, dir string) (string, error) {
				if dir != outDir {
					t.Errorf("download dir = %q, want %q", dir, outDir)
				}
				return installerFile, nil
			},
			verify: func(_ *update.Release, path string) error {
				verifiedPath = path
				return nil
			},
			launchInstaller: func(path, workDir string, args []string) error {
				launchedPath = path
				launchedDir = workDir
				launchedArgs = append([]string(nil), args...)
				return nil
			},
		}

		args := []string{"-release", "v0.4.0", "-dir", installDir, "-out", outDir, "-apply", "-restart"}
		if err := runUpdateWithDeps(args, deps); err != nil {
			t.Fatalf("runUpdate -apply failed: %v", err)
		}
		if resolvedSpec != "v0.4.0" {
			t.Fatalf("resolvedSpec = %q, want v0.4.0", resolvedSpec)
		}
		if verifiedPath != installerFile {
			t.Fatalf("verifiedPath = %q, want %q", verifiedPath, installerFile)
		}
		if launchedPath != installerFile || launchedDir != outDir {
			t.Fatalf("launched (%q, %q), want (%q, %q)", launchedPath, launchedDir, installerFile, outDir)
		}
		wantArgs := []string{
			"/SILENT",
			"/NORESTART",
			"/CLOSEAPPLICATIONS",
			"/NORESTARTAPPLICATIONS",
			"/DIR=" + installDir,
			"/LANG=chinesesimplified",
			"/DEZIROWAITPID=9876",
			"/LOG=" + filepath.Join(outDir, "install.log"),
			"/DEZIRORESTART=1",
		}
		if !reflect.DeepEqual(launchedArgs, wantArgs) {
			t.Fatalf("installer args =\n%v\nwant:\n%v", launchedArgs, wantArgs)
		}

		var got updateSummary
		if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if !got.Applied || got.InstallerPath != installerFile || !got.UpdateAvailable {
			t.Fatalf("unexpected apply summary: %+v", got)
		}
	})

	t.Run("apply without restart omits DEZIRORESTART", func(t *testing.T) {
		var buf bytes.Buffer
		outDir := t.TempDir()
		installDir := t.TempDir()
		installerFile := filepath.Join(outDir, "setup.exe")
		var launchedArgs []string

		deps := updateDeps{
			goos:            "windows",
			pid:             1234,
			stdout:          &buf,
			versionOverride: "0.3.0",
			check: func(_ context.Context, _ string) (*update.Release, error) {
				return &update.Release{Version: "0.4.0"}, nil
			},
			download: func(_ context.Context, _ *update.Release, _ string) (string, error) {
				return installerFile, nil
			},
			verify: func(_ *update.Release, _ string) error { return nil },
			launchInstaller: func(_, _ string, args []string) error {
				launchedArgs = args
				return nil
			},
		}

		if err := runUpdateWithDeps([]string{"-dir", installDir, "-out", outDir, "-apply"}, deps); err != nil {
			t.Fatalf("runUpdate -apply failed: %v", err)
		}
		for _, a := range launchedArgs {
			if strings.HasPrefix(a, "/DEZIRORESTART=") {
				t.Fatalf("unexpected /DEZIRORESTART flag when -restart is false: %v", launchedArgs)
			}
		}
	})

	t.Run("detects install-version.txt next to exe when development", func(t *testing.T) {
		var buf bytes.Buffer
		exeDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(exeDir, "install-version.txt"), []byte("0.3.5\n"), 0600); err != nil {
			t.Fatal(err)
		}
		var checkedVersion string
		deps := updateDeps{
			goos:            "windows",
			stdout:          &buf,
			versionOverride: "development",
			executablePath:  func() (string, error) { return filepath.Join(exeDir, "dezirobroso.exe"), nil },
			check: func(_ context.Context, current string) (*update.Release, error) {
				checkedVersion = current
				return nil, nil
			},
		}
		if err := runUpdateWithDeps([]string{"-check"}, deps); err != nil {
			t.Fatal(err)
		}
		if checkedVersion != "0.3.5" {
			t.Fatalf("checkedVersion = %q, want 0.3.5", checkedVersion)
		}
	})

	t.Run("rejects invalid flag combinations and non-windows apply", func(t *testing.T) {
		deps := updateDeps{goos: "windows", stdout: &bytes.Buffer{}}
		if err := runUpdateWithDeps([]string{"-check", "-apply"}, deps); err == nil {
			t.Fatal("expected error for -check with -apply")
		}
		if err := runUpdateWithDeps([]string{"extra-arg"}, deps); err == nil {
			t.Fatal("expected error for unexpected positional arg")
		}
		linuxDeps := updateDeps{goos: "linux", stdout: &bytes.Buffer{}}
		if err := runUpdateWithDeps([]string{"-apply"}, linuxDeps); err == nil {
			t.Fatal("expected error for -apply on non-Windows")
		}
	})

	t.Run("apply aborts if re-verify fails", func(t *testing.T) {
		launched := false
		deps := updateDeps{
			goos:            "windows",
			stdout:          &bytes.Buffer{},
			versionOverride: "0.3.0",
			check: func(_ context.Context, _ string) (*update.Release, error) {
				return &update.Release{Version: "0.4.0"}, nil
			},
			download: func(_ context.Context, _ *update.Release, dir string) (string, error) {
				return filepath.Join(dir, "setup.exe"), nil
			},
			verify: func(_ *update.Release, _ string) error {
				return errors.New("sha256 mismatch")
			},
			launchInstaller: func(_, _ string, _ []string) error {
				launched = true
				return nil
			},
		}
		if err := runUpdateWithDeps([]string{"-out", t.TempDir(), "-apply"}, deps); err == nil {
			t.Fatal("expected error when verify fails")
		}
		if launched {
			t.Fatal("installer must not be launched when verification fails")
		}
	})
}
