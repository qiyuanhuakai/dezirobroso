package pilot

import (
	"bufio"
	"bytes"
	"image"
	"slices"
	"strings"
	"testing"
)

func TestPSDUsesDrawingIDsAndCropsVisiblePixels(t *testing.T) {
	rev := New().Revisions[0]
	const swatch = "M 12 19 L 33 19 L 33 34 L 12 34 Z"
	layers := []Layer{
		{ID: "swatch", Name: "色块 🟣", Marks: []Mark{paint("swatch-ink", Base, swatch, "#a9514a")}},
		{ID: "empty", Name: "透明层"},
		{ID: "guide", Name: "参考", ReferenceOnly: true, Marks: []Mark{paint("guide-ink", Base, swatch, "#ffffff")}},
	}
	rev, err := rev.RebuildDrawing(nil, layers)
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	report, err := WritePSD(t.Context(), &data, rev)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data.Bytes(), []byte("8BPS\x00\x01")) || len(report.Layers) != 2 {
		t.Fatalf("unexpected PSD header or layer count: %+v", report)
	}
	swatchLayer, empty := report.Layers[0], report.Layers[1]
	if empty.LayerID != "empty" || !empty.Transparent || empty.Bounds != [4]int{0, 0, 1, 1} ||
		swatchLayer.LayerID != "swatch" || swatchLayer.Name != "色块 🟣" || swatchLayer.Transparent ||
		swatchLayer.FileID == empty.FileID || swatchLayer.Bounds != [4]int{12, 19, 21, 15} {
		t.Fatalf("wrong paint order, IDs or bounds: %+v", report.Layers)
	}

	reordered := []Layer{layers[1], {ID: "inserted", Name: "插入"}, layers[0], layers[2]}
	reordered[2].Name = "重命名"
	rev, err = rev.RebuildDrawing(nil, reordered)
	if err != nil {
		t.Fatal(err)
	}
	data.Reset()
	report, err = WritePSD(t.Context(), &data, rev)
	if err != nil {
		t.Fatal(err)
	}
	if report.Layers[2].Name != "重命名" || report.Layers[2].FileID != swatchLayer.FileID ||
		report.Layers[0].FileID != empty.FileID || report.Layers[1].LayerID != "inserted" {
		t.Fatalf("inserting and renaming perturbed a stable file ID: %+v", report.Layers)
	}

	stale := rev
	stale.Frozen = slices.Clone(rev.Frozen)
	stale.Frozen[0].Color = "#000000"
	data.Reset()
	if _, err := WritePSD(t.Context(), &data, stale); err == nil ||
		!strings.Contains(err.Error(), "E_STALE") || data.Len() != 0 {
		t.Fatalf("PSD published stale pixels: %v", err)
	}
}

func TestPSDWrapsEditablePaintStagesInObjectGroups(t *testing.T) {
	rev := New().Revisions[0]
	rev.Width, rev.Height = 64, 48
	rev.Brief = Brief{Title: "船首木构", Prompt: "Bow fittings", PaintStudy: &PaintStudy{Objects: []PaintStudyObject{
		{ID: "plank", Name: "斜铺板", Region: "plank-shape"},
		{ID: "rope", Name: "绳扣 🪢"},
	}}}
	shapes := map[string]Shape{"plank-shape": {Path: "M 8 10 L 40 13 L 37 27 L 10 33 Z"}}
	layers := []Layer{
		{ID: "plank-base", Name: "底色", Marks: []Mark{{ID: "fill", Stage: Base, Source: "plank-shape", Color: "#b29565"}}},
		{ID: "plank-shade", Name: "明暗", Marks: []Mark{{ID: "tone", Stage: Shade, Clip: "plank-shape",
			Path: "M 9 17 L 37 16 L 30 24 L 15 24 Z", Color: "#907550"}}},
		{ID: "guide", Name: "参考", ReferenceOnly: true},
		{ID: "plank-line", Name: "线稿", Marks: []Mark{{ID: "edge", Stage: Lineart, Source: "plank-shape", Color: "#53433a", Stroke: .9}}},
		{ID: "rope-line", Name: "缆绳", Marks: []Mark{{ID: "loop", Stage: Lineart, Path: "M 5 24 Q 30 18 51 11",
			Color: "#514039", Stroke: 1.2}}},
	}
	rev, err := rev.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	report, err := WritePSD(t.Context(), &file, rev)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Layers) != 4 || len(report.Groups) != 2 ||
		!slices.Equal(report.Groups[0].LayerIDs, []string{"plank-base", "plank-shade", "plank-line"}) ||
		!slices.Equal(report.Groups[1].LayerIDs, []string{"rope-line"}) {
		t.Fatalf("wrong stage membership or order: %+v", report)
	}
	if bytes.Count(file.Bytes(), []byte("8BIMlsct\x00\x00\x00\x04\x00\x00\x00\x03")) != 2 ||
		bytes.Count(file.Bytes(), []byte("8BIMlsct\x00\x00\x00\x0c\x00\x00\x00\x028BIMnorm")) != 2 {
		t.Fatal("PSD is missing paired section markers for its isolated groups")
	}
	file.Reset()
	originalID := report.Groups[0].FileID
	rev.Brief.PaintStudy.Objects[0].Name = "重命名的斜铺板"
	report, err = WritePSD(t.Context(), &file, rev)
	if err != nil || report.Groups[0].FileID != originalID {
		t.Fatalf("renaming a group must preserve its PSD identity: %+v, %v", report.Groups, err)
	}
}

func TestPSDMergedWhiteMatteIsSeparateFromRawLayer(t *testing.T) {
	img := image.NewNRGBA(image.Rect(16, 10, 18, 11))
	copy(img.Pix, []byte{20, 34, 60, 128, 120, 1, 2, 0})
	var data bytes.Buffer
	s := psdStream{w: bufio.NewWriter(&data)}
	s.plane(img, 0, false)
	s.plane(img, 0, true)
	s.plane(img, 3, false)
	if err := s.w.Flush(); err != nil {
		t.Fatal(err)
	}
	if s.err != nil || !bytes.Equal(data.Bytes(), []byte{20, 120, 137, 255, 128, 0}) {
		t.Fatalf("incorrect raw RGB, white matte or alpha: %v, %v", data.Bytes(), s.err)
	}
}

func TestPSDRowPacketsCapRepeatsAndLiterals(t *testing.T) {
	row := bytes.Repeat([]byte{177}, 130)
	for i := range 129 {
		row = append(row, byte(i))
	}
	row = append(row, 250, 250, 250)
	// 128 repeated bytes, then two literal 177s alongside 0 through 125.
	want := []byte{0x81, 177, 127, 177, 177}
	for i := range 126 {
		want = append(want, byte(i))
	}
	want = append(want, 2, 126, 127, 128, 254, 250)
	if encoded := packPSDRow(nil, row); !bytes.Equal(encoded, want) {
		t.Fatalf("wrong PackBits packet boundaries: %v", encoded)
	}
}

func TestPSDRowTableKeepsChannelOrderAndWhiteMatte(t *testing.T) {
	img := image.NewNRGBA(image.Rect(-4, 6, 15, 9))
	crop := image.Rect(2, 7, 13, 9)
	for x := crop.Min.X; x < crop.Max.X; x++ {
		copy(img.Pix[img.PixOffset(x, 7):], []byte{20, 34, 60, 128})
		copy(img.Pix[img.PixOffset(x, 8):], []byte{120, 1, 2, 0})
	}
	encoded, err := packPSDPlanes(t.Context(), img, crop, 0, 4, true)
	want := bytes.Repeat([]byte{0, 2}, 8)
	want = append(want, 246, 137, 246, 255, 246, 144, 246, 255, 246, 157, 246, 255, 246, 128, 246, 0)
	if err != nil || !bytes.Equal(encoded, want) {
		t.Fatalf("incorrect merged RLE payload: %v, %v", encoded, err)
	}

	encoded, err = packPSDPlanes(t.Context(), img, crop, 0, 1, false)
	if err != nil || !bytes.Equal(encoded, []byte{0, 2, 0, 2, 246, 20, 246, 120}) {
		t.Fatalf("incorrect unassociated layer RLE payload: %v, %v", encoded, err)
	}

	for y := crop.Min.Y; y < crop.Max.Y; y++ {
		for x := crop.Min.X; x < crop.Max.X; x++ {
			img.Pix[img.PixOffset(x, y)] = byte(x)
		}
	}
	if encoded, err := packPSDPlanes(t.Context(), img, crop, 0, 1, false); err != nil || encoded != nil {
		t.Fatalf("literal channel should favor raw data: %v, %v", encoded, err)
	}
}
