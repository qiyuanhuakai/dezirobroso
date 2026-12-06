package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func TestStudioExportsHighResolutionInochiStage(t *testing.T) {
	project := pilot.New()
	revision, err := project.Revisions[0].RebuildDrawing(nil, []pilot.Layer{{ID: "hair", Marks: []pilot.Mark{{
		ID: "curl", Stage: pilot.Base, Path: "M 20 20 L 80 20 L 80 100 L 20 100 Z", Color: "#666677",
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	revision.MotionParts = []pilot.MotionPart{{
		ID: "50cb0e99-01f8-5fb3-bfda-3b5248490eb3", Name: "前卷", Marks: []string{"curl"}, ExportEnabled: true,
	}}
	project.Revisions[0] = revision
	store := workspace.Store{Dir: filepath.Join(t.TempDir(), "project")}
	head, err := store.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	s.open(store.Dir, "")
	t.Cleanup(func() { s.cancel() })
	runStudioJob(t, s)
	tester := ui.NewTester(s.view, 1160, 1000)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("导出")
	click("导出格式")
	if tester.HasText("PSD 运动部件") || !tester.HasText("Inochi2D 模型") || !tester.HasText("Inochi2D 直播包") {
		t.Fatal("the animation export menu must present only Inochi2D")
	}
	click("Inochi2D 直播包")
	if !tester.HasText("检查已有 INP 网格…") || !tester.HasText("核对回放记录…") {
		t.Fatal("missing rig review actions")
	}
	click("图像尺寸")
	click(fmt.Sprintf("2× 高清重渲染 · %d × %d", revision.Width*2, revision.Height*2))
	click("2× Session 舞台采样")
	options, err := s.export.options()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(options.Out, "-stream-2x-stage2x.zip") {
		t.Fatalf("suggested export path omits the sampling options: %s", options.Out)
	}
	report, err := (outputJob{project: store.Dir, options: options}).run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	expectedCanvas := [2]int{revision.Width * 2, revision.Height * 2}
	if report.Inochi == nil || report.Inochi.StageZoom != 2 || report.Inochi.RasterScale != 2 ||
		report.Inochi.Canvas != expectedCanvas || *report.Revision != head.Current {
		t.Fatalf("incorrect high-resolution export: %+v", report.Inochi)
	}
	click("导出格式")
	click("PNG 合成图")
	options, err = s.export.options()
	if err != nil || options.InochiStageZoom != 0 || options.RasterScale != 2 || strings.Contains(options.Out, "stage2x") {
		t.Fatalf("the stage option should apply only to Inochi2D: %+v (%v)", options, err)
	}
	click("导出格式")
	click("ORA 绘画分层")
	click("图像尺寸")
	click(fmt.Sprintf("3× 高清重渲染 · %d × %d", revision.Width*3, revision.Height*3))
	options, err = s.export.options()
	if err != nil || options.RasterScale != 3 || options.InochiStageZoom != 0 || !strings.HasSuffix(options.Out, "-drawing-3x.ora") {
		t.Fatalf("incorrect scaled ORA options: %+v (%v)", options, err)
	}
}
