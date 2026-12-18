package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dezirobroso/internal/update"
	"github.com/egoist/mygo/ui"
)

func drainUpdateDispatch(t *testing.T, queue <-chan func(), view *ui.Tester) {
	t.Helper()
	select {
	case fn := <-queue:
		fn()
		view.Frame()
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for update UI dispatch")
	}
}

func TestDownloadFromReleaseFlow(t *testing.T) {
	s := newStudio()
	cache := t.TempDir()
	dispatch := make(chan func(), 4)
	resolveGate := make(chan struct{})
	downloadGate := make(chan struct{})
	var gotSpec, gotCache string

	u := &studioUpdate{
		cache:       cache,
		preference:  filepath.Join(t.TempDir(), "auto-update"),
		status:      "尚未检查更新",
		releaseSpec: " v0.4.0 ",
		dispatchFn:  func(fn func()) { dispatch <- fn },
		resolveFn: func(_ context.Context, spec string) (*update.Release, error) {
			gotSpec = spec
			<-resolveGate
			return &update.Release{Version: "0.4.0"}, nil
		},
		downloadFn: func(_ context.Context, rel *update.Release, dir string) (string, error) {
			gotCache = dir
			<-downloadGate
			return filepath.Join(dir, "dezirobroso-"+rel.Version+"-windows-x64-setup.exe"), nil
		},
	}
	s.updater = u

	view := ui.NewTester(s.view, 960, 560)
	if err := view.Click("设置"); err != nil {
		t.Fatal(err)
	}
	view.Frame()

	if err := view.Click("从 Release 下载"); err != nil {
		t.Fatal(err)
	}
	view.Frame()

	if !u.busy || u.status != "正在解析 Release…" {
		t.Fatalf("after click: busy=%t status=%q", u.busy, u.status)
	}
	if !view.HasText("正在解析 Release…") {
		t.Fatal("resolving status not rendered")
	}

	close(resolveGate)
	drainUpdateDispatch(t, dispatch, view)

	if gotSpec != "v0.4.0" {
		t.Fatalf("resolved spec = %q, want %q", gotSpec, "v0.4.0")
	}
	if !u.busy || u.release == nil || u.release.Version != "0.4.0" {
		t.Fatalf("after resolve: busy=%t release=%+v", u.busy, u.release)
	}
	if u.status != "正在下载并校验 v0.4.0…" || !view.HasText("正在下载并校验 v0.4.0…") {
		t.Fatalf("unexpected downloading status: %q", u.status)
	}

	close(downloadGate)
	drainUpdateDispatch(t, dispatch, view)

	wantInstaller := filepath.Join(cache, "dezirobroso-0.4.0-windows-x64-setup.exe")
	if u.busy || u.installer != wantInstaller || gotCache != cache {
		t.Fatalf("after download: busy=%t installer=%q cache=%q", u.busy, u.installer, gotCache)
	}
	if u.status != "v0.4.0 已下载" {
		t.Fatalf("final status = %q, want %q", u.status, "v0.4.0 已下载")
	}
	b, ok := view.Find("安装并重新打开")
	if !ok || b.Y < 0 || b.Y+b.H > 560 || b.X < 0 || b.X+b.W > 960 {
		t.Fatalf("install button missing or clipped: %+v", b)
	}
}

func TestDownloadFromReleaseBlankSpecAndAutomatic(t *testing.T) {
	s := newStudio()
	cache := t.TempDir()
	dispatch := make(chan func(), 4)
	var gotSpec string

	u := &studioUpdate{
		cache:       cache,
		automatic:   true,
		status:      "尚未检查更新",
		releaseSpec: "   ",
		dispatchFn:  func(fn func()) { dispatch <- fn },
		resolveFn: func(_ context.Context, spec string) (*update.Release, error) {
			gotSpec = spec
			return &update.Release{Version: "0.4.1"}, nil
		},
		downloadFn: func(_ context.Context, rel *update.Release, dir string) (string, error) {
			return filepath.Join(dir, "dezirobroso-"+rel.Version+"-windows-x64-setup.exe"), nil
		},
	}
	s.updater = u

	view := ui.NewTester(s.view, 960, 560)
	if err := view.Click("设置"); err != nil {
		t.Fatal(err)
	}
	view.Frame()

	s.downloadFromRelease(u.releaseSpec)
	drainUpdateDispatch(t, dispatch, view)
	drainUpdateDispatch(t, dispatch, view)

	if gotSpec != "" {
		t.Fatalf("blank spec resolved as %q, want empty", gotSpec)
	}
	if u.busy || u.installer == "" {
		t.Fatalf("expected downloaded installer, busy=%t installer=%q", u.busy, u.installer)
	}
	if u.status != "v0.4.1 已下载，关闭工作台后安装" {
		t.Fatalf("status = %q", u.status)
	}
}

func TestDownloadFromReleaseErrors(t *testing.T) {
	t.Run("resolve error", func(t *testing.T) {
		s := newStudio()
		dispatch := make(chan func(), 4)
		u := &studioUpdate{
			status:     "尚未检查更新",
			dispatchFn: func(fn func()) { dispatch <- fn },
			resolveFn: func(context.Context, string) (*update.Release, error) {
				return nil, errors.New("仅支持官方仓库 Release")
			},
		}
		s.updater = u

		view := ui.NewTester(s.view, 960, 560)
		if err := view.Click("设置"); err != nil {
			t.Fatal(err)
		}
		view.Frame()

		s.downloadFromRelease("https://example.com/releases/tag/v0.4.0")
		drainUpdateDispatch(t, dispatch, view)

		if u.busy || u.release != nil || u.installer != "" {
			t.Fatalf("unexpected state after resolve error: busy=%t rel=%+v inst=%q", u.busy, u.release, u.installer)
		}
		if !strings.Contains(u.status, "解析 Release 失败：") {
			t.Fatalf("unexpected status: %q", u.status)
		}
	})

	t.Run("download error keeps resolved release for retry", func(t *testing.T) {
		s := newStudio()
		dispatch := make(chan func(), 4)
		u := &studioUpdate{
			status:     "尚未检查更新",
			dispatchFn: func(fn func()) { dispatch <- fn },
			resolveFn: func(context.Context, string) (*update.Release, error) {
				return &update.Release{Version: "0.4.0"}, nil
			},
			downloadFn: func(context.Context, *update.Release, string) (string, error) {
				return "", errors.New("SHA-256 校验失败")
			},
		}
		s.updater = u

		view := ui.NewTester(s.view, 960, 560)
		if err := view.Click("设置"); err != nil {
			t.Fatal(err)
		}
		view.Frame()

		s.downloadFromRelease("v0.4.0")
		drainUpdateDispatch(t, dispatch, view)
		drainUpdateDispatch(t, dispatch, view)

		if u.busy || u.release == nil || u.installer != "" {
			t.Fatalf("unexpected state after download error: busy=%t rel=%+v inst=%q", u.busy, u.release, u.installer)
		}
		if !strings.Contains(u.status, "下载失败：") {
			t.Fatalf("unexpected status: %q", u.status)
		}
		if _, ok := view.Find("下载安装包"); !ok {
			t.Fatal("expected retry download button when release was resolved")
		}
	})
}

func TestOpenReleasePageAndDevBuildHint(t *testing.T) {
	t.Run("installed build opens latest or resolved release page", func(t *testing.T) {
		s := newStudio()
		var opened []string
		u := &studioUpdate{
			status: "当前已是最新版本",
			openURLFn: func(target string) error {
				opened = append(opened, target)
				return nil
			},
		}
		s.updater = u

		view := ui.NewTester(s.view, 960, 560)
		if err := view.Click("设置"); err != nil {
			t.Fatal(err)
		}
		view.Frame()

		if err := view.Click("Release 页面"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if len(opened) != 1 || opened[0] != update.LatestReleasePageURL {
			t.Fatalf("opened = %v, want [%s]", opened, update.LatestReleasePageURL)
		}

		u.release = &update.Release{Version: "0.4.0"}
		s.refreshUpdate()
		view.Frame()
		if err := view.Click("Release 页面"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		want := "https://github.com/qiyuanhuakai/dezirobroso/releases/tag/v0.4.0"
		if len(opened) != 2 || opened[1] != want {
			t.Fatalf("opened = %v, want second URL %s", opened, want)
		}

		u.openURLFn = func(string) error { return errors.New("browser unavailable") }
		if err := view.Click("Release 页面"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if !strings.Contains(u.status, "无法打开 Release 页面：") {
			t.Fatalf("expected error status, got %q", u.status)
		}
	})

	t.Run("dev build keeps hint and opens latest release", func(t *testing.T) {
		prev := openBrowser
		t.Cleanup(func() { openBrowser = prev })
		var opened string
		openBrowser = func(target string) error {
			opened = target
			return nil
		}

		s := newStudio()
		view := ui.NewTester(s.view, 960, 560)
		if err := view.Click("设置"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if !view.HasText("安装版支持在线更新") {
			t.Fatal("missing dev build update hint")
		}
		if err := view.Click("打开 Release"); err != nil {
			t.Fatal(err)
		}
		if opened != update.LatestReleasePageURL {
			t.Fatalf("opened = %q, want %q", opened, update.LatestReleasePageURL)
		}
	})
}

func TestUpdatePanelLayoutWithTransparencySlider(t *testing.T) {
	s := newStudio()
	s.appearance.Theme = mica
	s.updater = &studioUpdate{
		status:    "v0.4.0 已下载",
		release:   &update.Release{Version: "0.4.0"},
		installer: filepath.Join(t.TempDir(), "dezirobroso-0.4.0-windows-x64-setup.exe"),
	}
	view := ui.NewTester(s.view, 960, 560)
	if err := view.Click("设置"); err != nil {
		t.Fatal(err)
	}
	view.Frame()

	for _, label := range []string{"关闭设置", "恢复默认", "自动下载安装", "从 Release 下载", "Release 页面", "检查更新", "安装并重新打开"} {
		b, ok := view.Find(label)
		if !ok || b.Y < 0 || b.Y+b.H > 560 || b.X < 0 || b.X+b.W > 960 {
			t.Fatalf("%s missing or clipped at 960x560: %+v", label, b)
		}
	}
}
