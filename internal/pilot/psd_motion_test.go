package pilot

import (
	"bytes"
	"image"
	"image/draw"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestMotionPSDReleasesOnlyTheDeclaredClip(t *testing.T) {
	const (
		whiteID = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
		irisID  = "ad7545fb-2ec7-4aed-ad81-4c4b6a8ba70d"
	)
	revision := New().Revisions[0]
	shapes := map[string]Shape{
		"eye": {Path: "M 20 20 L 40 20 L 40 30 L 20 30 Z"},
	}
	layers := []Layer{
		{ID: "eye-paint", Name: "绘画", Marks: []Mark{
			fill("white", "eye", "#efdbd0"),
			{ID: "iris", Stage: Base, Color: "#405e46", Clip: "eye", Path: "M 24 15 L 36 15 L 36 35 L 24 35 Z"},
		}},
	}
	revision, err := revision.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatal(err)
	}
	revision.MotionParts = []MotionPart{
		{ID: whiteID, Name: "眼白", ExportEnabled: true, Marks: []string{"white"}},
		{ID: irisID, Name: "虹膜", ExportEnabled: true, Marks: []string{"iris"},
			Clip: &MotionClip{TargetPartID: whiteID, ShapeID: "eye"}},
	}
	doc, neutral, err := assembleMotion(t.Context(), revision)
	if err != nil {
		t.Fatal(err)
	}
	part := doc.report.Layers[1]
	if part.Bounds != [4]int{24, 15, 12, 20} || part.DynamicClip.PixelsOutsideShape != 120 ||
		part.DynamicClip.TargetLYID != doc.report.Layers[0].FileID ||
		neutral.NRGBAAt(30, 17).A != 0 || neutral.NRGBAAt(30, 25).A != 255 {
		t.Fatalf("iris lost its hidden pixels or neutral clipping: %+v", part)
	}
	texture, info, err := RenderMotionPart(t.Context(), revision, irisID)
	if err != nil {
		t.Fatal(err)
	}
	registered := image.NewNRGBA(image.Rect(0, 0, revision.Width, revision.Height))
	decodedBounds := doc.layers[1].pixels.Bounds()
	draw.Draw(registered, decodedBounds, doc.layers[1].pixels, decodedBounds.Min, draw.Src)
	if !bytes.Equal(texture.Pix, registered.Pix) || info.Bounds != part.Bounds ||
		info.DynamicClip.TargetPartID != whiteID || info.Canvas != [2]int{revision.Width, revision.Height} {
		t.Fatal("isolated motion texture differs from registered PSD pixels or metadata")
	}
	if _, _, err := RenderMotionPart(t.Context(), revision, "missing"); err == nil ||
		!strings.HasPrefix(err.Error(), "E_EXPORT_SCOPE:") {
		t.Fatalf("unknown motion part returned %v", err)
	}
	updatedLayers := slices.Clone(layers)
	updatedLayers[0].Marks = slices.Clone(layers[0].Marks)
	updatedLayers[0].Marks[1].Color = "#83482d"
	updated, err := revision.RebuildDrawing(shapes, updatedLayers)
	if err != nil {
		t.Fatal(err)
	}
	updated.ID, updated.Parent = "r002", revision.ID
	var psd bytes.Buffer
	report, err := WriteMotionPSD(t.Context(), &psd, updated, &revision)
	if err != nil {
		t.Fatal(err)
	}
	want := PSDPartDelta{PartID: irisID, ColorOnly: true}
	if !slices.Equal(report.Motion.Comparison.Parts, []PSDPartDelta{want}) || len(report.Motion.ReimportChecks) != 0 ||
		report.Layers[1].FileID != part.FileID {
		t.Fatalf("recolor changed geometry or identity: %+v", report)
	}

	updated.MotionParts = slices.Clone(updated.MotionParts)
	updated.MotionParts[1].Clip = nil
	psd.Reset()
	if _, err := WriteMotionPSD(t.Context(), &psd, updated, nil); err == nil ||
		!strings.Contains(err.Error(), "undeclared mask") || psd.Len() != 0 {
		t.Fatalf("an undeclared mask was silently baked: %v", err)
	}
}

func TestMotionPSDReportsCubismReimportChecks(t *testing.T) {
	marks := []Mark{
		{ID: "brow", Stage: Base, Color: "#221122", Path: "M 20 21 L 28 21 L 28 22 L 20 22 Z"},
		{ID: "lid", Stage: Base, Color: "#332233", Path: "M 21 24 L 27 24 L 27 25 L 21 25 Z"},
		{ID: "pin", Stage: Base, Color: "#553322", Path: "M 29 22 L 30 22 L 30 23 L 29 23 Z"},
		{ID: "arch", Stage: Base, Color: "#663344", Path: "M 18 18 L 33 18 L 33 30 L 18 30 Z"},
	}
	base, err := New().Revisions[0].RebuildDrawing(nil, []Layer{{ID: "portrait", Marks: marks}})
	if err != nil {
		t.Fatal(err)
	}
	brow := MotionPart{ID: "19a73aa9-d194-4714-a19b-5ecb455a75a5", Name: "眉", ExportEnabled: true, Marks: []string{"brow"}}
	lid := MotionPart{ID: "07800076-b427-4931-a811-231058ad3475", Name: "眼睑", ExportEnabled: true, Marks: []string{"lid"}}
	pin := MotionPart{ID: "406bf6d4-1639-4fe8-a026-1b8781aa52a9", Name: "发夹", ExportEnabled: true, Marks: []string{"pin"}}
	arch := MotionPart{ID: "581cf04b-1958-44bc-bfdb-8f8268756831", Name: "窗", ExportEnabled: true, Marks: []string{"arch"}}
	base.MotionParts = []MotionPart{brow, lid, pin}
	rename := brow
	rename.Name = "右眉"
	for _, tc := range []struct {
		name  string
		parts []MotionPart
		want  PSDCubismReimportCheck
	}{
		{"add", []MotionPart{arch, brow, lid, pin}, PSDCubismReimportCheck{Kind: CubismCheckAddedDrawOrder, PartIDs: []string{arch.ID}}},
		{"remove", []MotionPart{brow, lid}, PSDCubismReimportCheck{Kind: CubismCheckRemovedArtMesh, PartIDs: []string{pin.ID}}},
		{"rename", []MotionPart{rename, lid, pin}, PSDCubismReimportCheck{Kind: CubismCheckRenamedBinding, PartIDs: []string{brow.ID}}},
		{"reorder", []MotionPart{lid, brow, pin}, PSDCubismReimportCheck{Kind: CubismCheckCommonDrawOrder}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updated := base
			updated.MotionParts = tc.parts
			report, err := WriteMotionPSD(t.Context(), io.Discard, updated, &base)
			if err != nil {
				t.Fatal(err)
			}
			if got := report.Motion.ReimportChecks; !reflect.DeepEqual(got, []PSDCubismReimportCheck{tc.want}) {
				t.Fatalf("Cubism checks = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAlphaSupportReportsIslandsAndEnclosedHoles(t *testing.T) {
	img := image.NewNRGBA(image.Rect(20, 30, 25, 35))
	for y := range 3 {
		for x := range 3 {
			if x != 1 || y != 1 {
				img.Pix[img.PixOffset(20+x, 30+y)+3] = 255
			}
		}
	}
	img.Pix[img.PixOffset(24, 34)+3] = 12
	got := measureAlphaSupport(img, img.Bounds())
	if got != (PSDAlphaSupport{Pixels: 9, LowAlphaPixels: 1, Islands: 2, Holes: 1}) {
		t.Fatalf("wrong motion alpha support: %+v", got)
	}
}

func TestMotionPSDTextureCoverageUsesDocumentPixels(t *testing.T) {
	before := image.NewNRGBA(image.Rect(20, 30, 25, 35))
	after := image.NewNRGBA(image.Rect(20, 30, 27, 35))
	for _, point := range []image.Point{{20, 30}, {24, 34}, {22, 32}} {
		before.Pix[before.PixOffset(point.X, point.Y)+3] = 255
	}
	for _, point := range []image.Point{{20, 30}, {24, 34}, {23, 32}, {26, 31}} {
		after.Pix[after.PixOffset(point.X, point.Y)+3] = 12
	}
	alpha, rgb, support := diffPartPixels(before, after, false)
	want := PSDPartSupportDelta{
		Added:                      PixelDiff{2, [4]int{23, 31, 4, 2}},
		Removed:                    PixelDiff{1, [4]int{22, 32, 1, 1}},
		AddedOutsideBaselineBounds: PixelDiff{1, [4]int{26, 31, 1, 1}},
	}
	if !alpha || rgb || support != want {
		t.Fatalf("unexpected motion texture coverage change: %+v", support)
	}

	placeholder := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	ink := image.NewNRGBA(placeholder.Bounds())
	ink.Pix[3] = 255
	_, _, support = diffPartPixels(placeholder, ink, true)
	if support.AddedOutsideBaselineBounds != (PixelDiff{1, [4]int{0, 0, 1, 1}}) {
		t.Fatalf("transparent PSD placeholder was counted as visible bounds: %+v", support)
	}
}
