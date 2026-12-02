package main

import (
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func TestStudioExportsPixelArtAtCellResolution(t *testing.T) {
	project := pilot.New()
	rev := project.Revisions[0]
	rev.Width, rev.Height = 18, 21
	rev.Brief = pilot.Brief{Title: "像素稿", Prompt: "Pixel artwork", PixelCellSize: 3}
	rev, err := rev.RebuildDrawing(nil, []pilot.Layer{{ID: "pixel-layer-1", Name: "角色", Marks: []pilot.Mark{{
		ID: "pixel-1-1-2", Stage: pilot.Base, Path: "M 3 6 L 9 6 L 9 9 L 3 9 Z", Color: "#a018c8",
	}}}, {ID: "pixel-layer-2", Name: "花朵"}})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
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
	for _, label := range []string{"导出", "导出格式", "Aseprite 像素画"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	options, err := s.export.options()
	if err != nil || options.Format != "aseprite" || !strings.HasSuffix(options.Out, "-sprite.aseprite") {
		t.Fatalf("incorrect pixel export options: %+v (%v)", options, err)
	}
	report, err := (outputJob{project: store.Dir, options: options}).run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if report.OutputPixels == nil || *report.OutputPixels != [2]int{6, 7} || *report.Revision != head.Current {
		t.Fatalf("export must use the selected version and logical cell size: %+v", report)
	}
}
