package main

import (
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (s *studio) inochiStageInput(c *ui.Context) {
	e := s.export
	dir := filepath.Dir(e.path)
	previous, suggested := e.stageZoom, e.suggestPath(dir)
	viewKit(c).Checkbox(c.Key("inochi-stage-zoom"), &e.stageZoom, "2× Session 舞台采样").Disabled(s.outputBusy)
	if e.stageZoom != previous && e.path == suggested {
		e.path = e.suggestPath(dir)
	}
	if e.stageZoom {
		caption(c, "导出用于高清直播的模型。请配合较大的 Session 预览窗口使用。").Wrap()
	}
}

func (s *studio) inochiRigInput(c *ui.Context) {
	selection := s.export
	caption(c, "动作与追踪配置（可选）")
	viewKit(c).TextField(c.Key("inochi-rig-path"), &selection.inochiRig, "Inochi2D 动作配置路径").WidthPercent(100).Height(32).Disabled(s.outputBusy)
	if button(c, "choose-inochi-rig", "选择动作配置…", false).Disabled(s.outputBusy).Clicked() {
		s.chooseInochiRig()
	}
	if selection.inochiRig == "" {
		caption(c, "留空时导出可继续绑定的中性姿态模型。").Wrap()
	}
}

func (s *studio) chooseInochiRig() {
	window, selection := s.window, s.export
	if window == nil || selection == nil || s.outputBusy {
		return
	}
	s.outputBusy = true
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: "选择 Inochi2D 动作配置",
			Filters: []mygo.FileFilter{{Name: "动作配置", Extensions: []string{"json"}}},
		})
		window.Update(func() {
			if s.shut || s.export != selection {
				return
			}
			s.outputBusy = false
			if err != nil {
				selection.message = err.Error()
			} else if len(paths) != 0 {
				selection.inochiRig, selection.message = paths[0], ""
			}
		})
	}()
}
