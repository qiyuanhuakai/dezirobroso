package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type exportPreset struct {
	label, format, profile, suffix string
}

var exportPresets = []exportPreset{
	{"PNG 合成图", "png", "", "composite"},
	{"ORA 绘画分层", "ora", "", "drawing"},
	{"SVG 严格矢量", "svg", pilot.SVGStrictVector, "vector"},
	{"SVG 混合材质", "svg", pilot.SVGHybrid, "hybrid"},
	{"PSD 绘画分层", "psd", pilot.PSDDrawingProfile, "drawing"},
	{"Inochi2D 模型", "inp", pilot.InochiProfile, "puppet"},
	{"Inochi2D 直播包", "zip", workspace.InochiBundleProfile, "stream"},
}

type studioExport struct {
	allowControllerLoss bool
	source              *frame
	motionPart          *pilot.MotionPart
	presets             []exportPreset
	selected            string
	path                string
	inochiRig           string
	rigReview           string
	rasterSize          string
	stageZoom           bool
	message             string
	report              *workspace.ExportReport
	reportPath          string
}

func (s *studio) beginExport(motionPart *pilot.MotionPart) {
	if s.frame == nil || s.frame.request != s.request || s.busy || s.opening || s.outputBusy || s.edit != nil || s.export != nil || s.restore != nil {
		return
	}
	s.pickArmed = false
	source := s.frame
	presets := exportPresets
	if motionPart != nil {
		if !motionPart.ExportEnabled {
			return
		}
		presets = []exportPreset{{"PNG 运动部件", "png", "", "motion-" + motionPart.ID}}
	} else {
		rev := source.snapshot.Revision
		if !slices.ContainsFunc(rev.MotionParts, func(p pilot.MotionPart) bool { return p.ExportEnabled }) {
			presets = slices.DeleteFunc(slices.Clone(presets), exportPreset.isInochi)
		}
		if rev.Rig != nil {
			presets = append(slices.Clone(presets), exportPreset{"桌宠运行包", "dzpet", "", "pet"})
		}
		if rev.IsPixelGrid() {
			presets = append(slices.Clone(presets), exportPreset{"Aseprite 像素画", "aseprite", "", "sprite"})
		}
	}
	dir, err := filepath.Abs(filepath.Dir(source.request.path))
	if err != nil {
		s.message = err.Error()
		return
	}
	s.export = &studioExport{source: source, motionPart: motionPart, presets: presets, selected: presets[0].label}
	s.export.path = s.export.suggestPath(dir)
}

func (e *studioExport) preset() exportPreset {
	return e.presets[slices.IndexFunc(e.presets, func(p exportPreset) bool { return p.label == e.selected })]
}

func (e *studioExport) suggestPath(dir string) string {
	preset := e.preset()
	suffix := preset.suffix
	if scale := e.rasterScale(); scale > 1 {
		suffix += fmt.Sprintf("-%dx", scale)
	}
	if e.stageZoom && preset.isInochi() {
		suffix += "-stage2x"
	}
	name := e.source.snapshot.Revision.ID + "-" + suffix + "." + preset.format
	return filepath.Join(dir, name)
}

func (p exportPreset) isInochi() bool {
	return p.format == "inp" || p.format == "zip"
}

func (e *studioExport) rasterSizes() []string {
	preset := e.preset()
	rev := e.source.snapshot.Revision
	supported := preset.format == "dzpet" || preset.format == "png" || preset.format == "ora" || preset.profile == pilot.PSDDrawingProfile ||
		preset.isInochi()
	if !supported {
		return nil
	}
	limit := min(pilot.MaxRasterExportScale, pilot.MaxCanvasDimension/max(rev.Width, rev.Height))
	choices := []string{fmt.Sprintf("原画尺寸 · %d × %d", rev.Width, rev.Height)}
	for scale := 2; scale <= limit; scale++ {
		choices = append(choices, fmt.Sprintf("%d× 高清重渲染 · %d × %d", scale, rev.Width*scale, rev.Height*scale))
	}
	return choices
}

func (e *studioExport) rasterScale() int {
	return max(1, slices.Index(e.rasterSizes(), e.rasterSize)+1)
}

func (e *studioExport) options() (workspace.ExportOptions, error) {
	preset := e.preset()
	path := strings.TrimSpace(e.path)
	if path == "" {
		return workspace.ExportOptions{}, errors.New("请输入导出文件路径。")
	}
	ext := filepath.Ext(path)
	if !strings.EqualFold(ext, "."+preset.format) || (preset.format == "inp" && ext != ".inp") {
		return workspace.ExportOptions{}, fmt.Errorf("文件扩展名应为 .%s。", preset.format)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return workspace.ExportOptions{}, err
	}
	snapshot := e.source.snapshot
	options := workspace.ExportOptions{
		Format: preset.format, Profile: preset.profile, Out: path, Revision: snapshot.Revision.ID,
		ExpectedRevision: &snapshot.Ref, ExpectedProjectID: e.source.head.ProjectID,
	}
	if e.motionPart != nil {
		options.MotionPart = e.motionPart.ID
	}
	if scale := e.rasterScale(); scale > 1 {
		options.RasterScale = scale
	}
	if preset.isInochi() {
		options.AllowControllerLoss = e.allowControllerLoss
		options.InochiRig = strings.TrimSpace(e.inochiRig)
		if e.stageZoom {
			options.InochiStageZoom = 2
		}
	}
	return options, nil
}

func (s *studio) chooseExportPath() {
	window, selection := s.window, s.export
	if window == nil || selection == nil || s.outputBusy {
		return
	}
	preset, path := selection.preset(), selection.path
	s.outputBusy = true
	go func() {
		chosen, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: window, Title: "选择导出路径", DefaultPath: path,
			Filters: []mygo.FileFilter{{Name: preset.label, Extensions: []string{preset.format}}},
		})
		window.Update(func() {
			defer s.refresh()
			if s.shut || s.export != selection {
				return
			}
			s.outputBusy = false
			if err != nil {
				selection.message = err.Error()
			} else if chosen != "" {
				selection.path, selection.message = chosen, ""
			}
		})
	}()
}

type outputJob struct {
	project    string
	options    workspace.ExportOptions
	report     *workspace.ExportReport
	reportPath string
}

func (j outputJob) run(ctx context.Context) (*workspace.ExportReport, error) {
	if j.report != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return j.report, workspace.SaveExportReport(j.reportPath, *j.report)
	}
	report, err := workspace.ExportFile(ctx, j.project, j.options)
	return &report, err
}

func (s *studio) writeOutput(job outputJob) {
	window, selection := s.window, s.export
	if window == nil || selection == nil || s.outputBusy {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.outputBusy, s.outputCancel, selection.message = true, cancel, ""
	go func() {
		defer cancel()
		report, err := job.run(ctx)
		window.Update(func() {
			defer s.refresh()
			if s.shut || s.export != selection {
				return
			}
			s.outputBusy, s.outputCancel = false, nil
			if errors.Is(err, os.ErrExist) {
				selection.message = "目标文件已存在。请选择一个新文件名。"
			} else if err != nil {
				selection.message = err.Error()
			} else {
				selection.report, selection.reportPath = report, job.reportPath
			}
		})
	}()
}

func (s *studio) exportInspector() {
	e := s.export
	ui.Text("导出").Style(style.FontSize(17), style.FontWeight(style.Bold))
	s.scroll("export-panel").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.Stretch), style.Gap(10)).Children(func() {
			source := e.source.snapshot.Revision
			property("源工程与版本", source.Brief.Title+" · "+source.ID)
			if e.report == nil {
				if e.motionPart != nil {
					property("PNG 运动部件", e.motionPart.Name)
					caption("保留部件在画布上的相对位置。").Style(style.Wrap(true))
				} else {
					labels := make([]string, 0, len(e.presets))
					for _, preset := range e.presets {
						labels = append(labels, preset.label)
					}
					previous := e.selected
					s.selectControl(&e.selected, labels, "导出格式", s.outputBusy, func() {
						if e.selected != previous {
							e.path, e.message = e.suggestPath(filepath.Dir(e.path)), ""
						}
					}).Style(style.Width(style.Percent(100)))

				}
				if e.preset().isInochi() {
					s.inochiRigInput()
				}
				if e.preset().format == "aseprite" {
					caption("按原生像素格导出，保留透明背景和独立图层。").Style(style.Wrap(true))
				}
				if choices := e.rasterSizes(); len(choices) > 1 {
					if !slices.Contains(choices, e.rasterSize) {
						e.rasterSize = choices[0]
					}
					dir := filepath.Dir(e.path)
					previous, suggested := e.rasterSize, e.suggestPath(dir)
					s.selectControl(&e.rasterSize, choices, "图像尺寸", s.outputBusy, func() {
						if e.rasterSize != previous && e.path == suggested {
							e.path = e.suggestPath(dir)
						}
					}).Style(style.Width(style.Percent(100)))

				}
				if e.preset().isInochi() {
					s.inochiStageInput()
				}
				caption("文件路径")
				s.textField("output-path", &e.path, "导出文件路径").Style(style.Width(style.Percent(100))).Style(style.Height(32)).Disabled(s.outputBusy)
				s.button("pick-output", "另选路径…", false).Disabled(s.outputBusy).OnClick(func() {
					defer s.refresh()
					s.chooseExportPath()
				})
			} else {
				s.showExportReport(*e.report)
				property("报告文件", e.reportPath)
			}
			if e.message != "" {
				ui.Text(e.message).Style(style.FontSize(12), style.TextColor(s.feedbackInk("#a72e27", "#ffb3a7")))
			} else if s.outputBusy {
				caption("正在处理导出…")
			}
		})
	})
	if e.report == nil {
		s.button("write-output", "导出文件", true).Disabled(s.outputBusy).OnClick(func() {
			defer s.refresh()
			options, err := e.options()
			if err != nil {
				e.message = err.Error()
			} else {
				s.writeOutput(outputJob{project: e.source.request.path, options: options})
			}
		})
	} else if e.reportPath == "" {
		s.button("write-report", "保存导出报告", true).Disabled(s.outputBusy).OnClick(func() {
			defer s.refresh()
			s.writeOutput(outputJob{report: e.report, reportPath: e.report.Path + ".json"})
		})
	}
	s.button("close-export", "关闭导出", false).Disabled(s.outputBusy).OnClick(func() {
		defer s.refresh()
		s.export = nil
	})
}

func (s *studio) showExportReport(report workspace.ExportReport) {
	property("已导出", report.Path)
	property("配置", report.Profile)
	if size := report.OutputPixels; size != nil {
		property("输出尺寸", fmt.Sprintf("%d × %d px", size[0], size[1]))
	}
	property("SHA-256", report.SHA256)
	if part := report.MotionPart; part != nil {
		property("运动部件", part.Name)
		b := part.Bounds
		property("素材范围", fmt.Sprintf("(%d, %d) · %d × %d px", b[0], b[1], b[2], b[3]))
	}
	if report.SVGReport != nil {
		property("矢量操作", fmt.Sprint(report.VectorCount))
		property("嵌入栅格操作", fmt.Sprint(len(report.RasterizedParts)))
	}
	if inochi := report.Inochi; inochi != nil {
		property("模型画布", fmt.Sprintf("%d × %d px", inochi.Canvas[0], inochi.Canvas[1]))
		property("Session 舞台采样", fmt.Sprintf("%d×", max(1, inochi.StageZoom)))
		property("运动部件", fmt.Sprint(len(inochi.Parts)))
		if len(inochi.Groups) > 0 {
			property("动作组", fmt.Sprint(len(inochi.Groups)))
		}
		property("动作参数", fmt.Sprint(inochi.Parameters))
		property("面捕映射", fmt.Sprint(inochi.Tracking))
		if count := len(inochi.Unassigned); count > 0 {
			property("未分配到部件的绘制操作", fmt.Sprint(count))
		}
	}
	if report.PSDReport != nil {
		property("PSD 绘画层", fmt.Sprint(len(report.Layers)))
		if len(report.PSDReport.Groups) > 0 {
			property("PSD 对象组", fmt.Sprint(len(report.PSDReport.Groups)))
		}
	}
}
