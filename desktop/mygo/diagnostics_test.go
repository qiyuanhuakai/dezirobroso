package main

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func TestDiagnosticsPinReportAndLocateActualPaint(t *testing.T) {
	project := pilot.New()
	revision, err := project.Revisions[0].RebuildDrawing(nil, []pilot.Layer{{ID: "sample", Marks: []pilot.Mark{
		{ID: "block", Stage: pilot.Base, Color: "#325EAD", Path: "M 32 30 L 95 30 L 95 92 L 32 92 Z"},
		{ID: "accent", Stage: pilot.Shade, Color: "#864D38", Path: "M 34 32 L 42 32 L 42 45 L 34 45 Z"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = revision
	root := t.TempDir()
	store := workspace.Store{Dir: filepath.Join(root, "drawing")}
	head, err := store.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	t.Cleanup(func() { s.cancel() })
	s.open(store.Dir, "")
	runStudioJob(t, s)
	target := s.frame.diagnosticsTarget()
	sha := strings.Repeat("a", 64)
	jsonReport := fmt.Sprintf(`{
		"format":"dezirobroso-reference-diagnostics-v1",
		"canvas_size":[512,560],"reference":{"sha256":%q},
		"project_linking":{"sources":{"draft":{"verified_matching_rgba_pixels":true,
			"project_id":%q,"revision":{"number":1,"blob_sha256":%q},"render_profile":%q}}},
		"contour_hotspots":[{"box_xyxy":[32,30,96,94],"contours":{"reference_unmatched_pixels":3,"draft_unmatched_pixels":4},
			"project_samples":{"draft_unmatched":[{"xy":[99,99],"draft":{}},{"xy":[50,50],"draft":null},
				{"xy":[37,40],"draft":{"object":{"id":"untrusted-report-id"}}},
				{"xy":[62,54],"draft":{}},{"xy":[67,60],"draft":{}},{"xy":[62,54],"draft":{}}]}}],
		"appearance_hotspots":[{"box_xyxy":[40,40,64,64],"appearance":{"interior_color_error_pixels":3}}]
	}`, sha, head.ProjectID, target.revision.Blob, target.profile)
	reportPath := filepath.Join(root, "diagnostics.json")
	if err := os.WriteFile(reportPath, []byte(jsonReport), 0600); err != nil {
		t.Fatal(err)
	}
	wrong := target
	wrong.revision.Number++
	if _, err := readDiagnostics(reportPath, wrong); err == nil || !strings.Contains(err.Error(), "版本") {
		t.Fatalf("report for another revision was accepted: %v", err)
	}
	s.diagnostics, err = readDiagnostics(reportPath, target)
	if err != nil {
		t.Fatal(err)
	}
	s.reference = &studioReference{target: target.referenceTarget, sha: strings.Repeat("b", 64)}
	tester := ui.NewTester(s.view, 1160, 760)
	if s.diagnosticCanvasReady() || !tester.HasText("当前原图与报告不一致。请载入报告对应的 PNG。") {
		t.Fatal("incorrect source image did not suppress hotspot navigation")
	}
	s.reference = &studioReference{target: target.referenceTarget, sha: sha,
		normal: s.bitmap, opaque: s.bitmap, mode: referenceSplit, divider: .5}
	s.refresh()
	tester.Frame()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("内部色差")
	click("3 像素 · (40, 40)")
	if s.diagnostics.selected == nil || len(s.diagnostics.selected.samples) != 0 {
		t.Fatal("unsampled color hotspot had no location or acquired a false sample")
	}
	click("轮廓差异")
	click("7 像素 · (32, 30)")
	area := image.Rect(32, 30, 96, 94)
	if s.diagnostics.selected == nil || s.diagnostics.selected.area != area || s.zoom <= 1 {
		t.Fatal("contour hotspot did not zoom to the expected tile")
	}
	canvas, ok := tester.Find("绘画画布")
	if !ok {
		t.Fatal("missing canvas")
	}
	doc, scale := documentRect(canvas, s.frame.image.Bounds(), s.zoom, s.pan)
	center := positionOnCanvas(pilot.PathPoint{X: 64, Y: 62}, doc, scale)
	if math.Abs(float64(center.X-canvas.X-canvas.W/2)) > 1 || math.Abs(float64(center.Y-canvas.Y-canvas.H/2)) > 1 {
		t.Fatalf("tile center %+v did not align with canvas center", center)
	}
	if s.reference.divider != .125 {
		t.Fatalf("split divider did not align to the hotspot: %g", s.reference.divider)
	}
	click("查看采样笔画")
	if !s.pickPending || !s.diagnostics.panel || s.reference.mode != referenceSplit {
		t.Fatal("candidate query did not preserve the hotspot and reference comparison")
	}
	runStudioJob(t, s)
	tester.Frame()
	result := s.diagnostics.candidates
	if result == nil || result.SampleCount != 3 || result.CoveredSamples != 3 || len(result.Candidates) != 2 ||
		result.Candidates[0].Object.ID != "block" || result.Candidates[0].FrontmostSamples != 2 ||
		result.Candidates[1].Object.ID != "accent" || !tester.HasText("命中 3 / 3 个采样点") {
		t.Fatalf("candidate ranking did not use distinct live samples: %+v", result)
	}
	click("打开笔画 block")
	if s.selection != (pilot.Scope{Kind: "mark", ID: "block"}) || s.message != "已定位像素 62, 54" {
		t.Fatalf("workbench trusted a reported ID instead of the live paint result: %+v, %s", s.selection, s.message)
	}
	if s.diagnostics.panel || s.reference.mode != referenceDraft {
		t.Fatal("chosen candidate did not reveal the paint properties")
	}
	tester.Frame()
	click("差异热点")
	click("打开笔画 accent")
	tester.Frame()
	click("修改明暗颜色")
	click("新明暗颜色输入框")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("#FFE0A0")
	click("预览修改")
	runStudioJob(t, s)
	if s.edit.candidate == nil || s.edit.candidate.diff.Changed == 0 ||
		s.edit.candidate.proposal.Request.Ops[0].Slot != "shade" {
		t.Fatal("the hotspot's shade candidate could not be recolored")
	}
	current, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || current != head {
		t.Fatalf("hotspot navigation wrote the source project: %+v, %v", current, err)
	}
}
