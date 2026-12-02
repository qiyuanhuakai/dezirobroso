package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func TestStudioMotionPartPreviewAndExportPinDisplayedSnapshot(t *testing.T) {
	const iris = "fe994dd9-ef61-5ca2-b4ca-90ee038813e5"
	project := pilot.New()
	rev := project.Revisions[0]
	rev.MotionParts = []pilot.MotionPart{{ID: iris, Name: "虹膜", ExportEnabled: true, Marks: []string{"left-eye-iris"}, InternalClips: []string{"left-eye-aperture"}}}
	mark, err := rev.ScopeObject(pilot.Scope{Kind: "mark", ID: "left-eye-iris"})
	if err != nil {
		t.Fatal(err)
	}
	if mark.ClipShape != "" {
		rev.MotionParts[0].InternalClips = []string{mark.ClipShape}
	} else {
		rev.MotionParts[0].InternalClips = nil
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
	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("运动部件")
	click("虹膜")
	click("查看部件素材")
	runStudioJob(t, s)
	tester.Frame()
	if s.frame.request.scope != (pilot.Scope{Kind: "motion", ID: iris}) || s.frame.image.Bounds().Size() != image.Pt(rev.Width, rev.Height) {
		t.Fatal("the studio did not show the registered texture")
	}
	visibleDigest := s.frame.digest
	click("导出部件 PNG")
	if !tester.HasText("PNG 运动部件") || s.export == nil {
		t.Fatal("missing dedicated part export")
	}
	options, err := s.export.options()
	if err != nil || options.MotionPart != iris || options.Revision != "r001" || *options.ExpectedRevision != head.Current {
		t.Fatalf("export lost the selected part or revision: %+v %v", options, err)
	}
	report, err := (outputJob{project: store.Dir, options: options}).run(t.Context())
	if err != nil || report.MotionPart == nil || report.MotionPart.PartID != iris {
		t.Fatalf("invalid part export: %+v %v", report, err)
	}
	file, err := os.Open(options.Out)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoded, err := png.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	texture, ok := decoded.(*image.NRGBA)
	if !ok || pilot.RenderDigest(rev.Profile, texture) != visibleDigest {
		t.Fatal("the exported PNG did not match the displayed texture")
	}
}
