package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dezirobroso/internal/update"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Set by the Windows installer build.
var appVersion = "development"

type studioUpdate struct {
	dir, cache, preference string
	automatic, busy        bool
	status                 string
	releaseSpec            string
	release                *update.Release
	installer              string
	cancel                 context.CancelFunc

	// Injectable hooks for fast, offline unit tests.
	checkFn    func(ctx context.Context, current string) (*update.Release, error)
	resolveFn  func(ctx context.Context, spec string) (*update.Release, error)
	downloadFn func(ctx context.Context, rel *update.Release, dir string) (string, error)
	openURLFn  func(url string) error
	dispatchFn func(func())
}

func loadUpdate(configDir string) *studioUpdate {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" || configDir == "" || appVersion == "development" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	dir := filepath.Dir(exe)
	version, err := os.ReadFile(filepath.Join(dir, "install-version.txt"))
	if err != nil || strings.TrimSpace(string(version)) != appVersion {
		return nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil
	}
	preference := filepath.Join(configDir, "auto-update")
	_, err = os.Stat(preference)
	return &studioUpdate{
		dir: dir, cache: filepath.Join(cache, "Dezirobroso", "updates"),
		preference: preference, automatic: err == nil,
		status: "尚未检查更新",
	}
}

func (s *studio) setAutoUpdate(enabled bool) {
	u := s.updater
	var err error
	if enabled {
		err = os.MkdirAll(filepath.Dir(u.preference), 0700)
		if err == nil {
			err = os.WriteFile(u.preference, nil, 0600)
		}
	} else {
		err = os.Remove(u.preference)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	}
	if err != nil {
		u.status = "无法保存更新设置：" + err.Error()
		return
	}
	u.automatic = enabled
	if enabled && !u.busy {
		if u.release != nil && u.installer == "" {
			s.downloadUpdate()
		} else if u.installer == "" {
			s.checkUpdate()
		}
	}
}

func (s *studio) canDispatchUpdate() bool {
	return s.window != nil || (s.updater != nil && s.updater.dispatchFn != nil)
}

func (s *studio) dispatchUpdate(fn func()) {
	if s.updater != nil && s.updater.dispatchFn != nil {
		s.updater.dispatchFn(fn)
		return
	}
	if s.window != nil {
		s.window.Update(fn)
	}
}

func (s *studio) checkUpdate() {
	u := s.updater
	if u == nil || u.busy || !s.canDispatchUpdate() {
		return
	}
	u.busy, u.status = true, "正在检查更新…"
	u.release, u.installer = nil, ""
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	u.cancel = cancel
	check := u.checkFn
	if check == nil {
		check = update.Check
	}
	go func() {
		defer cancel()
		release, err := check(ctx, appVersion)
		s.dispatchUpdate(func() {
			defer s.refreshUpdate()
			if s.shut {
				return
			}
			u.busy, u.cancel = false, nil
			switch {
			case err != nil:
				u.status = "检查更新失败：" + err.Error()
			case release == nil:
				u.status = "当前已是最新版本"
			default:
				u.release, u.status = release, "发现新版本 v"+release.Version
				if u.automatic {
					s.downloadUpdate()
				}
			}
		})
	}()
}

func (s *studio) downloadUpdate() {
	u := s.updater
	if u == nil || u.busy || u.release == nil || !s.canDispatchUpdate() {
		return
	}
	u.busy, u.status = true, "正在下载并校验 v"+u.release.Version+"…"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	u.cancel = cancel
	release := u.release
	download := u.downloadFn
	if download == nil {
		download = func(ctx context.Context, rel *update.Release, dir string) (string, error) {
			return rel.Download(ctx, dir)
		}
	}
	go func() {
		defer cancel()
		path, err := download(ctx, release, u.cache)
		s.dispatchUpdate(func() {
			defer s.refreshUpdate()
			if s.shut {
				return
			}
			u.busy, u.cancel = false, nil
			if err != nil {
				u.status = "下载失败：" + err.Error()
				return
			}
			u.installer, u.status = path, "v"+release.Version+" 已下载"
			if u.automatic {
				u.status += "，关闭工作台后安装"
			}
		})
	}()
}

func (s *studio) downloadFromRelease(spec string) {
	u := s.updater
	if u == nil || u.busy || !s.canDispatchUpdate() {
		return
	}
	spec = strings.TrimSpace(spec)
	u.busy, u.status = true, "正在解析 Release…"
	u.release, u.installer = nil, ""
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	u.cancel = cancel
	resolve := u.resolveFn
	if resolve == nil {
		resolve = update.Resolve
	}
	download := u.downloadFn
	if download == nil {
		download = func(ctx context.Context, rel *update.Release, dir string) (string, error) {
			return rel.Download(ctx, dir)
		}
	}
	cache := u.cache
	go func() {
		defer cancel()
		resolveCtx, resolveCancel := context.WithTimeout(ctx, 30*time.Second)
		release, err := resolve(resolveCtx, spec)
		resolveCancel()
		if err != nil {
			s.dispatchUpdate(func() {
				defer s.refreshUpdate()
				if s.shut {
					return
				}
				u.busy, u.cancel = false, nil
				u.status = "解析 Release 失败：" + err.Error()
			})
			return
		}
		if release == nil {
			s.dispatchUpdate(func() {
				defer s.refreshUpdate()
				if s.shut {
					return
				}
				u.busy, u.cancel = false, nil
				u.status = "未找到可用的 Release 安装包"
			})
			return
		}
		if ctx.Err() != nil {
			return
		}
		s.dispatchUpdate(func() {
			defer s.refreshUpdate()
			if s.shut {
				return
			}
			u.release = release
			u.status = "正在下载并校验 v" + release.Version + "…"
		})
		path, err := download(ctx, release, cache)
		s.dispatchUpdate(func() {
			defer s.refreshUpdate()
			if s.shut {
				return
			}
			u.busy, u.cancel = false, nil
			if err != nil {
				u.status = "下载失败：" + err.Error()
				return
			}
			u.release = release
			u.installer, u.status = path, "v"+release.Version+" 已下载"
			if u.automatic {
				u.status += "，关闭工作台后安装"
			}
		})
	}()
}

var openBrowser = openBrowserURL

func openBrowserURL(target string) error {
	if !strings.HasPrefix(target, "https://github.com/") {
		return fmt.Errorf("拒绝打开非 GitHub 链接：%s", target)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func (s *studio) releasePageURL() string {
	if s.updater != nil && s.updater.release != nil {
		if page := s.updater.release.ReleasePageURL(); page != "" {
			return page
		}
	}
	return update.LatestReleasePageURL
}

func (s *studio) openReleasePage() {
	target := s.releasePageURL()
	opener := openBrowser
	if s.updater != nil && s.updater.openURLFn != nil {
		opener = s.updater.openURLFn
	}
	if err := opener(target); err != nil && s.updater != nil {
		s.updater.status = "无法打开 Release 页面：" + err.Error()
		s.refreshUpdate()
	}
}

func (s *studio) safeToUpdate() bool {
	return !s.busy && !s.outputBusy && !s.opening && s.edit == nil && s.restore == nil
}

func (u *studioUpdate) startInstaller(restart bool) error {
	if err := u.release.Verify(u.installer); err != nil {
		u.installer = ""
		return err
	}
	args := []string{"/SILENT", "/NORESTART", "/CLOSEAPPLICATIONS", "/NORESTARTAPPLICATIONS",
		"/DIR=" + u.dir, "/LANG=chinesesimplified", "/DEZIROWAITPID=" + strconv.Itoa(os.Getpid()),
		"/LOG=" + filepath.Join(u.cache, "install.log")}
	if restart {
		args = append(args, "/DEZIRORESTART=1")
	}
	cmd := exec.Command(u.installer, args...)
	cmd.Dir = u.cache
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	u.installer = ""
	return nil
}

func (s *studio) updatePanel() {
	u := s.updater
	ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text("软件更新").Style(style.FontSize(14), style.FontWeight(style.Bold))
			ui.Spacer()
			if appVersion == "development" {
				caption("开发版")
			} else {
				caption("v" + appVersion)
			}
		})
		if u == nil {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				caption("安装版支持在线更新")
				ui.Spacer()
				s.button("open-release-page", "打开 Release", false).OnClick(func() {
					s.openReleasePage()
				})
			})
			return
		}
		caption(u.status).Style(style.Wrap(true))
		auto := u.automatic
		s.toggle("automatic-update", &auto, "自动下载安装", func() { s.setAutoUpdate(auto); s.refreshUpdate() }).Style(style.Width(style.Fill))

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			s.textField("release-spec", &u.releaseSpec, "Release 版本或链接").
				Placeholder("留空获取最新，或填 v0.4.0 / Release 链接").
				Style(style.Grow(1), style.MinWidth(0), style.Height(30)).
				Disabled(u.busy)
			s.button("download-from-release", "从 Release 下载", false).Disabled(u.busy).OnClick(func() {
				defer s.refreshUpdate()
				s.downloadFromRelease(u.releaseSpec)
			})
		})

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			s.button("open-release-page", "Release 页面", false).OnClick(func() {
				s.openReleasePage()
			})
			ui.Spacer()
			s.button("check-release", "检查更新", false).Disabled(u.busy).OnClick(func() {
				defer s.refreshUpdate()
				s.checkUpdate()
			})
			if u.release != nil && u.installer == "" {
				s.button("download-release", "下载安装包", false).Disabled(u.busy).OnClick(func() {
					defer s.refreshUpdate()
					s.downloadUpdate()
				})
			}
			if u.installer != "" {
				s.button("restart-install", "安装并重新打开", false).Disabled(!s.safeToUpdate()).OnClick(func() {
					defer s.refreshUpdate()
					if err := u.startInstaller(true); err != nil {
						u.status = fmt.Sprintf("启动安装器失败：%v", err)
					} else if s.window != nil {
						s.window.Close()
					}
				})
			}
		})
	})
}
