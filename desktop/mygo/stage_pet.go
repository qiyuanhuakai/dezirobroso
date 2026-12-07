package main

import (
	"dezirobroso/internal/petimport"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"path/filepath"
	"strings"
)

// Run a second SDK instance from the beginning so the visible playback
// cursor, its physics history and the model being inspected stay intact.
func (s *studio) geometryControls(c *ui.Context, v *stageView, disabled bool) {
	if button(c, "stage-geometry", "审核回放网格", false).Disabled(disabled).Clicked() && s.window != nil {
		window, take, m := s.window, v.timeline, v.actors[0].model
		v.playing = false
		v.geometry = nil
		ctx := s.startRasterOperation()
		go func() {
			report, err := m.AuditSDK(ctx, take)
			window.Update(func() {
				if !s.finishRasterOperation(err) || s.stage != v {
					return
				}
				v.geometry = &report
			})
		}()
	}
	if r := v.geometry; r != nil {
		caption(c, fmt.Sprintf("%d 帧 · %d 个部件 · %d 次三角形采样", r.Frames, r.Parts, r.Triangles)).Wrap()
		if len(r.Affected) == 0 {
			caption(c, "采样帧未发现局部翻折。").Wrap()
		} else {
			w := r.Affected[0]
			caption(c, fmt.Sprintf("%d 个部件有风险。最小面积比 %.4f，位于第 %d 帧的 %s，三角形 %d。", len(r.Affected), w.Worst.Ratio, w.Worst.Frame, strings.Trim(w.Part, "\x00"), w.Worst.Triangle)).Wrap()
		}
		if r.Degenerate > 0 {
			caption(c, fmt.Sprintf("跳过 %d 个静止时面积为零的三角形。", r.Degenerate)).Wrap()
		}
	}
}

const byName = "按参数名匹配"

var petInputs = []string{byName, "不驱动", "头部左右", "头部俯仰", "歪头", "视线左右", "视线上下", "眨眼", "左眼闭合", "右眼闭合", "左眼睁开", "右眼睁开", "微笑", "张口", "挥手", "手腕", "呼吸", "休息", "身体摆动", "转头与俯仰 XY", "视线 XY", "配饰摆动 XY"}
var petRoles = []string{"", "None", "HeadYaw", "HeadPitch", "HeadRoll", "GazeX", "GazeY", "Blink", "BlinkLeft", "BlinkRight", "EyeOpenLeft", "EyeOpenRight", "Smile", "MouthOpen", "Wave", "Wrist", "Breath", "Sleep", "BodyLean", "HeadXY", "GazeXY", "BowFollow"}

func (v *stageView) mappedRoles() map[string]string {
	m := v.actors[0].model
	roles := map[string]string{}
	for i, p := range m.Parameters {
		if i >= len(v.assignments) {
			break
		}
		for j, label := range petInputs {
			if v.assignments[i] == label && j > 0 {
				roles[m.Key(p)] = petRoles[j]
				break
			}
		}
	}
	return roles
}

func (s *studio) petMappings(c *ui.Context, v *stageView, disabled bool) {
	m := v.actors[0].model
	if len(v.assignments) != len(m.Parameters) {
		v.assignments = make([]string, len(m.Parameters))
		for i := range v.assignments {
			v.assignments[i] = byName
		}
	}
	caption(c, "为原模型指定桌宠动作。双轴参数可同时控制左右和上下。").Wrap()
	ui.Row(c).Gap(6).Children(func() {
		if button(c, "test-inputs", "预览动作", false).Disabled(disabled).Clicked() {
			s.loadStageTimeline("")
		}
		if button(c, "save-pet", "另存桌宠包…", true).Disabled(disabled).Clicked() {
			s.saveImportedPet(v)
		}
	})
	ui.Scroll(c.Key("mapping-list")).Grow(1).MinHeight(0).WidthPercent(100).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
			for i, p := range m.Parameters {
				label := p.Name
				if m.Key(p) != p.Name {
					label += " · " + m.Key(p)
				}
				choices := petInputs
				if !p.Dual {
					choices = choices[:len(choices)-3]
				}
				caption(c, label).Wrap()
				selectControl(c.Key(fmt.Sprintf("input-%d", p.ID)), &v.assignments[i], choices, label, disabled).WidthPercent(100)
			}
		})
	})
}
func (s *studio) saveImportedPet(v *stageView) {
	if s.window == nil || s.outputBusy {
		return
	}
	src := v.actors[0]
	roles := v.mappedRoles()
	window := s.window
	ctx := s.startRasterOperation()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: "将当前模型另存为新桌宠包", DefaultPath: strings.TrimSuffix(src.path, filepath.Ext(src.path)) + ".dzpet", Filters: []mygo.FileFilter{{Name: "桌宠包", Extensions: []string{"dzpet"}}}})
		if err == nil && path != "" {
			if filepath.Ext(path) == "" {
				path += ".dzpet"
			}
			_, err = petimport.ImportMapped(ctx, src.path, path, roles, src.model.Hash)
		}
		window.Update(func() {
			if !s.finishRasterOperation(err) || s.stage != v || path == "" {
				return
			}
			s.openStage(path, false)
		})
	}()
}
