package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	presets "github.com/qiyuanhuakai/deziro-ui/packages/ui-presets"
)

// FlatWhite is published under the historical "macos" catalog key.
const flatWhite = "macos"
const liquidGlass = "liquid-glass"

type appearanceChoice struct {
	Theme        string             `json:"theme"`
	Mode         string             `json:"mode"`
	Transparency transparencyLevels `json:"transparency"`
}

type transparencyLevels struct {
	Glass   int `json:"liquid-glass"`
	Acrylic int `json:"acrylic"`
	Mica    int `json:"mica"`
}

func defaultAppearance() appearanceChoice {
	return appearanceChoice{Theme: flatWhite, Mode: "light", Transparency: transparencyLevels{Glass: 60, Acrylic: 36, Mica: 32}}
}

func (a *appearanceChoice) level(theme string) *int {
	switch theme {
	case liquidGlass:
		return &a.Transparency.Glass
	case acrylic:
		return &a.Transparency.Acrylic
	case mica:
		return &a.Transparency.Mica
	}
	return nil
}

func (a appearanceChoice) normalized() appearanceChoice {
	if a.Theme != liquidGlass && a.Theme != acrylic && a.Theme != mica {
		a.Theme = flatWhite
	}
	if a.Mode != "dark" {
		a.Mode = "light"
	}
	for _, theme := range []string{liquidGlass, acrylic, mica} {
		level := a.level(theme)
		*level = min(100, max(0, *level))
	}
	return a
}

func readAppearance(path string) appearanceChoice {
	choice := defaultAppearance()
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &choice) != nil {
			choice = defaultAppearance()
		}
	}
	return choice.normalized()
}

func (a appearanceChoice) save(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "appearance-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(a.normalized())
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (a appearanceChoice) platformMode() mygo.ThemeSource {
	if a.Mode == "dark" {
		return mygo.ThemeDark
	}
	return mygo.ThemeLight
}

// Material themes use the native compositor for the area behind the window.
// A window created without a material cannot enable one later on Windows.
const (
	acrylic = "acrylic"
	mica    = "mica"
)

var themeOptions = []uikit.SelectOption{
	{Value: flatWhite, Label: "平白"}, {Value: liquidGlass, Label: "液态玻璃"},
	{Value: acrylic, Label: "亚克力"}, {Value: mica, Label: "云母"},
}

func (a appearanceChoice) material() mygo.Vibrancy {
	switch a.Theme {
	case liquidGlass:
		return mygo.VibrancyGlass
	case acrylic:
		return mygo.VibrancyAcrylic
	case mica:
		return mygo.VibrancyMica
	default:
		return mygo.VibrancyNone
	}
}

func (a appearanceChoice) opacity() int {
	if level := a.level(a.Theme); level != nil {
		return 100 - *level
	}
	return 100
}

func (a appearanceChoice) useBackdrop(vibrant bool, pref ui.Preferences) bool {
	return a.Theme != flatWhite && vibrant && !pref.HighContrast && !pref.ReduceTransparency
}

func (a appearanceChoice) headerControls() controls.Kit {
	// The bundled themes supply native button recipes in addition to widget styles.
	fallback := func() controls.Kit {
		return controls.NewKit(presets.Select(a.Theme, a.Mode).Tokens(), a.Mode == "dark").WithInterfaceFont("Microsoft YaHei UI")
	}
	data, err := presets.ReadRecipe(a.Theme)
	if err != nil {
		return fallback()
	}
	theme, err := controls.ReadCompiledTheme(bytes.NewReader(data))
	if err != nil {
		return fallback()
	}
	kit, err := theme.Kit(a.Mode)
	if err != nil {
		return fallback()
	}
	return kit.WithInterfaceFont("Microsoft YaHei UI")
}

func (s *studio) feedbackInk(light, dark string) style.Color {
	if s.kit.Mode == "dark" {
		return style.Hex(dark)
	}
	return style.Hex(light)
}

type workspaceKey struct {
	Version int
	Width   float32
}

func (s *studio) view() {
	c := ui.Current()
	s.fields = ui.NewSignal(0)
	s.frameUI = ui.NewSignal(0)
	s.revisionUI = ui.NewSignal(0)
	s.scrolls = make(map[string]*ui.ScrollState)
	appearance := ui.NewSignal(s.appearance.normalized())
	s.themeUI = appearance
	s.saveErrorUI = ui.NewSignal("")
	s.updateUI = ui.NewSignal(0)
	s.dialogUI = ui.NewSignal(s.settingsOpen)
	ui.Watch(s.dialogUI.Get, func(open, _ bool) { s.settingsOpen = open })
	vibrant := c.Vibrancy()
	size := c.Size()
	c.Root().Style(style.Font("Microsoft YaHei UI"), style.TextColor(style.Palette.Text), style.Dynamic(func() style.Attr {
		choice := appearance.Get()
		p := presets.Select(choice.Theme, choice.Mode)
		if choice.useBackdrop(vibrant.Get(), c.Preferences()) {
			return style.Background(p.SystemBackdropBackground(choice.opacity()))
		}
		return style.Background(p.WindowBackground(100))
	}))
	// Keep the slider mounted while the material and tint update.
	ui.DynamicOn(func() [2]string { a := appearance.Get(); return [2]string{a.Theme, a.Mode} }, func(_ [2]string) {
		choice := appearance.Peek()
		s.headerKit = choice.headerControls()
		preset := presets.Select(choice.Theme, choice.Mode)
		s.kit = preset.Kit().WithInterfaceFont("Microsoft YaHei UI").WithSurfaceOpacityReader(func() int { return appearance.Get().opacity() })
		s.kit.Apply(c)
		ui.DynamicOn(func() workspaceKey { return workspaceKey{s.revisionUI.Get(), size.Get().Width} }, func(_ workspaceKey) {
			s.kit.WindowContent(c, s.workspaceView)
		})
		s.settingsDialog(c, choice)
	})
}

// Keep the Windows swap chain capable of switching materials. Flat White
// paints an opaque window even when Mica is provisioned at creation.
func (a appearanceChoice) startupMaterial() mygo.Vibrancy {
	if a.Theme == flatWhite {
		return mygo.VibrancyMica
	}
	return a.material()
}

// The window already paints the material tint. In the header only the
// buttons should add a surface, including in the compact second row.
func (s *studio) headerBackground() style.Attr {
	c := ui.Current()
	vibrant := c.Vibrancy()
	return style.Background(func() style.Color {
		if s.themeUI.Get().useBackdrop(vibrant.Get(), c.Preferences()) {
			return style.Transparent
		}
		return c.Theme().Surface
	})
}

func (s *studio) chrome() style.Attr {
	c := ui.Current()
	return style.Background(func() style.Color {
		color := c.Theme().Surface
		pref := c.Preferences()
		if pref.ReduceTransparency || pref.HighContrast {
			return color
		}
		opacity := float32(s.themeUI.Get().opacity()) / 100
		// Keep a small amount of tint under text even at maximum transparency.
		return color.Alpha(.14 + .86*opacity)
	})
}

type settingsSurface struct {
	choice *ui.Signal[appearanceChoice]
}

func (m settingsSurface) PaintMaterial(p *ui.Painter, r ui.Rect, radii [4]float32) {
	pref := p.Preferences()
	choice := m.choice.Peek()
	t := float32(100-choice.opacity()) / 100
	if t > 0 && !pref.HighContrast && !pref.ReduceTransparency {
		switch choice.Theme {
		case liquidGlass:
			glass.Glass{Clarity: .3 * t, Tint: p.Theme().Surface.Alpha(1 - .9*t)}.PaintMaterial(p, r, radii)
			return
		case acrylic:
			glass.Blur{Radius: 20}.PaintMaterial(p, r, radii)
			p.Fill(r, p.Theme().Surface.Alpha(1-.6*t), radii[0])
			return
		}
	}
	p.Fill(r, p.Theme().Surface, radii[0])
}

func (s *studio) settingsDialog(c *ui.Context, choice appearanceChoice) {
	controls.DialogView(s.dialogUI, controls.DialogOptions{Title: "工作台设置"}, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.Hex("#09142c").Alpha(.23)))
		radius := float32(14)
		switch choice.Theme {
		case liquidGlass:
			radius = 24
		case mica, acrylic:
			radius = 10
		}
		panel.Style(style.Width(474), style.Padding(22), style.Radius(radius),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			style.Shadow(style.BoxShadow{Y: 12, Blur: 38, Color: style.Hex("#071529").Alpha(.19)})).
			Material(settingsSurface{choice: s.themeUI})
		ui.Column().Style(style.Gap(14)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text("工作台设置").Style(style.FontWeight(style.Bold), style.FontSize(19))
				ui.Spacer()
				ui.ButtonBase().Label("关闭设置").FocusRing(true).Style(style.Width(28), style.Height(28), style.Radius(14), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(style.Palette.Border))).OnClick(func() { s.dialogUI.Set(false) }).Children(func() {
					ui.Text("×").Style(style.FontSize(20)).PassThrough(true)
				})
			})
			ui.Text("界面主题").Style(style.FontSize(13), style.FontWeight(style.Bold))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				for _, option := range themeOptions {
					s.themeTile(c, option, choice)
				}
			})
			if choice.Theme != flatWhite {
				s.transparencyControl(c, panel)
			}
			mode := ui.NewSignal(choice.Mode == "dark")
			s.kit.SettingsToggle(c, mode, "深色模式").Style(style.Width(style.Fill))
			ui.Watch(mode.Get, func(dark, _ bool) {
				m := "light"
				if dark {
					m = "dark"
				}
				next := s.appearance
				next.Mode = m
				s.setAppearance(next)
			})
			ui.DynamicOn(s.saveErrorUI.Get, func(message string) {
				if message != "" {
					caption(message).Style(style.Wrap(true))
				}
			})
			ui.DynamicOn(s.updateUI.Get, func(_ int) { s.updatePanel() })
		})
	})
}

// The swatches are drawn locally so they can preview each palette even on
// hosts without the Windows compositor.
func (s *studio) themeTile(c *ui.Context, option uikit.SelectOption, choice appearanceChoice) {
	selected := option.Value == choice.Theme
	edge := style.Palette.Border
	if selected {
		edge = style.Palette.Accent
	}
	button := ui.ButtonBase().Label(option.Label).FocusRing(true).Style(style.Grow(1), style.Width(0), style.Padding(5), style.Gap(6), style.Radius(10), style.Align(style.Center), style.Cursor(style.CursorPointer),
		style.Background(func() style.Color { return c.Theme().Surface.Alpha(.64) }), style.BorderWidth(2), style.BorderColor(edge), style.Hover(style.BorderColor(style.Palette.Accent)))
	button.OnClick(func() { next := s.appearance; next.Theme = option.Value; s.setAppearance(next) }).Children(func() {
		ui.Column().PassThrough(true).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Box().PassThrough(true).Style(style.Width(style.Fill), style.Height(49)).Draw(func(p *ui.Painter, r ui.Rect) {
				from, to := "#e5e9f0", "#b8c4d5"
				round, alpha := float32(4), float32(1)
				switch option.Value {
				case liquidGlass:
					from, to, round, alpha = "#53cddc", "#ab87f9", 10, .56
				case acrylic:
					from, to, alpha = "#afdbff", "#437fc8", .66
				case mica:
					from, to, alpha = "#b5c4ef", "#6977ac", .88
				}
				p.FillGradient(r, ui.LinearGradient{From: style.Hex(from), To: style.Hex(to), Angle: 125}, 6)
				p.Fill(ui.Rect{X: r.X + 10, Y: r.Y + 8, W: r.W - 20, H: r.H - 16}, p.Theme().Surface.Alpha(alpha), round)
				p.Fill(ui.Rect{X: r.X + 16, Y: r.Y + 14, W: 12, H: 21}, p.Theme().Surface.Alpha(.85), 3)
				p.Fill(ui.Rect{X: r.X + 34, Y: r.Y + 17, W: 19, H: 4}, p.Theme().Accent, 2)
				p.Fill(ui.Rect{X: r.X + 34, Y: r.Y + 26, W: r.W - 52, H: 3}, p.Theme().Text.Alpha(.28), 1.5)
			})
			label := ui.Text(option.Label).PassThrough(true).Style(style.FontSize(13))
			if selected {
				label.Style(style.TextColor(style.Palette.Accent), style.FontWeight(style.Bold))
			}
		})
	})
}

func (s *studio) transparencyControl(c *ui.Context, panel ui.Element) {
	theme := s.appearance.Theme
	defaults := defaultAppearance()
	reset := float64(*defaults.level(theme))
	value := ui.NewSignal(float64(100 - s.appearance.opacity()))
	held := false
	blocked := func() bool { pref := c.Preferences(); return pref.HighContrast || pref.ReduceTransparency }
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
		ui.Text("透明度").Style(style.FontSize(13), style.FontWeight(style.Bold))
		s.themedSlider(value, 0, 100, 1, "主题透明度").Style(style.Grow(1), style.MinWidth(0)).Disabled(blocked).OnPress(func(down bool) {
			held = down
			if !down {
				s.saveAppearance()
			}
		})
		ui.Text(func() string { return fmt.Sprintf("%.0f%%", value.Get()) }).Style(style.Width(40), style.FontSize(13))
		s.kit.CompactSettingsAction(c, "恢复默认", false).Disabled(func() bool { return blocked() || value.Get() == reset }).OnClick(func() { value.Set(reset) })
	})
	ui.Watch(value.Get, func(v, _ float64) {
		if theme != s.appearance.Theme {
			return
		}
		level := s.appearance.level(theme)
		next := int(math.Round(v))
		if *level == next {
			return
		}
		*level = next
		s.themeUI.Set(s.appearance)
		panel.Repaint()
		if !held {
			s.saveAppearance()
		}
	})
}

func (s *studio) saveAppearance() {
	if s.appearancePath == "" {
		return
	}
	message := ""
	if err := s.appearance.save(s.appearancePath); err != nil {
		message = "无法保存外观设置：" + err.Error()
	}
	s.saveErrorUI.Set(message)
}

func (s *studio) setAppearance(next appearanceChoice) {
	old := s.appearance.normalized()
	next = next.normalized()
	if next == old {
		return
	}
	s.appearance = next
	s.saveAppearance()
	if s.window != nil {
		if old.Mode != next.Mode {
			mygo.Theme.SetSource(next.platformMode())
		}
		s.window.SetVibrancy(next.material())
	}
	s.themeUI.Set(next)
}

func (s *studio) settingsButton() {
	s.headerButton("settings", "设置", false).OnClick(func() { s.dialogUI.Set(true) })
}
