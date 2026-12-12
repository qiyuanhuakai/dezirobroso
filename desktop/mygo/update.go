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
	release                *update.Release
	installer              string
	cancel                 context.CancelFunc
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

func (s *studio) checkUpdate() {
	u := s.updater
	if u == nil || u.busy || s.window == nil {
		return
	}
	u.busy, u.status = true, "正在检查更新…"
	u.release, u.installer = nil, ""
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	u.cancel = cancel
	window := s.window
	go func() {
		defer cancel()
		release, err := update.Check(ctx, appVersion)
		window.Update(func() {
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
	if u.busy || u.release == nil {
		return
	}
	u.busy, u.status = true, "正在下载并校验 v"+u.release.Version+"…"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	u.cancel = cancel
	release, window := u.release, s.window
	go func() {
		defer cancel()
		path, err := release.Download(ctx, u.cache)
		window.Update(func() {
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
		caption("安装版支持在线更新")
		return
	}
	caption(u.status).Style(style.Wrap(true))
	auto := u.automatic
	s.toggle("automatic-update", &auto, "自动下载安装", func() { s.setAutoUpdate(auto); s.refreshUpdate() }).Style(style.Width(style.Fill))

	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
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
				} else {
					s.window.Close()
				}
			})
		}
	})
}
