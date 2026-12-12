package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func TestReferenceComparisonKeepsDraftAndCandidateAligned(t *testing.T) {
	project := pilot.New()
	rev, err := project.Revisions[0].RebuildDrawing(nil, []pilot.Layer{{ID: "sample", Marks: []pilot.Mark{{
		ID: "block", Stage: pilot.Base, Color: "#189F37", Path: "M 0 0 L 512 0 L 512 560 L 0 560 Z",
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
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
	target := s.frame.referenceTarget()
	photo := image.NewNRGBA(image.Rectangle{Max: target.size})
	red := color.NRGBA{R: 180, G: 30, B: 72}
	for y := range photo.Bounds().Dy() {
		for x := range photo.Bounds().Dx() {
			photo.SetNRGBA(x, y, red)
		}
	}
	path := filepath.Join(root, "reference.png")
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, photo); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	pixels, err := readReference(path, target.size)
	if err != nil {
		t.Fatal(err)
	}
	if pixels.normal.NRGBAAt(0, 0) != red || pixels.opaque.NRGBAAt(0, 0) != (color.NRGBA{R: red.R, G: red.G, B: red.B, A: 255}) {
		t.Fatal("reference did not retain RGB hidden under transparent pixels")
	}
	s.publishReference(target, pixels, nil)
	initial := s.reference
	_, err = readReference(path, image.Pt(511, 560))
	if err == nil || !strings.Contains(err.Error(), "同尺寸") {
		t.Fatalf("mismatched reference was not rejected: %v", err)
	}
	s.publishReference(target, referencePixels{}, err)
	if s.reference != initial {
		t.Fatal("failed replacement removed the existing reference")
	}
	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	canvas, ok := tester.Find("绘画画布")
	if !ok {
		t.Fatal("missing canvas")
	}
	doc, _ := documentRect(canvas, photo.Bounds(), s.zoom, s.pan)
	sample := func(fraction float32) color.RGBA {
		return tester.Image().RGBAAt(int(doc.X+doc.W*fraction), int(doc.Y+doc.H*.5))
	}
	if sample(.25).R == red.R || sample(.75).G != 159 {
		t.Fatal("split did not initially preserve reference alpha and show the draft on the right")
	}
	click("忽略原图透明度")
	if sample(.25).R != red.R || sample(.75).G != 159 {
		t.Fatal("split did not align stored reference RGB on the left and draft on the right")
	}
	slider, ok := tester.Find("分屏位置")
	if !ok {
		t.Fatal("missing split slider")
	}
	at := func(f float32) ui.Point { return ui.Point{X: slider.X + slider.W*f, Y: slider.Y + slider.H*.5} }
	tester.PressButton(at(.5), 0, 1)
	tester.MoveTo(at(.23))
	tester.Frame()
	if s.reference.divider >= .3 || sample(.4).G != 159 {
		t.Fatal("divider did not follow the pointer")
	}
	tester.MoveTo(at(.85))
	tester.Frame()
	if s.reference.divider <= .75 || sample(.75).R != red.R {
		t.Fatal("lost pointer capture while dragging divider")
	}
	tester.ReleaseButton(at(.85), 0)
	if s.reference.divider <= .75 || sample(.75).R != red.R {
		t.Fatal("moving the divider did not reveal the corresponding reference pixels")
	}
	click("原图")
	if sample(.9).R != red.R || s.pickArmed {
		t.Fatal("reference-only mode did not show the source")
	}
	click("画稿")
	if sample(.25).G != 159 || len(s.jobs) != 0 {
		t.Fatal("returning to the draft altered the render request")
	}
	s.selectObject(pilot.Scope{Kind: "mark", ID: "block"})
	s.refresh()
	tester.Frame()
	click("修改底色")
	click("新底色输入框")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("#173BB8")
	click("预览修改")
	runStudioJob(t, s)
	if s.edit.candidate == nil {
		t.Fatalf("candidate was not created: %s", s.edit.message)
	}
	tester.Frame()
	click("分屏")
	if !tester.HasText("100.667 → 99.333") {
		t.Fatal("candidate review missed improvement over the stored reference RGB")
	}
	click("忽略原图透明度")
	if !tester.HasText("82.667 → 85.333") {
		t.Fatal("candidate review did not switch to the composited error")
	}
	click("定位误差升高区域")
	if !s.edit.showDiff || !s.edit.referenceFocus {
		t.Fatal("locating higher error did not open the edit difference view")
	}
	click("修改预览")
	click("忽略原图透明度")
	left, right := sample(.25), sample(float32((1+s.reference.divider)/2))
	if left.R != red.R || right.B != 184 {
		t.Fatalf("split did not retain alignment for the candidate: left %+v, right %+v, divider %g", left, right, s.reference.divider)
	}
	click("局部对照")
	probe := func(label string) color.RGBA {
		t.Helper()
		tile, found := tester.Find(label + "图像")
		if !found {
			t.Fatalf("missing local review tile %s", label)
		}
		return tester.Image().RGBAAt(int(tile.X+tile.W*.5), int(tile.Y+tile.H*.5))
	}
	if !s.edit.showLocal || probe("原图局部").R != red.R || probe("修改前局部").G != 159 ||
		probe("候选局部").B != 184 || probe("误差变化") != (color.RGBA{49, 219, 202, 255}) {
		t.Fatal("local review did not align source, before, candidate, and stored RGB improvement")
	}
	click("忽略原图透明度")
	if probe("原图局部") != (color.RGBA{161, 139, 146, 255}) || probe("误差变化") != (color.RGBA{255, 83, 123, 255}) {
		t.Fatal("local comparison did not update the image and markers when changing alpha mode")
	}
	click("色样对照")
	canvas, ok = tester.Find("绘画画布")
	if !ok {
		t.Fatal("swatch sampling did not restore the main canvas")
	}
	doc, scale := documentRect(canvas, photo.Bounds(), s.zoom, s.pan)
	tester.ClickAt(ui.Point{X: doc.X + 20.5*scale, Y: doc.Y + 20.5*scale})
	swatch := s.reference.swatch
	if swatch == nil || swatch.point != image.Pt(20, 20) || swatch.key.draft != s.edit.candidate.after ||
		!tester.HasText("#A18B92") || !tester.HasText("缺少 625 像素") {
		t.Fatalf("swatch did not use the aligned reference and preview candidate: %+v", swatch)
	}
	click("忽略原图透明度")
	if !tester.HasText("#B41E48") || !swatch.key.storedRGB || s.reference.swatch != swatch {
		t.Fatal("changing the alpha policy did not recompute the selected swatch")
	}
	click("放大查看色样区域")
	if s.zoom <= 1 {
		t.Fatal("locating the swatch did not zoom in")
	}
	click("关闭色样对照")
	if s.reference.swatch != nil || s.edit.candidate == nil {
		t.Fatal("closing the swatch affected the preview candidate")
	}
	s.fit()
	tester.Frame()
	click("修改差异")
	if sample(.25).R != 230 {
		t.Fatal("reference obscured edit difference pixels")
	}
	click("关闭编辑")
	click("关闭对照")
	current, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || current != head || s.reference != nil {
		t.Fatalf("reference comparison affected the saved project: %+v, %v", current, err)
	}
}
