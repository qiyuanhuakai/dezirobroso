package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
)

// Keep the editor's document state independent of the lifetime of a mounted
// control. Refresh structural panels after an action, not on each keystroke.
type studioUI struct {
	fields, frameUI      *ui.Signal[int]
	editorCanvas         ui.Element
	kit                  uikit.Kit
	headerKit            controls.Kit
	saveErrorUI          *ui.Signal[string]
	revisionUI, updateUI *ui.Signal[int]
	dialogUI             *ui.Signal[bool]
	themeUI              *ui.Signal[appearanceChoice]
	scrolls              map[string]*ui.ScrollState
}

func (s *studio) refresh() {
	if s.revisionUI != nil && !s.shut {
		s.revisionUI.Set(s.revisionUI.Peek() + 1)
	}
}

func (s *studio) refreshUpdate() {
	if s.updateUI != nil && !s.shut {
		s.updateUI.Set(s.updateUI.Peek() + 1)
	}
}

func (s *studio) scroll(key string) ui.Element {
	if s.scrolls[key] == nil {
		s.scrolls[key] = ui.NewScrollState()
	}
	return ui.ScrollView().Key(key).TrackScroll(s.scrolls[key])
}

func bindValue[T comparable](value *T, changed ...func()) *ui.Signal[T] {
	signal := ui.NewSignal(*value)
	ui.Watch(signal.Get, func(next, _ T) {
		if *value == next {
			return
		}
		*value = next
		for _, fn := range changed {
			fn()
		}
	})
	return signal
}

func (s *studio) selectControl(value *string, choices []string, label string, disabled bool, changed ...func()) ui.Element {
	options := make([]uikit.SelectOption, len(choices))
	for i, name := range choices {
		options[i] = uikit.SelectOption{Value: name, Label: name}
	}
	return s.kit.Select(ui.Current(), bindValue(value, append(changed, s.refresh)...), label, options, disabled)
}

func (s *studio) checkbox(key string, value *bool, label string, changed ...func()) ui.Element {
	return s.kit.Checkbox(ui.Current(), bindValue(value, append(changed, s.refresh)...), label).Key(key)
}

func (s *studio) toggle(key string, value *bool, label string, changed func()) ui.Element {
	return s.kit.SettingsToggle(ui.Current(), bindValue(value, changed), label).Key(key)
}

func (s *studio) textField(key string, value *string, label string) *ui.TextInputElement {
	t := s.kit.TextField(ui.Current(), bindValue(value, func() { s.fields.Set(s.fields.Peek() + 1) }), label)
	t.Key(key)
	return t
}

// The kit reads the focus color at creation. A theme change already
// remounts the control, while its value remains bound to the signal.
func (s *studio) themedSlider(value *ui.Signal[float64], min, max, step float64, label string) ui.Element {
	return ui.Untrack(func() ui.Element { return s.kit.Slider(value, min, max, step, label) })
}

func (s *studio) slider(key string, value *float64, min, max float64, label string) ui.Element {
	held := false
	signal := bindValue(value, func() {
		s.editorCanvas.Repaint()
		s.refreshFrame()
		if !held {
			s.refresh()
		}
	})
	el := s.themedSlider(signal, min, max, 0, label).Key(key)

	return el.OnPress(func(down bool) {
		held = down
		if !down {
			s.refresh()
		}
	})
}

// Frame changes must leave pointer capture, keyboard focus and the modal intact.
func (s *studio) refreshFrame() {
	if s.frameUI != nil && !s.shut {
		s.frameUI.Set(s.frameUI.Peek() + 1)
	}
}

func (s *studio) liveCaption(text func() string) ui.Element {
	return ui.Text(func() string { s.frameUI.Get(); return text() }).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
}

func (s *studio) pointer(box ui.Element, input func(ui.PointerEvent) bool) {
	handled := false
	box.OnPointer(func(ev ui.PointerEvent) {
		handled = input(ev) || handled
		if !handled {
			return
		}
		if ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel {
			handled = false
			s.refresh()
		} else {
			box.Repaint()
		}
	})
}

func (s *studio) panCanvas(box ui.Element, pan *ui.Point) {
	var start, origin ui.Point
	s.pointer(box, func(ev ui.PointerEvent) bool {
		if ev.Button != 0 {
			return false
		}
		if ev.Kind == ui.PointerPress {
			start = ev.Window
			origin = *pan
		}
		pan.X = origin.X + ev.Window.X - start.X
		pan.Y = origin.Y + ev.Window.Y - start.Y
		if ev.Kind == ui.PointerCancel {
			*pan = origin
		}
		return true
	})
}
