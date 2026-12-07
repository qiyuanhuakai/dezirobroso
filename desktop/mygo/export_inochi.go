package main

import (
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/rigreview"
	"path/filepath"
	"strings"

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
	if selection.source.snapshot.Revision.Rig != nil && strings.TrimSpace(selection.inochiRig) == "" {
		if button(c, "preview-project-rig", "预览本版绑定", true).Disabled(!s.canOpenAnimation()).Clicked() {
			s.previewProjectRig()
		}
	}
	if rig := selection.source.snapshot.Revision.Rig; selection.inochiRig != "" || rig != nil && rig.HasControllers() {
		viewKit(c).Checkbox(c.Key("cloth-controls-only"), &selection.allowControllerLoss, "允许省略桌宠控制器").Disabled(s.outputBusy)
		caption(c, "INP 保留参数键，动作、组合驱动、动态附着和布料求解需使用桌宠包。").Wrap()
	}
	if button(c, "preview-inp", "打开 INP 预览…", false).Disabled(!s.canOpenAnimation()).Clicked() {
		s.stageDialog("model")
	}
	if button(c, "audit-inochi-model", "检查模型网格…", false).Disabled(s.outputBusy).Clicked() {
		s.auditInochi(false)
	}
	if button(c, "check-inochi-capture", "核对回放记录…", false).Disabled(s.outputBusy).Clicked() {
		s.auditInochi(true)
	}
	if selection.rigReview != "" {
		caption(c, selection.rigReview).Wrap()
	}
	caption(c, "动作与追踪配置（可选）")
	viewKit(c).TextField(c.Key("inochi-rig-path"), &selection.inochiRig, "Inochi2D 动作配置路径").WidthPercent(100).Height(32).Disabled(s.outputBusy)
	if button(c, "choose-inochi-rig", "选择动作配置…", false).Disabled(s.outputBusy).Clicked() {
		s.chooseInochiRig()
	}
	if selection.inochiRig == "" {
		caption(c, "留空时使用本版工程绑定。未绑定的工程导出中性姿态。").Wrap()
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

func (s *studio) auditInochi(capture bool) {
	window, selection := s.window, s.export
	if window == nil || selection == nil || s.outputBusy {
		return
	}
	s.outputBusy = true
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: "检查 Inochi2D 模型", Filters: []mygo.FileFilter{{Name: "Inochi2D / Dezirobroso", Extensions: []string{"inp", "dzpet"}}}})
		summary := ""
		if err == nil && len(paths) > 0 && capture {
			var receipts []string
			receipts, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: "选择 Session 回放记录", Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}}})
			if err == nil && len(receipts) > 0 {
				var result rigreview.Check
				result, err = petpack.CheckCapture(paths[0], receipts[0], "")
				if err == nil {
					summary = filepath.Base(paths[0]) + " · "
					if result.Consistent {
						summary += "模型摘要匹配，记录有输入且无跳帧。未核对时间线。"
					} else {
						summary += "回放记录异常 · " + strings.Join(result.Issues, "，")
					}
				}
			}
		} else if err == nil && len(paths) > 0 {
			var r rigreview.Report
			r, err = petpack.Audit(paths[0])
			if err == nil {
				summary = filepath.Base(paths[0]) + " · " + r.Summary()
			}
		}
		window.Update(func() {
			if s.shut {
				return
			}
			s.outputBusy = false
			if s.export != selection {
				return
			}
			if err != nil {
				selection.rigReview = "检查失败 · " + err.Error()
			} else if summary != "" {
				selection.rigReview = summary
			}
		})
	}()
}
