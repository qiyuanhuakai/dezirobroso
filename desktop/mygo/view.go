package main

import (
	"fmt"
	"image"
	"math"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
)

func caption(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(12).TextColor(c.Theme().TextMuted)
}

func button(c *ui.Context, key, text string, selected bool) ui.Element {
	return viewKit(c).Button(c.Key(key), uikit.ButtonOptions{Label: text, Selected: selected}).Height(32)
}

func (s *studio) workspaceView(c *ui.Context) {
	if s.stage != nil {
		s.stagePanel(c, s.stage)
		return
	}

	ui.Column(c).Fill().Children(func() {
		s.header(c)
		ui.Box(c).Height(1).WidthPercent(100).Background(c.Theme().Border)
		if s.raster != nil {
			s.rasterView(c)
			return
		}
		if s.animation != nil {
			s.animationView(c)
			return
		}
		if s.frame == nil {
			ui.Column(c).Grow(1).WidthPercent(100).Center().Gap(12).Children(func() {
				ui.Text(c, "打开绘画工程").FontSize(24).Bold()
				if s.outputBusy {
					caption(c, "正在打开文件…")
				} else if s.busy {
					caption(c, "正在读取工程…")
				} else if s.message != "" {
					caption(c, s.message).Wrap().MaxWidth(480)
				}
				if button(c, "open-empty", "选择工程目录", true).Disabled(s.busy || s.opening || s.outputBusy).Clicked() {
					s.chooseProject()
				}
			})
			return
		}
		ui.Row(c).Grow(1).MinHeight(0).WidthPercent(100).AlignItems(ui.Stretch).Children(func() {
			s.layerList(c)
			ui.Box(c).Width(1).Background(c.Theme().Border)
			ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				s.tools(c)
				s.referenceBar(c)
				s.canvas(c)
				s.status(c)
			})
			ui.Box(c).Width(1).Background(c.Theme().Border)
			s.inspector(c)
		})
	})
}

func (s *studio) header(c *ui.Context) {
	width, _ := c.Size()
	compact := s.frame != nil && width < 1360
	height, titleWidth := float32(61), width-1220
	if compact {
		height, titleWidth = 46, width-580
	}
	ui.Row(c).WidthPercent(100).Height(height).AlignItems(ui.Center).Padding(0, 18).Gap(10).Background(c.Theme().Surface).Children(func() {
		ui.Text(c, "dezirobroso").Font("Segoe UI").FontSize(17).Bold().TextColor(c.Theme().Accent)
		if s.frame != nil {
			ui.Box(c).Width(1).Height(21).Background(c.Theme().Border).Margin(0, 4)
			title := s.frame.snapshot.Revision.Brief.Title
			ui.Text(c, title).FontSize(17).Bold().MaxWidth(titleWidth).Clip().Tooltip(title)
		}
		ui.Spacer(c)
		if s.frame != nil {
			s.versions(c)
			if button(c, "refresh", "刷新", false).Disabled(s.edit != nil || s.restore != nil).Clicked() {
				s.load(s.request)
			}
		}
		if !compact {
			s.fileActions(c)
		}
		if s.frame != nil && button(c, "export", "导出", s.export != nil).
			Disabled(s.busy || s.outputBusy || s.opening || s.edit != nil || s.export != nil || s.restore != nil).Clicked() {
			s.beginExport(nil)
		}
		s.settingsButton(c)
	})
	if compact {
		ui.Row(c).FillWidth().Height(42).AlignItems(ui.Center).PaddingX(18).Gap(10).Background(c.Theme().Surface).Children(func() { s.fileActions(c) })
	}
}

func (s *studio) fileActions(c *ui.Context) {
	if button(c, "open", "打开工程", false).Disabled(s.opening || s.outputBusy || s.edit != nil || s.restore != nil).Clicked() {
		s.chooseProject()
	}
	if button(c, "open-ora", "打开 ORA", false).Disabled(s.busy || s.opening || s.outputBusy || s.edit != nil || s.restore != nil).Clicked() {
		s.chooseRaster()
	}
	if s.frame == nil && button(c, "open-inp", "Inochi2D", false).Disabled(!s.canOpenAnimation()).Clicked() {
		s.stageDialog("model")
	}
	if button(c, "open-animation", "打开像素动画", false).Disabled(!s.canOpenAnimation()).Clicked() {
		s.chooseAnimation()
	}
	if s.frame != nil {
		if button(c, "open-proposal", "打开候选", false).Disabled(!s.canReviewProposal()).Clicked() {
			s.chooseProposal()
		}
		label := "打开参考图"
		if s.reference != nil {
			label = "更换参考图"
		}
		if button(c, "open-reference", label, false).Disabled(!s.canChooseReference()).Clicked() {
			s.chooseReference()
		}
		s.diagnosticsHeader(c)
	}
}

func (s *studio) versions(c *ui.Context) {
	choices := []string{"最新版本"}
	for n := s.frame.head.Current.Number; n >= 1; n-- {
		choices = append(choices, fmt.Sprintf("r%03d", n))
	}
	selected := s.request.revision
	if selected == "" {
		selected = choices[0]
	}
	previous := selected
	selectControl(c.Key("revision"), &selected, choices, "版本", s.edit != nil || s.restore != nil).Width(117)
	if selected == previous || s.edit != nil || s.restore != nil {
		return
	}
	req := s.request
	req.scope = pilot.Scope{}
	req.baseline = ""
	req.revision = selected
	if selected == choices[0] {
		req.revision = ""
	}
	if req.mode == "diff" && req.revision == "r001" {
		req.mode = "full"
	}
	s.selection, s.isolated = pilot.Scope{}, false
	s.load(req)
}

func (s *studio) layerList(c *ui.Context) {
	ui.Column(c).Width(206).MinHeight(0).AlignItems(ui.Stretch).Padding(12, 10).Gap(8).Background(c.Theme().Surface).Children(func() {
		ui.Row(c).Gap(6).Children(func() {
			if button(c, "tree-layers", "绘画图层", !s.motionTree).Grow(1).Disabled(s.edit != nil).Clicked() {
				s.motionTree = false
			}
			if button(c, "tree-motion", "运动部件", s.motionTree).Grow(1).
				Disabled(s.edit != nil || len(s.frame.snapshot.Revision.MotionParts) == 0).Clicked() {
				s.motionTree = true
			}
		})
		ui.Scroll(c.Key("tree-list")).Grow(1).MinHeight(0).WidthPercent(100).Children(func() {
			ui.Column(c).WidthPercent(100).AlignItems(ui.Stretch).Gap(4).Children(func() {
				if s.motionTree {
					s.motionList(c)
					return
				}
				if button(c, "whole", "完整画稿", s.selection.ID == "").WidthPercent(100).
					Disabled(s.edit != nil || s.pickPending).Clicked() {
					s.selectObject(pilot.Scope{})
				}
				rev := s.frame.snapshot.Revision
				for i := len(rev.Layers) - 1; i >= 0; i-- {
					layer := rev.Layers[i]
					target := pilot.Scope{Kind: "layer", ID: layer.ID}
					ui.Row(c.Key("layer-row-" + layer.ID)).WidthPercent(100).Gap(4).Children(func() {
						marker := "›"
						if s.expanded[layer.ID] {
							marker = "⌄"
						}
						if button(c, "layer-expand-"+layer.ID, marker, false).Width(28).Label("展开 " + layer.Name).Clicked() {
							s.expanded[layer.ID] = !s.expanded[layer.ID]
						}
						name := layer.Name
						if name == "" {
							name = layer.ID
						}
						if layer.Locked {
							name = "锁定 · " + name
						}
						if button(c, "layer-"+layer.ID, name, s.selection == target).Grow(1).MinWidth(0).
							Disabled(s.edit != nil || s.pickPending).Clicked() {
							s.selectObject(target)
						}
					})
					if s.expanded[layer.ID] {
						for _, mark := range layer.Marks {
							target := pilot.Scope{Kind: "mark", ID: mark.ID}
							if button(c, "mark-"+mark.ID, mark.ID, s.selection == target).WidthPercent(100).
								Height(29).FontSize(11).Margin(0, 0, 0, 18).Disabled(s.edit != nil || s.pickPending).Clicked() {
								s.selectObject(target)
							}
						}
					}
				}
			})
		})
	})
}

func (s *studio) motionList(c *ui.Context) {
	parts := s.frame.snapshot.Revision.MotionParts
	for i := len(parts) - 1; i >= 0; i-- {
		part := parts[i]
		target := pilot.Scope{Kind: "motion", ID: part.ID}
		name := part.Name
		if !part.ExportEnabled {
			name += " · 关闭"
		}
		if button(c, "motion-"+part.ID, name, s.selection == target).WidthPercent(100).Disabled(s.pickPending).Clicked() {
			s.selectScope(target, part.ExportEnabled)
		}
	}
}

func (s *studio) selectObject(scope pilot.Scope) {
	s.selectScope(scope, scope.Kind != "motion")
}

func (s *studio) selectScope(scope pilot.Scope, canIsolate bool) {
	if s.edit != nil || s.restore != nil || s.pickPending {
		return
	}
	s.pickArmed = false
	s.selection = scope
	if s.isolated {
		req := s.request
		if !canIsolate || scope.ID == "" {
			s.isolated, req.scope = false, pilot.Scope{}
		} else {
			req.scope = scope
		}
		s.load(req)
	}
}

func (s *studio) tools(c *ui.Context) {
	ui.Row(c).WidthPercent(100).Height(50).AlignItems(ui.Center).Padding(0, 12).Gap(5).Background(c.Theme().Surface).Children(func() {
		edit := s.edit
		if edit != nil && edit.candidate != nil {
			if button(c, "candidate-full", "修改预览", !edit.showDiff && !edit.showLocal).Clicked() {
				edit.showDiff, edit.showLocal = false, false
			}
			if button(c, "candidate-diff", "修改差异", edit.showDiff).Clicked() {
				edit.showDiff, edit.showLocal = true, false
			}
			if edit.localReview != nil && s.activeReferenceImpact(edit) != nil &&
				button(c, "candidate-local-review", "局部对照", edit.showLocal).Clicked() {
				edit.showDiff, edit.showLocal = false, true
			}
		} else if edit != nil && edit.externalName == "" && !edit.layerLock {
			if edit.scaling != nil {
				scalingTools(c, edit)
			}
			s.regionTools(c, edit)
		} else if edit == nil && s.restore == nil {
			for _, mode := range []struct{ id, title string }{
				{"full", "合成"}, {"lineart", "线稿"}, {"base", "底色"}, {"layout", "构图"}, {"diff", "版本差异"},
			} {
				disabled := mode.id == "diff" && s.frame.snapshot.Revision.Parent == ""
				if button(c, "mode-"+mode.id, mode.title, s.request.mode == mode.id).Disabled(disabled).Clicked() {
					s.isolated = false
					req := s.request
					req.mode, req.scope = mode.id, pilot.Scope{}
					s.load(req)
				}
			}
		}
		s.swatchControl(c)
		ui.Spacer(c)
		if edit != nil && edit.showLocal {
			return
		}
		if button(c, "zoom-out", "−", false).Width(30).Label("缩小").Clicked() {
			s.zoom = max(.35, s.zoom/1.25)
		}
		if button(c, "fit", fmt.Sprintf("%d%%", int(math.Round(float64(s.zoom*100)))), false).
			Width(72).Label("适应画布").Clicked() {
			s.fit()
		}
		if button(c, "zoom-in", "+", false).Width(30).Label("放大").Clicked() {
			s.zoom = min(5, s.zoom*1.25)
		}
	})
}

func (s *studio) fit() { s.zoom, s.pan = 1, ui.Point{} }

func (s *studio) canvas(c *ui.Context) {
	if edit := s.edit; edit != nil && edit.showLocal && edit.localReview != nil && s.activeReferenceImpact(edit) != nil {
		s.localReferenceCanvas(c, edit.localReview)
		return
	}
	box := ui.Box(c.Key("canvas")).Grow(1).MinHeight(0).WidthPercent(100).Background(c.Theme().Background).Clip().Label("绘画画布")
	s.canvasViewport = box.Bounds()
	edit := s.edit
	swatch := s.activeSwatch()
	var draft *pathDraft
	if edit != nil && edit.candidate == nil && !edit.pending && !edit.conflicted && !edit.region.choosing {
		draft = edit.path
	}
	if edit != nil && edit.region.choosing {
		canvas := box.Bounds()
		box.Cursor(ui.CursorCrosshair).HandleInput(func(ev ui.InputEvent) bool { return s.regionInput(edit, canvas, ev) })
	} else if edit.choosingScaleOrigin() {
		canvas := box.Bounds()
		box.Cursor(ui.CursorCrosshair).HandleInput(func(ev ui.InputEvent) bool { return s.scaleOriginInput(edit, canvas, ev) })
	} else if draft != nil {
		canvas := box.Bounds()
		box.HandleInput(func(ev ui.InputEvent) bool { return s.pathInput(draft, canvas, ev) })
	} else if swatch != nil && swatch.sampling {
		canvas := box.Bounds()
		box.Cursor(ui.CursorCrosshair).HandleInput(func(ev ui.InputEvent) bool { return s.swatchInput(swatch, canvas, ev) })
	} else if s.pickArmed {
		canvas := box.Bounds()
		box.Cursor(ui.CursorCrosshair).HandleInput(func(ev ui.InputEvent) bool { return s.pickInput(canvas, ev) })
	} else if dx, dy, dragging := box.Dragged(); dragging {
		s.pan.X += dx
		s.pan.Y += dy
	}
	bitmap, pixels, zoom, pan := s.bitmap, s.frame.image, s.zoom, s.pan
	reference := s.activeReference()
	showReference := reference != nil && reference.mode != referenceDraft
	if edit != nil && edit.candidate != nil {
		bitmap, pixels = edit.bitmap, edit.candidate.after
		if edit.showDiff {
			bitmap = edit.diffBitmap
			showReference = false
		}
	}
	if swatch != nil {
		swatch.measure(reference, pixels)
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		doc, scale := documentRect(r, pixels.Bounds(), zoom, pan)
		if scale <= 0 {
			return
		}
		p.Clip(r, 0, func() {
			p.Fill(ui.Rect{X: doc.X - 1, Y: doc.Y - 1, W: doc.W + 2, H: doc.H + 2}, p.Theme().Border, 0)
			if swatch != nil {
				swatch.draw(p, reference, doc, scale, bitmap)
				return
			}
			checker(p, doc, scale)
			if showReference {
				reference.draw(p, doc, bitmap)
			} else {
				p.Image(bitmap, doc, ui.FillBox)
			}
			s.drawDiagnosticFocus(p, doc, scale)
			if draft != nil {
				draft.draw(p, doc, scale)
			}
			if edit != nil {
				s.drawReferenceImpact(p, doc, scale, edit)
				edit.region.draw(p, doc, scale)
				if edit.scaling != nil && edit.candidate == nil {
					if origin, valid := edit.scaling.origin(); valid {
						drawScaleOrigin(p, origin, doc, scale)
					}
				}
			}
		})
	})
}

func documentRect(canvas ui.Rect, bounds image.Rectangle, zoom float32, pan ui.Point) (ui.Rect, float32) {
	width, height := float32(bounds.Dx()), float32(bounds.Dy())
	scale := min((canvas.W-38)/width, (canvas.H-38)/height) * zoom
	w, h := width*scale, height*scale
	return ui.Rect{X: canvas.X + (canvas.W-w)/2 + pan.X, Y: canvas.Y + (canvas.H-h)/2 + pan.Y, W: w, H: h}, scale
}

func canvasPixel(canvas ui.Rect, bounds image.Rectangle, zoom float32, pan ui.Point, x, y float32) (image.Point, bool) {
	doc, scale := documentRect(ui.Rect{W: canvas.W, H: canvas.H}, bounds, zoom, pan)
	if scale <= 0 || x < doc.X || y < doc.Y || x >= doc.X+doc.W || y >= doc.Y+doc.H {
		return image.Point{}, false
	}
	at := bounds.Min.Add(image.Pt(int((x-doc.X)/scale), int((y-doc.Y)/scale)))
	return at, at.In(bounds)
}

func checker(p *ui.Painter, doc ui.Rect, scale float32) {
	// The checkerboard is a display aid. It occupies no document pixels.
	p.Fill(doc, ui.Hex("#313842"), 0)
	size := 20 * scale
	for y, row := float32(0), 0; y < doc.H; y, row = y+size, row+1 {
		for x := float32(row%2) * size; x < doc.W; x += 2 * size {
			p.Fill(ui.Rect{X: doc.X + x, Y: doc.Y + y, W: min(size, doc.W-x), H: min(size, doc.H-y)}, ui.Hex("#39414c"), 0)
		}
	}
}

func (s *studio) status(c *ui.Context) {
	ui.Row(c).WidthPercent(100).Height(31).AlignItems(ui.Center).Padding(0, 10).Gap(10).Background(c.Theme().Surface).Children(func() {
		caption(c, s.frame.snapshot.Revision.ID)
		bounds := s.frame.image.Bounds()
		caption(c, fmt.Sprintf("%d × %d px", bounds.Dx(), bounds.Dy()))
		if edit := s.edit; edit != nil && edit.candidate != nil {
			caption(c, fmt.Sprintf("修改预览 · %d 个差异像素", edit.candidate.diff.Changed))
		} else if s.frame.diff != nil {
			caption(c, fmt.Sprintf("基线 %s · %d 个差异像素", s.frame.baseline, s.frame.diff.Changed))
		}
		ui.Spacer(c)
		if s.pickPending {
			caption(c, "正在查找笔画…")
		} else if s.busy {
			caption(c, "正在读取版本…")
		} else if s.referenceLoading {
			caption(c, "正在读取参考图…")
		} else if s.diagnosticsLoading {
			caption(c, "正在读取诊断报告…")
		} else if s.restore != nil && s.restore.pending {
			caption(c, "正在恢复旧版…")
		} else if s.edit != nil && s.edit.pending {
			caption(c, "正在处理修改…")
		} else if s.edit != nil && s.edit.region.choosing {
			caption(c, "拖动以框选允许区")
		} else if s.edit.choosingScaleOrigin() {
			caption(c, "点击画布以指定固定点")
		} else if swatch := s.activeSwatch(); swatch != nil && swatch.sampling {
			caption(c, "点击原图取色")
		} else if s.pickArmed {
			caption(c, "点击画稿以选中笔画")
		} else if s.message != "" {
			caption(c, s.message).Clip()
		} else if ref := s.activeReference(); ref != nil && ref.mode != referenceDraft && (s.edit == nil || !s.edit.showDiff) {
			caption(c, "参考图 · "+ref.name).Clip()
		} else {
			caption(c, "拖动画布可平移")
		}
	})
}

func (s *studio) inspector(c *ui.Context) {
	ui.Column(c).Width(216).MinHeight(0).AlignItems(ui.Stretch).Padding(15, 13).Gap(12).Background(c.Theme().Surface).Children(func() {
		if swatch := s.activeSwatch(); swatch != nil {
			s.swatchInspector(c, swatch)
			return
		}
		if s.restore != nil {
			s.restoreInspector(c)
			return
		}
		if s.edit != nil {
			s.editInspector(c)
			return
		}
		if s.export != nil {
			s.exportInspector(c)
			return
		}
		if s.diagnostics != nil && s.diagnostics.panel {
			s.diagnosticsInspector(c)
			return
		}
		ui.Text(c, "属性").FontSize(15).Bold()
		s.pickControl(c)
		if s.request.mode == "diff" && s.frame.diff != nil {
			s.comparisonBaseline(c)
			if s.frame.snapshot.Ref == s.frame.head.Current &&
				button(c, "restore-baseline", "恢复此基线", false).Disabled(!s.canRestore()).Clicked() {
				s.beginRestore()
			}
			if s.frame.request == s.request {
				workflowImpactPanel(c, "comparison", s.frame.impact, s.frame.snapshot.Revision.Layers, &s.comparisonImpactExpanded)
			}
		}
		rev := s.frame.snapshot.Revision
		switch s.selection.Kind {
		case "":
			ui.Text(c, rev.Brief.Title).FontSize(18).Bold().Wrap()
			property(c, "绘画图层", fmt.Sprint(len(rev.Layers)))
			property(c, "运动部件", fmt.Sprint(len(rev.MotionParts)))
			property(c, "版本", rev.ID)
			if restore := s.frame.snapshot.Restore; restore != nil {
				property(c, "恢复自", fmt.Sprintf("r%03d", restore.Request.Source.Number))
			}
		case "motion":
			s.motionProperties(c)
		case "shape":
			s.shapeProperties(c)
		default:
			s.objectProperties(c)
		}
	})
}

func (s *studio) comparisonBaseline(c *ui.Context) {
	const previous = "上一版"
	choices := []string{previous}
	for n := s.frame.snapshot.Ref.Number - 2; n >= 1; n-- {
		choices = append(choices, fmt.Sprintf("r%03d", n))
	}
	selected := s.request.baseline
	if selected == "" {
		selected = previous
	}
	before := selected
	ui.Column(c).Gap(4).Children(func() {
		caption(c, "比较基线")
		selectControl(c.Key("comparison-baseline"), &selected, choices, "选择比较基线", s.busy || len(choices) == 1).WidthPercent(100)
	})
	if selected != before && !s.busy {
		req := s.request
		req.baseline = selected
		if selected == previous {
			req.baseline = ""
		}
		s.load(req)
	}
}

func property(c *ui.Context, label, value string) {
	if value == "" {
		return
	}
	ui.Column(c).Gap(2).Children(func() {
		caption(c, label)
		ui.Text(c, value).FontSize(12).Wrap()
	})
}

func (s *studio) objectProperties(c *ui.Context) {
	rev := s.frame.snapshot.Revision
	object, err := rev.ScopeObject(s.selection)
	if err != nil {
		caption(c, err.Error()).Wrap()
		return
	}
	name := object.Name
	if name == "" {
		name = object.ID
	}
	ui.Text(c, name).FontSize(17).Bold().Wrap()
	if object.Name != "" {
		property(c, "图层 ID", object.ID)
	}
	if object.Kind == "layer" {
		property(c, "绘制操作", fmt.Sprint(len(object.MarkIDs)))
	} else {
		property(c, "所属图层", object.LayerID)
		property(c, "颜色", object.Color)
	}
	s.shapeLink(c, "源形状", object.SourceShape)
	s.shapeLink(c, "遮罩", object.ClipShape)
	if object.ManualPath {
		property(c, "编辑状态", "含手工精修")
	}
	if object.ReferenceOnly {
		property(c, "图层状态", "参考资料")
	} else if object.Kind == "layer" || object.Locked {
		property(c, "图层状态", layerLockStatus(object.Locked))
	}
	if s.canEdit(object, "set_layer_lock") {
		label := "锁定图层"
		if object.Locked {
			label = "解锁图层"
		}
		if button(c, "set-layer-lock", label, false).Clicked() {
			s.beginLayerLock(object)
		}
	}
	if object.StrokeWidth > 0 {
		width := fmt.Sprint(object.StrokeWidth)
		property(c, "线宽", width+" px")
		if s.canEdit(object, "set_stroke_width") && button(c, "stroke-width", "修改线宽", true).Clicked() {
			s.edit = &studioEdit{base: s.frame, object: object, strokeWidth: &width}
			s.message = ""
		}
	}
	if s.canEdit(object, "set_material_rgb") && button(c, "recolor", "修改"+paintColorLabel(object.Stage), true).Clicked() {
		s.edit = &studioEdit{base: s.frame, object: object, color: object.Color}
		s.message = ""
	}
	s.translationButton(c, object)
	s.scalingButton(c, object)
	s.isolateButton(c)
}

func (s *studio) shapeLink(c *ui.Context, relation, id string) {
	if id == "" {
		return
	}
	ui.Column(c).Gap(3).WidthPercent(100).Children(func() {
		caption(c, relation)
		if button(c, "shape-link-"+relation, id, false).WidthPercent(100).
			Label("检查" + relation + " " + id).Disabled(s.busy).Clicked() {
			s.selectObject(pilot.Scope{Kind: "shape", ID: id})
		}
	})
}

func (s *studio) shapeProperties(c *ui.Context) {
	rev := s.frame.snapshot.Revision
	object, err := rev.ScopeObject(s.selection)
	if err != nil {
		caption(c, err.Error()).Wrap()
		return
	}
	ui.Text(c, object.ID).FontSize(17).Bold().Wrap()
	property(c, "关联绘制", fmt.Sprint(len(object.Uses)))
	if object.Locked {
		caption(c, "此形状受关联绘制的图层锁定保护。").Wrap()
	}
	if s.canEdit(object, "set_path") && button(c, "reshape", "修改轮廓", true).Clicked() {
		draft, err := newPathDraft(rev.Shapes[object.ID].Path)
		if err != nil {
			s.message = err.Error()
		} else {
			s.edit = &studioEdit{base: s.frame, object: object, path: draft}
			s.message = ""
		}
	}
	s.translationButton(c, object)
	s.scalingButton(c, object)
	s.isolateButton(c)
	ui.Scroll(c.Key("shape-uses")).Grow(1).MinHeight(0).WidthPercent(100).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			for _, use := range object.Uses {
				relation := "遮罩"
				if use.Geometry {
					relation = "轮廓"
				}
				if use.Geometry && use.Mask {
					relation = "轮廓与遮罩"
				}
				property(c, relation, use.MarkID)
			}
		})
	})
}

func (s *studio) isolateButton(c *ui.Context) {
	label := "隔离查看"
	if s.selection.Kind == "motion" {
		label = "查看部件素材"
	}
	if s.isolated {
		label = "返回全图"
	}
	if button(c, "isolate", label, s.isolated).Clicked() {
		s.isolated = !s.isolated
		req := s.request
		req.mode, req.scope = "full", pilot.Scope{}
		if s.isolated {
			req.scope = s.selection
		}
		s.load(req)
	}
}

func (s *studio) motionProperties(c *ui.Context) {
	parts := s.frame.snapshot.Revision.MotionParts
	for _, part := range parts {
		if part.ID != s.selection.ID {
			continue
		}
		ui.Text(c, part.Name).FontSize(17).Bold().Wrap()
		property(c, "部件 ID", part.ID)
		property(c, "绘制操作", fmt.Sprint(len(part.Marks)))
		status := "启用"
		if !part.ExportEnabled {
			status = "关闭"
		}
		property(c, "运动导出", status)
		if part.Clip != nil {
			for _, target := range parts {
				if target.ID == part.Clip.TargetPartID {
					property(c, "动态裁剪目标", target.Name)
					break
				}
			}
			if part.ExportEnabled {
				caption(c, "素材保留裁剪范围外的像素，用于绑定时的动态裁剪。").Wrap()
			}
		}
		if part.ExportEnabled {
			s.isolateButton(c)
			if button(c, "export-motion-png", "导出部件 PNG", false).
				Disabled(s.busy || s.frame.request != s.request || s.opening || s.outputBusy).Clicked() {
				s.beginExport(&part)
			}
		}
		return
	}
}
