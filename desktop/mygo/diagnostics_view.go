package main

import (
	"context"
	"fmt"
	"image"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type hotspotPickJob struct {
	revision pilot.Revision
	report   *studioDiagnostics
	hotspot  *diagnosticHotspot
}

func (job *hotspotPickJob) run(ctx context.Context) (pilot.PixelPickSummary, error) {
	const hitDepth = 8
	picks, err := pilot.PickPixels(ctx, job.revision, job.hotspot.samples, hitDepth, false)
	if err != nil {
		return pilot.PixelPickSummary{}, err
	}
	return pilot.SummarizePixelPicks(picks), nil
}

func (s *studio) publishHotspotPick(generation uint64, job *hotspotPickJob, summary pilot.PixelPickSummary, err error) {
	if s.shut || generation != s.generation || !s.pickPending {
		return
	}
	s.pickPending, s.busy = false, false
	if !s.diagnosticCanvasReady() || s.diagnostics != job.report || s.diagnostics.selected != job.hotspot {
		return
	}
	if err != nil {
		s.message = err.Error()
		return
	}
	s.diagnostics.candidates = &summary
}

func (s *studio) diagnosticsHeader() {
	canOpen := !s.busy && !s.opening && !s.outputBusy && !s.diagnosticsLoading && s.frame.request == s.request &&
		s.edit == nil && s.restore == nil && s.export == nil
	s.headerButton("diagnostics", "差异热点", s.diagnostics != nil && s.diagnostics.panel).Disabled(!canOpen).OnClick(func() {
		defer s.refresh()
		if s.diagnostics != nil {
			s.diagnostics.panel = !s.diagnostics.panel
		} else {
			s.chooseDiagnostics()
		}
	})
}

func (s *studio) chooseDiagnostics() {
	window := s.window
	if window == nil || s.opening || s.diagnosticsLoading {
		return
	}
	s.opening, s.pickArmed = true, false
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: "打开临摹诊断报告",
			Filters: []mygo.FileFilter{{Name: "JSON 诊断报告", Extensions: []string{"json"}}},
		})
		window.Update(func() {
			defer s.refresh()
			if s.shut {
				return
			}
			s.opening = false
			if err != nil {
				s.message = err.Error()
			} else if len(paths) != 0 && s.frame != nil && s.frame.request == s.request {
				s.loadDiagnostics(paths[0])
			}
		})
	}()
}

func (s *studio) loadDiagnostics(path string) {
	window, target := s.window, s.frame.diagnosticsTarget()
	s.diagnosticsLoading, s.message = true, ""
	go func() {
		result, err := readDiagnostics(path, target)
		window.Update(func() {
			defer s.refresh()
			s.diagnosticsLoading = false
			if s.shut || s.frame == nil || s.frame.diagnosticsTarget() != target || s.request.path != target.projectPath {
				return
			}
			if err != nil {
				s.message = err.Error()
				return
			}
			s.diagnostics = result
			s.pickArmed = false
		})
	}()
}

func (s *studio) hasCurrentDiagnostics() bool {
	return s.diagnostics != nil && s.frame != nil && s.frame.request == s.request &&
		s.frame.diagnosticsTarget() == s.diagnostics.target
}

func (s *studio) diagnosticCanvasReady() bool {
	return s.hasCurrentDiagnostics() && !s.busy && !s.opening && !s.diagnosticsLoading && !s.referenceLoading &&
		s.frame.request.mode == "full" && s.frame.request.scope.ID == "" &&
		(s.reference == nil || s.reference.sha == s.diagnostics.referenceSHA)
}

func (s *studio) diagnosticsInspector() {
	diagnostic := s.diagnostics
	ui.Text("差异热点").Style(style.FontSize(17), style.FontWeight(style.Bold))
	property("报告", diagnostic.name)
	switch {
	case !s.hasCurrentDiagnostics():
		caption("报告对应的版本与当前画稿不同。请选择对应的版本，或更换报告。").Style(style.Wrap(true))
	case s.reference != nil && s.reference.sha != diagnostic.referenceSHA:
		caption("当前原图与报告不一致。请载入报告对应的 PNG。").Style(style.Wrap(true))
	case s.frame.request.mode != "full" || s.frame.request.scope.ID != "":
		caption("请返回全图合成视图定位热点。").Style(style.Wrap(true))
	default:
		s.diagnosticList(diagnostic)
	}
	s.button("replace-diagnostics", "更换报告", false).Disabled(s.busy || s.opening || s.diagnosticsLoading).OnClick(func() {
		defer s.refresh()
		s.chooseDiagnostics()
	})
	s.button("close-diagnostics", "返回属性", false).OnClick(func() {
		defer s.refresh()
		diagnostic.panel = false
	})
}

func (s *studio) diagnosticList(diagnostic *studioDiagnostics) {
	if diagnostic.candidates != nil {
		s.hotspotCandidates(diagnostic)
		return
	}
	ui.Row().Style(style.Gap(6), style.Width(style.Percent(100))).Children(func() {
		s.button("contour-hotspots", "轮廓差异", !diagnostic.showColors).Style(style.Grow(1)).
			Disabled(s.pickPending).OnClick(func() {
			defer s.refresh()
			if diagnostic.showColors {
				diagnostic.showColors, diagnostic.selected = false, nil
			}
		})
		s.button("color-hotspots", "内部色差", diagnostic.showColors).Style(style.Grow(1)).
			Disabled(s.pickPending).OnClick(func() {
			defer s.refresh()
			if !diagnostic.showColors {
				diagnostic.showColors, diagnostic.selected = true, nil
			}
		})
	})
	entries := diagnostic.contours
	if diagnostic.showColors {
		entries = diagnostic.colors
	}
	if len(entries) == 0 {
		caption("此类差异没有热点。")
	}
	s.scroll("diagnostic-hotspot-list").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.Stretch), style.Gap(6)).Children(func() {
			for i := range entries {
				entry := &entries[i]
				label := fmt.Sprintf("%d 像素 · (%d, %d)", entry.pixels, entry.area.Min.X, entry.area.Min.Y)
				s.button(fmt.Sprint("hotspot-", i), label, entry == diagnostic.selected).
					Disabled(!s.diagnosticCanvasReady()).OnClick(func() {
					defer s.refresh()
					diagnostic.selected = entry
					s.focusHotspot(entry.area)
				})
			}
		})
	})
	if selected := diagnostic.selected; selected != nil {
		if len(selected.samples) != 0 {
			s.button("inspect-hotspot-paint", "查看采样笔画", true).Disabled(!s.diagnosticCanvasReady()).OnClick(func() {
				defer s.refresh()
				s.pickArmed, s.pickPending, s.busy, s.message = false, true, true, ""
				s.enqueue(renderJob{hotspot: &hotspotPickJob{
					revision: s.frame.snapshot.Revision, report: diagnostic, hotspot: selected,
				}})
			})
		} else {
			caption("此热点没有已采样的画稿笔画。")
		}
		s.button("clear-hotspot-focus", "清除热点框", false).Disabled(s.pickPending).OnClick(func() {
			defer s.refresh()
			diagnostic.selected = nil
		})
	}
}

func (s *studio) hotspotCandidates(diagnostic *studioDiagnostics) {
	summary := diagnostic.candidates
	caption(fmt.Sprintf("命中 %d / %d 个采样点", summary.CoveredSamples, summary.SampleCount)).Style(style.Wrap(true))
	if summary.TruncatedSamples != 0 {
		caption(fmt.Sprintf("%d 个采样点的命中清单已截断。", summary.TruncatedSamples)).Style(style.Wrap(true))
	}
	if len(summary.Candidates) == 0 {
		caption("这些采样点没有命中笔画。").Style(style.Wrap(true))
	}
	s.scroll("hotspot-candidates").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.Stretch), style.Gap(10)).Children(func() {
			for i, candidate := range summary.Candidates {
				object := candidate.Object
				ui.Column().Key("candidate-"+object.ID).Style(style.Width(style.Percent(100)), style.Gap(3)).Children(func() {
					ui.Text(object.ID).Style(style.FontSize(12), style.FontWeight(style.Bold))
					caption(candidate.LayerName).Style(style.Wrap(true))
					caption(fmt.Sprintf("最上层 %d · 命中 %d", candidate.FrontmostSamples, candidate.HitSamples)).Style(style.Wrap(true))
					s.button("open-candidate-"+object.ID, "打开笔画", i == 0).Style(style.Width(style.Percent(100))).
						Label("打开笔画 " + object.ID).Disabled(!s.diagnosticCanvasReady()).OnClick(func() {
						defer s.refresh()
						if ref := s.activeReference(); ref != nil {
							ref.mode = referenceDraft
						}
						diagnostic.panel = false
						s.motionTree = false
						s.expanded[object.LayerID] = true
						s.selectObject(object.Scope)
						s.message = fmt.Sprintf("已定位像素 %d, %d", candidate.ExampleXY[0], candidate.ExampleXY[1])
					})
				})
			}
		})
	})
	s.button("back-to-hotspots", "返回热点", false).OnClick(func() {
		defer s.refresh()
		diagnostic.candidates = nil
	})
}

func (s *studio) focusHotspot(area image.Rectangle) {
	canvas := s.canvasViewport
	bounds := s.frame.image.Bounds()
	_, fit := documentRect(canvas, bounds, 1, ui.Point{})
	if fit <= 0 {
		return
	}
	s.zoom = min(5, max(1, min(canvas.W/float32(area.Dx()), canvas.H/float32(area.Dy()))*.58/fit))
	scale := fit * s.zoom
	s.pan = ui.Point{
		X: (float32(bounds.Dx()-area.Min.X-area.Max.X) / 2) * scale,
		Y: (float32(bounds.Dy()-area.Min.Y-area.Max.Y) / 2) * scale,
	}
	if ref := s.activeReference(); ref != nil && ref.mode == referenceSplit {
		ref.divider = float64(area.Min.X+area.Max.X) / (2 * float64(bounds.Dx()))
	}
}

func (s *studio) drawDiagnosticFocus(p *ui.Painter, doc ui.Rect, scale float32) {
	if s.edit != nil || !s.diagnosticCanvasReady() || s.diagnostics.selected == nil {
		return
	}
	area := s.diagnostics.selected.area
	p.StrokeDashed(ui.Rect{X: doc.X + float32(area.Min.X)*scale, Y: doc.Y + float32(area.Min.Y)*scale,
		W: float32(area.Dx()) * scale, H: float32(area.Dy()) * scale}, p.Theme().Accent, 0, 2)
}
