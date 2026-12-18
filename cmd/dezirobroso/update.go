package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dezirobroso/internal/update"
)

// Set by the Windows installer build via -ldflags "-X main.appVersion=...".
var appVersion = "development"

type updateSummary struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	ReleaseURL      string `json:"release_url"`
	DownloadURL     string `json:"download_url"`
	SHA256          string `json:"sha256"`
	InstallerPath   string `json:"installer_path"`
	Applied         bool   `json:"applied"`
}

type updateDeps struct {
	goos              string
	pid               int
	stdout            io.Writer
	check             func(ctx context.Context, current string) (*update.Release, error)
	resolve           func(ctx context.Context, spec string) (*update.Release, error)
	download          func(ctx context.Context, rel *update.Release, dir string) (string, error)
	verify            func(rel *update.Release, path string) error
	launchInstaller   func(installerPath, workDir string, args []string) error
	executablePath    func() (string, error)
	defaultCacheDir   func() (string, error)
	localAppData      func() string
	versionOverride   string
}

func defaultUpdateDeps() updateDeps {
	return updateDeps{
		goos:   runtime.GOOS,
		pid:    os.Getpid(),
		stdout: os.Stdout,
		check:  update.Check,
		resolve: update.Resolve,
		download: func(ctx context.Context, rel *update.Release, dir string) (string, error) {
			return rel.Download(ctx, dir)
		},
		verify: func(rel *update.Release, path string) error {
			return rel.Verify(path)
		},
		launchInstaller: func(installerPath, workDir string, args []string) error {
			cmd := exec.Command(installerPath, args...)
			cmd.Dir = workDir
			if err := cmd.Start(); err != nil {
				return err
			}
			_ = cmd.Process.Release()
			return nil
		},
		executablePath:  os.Executable,
		defaultCacheDir: os.UserCacheDir,
		localAppData:    func() string { return os.Getenv("LOCALAPPDATA") },
		versionOverride: appVersion,
	}
}

func runUpdate(args []string) error {
	return runUpdateWithDeps(args, defaultUpdateDeps())
}

func runUpdateWithDeps(args []string, deps updateDeps) error {
	flags := flag.NewFlagSet("update", flag.ContinueOnError)
	checkOnly := flags.Bool("check", false, "check or resolve release metadata without downloading")
	releaseSpec := flags.String("release", "", "specific release to resolve (latest, vX.Y.Z, or official GitHub Releases URL)")
	installDir := flags.String("dir", "", "target installation directory when applying an update")
	outDir := flags.String("out", "", "directory to store the downloaded installer")
	apply := flags.Bool("apply", false, "verify and launch the Windows installer silently")
	restart := flags.Bool("restart", false, "relaunch Dezirobroso Workbench after applying the update")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: update [-check] [-release LATEST|vX.Y.Z|URL] [-dir INSTALL_DIR] [-out DIR] [-apply] [-restart]")
	}
	if *checkOnly && *apply {
		return errors.New("update: -check and -apply cannot be used together")
	}
	if *apply && deps.goos != "windows" {
		return errors.New("update: -apply is only supported on Windows")
	}

	spec := strings.TrimSpace(*releaseSpec)
	current := deps.detectCurrentVersion(strings.TrimSpace(*installDir), spec != "")

	checkCtx, cancelCheck := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelCheck()

	var (
		rel *update.Release
		err error
	)
	if spec != "" {
		rel, err = deps.resolve(checkCtx, spec)
	} else {
		rel, err = deps.check(checkCtx, current)
	}
	if err != nil {
		return err
	}

	summary := updateSummary{
		CurrentVersion: current,
		ReleaseURL:     update.LatestReleasePageURL,
	}
	if rel != nil {
		summary.LatestVersion = rel.Version
		summary.ReleaseURL = rel.ReleasePageURL()
		summary.DownloadURL = rel.DownloadURL()
		summary.SHA256 = rel.SHA256()
		if spec == "" {
			summary.UpdateAvailable = true
		} else {
			summary.UpdateAvailable = compareVersions(rel.Version, current) > 0
		}
	}

	if rel != nil && !*checkOnly {
		targetOut, err := deps.resolveOutDir(strings.TrimSpace(*outDir))
		if err != nil {
			return err
		}
		dlCtx, cancelDownload := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancelDownload()
		installerPath, err := deps.download(dlCtx, rel, targetOut)
		if err != nil {
			return err
		}
		summary.InstallerPath = installerPath

		if *apply {
			if err := deps.verify(rel, installerPath); err != nil {
				return err
			}
			targetInstallDir, err := deps.resolveInstallDir(strings.TrimSpace(*installDir))
			if err != nil {
				return err
			}
			installerArgs := buildInstallerArgs(targetInstallDir, targetOut, deps.pid, *restart)
			if err := deps.launchInstaller(installerPath, targetOut, installerArgs); err != nil {
				return err
			}
			summary.Applied = true
		}
	}

	enc := json.NewEncoder(deps.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(summary)
}

func (d updateDeps) detectCurrentVersion(installDir string, hasReleaseSpec bool) string {
	v := strings.TrimSpace(d.versionOverride)
	if v != "" && v != "development" {
		return strings.TrimPrefix(v, "v")
	}
	candidates := make([]string, 0, 2)
	if installDir != "" {
		candidates = append(candidates, installDir)
	}
	if d.executablePath != nil {
		if exe, err := d.executablePath(); err == nil && exe != "" {
			candidates = append(candidates, filepath.Dir(exe))
		}
	}
	for _, dir := range candidates {
		data, err := os.ReadFile(filepath.Join(dir, "install-version.txt"))
		if err != nil {
			continue
		}
		if ver := strings.TrimSpace(string(data)); ver != "" {
			return strings.TrimPrefix(ver, "v")
		}
	}
	if hasReleaseSpec {
		return "0.0.0"
	}
	return "0.0.0"
}

func (d updateDeps) resolveOutDir(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	if d.localAppData != nil {
		if local := strings.TrimSpace(d.localAppData()); local != "" && d.goos == "windows" {
			return filepath.Join(local, "Dezirobroso", "updates"), nil
		}
	}
	if d.defaultCacheDir != nil {
		cache, err := d.defaultCacheDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(cache, "Dezirobroso", "updates"), nil
	}
	return "", errors.New("无法确定更新下载目录，请通过 -out 指定")
}

func (d updateDeps) resolveInstallDir(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	if d.executablePath != nil {
		if exe, err := d.executablePath(); err == nil && exe != "" {
			dir := filepath.Dir(exe)
			if _, err := os.Stat(filepath.Join(dir, "install-version.txt")); err == nil {
				return dir, nil
			}
			if _, err := os.Stat(filepath.Join(dir, "dezirobroso-workbench.exe")); err == nil {
				return dir, nil
			}
		}
	}
	if d.localAppData != nil {
		if local := strings.TrimSpace(d.localAppData()); local != "" {
			return filepath.Join(local, "Programs", "Dezirobroso"), nil
		}
	}
	if d.defaultCacheDir != nil {
		if cache, err := d.defaultCacheDir(); err == nil && cache != "" {
			return filepath.Join(cache, "Programs", "Dezirobroso"), nil
		}
	}
	return "", errors.New("无法确定安装目录，请通过 -dir 指定")
}

func buildInstallerArgs(installDir, outDir string, pid int, restart bool) []string {
	args := []string{
		"/SILENT",
		"/NORESTART",
		"/CLOSEAPPLICATIONS",
		"/NORESTARTAPPLICATIONS",
		"/DIR=" + installDir,
		"/LANG=chinesesimplified",
		"/DEZIROWAITPID=" + strconv.Itoa(pid),
		"/LOG=" + filepath.Join(outDir, "install.log"),
	}
	if restart {
		args = append(args, "/DEZIRORESTART=1")
	}
	return args
}

func compareVersions(a, b string) int {
	pa, okA := parseSemverParts(a)
	pb, okB := parseSemverParts(b)
	if !okA || !okB {
		if a == b {
			return 0
		}
		return 1
	}
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func parseSemverParts(version string) ([3]uint32, bool) {
	var out [3]uint32
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(version), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return out, false
		}
		out[i] = uint32(n)
	}
	return out, true
}
