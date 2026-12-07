package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	presets "github.com/qiyuanhuakai/deziro-ui/packages/ui-presets"
)

// FlatWhite is published under the historical "macos" catalog key.
const flatWhite = "macos"
const liquidGlass = "liquid-glass"

type appearanceChoice struct {
	Theme string `json:"theme"`
	Mode  string `json:"mode"`
}

func (a appearanceChoice) normalized() appearanceChoice {
	if a.Theme != liquidGlass {
		a.Theme = flatWhite
	}
	if a.Mode != "dark" {
		a.Mode = "light"
	}
	return a
}

func readAppearance(path string) appearanceChoice {
	var choice appearanceChoice
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &choice) != nil {
			choice = appearanceChoice{}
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

// Store the active kit on the view root, so nested controls and popups use
// this window's catalog without sharing mutable style state across windows.
func viewKit(c *ui.Context) *uikit.Kit {
	return ui.Local(c.Root(), "deziro-workbench-kit", func() uikit.Kit { return presets.Select(flatWhite, "light").Kit() })
}

func feedbackInk(c *ui.Context, light, dark string) ui.Color {
	if viewKit(c).Mode == "dark" {
		return ui.Hex(dark)
	}
	return ui.Hex(light)
}

func selectControl(c *ui.Context, value *string, choices []string, label string, disabled bool) ui.Element {
	options := make([]uikit.SelectOption, len(choices))
	for i, name := range choices {
		options[i] = uikit.SelectOption{Value: name, Label: name}
	}
	return viewKit(c).Select(c, value, label, options, disabled)
}

func (s *studio) view(c *ui.Context) {
	choice := s.appearance.normalized()
	preset := presets.Select(choice.Theme, choice.Mode)
	kit := preset.Kit().WithInterfaceFont("Microsoft YaHei UI")
	kit.Apply(c)
	*viewKit(c) = kit
	c.Root().Font("Microsoft YaHei UI").TextColor(c.Theme().Text).Background(c.Theme().Background)
	kit.WindowContent(c, func() { s.workspaceView(c) })
	kit.Dialog(c.Key("settings-dialog"), &s.settingsOpen, "工作台设置", "关闭设置", false, func() {
		ui.Text(c, "外观").FontSize(14).Bold()
		theme := choice.Theme
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "主题").FontSize(13)
			ui.Spacer(c)
			kit.Select(c.Key("appearance-theme"), &theme, "界面主题", []uikit.SelectOption{{Value: flatWhite, Label: "平白"}, {Value: liquidGlass, Label: "液态玻璃"}}, false).Width(144)
		})
		dark := choice.Mode == "dark"
		kit.SettingsToggle(c.Key("appearance-mode"), &dark, "深色模式").FillWidth()
		mode := "light"
		if dark {
			mode = "dark"
		}
		next := appearanceChoice{theme, mode}
		if next != choice {
			s.appearance = next
			s.appearanceError = ""
			if s.appearancePath != "" {
				if err := next.save(s.appearancePath); err != nil {
					s.appearanceError = "无法保存外观设置：" + err.Error()
				}
			}
			if s.window != nil {
				if mode != choice.Mode {
					mygo.Theme.SetSource(next.platformMode())
				}
				s.window.Invalidate()
			}
		}
		if s.appearanceError != "" {
			caption(c, s.appearanceError).Wrap()
		}
		ui.Box(c).Height(1).FillWidth().Background(c.Theme().Border)
		s.updatePanel(c)
	})
}

func (s *studio) settingsButton(c *ui.Context) {
	if button(c, "settings", "设置", s.settingsOpen).Clicked() {
		s.settingsOpen = true
	}
}
