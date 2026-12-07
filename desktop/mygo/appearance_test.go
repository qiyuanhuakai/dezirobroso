package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Exercise the visible controls and their rendering, including the overlay
// menu. The popup must remain usable at the minimum supported window size.
func TestAppearanceSwitchesAndRestores(t *testing.T) {
	s := newStudio()
	s.appearancePath = filepath.Join(t.TempDir(), "appearance.json")
	view := ui.NewTester(s.view, 960, 560)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	captures := map[string][]byte{}
	capture := func(theme, mode string) {
		t.Helper()
		want := appearanceChoice{theme, mode}
		if got := s.appearance.normalized(); got != want {
			t.Fatalf("wanted %v, got %v", want, got)
		}
		if got := readAppearance(s.appearancePath); got != want {
			t.Fatalf("saved %v, want %v", got, want)
		}
		bounds, ok := view.Find("选择工程目录")
		if !ok || bounds.W <= 0 || bounds.H <= 0 {
			t.Fatal("missing workbench button")
		}
		var b bytes.Buffer
		if err := png.Encode(&b, view.Image()); err != nil {
			t.Fatal(err)
		}
		key := theme + "-" + mode
		for other, data := range captures {
			if bytes.Equal(data, b.Bytes()) {
				t.Fatalf("%s rendered identically to %s", key, other)
			}
		}
		captures[key] = b.Bytes()
		if dir := os.Getenv("DEZIRO_APPEARANCE_SNAPSHOTS"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, key+".png"), b.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if view.HasText("深色模式") || view.HasText("主题") {
		t.Fatal("settings leaked into workspace")
	}
	click("设置")
	capture(flatWhite, "light")
	click("深色模式")
	capture(flatWhite, "dark")
	click("界面主题")
	click("液态玻璃")
	capture(liquidGlass, "dark")
	click("深色模式")
	capture(liquidGlass, "light")
	click("界面主题")
	click("平白")
	if got := readAppearance(s.appearancePath); got != (appearanceChoice{flatWhite, "light"}) {
		t.Fatalf("could not return to default: %+v", got)
	}
	click("关闭设置")
	if s.settingsOpen || view.HasText("深色模式") {
		t.Fatal("settings did not close")
	}
}

func TestSettingsUpdates(t *testing.T) {
	s := newStudio()
	u := &studioUpdate{preference: filepath.Join(t.TempDir(), "auto-update"), status: "当前已是最新版本"}
	s.updater = u
	view := ui.NewTester(s.view, 960, 560)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	if view.HasText("检查更新") || view.HasText(u.status) {
		t.Fatal("update controls outside settings")
	}
	click("设置")
	for _, label := range []string{"检查更新", "自动下载安装", "深色模式", u.status} {
		b, ok := view.Find(label)
		if !ok || b.Y < 0 || b.Y+b.H > 560 || b.X < 0 || b.X+b.W > 960 {
			t.Fatalf("%s missing or clipped: %+v", label, b)
		}
	}
	if dir := os.Getenv("DEZIRO_APPEARANCE_SNAPSHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "settings.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, view.Image()); err != nil {
			t.Fatal(err)
		}
	}
	click("自动下载安装")
	if _, err := os.Stat(u.preference); err != nil || !u.automatic {
		t.Fatalf("auto update not saved: %v", err)
	}
	click("关闭设置")
	click("设置")
	click("自动下载安装")
	if _, err := os.Stat(u.preference); !os.IsNotExist(err) || u.automatic {
		t.Fatal("auto update not cleared")
	}
}
