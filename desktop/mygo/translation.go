package main

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/style"
)

type translationDraft struct {
	horizontal, vertical string
}

func (d translationDraft) offset(kind string) (workspace.PathTranslation, error) {
	dx, xErr := strconv.ParseFloat(strings.TrimSpace(d.horizontal), 32)
	dy, yErr := strconv.ParseFloat(strings.TrimSpace(d.vertical), 32)
	if xErr != nil || yErr != nil || math.IsNaN(dx) || math.IsNaN(dy) || math.IsInf(dx, 0) || math.IsInf(dy, 0) {
		return workspace.PathTranslation{}, errors.New("请输入有效的水平和垂直偏移。")
	}
	if dx == 0 && dy == 0 {
		return workspace.PathTranslation{}, errors.New("请输入至少一个非零偏移。")
	}
	target := "paint"
	if kind == "shape" {
		target = "shape"
	}
	return workspace.PathTranslation{Target: target, DX: float32(dx), DY: float32(dy)}, nil
}

func translationTitle(object pilot.ScopedObject) string {
	if object.Kind == "shape" {
		return "平移形状"
	}
	return "平移笔画"
}

func (s *studio) translationButton(object pilot.ScopedObject) {
	if s.canEdit(object, "translate_path") {
		s.button("translate-path", translationTitle(object), false).OnClick(func() {
			defer s.refresh()
			s.edit = &studioEdit{base: s.frame, object: object, translation: &translationDraft{horizontal: "0", vertical: "0"}}
			s.message = ""
		})
	}
}

func (s *studio) translationInputs(edit *studioEdit) {
	disabled := edit.pending || edit.conflicted || edit.region.choosing
	caption("水平偏移（px）")
	s.textField("offset-x", &edit.translation.horizontal, "水平偏移输入框").Style(style.Width(style.Percent(100))).Style(style.Height(32)).Disabled(disabled).OnChange(func() { edit.region.outside, edit.message = pilot.PixelDiff{}, "" })
	caption("垂直偏移（px）")
	s.textField("offset-y", &edit.translation.vertical, "垂直偏移输入框").Style(style.Width(style.Percent(100))).Style(style.Height(32)).Disabled(disabled).OnChange(func() { edit.region.outside, edit.message = pilot.PixelDiff{}, "" })
	caption("正值向右或向下，负值反向。").Style(style.Wrap(true))

}
