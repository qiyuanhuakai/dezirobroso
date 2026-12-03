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
}
