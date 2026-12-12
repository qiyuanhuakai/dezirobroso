package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// All themes and both modes must be accessible at the minimum window size.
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
		want := appearanceChoice{Theme: theme, Mode: mode, Transparency: defaultAppearance().Transparency}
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
	click("液态玻璃")
	capture(liquidGlass, "dark")
	click("深色模式")
	capture(liquidGlass, "light")
	click("亚克力")
	capture(acrylic, "light")
	click("深色模式")
	capture(acrylic, "dark")
	click("云母")
	capture(mica, "dark")
	click("深色模式")
	capture(mica, "light")
	click("平白")
	if got := readAppearance(s.appearancePath); got != (appearanceChoice{Theme: flatWhite, Mode: "light", Transparency: defaultAppearance().Transparency}) {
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

func TestWindowMaterialsAndAccessibility(t *testing.T) {
	for _, tc := range []struct {
		theme    string
		material mygo.Vibrancy
	}{
		{flatWhite, mygo.VibrancyNone}, {liquidGlass, mygo.VibrancyGlass}, {acrylic, mygo.VibrancyAcrylic}, {mica, mygo.VibrancyMica},
	} {
		t.Run(tc.theme, func(t *testing.T) {
			s := newStudio()
			s.appearance = appearanceChoice{Theme: tc.theme, Mode: "light", Transparency: defaultAppearance().Transparency}
			if s.appearance.material() != tc.material || s.appearance.startupMaterial() == mygo.VibrancyNone {
				t.Fatal("unexpected window material")
			}
			view := ui.NewTester(s.view, 960, 560)
			verify := func(transparent bool) {
				t.Helper()
				view.Frame()
				_, _, _, a := view.Image().At(70, 180).RGBA()
				if (a < 65535) != transparent {
					t.Fatalf("window alpha %d, expected transparency %t", a, transparent)
				}
			}
			verify(false)
			view.SetVibrancy(true)
			verify(tc.theme != flatWhite)
			view.SetPreferences(ui.Preferences{ReduceTransparency: true})
			verify(false)
			view.SetPreferences(ui.Preferences{HighContrast: true})
			verify(false)
			view.SetPreferences(ui.Preferences{})
			verify(tc.theme != flatWhite)
			view.SetVibrancy(false)
			verify(false)
		})
	}
}

func TestTransparencyDragAndRestore(t *testing.T) {
	s := newStudio()
	s.appearancePath = filepath.Join(t.TempDir(), "appearance.json")
	// Existing installations only have a theme and mode.
	if err := os.WriteFile(s.appearancePath, []byte(`{"theme":"liquid-glass","mode":"dark"}`), 0600); err != nil {
		t.Fatal(err)
	}
	s.appearance = readAppearance(s.appearancePath)
	if s.appearance.opacity() != 40 {
		t.Fatal("lost default glass tint")
	}
	s.updater = &studioUpdate{status: "当前已是最新版本"}
	v := ui.NewTester(s.view, 960, 560)
	v.SetVibrancy(true)
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
		v.Frame()
	}
	click("设置")
	drag := func() int {
		t.Helper()
		r, ok := v.Find("主题透明度")
		if !ok || r.W < 120 {
			t.Fatalf("missing slider: %v", r)
		}
		at := func(f float32) ui.Point { return ui.Point{X: r.X + r.W*f, Y: r.Y + r.H/2} }
		v.PressButton(at(.5), 0, 1)
		v.MoveTo(at(.2))
		v.Frame()
		low := s.appearance.opacity()
		a := v.Image().RGBAAt(70, 180).A
		v.MoveTo(at(.8))
		v.Frame()
		high := s.appearance.opacity()
		b := v.Image().RGBAAt(70, 180).A
		if low < 70 || high > 30 || a <= b {
			t.Fatalf("slider preview failed: opacity %d -> %d alpha %d -> %d", low, high, a, b)
		}
		v.ReleaseButton(at(.8), 0)
		v.Frame()
		if got := readAppearance(s.appearancePath); got != s.appearance {
			t.Fatalf("did not save on release: %+v, want %+v", got, s.appearance)
		}
		return s.appearance.opacity()
	}
	glassOpacity := drag()
	click("亚克力")
	if s.appearance.opacity() != 64 {
		t.Fatal("acrylic inherited glass level")
	}
	drag()
	click("恢复默认")
	if s.appearance.opacity() != 64 {
		t.Fatal("reset failed")
	}
	click("云母")
	if s.appearance.opacity() != 68 {
		t.Fatal("mica inherited acrylic level")
	}
	micaOpacity := drag()
	click("深色模式")
	if s.appearance.opacity() != micaOpacity {
		t.Fatal("dark toggle changed level")
	}
	for _, label := range []string{"关闭设置", "检查更新", "自动下载安装", "恢复默认"} {
		if bounds, ok := v.Find(label); !ok || bounds.Y < 0 || bounds.Y+bounds.H > 560 {
			t.Fatalf("%s clipped: %v", label, bounds)
		}
	}
	click("平白")
	if _, ok := v.Find("主题透明度"); ok {
		t.Fatal("unexpected slider for flat white")
	}
	click("液态玻璃")
	if s.appearance.opacity() != glassOpacity {
		t.Fatal("lost glass level")
	}
	click("关闭设置")
	restored := readAppearance(s.appearancePath)
	if restored != s.appearance || restored.Transparency.Mica != 100-micaOpacity || restored.Transparency.Acrylic != 36 {
		t.Fatalf("failed to restore settings: %+v", restored)
	}
}

func TestHeaderUsesWindowMaterial(t *testing.T) {
	for _, theme := range []string{liquidGlass, acrylic, mica} {
		for _, mode := range []string{"light", "dark"} {
			s := newStudio()
			s.appearance.Theme, s.appearance.Mode = theme, mode
			v := ui.NewTester(s.view, 960, 560)
			v.SetVibrancy(true)
			v.Frame()
			button, ok := v.Find("打开工程")
			if !ok {
				t.Fatal("missing project button")
			}
			check := func() {
				t.Helper()
				v.Frame()
				img := v.Image()
				y := int(button.Y + button.H/2)
				body := img.RGBAAt(300, 180)
				bar := img.RGBAAt(300, y)
				gap := img.RGBAAt(int(button.X)-5, y)
				fill := img.RGBAAt(int(button.X)+6, y)
				if bar != body || gap != body {
					t.Errorf("%s %s opacity=%d window=%v header=%v gap=%v", theme, mode, s.appearance.opacity(), body, bar, gap)
				}
				if body.A == 0 && fill.A == 0 {
					t.Errorf("%s %s: missing button surface", theme, mode)
				}
			}
			check()
			for _, level := range []int{0, 85, 100} {
				*s.appearance.level(theme) = level
				s.themeUI.Set(s.appearance)
				check()
			}
			v.SetPreferences(ui.Preferences{ReduceTransparency: true})
			v.Frame()
			if v.Image().RGBAAt(300, 30).A != 255 {
				t.Fatal("header did not respect reduced transparency")
			}
		}
	}
}

func TestHeaderActionsAcrossThemes(t *testing.T) {
	for _, option := range themeOptions {
		s := newStudio()
		s.appearance.Theme = option.Value
		v := ui.NewTester(s.view, 960, 560)
		v.SetVibrancy(true)
		v.Frame()
		var previous float32
		for _, label := range []string{"打开工程", "打开 ORA", "Inochi2D", "打开像素动画", "设置"} {
			b, ok := v.Find(label)
			if !ok || b.X < previous || b.X+b.W > 960 || b.Y < 0 || b.Y+b.H > 61 || b.W < 28 {
				t.Fatalf("%s: %s unavailable at minimum width: %+v", option.Value, label, b)
			}
			previous = b.X + b.W
		}
		if dir := os.Getenv("DEZIRO_APPEARANCE_SNAPSHOTS"); dir != "" {
			var buf bytes.Buffer
			if err := png.Encode(&buf, v.Image()); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "header-"+option.Value+".png"), buf.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
