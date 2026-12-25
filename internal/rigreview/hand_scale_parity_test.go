package rigreview

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func makeSolidAlphaPNG(t *testing.T, w, h, ox0, oy0, ox1, oy1 int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	c := color.NRGBA{255, 200, 180, 255}
	for y := oy0; y < oy1; y++ {
		for x := ox0; x < ox1; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func packINPWithTextures(t *testing.T, children []any, pngBlobs [][]byte) []byte {
	t.Helper()
	doc := map[string]any{
		"nodes": map[string]any{
			"uuid":     1,
			"name":     "Root",
			"type":     "Node",
			"children": children,
		},
		"param": []any{},
	}
	jb, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	var out bytes.Buffer
	out.WriteString("TRNSRTS\x00")
	var u32 [4]byte
	binary.BigEndian.PutUint32(u32[:], uint32(len(jb)))
	out.Write(u32[:])
	out.Write(jb)

	out.WriteString("TEX_SECT")
	binary.BigEndian.PutUint32(u32[:], uint32(len(pngBlobs)))
	out.Write(u32[:])
	for _, b := range pngBlobs {
		binary.BigEndian.PutUint32(u32[:], uint32(len(b)))
		out.Write(u32[:])
		out.WriteByte(0) // PNG
		out.Write(b)
	}
	return out.Bytes()
}

func buildTexturedRectPart(uuid uint32, name string, x0, y0, x1, y1 float64, texID int) map[string]any {
	p := buildRectPart(uuid, name, x0, y0, x1, y1, -71.0)
	p["textures"] = []int{texID}
	return p
}

func TestHandScaleParityBalancedPasses(t *testing.T) {
	restPNG := makeSolidAlphaPNG(t, 200, 200, 0, 0, 200, 200)
	gripPNG := makeSolidAlphaPNG(t, 200, 200, 10, 15, 190, 185) // 180x170 opaque
	inp := packINPWithTextures(t, []any{
		buildTexturedRectPart(10, "common_L_hand_palm_back", -100, -100, 100, 100, 0),
		buildTexturedRectPart(11, "grip_palm_back_L", -100, -100, 100, 100, 1),
	}, [][]byte{restPNG, gripPNG})

	rep, err := AuditHandScaleParityBytes(inp, DefaultHandScaleOptions())
	if err != nil {
		t.Fatalf("AuditHandScaleParityBytes: %v", err)
	}
	if !rep.UsedTextureAlpha || !rep.Passed || len(rep.Findings) != 0 {
		t.Fatalf("expected clean pass with tex alpha, got tex=%v passed=%v findings=%+v", rep.UsedTextureAlpha, rep.Passed, rep.Findings)
	}
}

func TestHandScaleParityShrunkTransparentPaddingTrap(t *testing.T) {
	restPNG := makeSolidAlphaPNG(t, 200, 200, 0, 0, 200, 200)
	shrunkPNG := makeSolidAlphaPNG(t, 200, 200, 65, 60, 135, 140) // 70x80 opaque inside 200x200 canvas!
	inp := packINPWithTextures(t, []any{
		buildTexturedRectPart(10, "common_L_hand_palm_back", -100, -100, 100, 100, 0),
		buildTexturedRectPart(11, "grip_palm_back_L", -100, -100, 100, 100, 1),
	}, [][]byte{restPNG, shrunkPNG})

	rep, err := AuditHandScaleParityBytes(inp, DefaultHandScaleOptions())
	if err != nil {
		t.Fatalf("AuditHandScaleParityBytes: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected failure for shrunk transparent-padded grip hand")
	}
	gotShrunk, gotTrap := false, false
	for _, f := range rep.Findings {
		if f.Rule == "hand_swap_shrunk" && f.RecommendedScaleFactor > 2.4 && f.RecommendedScaleFactor < 2.9 {
			gotShrunk = true
		}
		if f.Rule == "hand_transparent_padding_trap" {
			gotTrap = true
		}
	}
	if !gotShrunk || !gotTrap {
		t.Fatalf("expected hand_swap_shrunk & hand_transparent_padding_trap, got %+v", rep.Findings)
	}
}

func TestHandScaleParityOversizedAndEmptyAlpha(t *testing.T) {
	restPNG := makeSolidAlphaPNG(t, 100, 100, 0, 0, 100, 100)
	bigPNG := makeSolidAlphaPNG(t, 100, 100, 0, 0, 100, 100)
	emptyPNG := makeSolidAlphaPNG(t, 32, 32, 0, 0, 0, 0)
	inp := packINPWithTextures(t, []any{
		buildTexturedRectPart(10, "common_R_hand_palm_back", -50, -50, 50, 50, 0),
		buildTexturedRectPart(11, "grip_palm_back_R", -100, -100, 100, 100, 1),
		buildTexturedRectPart(12, "common_R_hand_grip_front", -16, -16, 16, 16, 2),
	}, [][]byte{restPNG, bigPNG, emptyPNG})

	rep, err := AuditHandScaleParityBytes(inp, DefaultHandScaleOptions())
	if err != nil {
		t.Fatalf("AuditHandScaleParityBytes: %v", err)
	}
	gotBig, gotEmpty := false, false
	for _, f := range rep.Findings {
		if f.Rule == "hand_swap_oversized" {
			gotBig = true
		}
		if f.Rule == "hand_empty_alpha_part" && f.Part == "common_R_hand_grip_front" {
			gotEmpty = true
		}
	}
	if !gotBig || !gotEmpty {
		t.Fatalf("expected hand_swap_oversized & hand_empty_alpha_part, got %+v", rep.Findings)
	}
}

func TestAuditHandSilhouetteSausageFingers(t *testing.T) {
	// 4 parallel horizontal thin bars separated by empty gaps -> un-foreshortened "sausage/comb" hand.
	sausage := image.NewNRGBA(image.Rect(0, 0, 120, 120))
	c := color.NRGBA{250, 210, 195, 255}
	for _, y0 := range []int{10, 36, 62, 88} {
		for y := y0; y < y0+12; y++ {
			for x := 10; x < 110; x++ {
				sausage.SetNRGBA(x, y, c)
			}
		}
	}
	sm := AuditHandSilhouettePNG(sausage, 16)
	if !sm.IsSausageFingers || sm.HorizontalGapBands < 3 || sm.MaxStripAspectRatio <= 3.2 {
		t.Fatalf("expected sausage fingers detection, got %+v", sm)
	}

	// Compact solid curled fist -> passes cleanly.
	fist := image.NewNRGBA(image.Rect(0, 0, 120, 120))
	for y := 20; y < 100; y++ {
		for x := 25; x < 95; x++ {
			fist.SetNRGBA(x, y, c)
		}
	}
	fm := AuditHandSilhouettePNG(fist, 16)
	if fm.IsSausageFingers {
		t.Fatalf("expected compact fist to pass silhouette check, got %+v", fm)
	}
}
