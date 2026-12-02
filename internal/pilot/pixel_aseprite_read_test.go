package pilot

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOpenIndexedAsepriteWithCompressedLinkedCelAndReverseTag(t *testing.T) {
	var chunks, frames bytes.Buffer
	appendAsepriteLayer(&chunks, "角色", false)
	var palette [20]byte
	binary.LittleEndian.PutUint32(palette[:], 3)
	binary.LittleEndian.PutUint32(palette[8:], 2)
	appendAsepriteChunk(&chunks, 0x2019, append(palette[:], 0, 0, 20, 30, 40, 255,
		0, 0, 240, 0, 0, 255, 0, 0, 0, 0, 240, 255))
	var tag [29]byte
	tag[0], tag[12], tag[14], tag[27] = 1, 1, 1, 4
	appendAsepriteChunk(&chunks, 0x2018, append(tag[:], "back"...))
	var compressed bytes.Buffer
	compressor := zlib.NewWriter(&compressed)
	if _, err := compressor.Write([]byte{1, 2, 0}); err != nil {
		t.Fatal(err)
	}
	if err := compressor.Close(); err != nil {
		t.Fatal(err)
	}
	header := asepriteCelHeader(0, 2, image.Point{})
	cell := append(header[:], 3, 0, 1, 0)
	appendAsepriteChunk(&chunks, 0x2005, append(cell, compressed.Bytes()...))
	appendAsepriteFrame(&frames, &chunks, 4, 0)
	chunks.Reset()
	link := asepriteCelHeader(0, 1, image.Pt(-1, 0))
	link[6] = 128
	appendAsepriteChunk(&chunks, 0x2005, append(link[:], 0, 0))
	appendAsepriteFrame(&frames, &chunks, 1, 77)
	var file bytes.Buffer
	if err := writeAseprite(&file, image.Pt(3, 2), 2, 120, &frames); err != nil {
		t.Fatal(err)
	}
	file.Bytes()[12] = 8
	path := filepath.Join(t.TempDir(), "原稿.ASE")
	if err := os.WriteFile(path, file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	drawing, err := OpenPixelAnimation(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(drawing.Actions) != 1 || drawing.Actions[0].Name != "back" || !slices.Equal(drawing.Actions[0].PlaybackFrames(), []int{1, 0}) {
		t.Fatalf("unexpected action: %+v", drawing.Actions)
	}
	a, b := drawing.FrameImage(0), drawing.FrameImage(1)
	if a.NRGBAAt(0, 0) != (color.NRGBA{R: 240, A: 255}) || a.NRGBAAt(2, 0).A != 0 ||
		b.NRGBAAt(0, 0).B < 237 || b.NRGBAAt(0, 0).A != 128 || b.NRGBAAt(1, 0).A != 0 ||
		drawing.Frames[0].DurationMS != 120 || drawing.Frames[1].DurationMS != 77 {
		t.Fatalf("incorrect linked or indexed cel: %v %v %v %v", a.NRGBAAt(0, 0), a.NRGBAAt(2, 0), b.NRGBAAt(0, 0), b.NRGBAAt(1, 0))
	}
	var original bytes.Buffer
	if err := drawing.WriteAseprite(t.Context(), &original); err != nil || !bytes.Equal(original.Bytes(), file.Bytes()) {
		t.Fatalf("Aseprite re-export changed the original file: %v", err)
	}
	if err := drawing.SetFrameTimings([]PixelFrameTiming{{Frame: 1, DurationMS: 45}, {Frame: 2, DurationMS: 0}}); err == nil || drawing.Frames[0].DurationMS != 120 {
		t.Fatal("an invalid batch must leave every frame unchanged")
	}
	if err := drawing.SetFrameTimings([]PixelFrameTiming{{Frame: 1, DurationMS: 90}, {Frame: 1, DurationMS: 91}}); err == nil {
		t.Fatal("a batch with repeated frame numbers must be rejected")
	}
	if err := drawing.SetFrameTimings([]PixelFrameTiming{{Frame: 2, DurationMS: 330}}); err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(file.Bytes())
	binary.LittleEndian.PutUint16(want[128+ase32(want[128:])+8:], 330)
	var revised bytes.Buffer
	if err := drawing.WriteAseprite(t.Context(), &revised); err != nil || !bytes.Equal(revised.Bytes(), want) {
		t.Fatalf("timing edit must preserve indexed cels, legacy duration, tags and container data: %v", err)
	}
	if _, err := drawing.FrameProject(t.Context(), 2, 1, "半透明"); err == nil || !strings.Contains(err.Error(), "半透明") {
		t.Fatalf("a semi-transparent linked cel must be rejected for opaque-cell editing: %v", err)
	}
}

func TestAsepritePlaybackPasses(t *testing.T) {
	for _, test := range []struct {
		name, direction string
		to, repeat      int
		want            []int
	}{
		{"loop", "pingpong", 2, 0, []int{0, 1, 2, 1}},
		{"once", "pingpong_reverse", 2, 1, []int{2, 1, 0}},
		{"round trip", "pingpong", 2, 2, []int{0, 1, 2, 1, 0}},
		{"three legs", "pingpong_reverse", 2, 3, []int{2, 1, 0, 1, 2, 1, 0}},
		{"restart", "reverse", 2, 2, []int{2, 1, 0, 2, 1, 0}},
		{"single frame", "pingpong", 0, 3, []int{0, 0, 0}},
	} {
		t.Run(test.name, func(t *testing.T) {
			action := PixelAction{To: test.to, Direction: test.direction, Repeat: test.repeat, Loop: test.repeat == 0}
			order := action.PlaybackFrames()
			passes, finalSlots := action.PlaybackPasses()
			got := append(slices.Repeat(order, passes), order[:finalSlots]...)
			if !slices.Equal(got, test.want) {
				t.Fatalf("playback = %v, want %v", got, test.want)
			}
		})
	}
}

func TestOpenAsepriteCompositesNestedGroupsBeforeApplyingOpacity(t *testing.T) {
	var chunks, frames bytes.Buffer
	addLayer := func(name string, flags, kind, depth uint16, opacity byte) {
		layer := make([]byte, 18)
		binary.LittleEndian.PutUint16(layer, flags)
		binary.LittleEndian.PutUint16(layer[2:], kind)
		binary.LittleEndian.PutUint16(layer[4:], depth)
		layer[12] = opacity
		binary.LittleEndian.PutUint16(layer[16:], uint16(len(name)))
		appendAsepriteChunk(&chunks, 0x2004, append(layer, name...))
	}
	addCel := func(layer uint16, x, width int, fill color.NRGBA) {
		header := asepriteCelHeader(layer, 0, image.Pt(x, 0))
		pixels := bytes.Repeat([]byte{fill.R, fill.G, fill.B, fill.A}, width)
		body := append(header[:], byte(width), 0, 1, 0)
		appendAsepriteChunk(&chunks, 0x2005, append(body, pixels...))
	}
	addLayer("背景", 1, 0, 0, 255)
	addLayer("外组", 1, 1, 0, 128)
	addLayer("下笔", 1, 0, 1, 255)
	addLayer("内组", 1, 1, 1, 64)
	addLayer("上笔", 1, 0, 2, 255)
	addLayer("全透明组", 1, 1, 1, 0)
	addLayer("透明组内", 1, 0, 2, 255)
	addLayer("隐藏组", 0, 1, 0, 255)
	addLayer("隐藏组内", 1, 0, 1, 255)
	addLayer("前景", 1, 0, 0, 255)
	red := color.NRGBA{R: 255, A: 255}
	green := color.NRGBA{G: 255, A: 255}
	blue := color.NRGBA{B: 255, A: 255}
	yellow := color.NRGBA{R: 255, G: 255, A: 255}
	addCel(0, 2, 2, blue)
	addCel(2, 0, 3, red)
	addCel(4, 1, 2, green)
	addCel(6, 3, 1, red)
	addCel(8, 0, 5, blue)
	addCel(9, 4, 1, yellow)
	appendAsepriteFrame(&frames, &chunks, 16, 110)
	chunks.Reset()
	for _, layer := range []uint16{0, 2, 4, 6, 9} {
		x := map[uint16]int{0: 2, 2: -1, 4: 1, 6: 3, 9: 4}[layer]
		link := asepriteCelHeader(layer, 1, image.Pt(x, 0))
		appendAsepriteChunk(&chunks, 0x2005, append(link[:], 0, 0))
	}
	appendAsepriteFrame(&frames, &chunks, 5, 73)
	chunks.Reset()
	for _, placement := range []struct {
		layer uint16
		x     int
		z     int16
	}{{0, 2, 0}, {2, 0, 1}, {4, 1, 32767}, {9, 2, -2}} {
		link := asepriteCelHeader(placement.layer, 1, image.Pt(placement.x, 0))
		binary.LittleEndian.PutUint16(link[9:], uint16(placement.z))
		appendAsepriteChunk(&chunks, 0x2005, append(link[:], 0, 0))
	}
	appendAsepriteFrame(&frames, &chunks, 4, 123)
	var file bytes.Buffer
	if err := writeAseprite(&file, image.Pt(5, 1), 3, 110, &frames); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "groups.aseprite")
	open := func(flags uint32) *PixelAnimation {
		t.Helper()
		binary.LittleEndian.PutUint32(file.Bytes()[14:], flags)
		if err := os.WriteFile(path, file.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		model, err := OpenPixelAnimation(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		return model
	}
	modern := open(1 | aseCompositeGroups)
	first, second := modern.FrameImage(0), modern.FrameImage(1)
	if first.NRGBAAt(0, 0) != (color.NRGBA{R: 255, A: 128}) || first.NRGBAAt(3, 0) != blue ||
		first.NRGBAAt(4, 0) != yellow || second.NRGBAAt(2, 0) != (color.NRGBA{G: 32, B: 223, A: 255}) {
		t.Fatalf("unexpected transparent group, hidden layer, or linked cel: %v %v %v %v",
			first.NRGBAAt(0, 0), first.NRGBAAt(3, 0), first.NRGBAAt(4, 0), second.NRGBAAt(2, 0))
	}
	overlap := first.NRGBAAt(1, 0)
	if overlap.R < 190 || overlap.R > 192 || overlap.G < 63 || overlap.G > 65 || overlap.B != 0 || overlap.A != 128 {
		t.Fatalf("group opacity must be applied to the composite, got %v", overlap)
	}
	shifted := modern.FrameImage(2)
	if shifted.NRGBAAt(1, 0) != (color.NRGBA{R: 255, A: 128}) ||
		shifted.NRGBAAt(2, 0) != (color.NRGBA{R: 255, G: 127, A: 255}) {
		t.Fatalf("linked cel offsets must sort inside each sibling scope: %v %v", shifted.NRGBAAt(1, 0), shifted.NRGBAAt(2, 0))
	}
	var original bytes.Buffer
	if err := modern.WriteAseprite(t.Context(), &original); err != nil || !bytes.Equal(original.Bytes(), file.Bytes()) {
		t.Fatalf("saving should preserve the original groups: %v", err)
	}
	legacyModel := open(1)
	legacy := legacyModel.FrameImage(0)
	if legacy.NRGBAAt(0, 0) != red || legacy.NRGBAAt(1, 0) != green || legacy.NRGBAAt(3, 0) != red {
		t.Fatalf("legacy non-isolated groups must ignore group opacity: %v %v %v",
			legacy.NRGBAAt(0, 0), legacy.NRGBAAt(1, 0), legacy.NRGBAAt(3, 0))
	}
	if got := legacyModel.FrameImage(2).NRGBAAt(2, 0); got != green {
		t.Fatalf("a legacy flattened group may restack a child across groups: %v", got)
	}
}

func TestAsepriteDrawOrderKeepsEmptySlotsAndUsesSignedTies(t *testing.T) {
	red := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	green := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	blue := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	painted := []*image.NRGBA{red, nil, green, nil, blue}
	placements := map[int]aseCel{0: {zIndex: 1}, 4: {zIndex: -2}}
	got := orderedAseCels([]int{0, 1, 2, 3, 4}, painted, placements)
	if !slices.Equal(got, []int{0, 4, 2}) {
		t.Fatal("empty positions must count, and a negative offset must sort behind an unshifted cel at the same depth")
	}
}

func TestAsepriteFrameProjectKeepsLinkPlacementStackAndEmptyLayer(t *testing.T) {
	var chunks, frames, file bytes.Buffer
	appendAsepriteLayer(&chunks, "袖口", false)
	appendAsepriteLayer(&chunks, "空层", false)
	appendAsepriteLayer(&chunks, "裙摆", true)
	blue := color.NRGBA{B: 200, A: 255}
	red := color.NRGBA{R: 225, A: 255}
	sleeve := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	sleeve.SetNRGBA(0, 0, red)
	appendAsepriteCel(&chunks, sleeve, 0)
	appendAsepriteFrame(&frames, &chunks, 4, 90)
	chunks.Reset()
	link := asepriteCelHeader(0, 1, image.Pt(2, 1))
	binary.LittleEndian.PutUint16(link[9:], 3)
	appendAsepriteChunk(&chunks, 0x2005, append(link[:], 0, 0))
	skirt := image.NewNRGBA(image.Rect(2, 1, 4, 2))
	skirt.SetNRGBA(2, 1, blue)
	skirt.SetNRGBA(3, 1, blue)
	appendAsepriteCel(&chunks, skirt, 2)
	appendAsepriteFrame(&frames, &chunks, 2, 125)
	if err := writeAseprite(&file, image.Pt(4, 3), 2, 90, &frames); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "帧.aseprite")
	if err := os.WriteFile(path, file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	animation, err := OpenPixelAnimation(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	project, err := animation.FrameProject(t.Context(), 2, 3, "选定帧")
	if err != nil {
		t.Fatal(err)
	}
	rev := project.Revisions[0]
	if rev.Width != 12 || rev.Height != 9 || !rev.IsPixelGrid() || len(rev.Layers) != 3 {
		t.Fatalf("unexpected project: %+v", rev.Brief)
	}
	if rev.Layers[0].Name != "裙摆" || !rev.Layers[0].Locked || rev.Layers[1].Name != "空层" ||
		len(rev.Layers[1].Marks) != 0 || rev.Layers[2].Name != "袖口" || rev.Layers[2].Locked {
		t.Fatalf("unexpected frame layer order or locks: %+v", rev.Layers)
	}
	var rendered bytes.Buffer
	if native, err := WritePixelAseprite(t.Context(), &rendered, rev); err != nil || native != [2]int{4, 3} {
		t.Fatalf("failed native cell export: %v %v", native, err)
	}
	newDrawing := filepath.Join(t.TempDir(), "导出.aseprite")
	if err := os.WriteFile(newDrawing, rendered.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	opened, err := OpenPixelAnimation(t.Context(), newDrawing)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(opened.FrameImage(0).Pix, animation.FrameImage(1).Pix) ||
		opened.FrameImage(0).NRGBAAt(2, 1) != red || opened.FrameImage(0).NRGBAAt(3, 1) != blue {
		t.Fatal("the exported grid no longer matches the selected source frame")
	}
}

func TestAsepriteBlendModesInGroupsAndSpriteSheet(t *testing.T) {
	var chunks, frames, file bytes.Buffer
	layer := func(name string, group bool, depth byte, blend aseBlendMode, opacity byte) {
		header := make([]byte, 18)
		header[0], header[4], header[12], header[16] = 1, depth, opacity, byte(len(name))
		if group {
			header[2] = 1
		}
		binary.LittleEndian.PutUint16(header[10:], uint16(blend))
		appendAsepriteChunk(&chunks, 0x2004, append(header, name...))
	}
	cel := func(index uint16, x, width int, r, g, b byte) {
		header := asepriteCelHeader(index, 0, image.Pt(x, 0))
		pixels := bytes.Repeat([]byte{r, g, b, 255}, width)
		body := append(header[:], byte(width), 0, 1, 0)
		appendAsepriteChunk(&chunks, 0x2005, append(body, pixels...))
	}
	layer("base", false, 0, aseNormal, 255)
	layer("multiply group", true, 0, aseMultiply, 128)
	layer("paint", false, 1, aseNormal, 255)
	layer("screen", false, 1, aseScreen, 255)
	cel(0, 0, 2, 200, 100, 80)
	cel(2, 0, 3, 120, 80, 200)
	cel(3, 1, 2, 80, 0, 100)
	appendAsepriteFrame(&frames, &chunks, 7, 90)
	chunks.Reset()
	for _, index := range []uint16{0, 2, 3} {
		header := asepriteCelHeader(index, 1, image.Point{})
		appendAsepriteChunk(&chunks, 0x2005, append(header[:], 0, 0))
	}
	appendAsepriteFrame(&frames, &chunks, 3, 140)
	if err := writeAseprite(&file, image.Pt(3, 1), 2, 90, &frames); err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint32(file.Bytes()[14:], 1|aseCompositeGroups)
	path := filepath.Join(t.TempDir(), "blend.aseprite")
	if err := os.WriteFile(path, file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	animation, err := OpenPixelAnimation(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	shadow := color.NRGBA{R: 147, G: 66, B: 72, A: 255}
	highlight := color.NRGBA{R: 164, G: 66, B: 75, A: 255}
	want := [2][3]color.NRGBA{
		{shadow, highlight, {R: 162, G: 80, B: 222, A: 128}},
		{highlight, highlight, {R: 120, G: 80, B: 200, A: 128}},
	}
	var atlas, timings, saved bytes.Buffer
	if err := animation.WriteSpriteSheet(t.Context(), &atlas, &timings, "atlas.png"); err != nil {
		t.Fatal(err)
	}
	sheet, err := png.Decode(&atlas)
	if err != nil {
		t.Fatal(err)
	}
	for frame, pixels := range want {
		preview := animation.FrameImage(frame)
		for x, pixel := range pixels {
			if got := preview.NRGBAAt(x, 0); got != pixel {
				t.Fatalf("frame %d x=%d: got %v, want %v", frame, x, got, pixel)
			}
			if got := color.NRGBAModel.Convert(sheet.At(3*frame+x, 0)); got != pixel {
				t.Fatalf("atlas frame %d x=%d: got %v, want %v", frame, x, got, pixel)
			}
		}
	}
	if err := animation.WriteAseprite(t.Context(), &saved); err != nil || !bytes.Equal(saved.Bytes(), file.Bytes()) {
		t.Fatalf("saving must preserve blend modes and groups: %v", err)
	}
}
