package main

import (
	"fmt"
	"image"
	"math"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
)

func caption(text string) ui.Element {
	return ui.Text(text).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
}

func (s *studio) button(key, text string, selected bool) ui.Element {
	return s.kit.Button(ui.Current(), uikit.ButtonOptions{Label: text, Selected: selected}).
		Key(key).Style(style.Padding(0, 7), style.MinWidth(0))
}

func (s *studio) workspaceView() {
	if s.stage != nil {
		s.stagePanel(s.stage)
		return
	}
	if s.replay != nil {
		s.replayView()
		return
	}

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		s.header()
		ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))
		if s.raster != nil {
			s.rasterView()
			return
		}
		if s.animation != nil {
			s.animationView()
			return
		}
		if s.frame == nil {
			ui.Column().Style(style.Grow(1), style.Width(style.Percent(100)), style.Align(style.Center), style.Justify(style.Center), style.Gap(12)).Children(func() {
				ui.Text("打开绘画工程").Style(style.FontSize(24), style.FontWeight(style.Bold))
				if s.outputBusy {
					caption("正在打开文件…")
				} else if s.busy {
					caption("正在读取工程…")
				} else if s.message != "" {
					caption(s.message).Style(style.Wrap(true), style.MaxWidth(480))
				}
				s.button("open-empty", "选择工程目录", true).Disabled(s.busy || s.opening || s.outputBusy).OnClick(func() {
					defer s.refresh()
					s.chooseProject()
				})
			})
			return
		}
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)), style.Align(style.Stretch)).Children(func() {
			s.layerList()
			ui.Box().Style(style.Width(1), style.Background(style.Palette.Border))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
				s.tools()
				s.referenceBar()
				s.canvas()
				s.status()
			})
			ui.Box().Style(style.Width(1), style.Background(style.Palette.Border))
			s.inspector()
		})
	})
}

// Use the theme's compiled button recipe without editor-specific sizing.
func (s *studio) headerButton(key, label string, active bool) ui.Element {
	return s.headerKit.Button(ui.Current(), controls.ButtonOptions{Label: label, Primary: active}).Key(key)
}

func (s *studio) header() {
	width := ui.Current().Size().Peek().Width
	compact := s.frame != nil && width < 1360
	height, titleWidth := float32(61), width-1220
	if compact {
		height, titleWidth = 46, width-580
	}
	ui.Row().Style(style.Width(style.Percent(100)), style.Height(height), style.Align(style.Center), style.Padding(0, 18), style.Gap(10), s.headerBackground()).Children(func() {
		ui.Text("dezirobroso").Style(style.Font("Segoe UI"), style.FontSize(17), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent))
		if s.frame != nil {
			ui.Box().Style(style.Width(1), style.Height(21), style.Background(style.Palette.Border), style.Margin(0, 4))
			title := s.frame.snapshot.Revision.Brief.Title
			ui.Text(title).Style(style.FontSize(17), style.FontWeight(style.Bold), style.MaxWidth(titleWidth), style.Overflow(style.Clip)).Tooltip(title)
		}
		ui.Spacer()
		if s.frame != nil {
			s.versions()
			s.headerButton("refresh", "刷新", false).Disabled(s.edit != nil || s.restore != nil).OnClick(func() {
				defer s.refresh()
				s.load(s.request)
			})
		}
		if !compact {
			s.fileActions()
		}
		if s.frame != nil {
			s.headerButton("export", "导出", s.export != nil).
				Disabled(s.busy || s.outputBusy || s.opening || s.edit != nil || s.export != nil || s.restore != nil).OnClick(func() {
				defer s.refresh()
				s.beginExport(nil)
			})
		}
		s.settingsButton()
	})
	if compact {
		ui.Row().Style(style.Width(style.Fill), style.Height(42), style.Align(style.Center), style.Padding(0, 18, 0, 18), style.Gap(10), s.headerBackground()).Children(func() { s.fileActions() })
	}
}

func (s *studio) fileActions() {
	s.headerButton("open", "打开工程", false).Disabled(s.opening || s.outputBusy || s.edit != nil || s.restore != nil).OnClick(func() {
		defer s.refresh()
		s.chooseProject()
	})
	s.headerButton("open-ora", "打开 ORA", false).Disabled(s.busy || s.opening || s.outputBusy || s.edit != nil || s.restore != nil).OnClick(func() {
		defer s.refresh()
		s.chooseRaster()
	})
	if s.frame == nil {
		s.headerButton("open-inp", "Inochi2D", false).Disabled(!s.canOpenAnimation()).OnClick(func() {
			defer s.refresh()
			s.stageDialog("model")
		})
	}
	s.headerButton("open-animation", "打开像素动画", false).Disabled(!s.canOpenAnimation()).OnClick(func() {
		defer s.refresh()
		s.chooseAnimation()
	})
	if s.frame != nil {
		s.headerButton("open-replay", "绘画回放", s.replay != nil).Disabled(!s.canOpenReplay()).OnClick(func() {
			defer s.refresh()
			s.openReplay()
		})
		s.headerButton("open-proposal", "打开候选", false).Disabled(!s.canReviewProposal()).OnClick(func() {
			defer s.refresh()
			s.chooseProposal()
		})
		label := "打开参考图"
		if s.reference != nil {
			label = "更换参考图"
		}
		s.headerButton("open-reference", label, false).Disabled(!s.canChooseReference()).OnClick(func() {
			defer s.refresh()
			s.chooseReference()
		})
		s.diagnosticsHeader()
	}
}

func (s *studio) versions() {
	choices := []string{"最新版本"}
	for n := s.frame.head.Current.Number; n >= 1; n-- {
		choices = append(choices, fmt.Sprintf("r%03d", n))
	}
	selected := s.request.revision
	if selected == "" {
		selected = choices[0]
	}
	previous := selected
	s.selectControl(&selected, choices, "版本", s.edit != nil || s.restore != nil, func() {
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
	}).Style(style.Width(117))

}

func (s *studio) layerList() {
	ui.Column().Style(style.Width(206), style.MinHeight(0), style.Align(style.Stretch), style.Padding(12, 10), style.Gap(8), s.chrome()).Children(func() {
		ui.Row().Style(style.Gap(6)).Children(func() {
			s.button("tree-layers", "绘画图层", !s.motionTree).Style(style.Grow(1)).Disabled(s.edit != nil).OnClick(func() {
				defer s.refresh()
				s.motionTree = false
			})
			s.button("tree-motion", "运动部件", s.motionTree).Style(style.Grow(1)).
				Disabled(s.edit != nil || len(s.frame.snapshot.Revision.MotionParts) == 0).OnClick(func() {
				defer s.refresh()
				s.motionTree = true
			})
		})
		s.scroll("tree-list").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.Stretch), style.Gap(4)).Children(func() {
				if s.motionTree {
					s.motionList()
					return
				}
				s.button("whole", "完整画稿", s.selection.ID == "").Style(style.Width(style.Percent(100))).
					Disabled(s.edit != nil || s.pickPending).OnClick(func() {
					defer s.refresh()
					s.selectObject(pilot.Scope{})
				})
				rev := s.frame.snapshot.Revision
				for i := len(rev.Layers) - 1; i >= 0; i-- {
					layer := rev.Layers[i]
					target := pilot.Scope{Kind: "layer", ID: layer.ID}
					ui.Row().Key("layer-row-"+layer.ID).Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
						marker := "›"
						if s.expanded[layer.ID] {
							marker = "⌄"
						}
						s.button("layer-expand-"+layer.ID, marker, false).Style(style.Width(28), style.Padding(0)).Label("展开 " + layer.Name).OnClick(func() {
							defer s.refresh()
							s.expanded[layer.ID] = !s.expanded[layer.ID]
						})
						name := layer.Name
						if name == "" {
							name = layer.ID
						}
						if layer.Locked {
							name = "锁定 · " + name
						}
						s.button("layer-"+layer.ID, name, s.selection == target).Tooltip(name).Style(style.Grow(1), style.MinWidth(0)).
							Disabled(s.edit != nil || s.pickPending).OnClick(func() {
							defer s.refresh()
							s.selectObject(target)
						})
					})
					if s.expanded[layer.ID] {
						for _, mark := range layer.Marks {
							target := pilot.Scope{Kind: "mark", ID: mark.ID}
							s.button("mark-"+mark.ID, mark.ID, s.selection == target).Style(style.Width(style.Percent(100)), style.Height(29), style.FontSize(11), style.Margin(0, 0, 0, 18)).Disabled(s.edit != nil || s.pickPending).OnClick(func() {
								defer s.refresh()
								s.selectObject(target)
							})
						}
					}
				}
			})
		})
	})
}

func (s *studio) motionList() {
	parts := s.frame.snapshot.Revision.MotionParts
	for i := len(parts) - 1; i >= 0; i-- {
		part := parts[i]
		target := pilot.Scope{Kind: "motion", ID: part.ID}
		name := part.Name
		if !part.ExportEnabled {
			name += " · 关闭"
		}
		s.button("motion-"+part.ID, name, s.selection == target).Style(style.Width(style.Percent(100))).Disabled(s.pickPending).OnClick(func() {
			defer s.refresh()
			s.selectScope(target, part.ExportEnabled)
		})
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

func (s *studio) tools() {
	ui.Row().Style(style.Width(style.Percent(100)), style.Height(50), style.Align(style.Center), style.Padding(0, 12), style.Gap(5), s.chrome()).Children(func() {
		edit := s.edit
		if edit != nil && edit.candidate != nil {
			s.button("candidate-full", "修改预览", !edit.showDiff && !edit.showLocal).OnClick(func() {
				defer s.refresh()
				edit.showDiff, edit.showLocal = false, false
			})
			s.button("candidate-diff", "修改差异", edit.showDiff).OnClick(func() {
				defer s.refresh()
				edit.showDiff, edit.showLocal = true, false
			})
			if edit.localReview != nil && s.activeReferenceImpact(edit) != nil {
				s.button("candidate-local-review", "局部对照", edit.showLocal).OnClick(func() {
					defer s.refresh()
					edit.showDiff, edit.showLocal = false, true
				})
			}
		} else if edit != nil && edit.externalName == "" && !edit.layerLock {
			if edit.scaling != nil {
				s.scalingTools(edit)
			}
			s.regionTools(edit)
		} else if edit == nil && s.restore == nil {
			for _, mode := range []struct{ id, title string }{
				{"full", "合成"}, {"lineart", "线稿"}, {"base", "底色"}, {"layout", "构图"}, {"diff", "版本差异"},
			} {
				disabled := mode.id == "diff" && s.frame.snapshot.Revision.Parent == ""
				s.button("mode-"+mode.id, mode.title, s.request.mode == mode.id).Disabled(disabled).OnClick(func() {
					defer s.refresh()
					s.isolated = false
					req := s.request
					req.mode, req.scope = mode.id, pilot.Scope{}
					s.load(req)
				})
			}
		}
		s.swatchControl()
		ui.Spacer()
		if edit != nil && edit.showLocal {
			return
		}
		s.button("zoom-out", "−", false).Style(style.Width(30)).Label("缩小").OnClick(func() {
			defer s.refresh()
			s.zoom = max(.35, s.zoom/1.25)
		})
		s.button("fit", fmt.Sprintf("%d%%", int(math.Round(float64(s.zoom*100)))), false).
			Style(style.Width(72)).Label("适应画布").OnClick(func() {
			defer s.refresh()
			s.fit()
		})
		s.button("zoom-in", "+", false).Style(style.Width(30)).Label("放大").OnClick(func() {
			defer s.refresh()
			s.zoom = min(5, s.zoom*1.25)
		})
	})
}

func (s *studio) fit() { s.zoom, s.pan = 1, ui.Point{} }

func (s *studio) canvas() {
	if edit := s.edit; edit != nil && edit.showLocal && edit.localReview != nil && s.activeReferenceImpact(edit) != nil {
		s.localReferenceCanvas(edit.localReview)
		return
	}
	box := ui.Box().Key("canvas").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)), style.Background(style.Palette.Background), style.Overflow(style.Clip)).Label("绘画画布")

	edit := s.edit
	swatch := s.activeSwatch()
	var draft *pathDraft
	if edit != nil && edit.candidate == nil && !edit.pending && !edit.conflicted && !edit.region.choosing {
		draft = edit.path
	}
	if edit != nil && edit.region.choosing {
		s.pointer(box.Style(style.Cursor(style.CursorCrosshair)), func(ev ui.PointerEvent) bool { return s.regionInput(edit, box.Bounds(), ev) })
	} else if edit.choosingScaleOrigin() {
		s.pointer(box.Style(style.Cursor(style.CursorCrosshair)), func(ev ui.PointerEvent) bool { return s.scaleOriginInput(edit, box.Bounds(), ev) })
	} else if draft != nil {
		s.pointer(box, func(ev ui.PointerEvent) bool { return s.pathInput(draft, box.Bounds(), ev) })
	} else if swatch != nil && swatch.sampling {
		s.pointer(box.Style(style.Cursor(style.CursorCrosshair)), func(ev ui.PointerEvent) bool { return s.swatchInput(swatch, box.Bounds(), ev) })
	} else if s.pickArmed {
		s.pointer(box.Style(style.Cursor(style.CursorCrosshair)), func(ev ui.PointerEvent) bool { return s.pickInput(box.Bounds(), ev) })
	} else {
		s.panCanvas(box, &s.pan)
	}

	bitmap, pixels := s.bitmap, s.frame.image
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
	s.editorCanvas = box
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		s.canvasViewport = r
		doc, scale := documentRect(r, pixels.Bounds(), s.zoom, s.pan)
		if scale <= 0 {
			return
		}
		p.Clip(r, 0, func() {
			p.Fill(ui.Rect{X: doc.X - 1, Y: doc.Y - 1, W: doc.W + 2, H: doc.H + 2}, p.Theme().Border, 0)
			if swatch != nil {
				swatch.measure(reference, pixels)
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
	p.Fill(doc, style.Hex("#313842"), 0)
	size := 20 * scale
	for y, row := float32(0), 0; y < doc.H; y, row = y+size, row+1 {
		for x := float32(row%2) * size; x < doc.W; x += 2 * size {
			p.Fill(ui.Rect{X: doc.X + x, Y: doc.Y + y, W: min(size, doc.W-x), H: min(size, doc.H-y)}, style.Hex("#39414c"), 0)
		}
	}
}

func (s *studio) status() {
	ui.Row().Style(style.Width(style.Percent(100)), style.Height(31), style.Align(style.Center), style.Padding(0, 10), style.Gap(10), s.chrome()).Children(func() {
		caption(s.frame.snapshot.Revision.ID)
		bounds := s.frame.image.Bounds()
		caption(fmt.Sprintf("%d × %d px", bounds.Dx(), bounds.Dy()))
		if edit := s.edit; edit != nil && edit.candidate != nil {
			caption(fmt.Sprintf("修改预览 · %d 个差异像素", edit.candidate.diff.Changed))
		} else if s.frame.diff != nil {
			caption(fmt.Sprintf("基线 %s · %d 个差异像素", s.frame.baseline, s.frame.diff.Changed))
		}
		ui.Spacer()
		if s.pickPending {
			caption("正在查找笔画…")
		} else if s.busy {
			caption("正在读取版本…")
		} else if s.referenceLoading {
			caption("正在读取参考图…")
		} else if s.diagnosticsLoading {
			caption("正在读取诊断报告…")
		} else if s.restore != nil && s.restore.pending {
			caption("正在恢复旧版…")
		} else if s.edit != nil && s.edit.pending {
			caption("正在处理修改…")
		} else if s.edit != nil && s.edit.region.choosing {
			caption("拖动以框选允许区")
		} else if s.edit.choosingScaleOrigin() {
			caption("点击画布以指定固定点")
		} else if swatch := s.activeSwatch(); swatch != nil && swatch.sampling {
			caption("点击原图取色")
		} else if s.pickArmed {
			caption("点击画稿以选中笔画")
		} else if s.message != "" {
			caption(s.message).Style(style.Overflow(style.Clip))
		} else if ref := s.activeReference(); ref != nil && ref.mode != referenceDraft && (s.edit == nil || !s.edit.showDiff) {
			caption("参考图 · " + ref.name).Style(style.Overflow(style.Clip))
		} else {
			caption("拖动画布可平移")
		}
	})
}

func (s *studio) inspector() {
	ui.Column().Style(style.Width(216), style.MinHeight(0), style.Align(style.Stretch), style.Padding(15, 13), style.Gap(12), s.chrome()).Children(func() {
		if swatch := s.activeSwatch(); swatch != nil {
			s.swatchInspector(swatch)
			return
		}
		if s.restore != nil {
			s.restoreInspector()
			return
		}
		if s.edit != nil {
			s.editInspector()
			return
		}
		if s.export != nil {
			s.exportInspector()
			return
		}
		if s.diagnostics != nil && s.diagnostics.panel {
			s.diagnosticsInspector()
			return
		}
		ui.Text("属性").Style(style.FontSize(15), style.FontWeight(style.Bold))
		s.pickControl()
		if s.request.mode == "diff" && s.frame.diff != nil {
			s.comparisonBaseline()
			if s.frame.snapshot.Ref == s.frame.head.Current {
				s.button("restore-baseline", "恢复此基线", false).Disabled(!s.canRestore()).OnClick(func() {
					defer s.refresh()
					s.beginRestore()
				})
			}
			if s.frame.request == s.request {
				s.workflowImpactPanel("comparison", s.frame.impact, s.frame.snapshot.Revision.Layers, &s.comparisonImpactExpanded)
			}
		}
		rev := s.frame.snapshot.Revision
		switch s.selection.Kind {
		case "":
			ui.Text(rev.Brief.Title).Style(style.FontSize(18), style.FontWeight(style.Bold))
			property("绘画图层", fmt.Sprint(len(rev.Layers)))
			property("运动部件", fmt.Sprint(len(rev.MotionParts)))
			property("版本", rev.ID)
			if restore := s.frame.snapshot.Restore; restore != nil {
				property("恢复自", fmt.Sprintf("r%03d", restore.Request.Source.Number))
			}
		case "motion":
			s.motionProperties()
		case "shape":
			s.shapeProperties()
		default:
			s.objectProperties()
		}
	})
}

func (s *studio) comparisonBaseline() {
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
	ui.Column().Style(style.Gap(4)).Children(func() {
		caption("比较基线")
		s.selectControl(&selected, choices, "选择比较基线", s.busy || len(choices) == 1, func() {
			if selected != before && !s.busy {
				req := s.request
				req.baseline = selected
				if selected == previous {
					req.baseline = ""
				}
				s.load(req)
			}
		}).Style(style.Width(style.Percent(100)))
	})

}

func property(label, value string) {
	if value == "" {
		return
	}
	ui.Column().Style(style.Gap(2)).Children(func() {
		caption(label)
		ui.Text(value).Style(style.FontSize(12))
	})
}

func (s *studio) objectProperties() {
	rev := s.frame.snapshot.Revision
	object, err := rev.ScopeObject(s.selection)
	if err != nil {
		caption(err.Error()).Style(style.Wrap(true))
		return
	}
	name := object.Name
	if name == "" {
		name = object.ID
	}
	ui.Text(name).Style(style.FontSize(17), style.FontWeight(style.Bold))
	if object.Name != "" {
		property("图层 ID", object.ID)
	}
	if object.Kind == "layer" {
		property("绘制操作", fmt.Sprint(len(object.MarkIDs)))
	} else {
		property("所属图层", object.LayerID)
		property("颜色", object.Color)
	}
	s.shapeLink("源形状", object.SourceShape)
	s.shapeLink("遮罩", object.ClipShape)
	if object.ManualPath {
		property("编辑状态", "含手工精修")
	}
	if object.ReferenceOnly {
		property("图层状态", "参考资料")
	} else if object.Kind == "layer" || object.Locked {
		property("图层状态", layerLockStatus(object.Locked))
	}
	if s.canEdit(object, "set_layer_lock") {
		label := "锁定图层"
		if object.Locked {
			label = "解锁图层"
		}
		s.button("set-layer-lock", label, false).OnClick(func() {
			defer s.refresh()
			s.beginLayerLock(object)
		})
	}
	if object.StrokeWidth > 0 {
		width := fmt.Sprint(object.StrokeWidth)
		property("线宽", width+" px")
		if s.canEdit(object, "set_stroke_width") {
			s.button("stroke-width", "修改线宽", true).OnClick(func() {
				defer s.refresh()
				s.edit = &studioEdit{base: s.frame, object: object, strokeWidth: &width}
				s.message = ""
			})
		}
	}
	if s.canEdit(object, "set_material_rgb") {
		s.button("recolor", "修改"+paintColorLabel(object.Stage), true).OnClick(func() {
			defer s.refresh()
			s.edit = &studioEdit{base: s.frame, object: object, color: object.Color}
			s.message = ""
		})
	}
	s.translationButton(object)
	s.scalingButton(object)
	s.isolateButton()
}

func (s *studio) shapeLink(relation, id string) {
	if id == "" {
		return
	}
	ui.Column().Style(style.Gap(3), style.Width(style.Percent(100))).Children(func() {
		caption(relation)
		s.button("shape-link-"+relation, id, false).Style(style.Width(style.Percent(100))).
			Label("检查" + relation + " " + id).Disabled(s.busy).OnClick(func() {
			defer s.refresh()
			s.selectObject(pilot.Scope{Kind: "shape", ID: id})
		})
	})
}

func (s *studio) shapeProperties() {
	rev := s.frame.snapshot.Revision
	object, err := rev.ScopeObject(s.selection)
	if err != nil {
		caption(err.Error()).Style(style.Wrap(true))
		return
	}
	ui.Text(object.ID).Style(style.FontSize(17), style.FontWeight(style.Bold))
	property("关联绘制", fmt.Sprint(len(object.Uses)))
	if object.Locked {
		caption("此形状受关联绘制的图层锁定保护。").Style(style.Wrap(true))
	}
	if s.canEdit(object, "set_path") {
		s.button("reshape", "修改轮廓", true).OnClick(func() {
			defer s.refresh()
			draft, err := newPathDraft(rev.Shapes[object.ID].Path)
			if err != nil {
				s.message = err.Error()
			} else {
				s.edit = &studioEdit{base: s.frame, object: object, path: draft}
				s.message = ""
			}
		})
	}
	s.translationButton(object)
	s.scalingButton(object)
	s.isolateButton()
	s.scroll("shape-uses").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			for _, use := range object.Uses {
				relation := "遮罩"
				if use.Geometry {
					relation = "轮廓"
				}
				if use.Geometry && use.Mask {
					relation = "轮廓与遮罩"
				}
				property(relation, use.MarkID)
			}
		})
	})
}

func (s *studio) isolateButton() {
	label := "隔离查看"
	if s.selection.Kind == "motion" {
		label = "查看部件素材"
	}
	if s.isolated {
		label = "返回全图"
	}
	s.button("isolate", label, s.isolated).OnClick(func() {
		defer s.refresh()
		s.isolated = !s.isolated
		req := s.request
		req.mode, req.scope = "full", pilot.Scope{}
		if s.isolated {
			req.scope = s.selection
		}
		s.load(req)
	})
}

func (s *studio) motionProperties() {
	parts := s.frame.snapshot.Revision.MotionParts
	for _, part := range parts {
		if part.ID != s.selection.ID {
			continue
		}
		ui.Text(part.Name).Style(style.FontSize(17), style.FontWeight(style.Bold))
		property("部件 ID", part.ID)
		property("绘制操作", fmt.Sprint(len(part.Marks)))
		status := "启用"
		if !part.ExportEnabled {
			status = "关闭"
		}
		property("运动导出", status)
		if part.Clip != nil {
			for _, target := range parts {
				if target.ID == part.Clip.TargetPartID {
					property("动态裁剪目标", target.Name)
					break
				}
			}
			if part.ExportEnabled {
				caption("素材保留裁剪范围外的像素，用于绑定时的动态裁剪。").Style(style.Wrap(true))
			}
		}
		if part.ExportEnabled {
			s.isolateButton()
			s.button("export-motion-png", "导出部件 PNG", false).
				Disabled(s.busy || s.frame.request != s.request || s.opening || s.outputBusy).OnClick(func() {
				defer s.refresh()
				s.beginExport(&part)
			})
		}
		return
	}
}
