package psdimport

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeGradientRect(w, h, pad int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w+2*pad, h+2*pad))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x+pad, y+pad, color.NRGBA{
				R: uint8((int(c.R) + x*3) & 0xff),
				G: uint8((int(c.G) + y*5) & 0xff),
				B: c.B,
				A: c.A,
			})
		}
	}
	return img
}

func TestReadPSD_RawAndRLE_RGB8_TightCrop(t *testing.T) {
	for _, rle := range []bool{false, true} {
		name := "raw"
		if rle {
			name = "rle"
		}
		t.Run(name, func(t *testing.T) {
			// Image with 4px transparent margin around a 16x12 painted block.
			padded := makeGradientRect(16, 12, 4, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
			// Second layer with semi-transparent pixels and solid runs (good PackBits stress).
			solid := image.NewNRGBA(image.Rect(0, 0, 20, 10))
			for y := 0; y < 10; y++ {
				for x := 0; x < 20; x++ {
					solid.SetNRGBA(x, y, color.NRGBA{R: 42, G: 128, B: 220, A: 180})
				}
			}

			layers := []WriteLayerSpec{
				{
					Name:       "torso",
					LayerID:    101,
					Left:       10,
					Top:        20,
					Image:      padded,
					BlendMode:  "norm",
					Opacity:    255,
					OpacitySet: true,
				},
				{
					Name:       "腮红_blush", // odd UTF-16 length test!
					LayerID:    102,
					Left:       30,
					Top:        40,
					Image:      solid,
					BlendMode:  "mul ",
					Opacity:    180,
					OpacitySet: true,
					Clipping:   true,
					Hidden:     true,
				},
			}

			var buf bytes.Buffer
			err := WriteMinimalPSD(&buf, WriteOptions{
				CanvasWidth:  128,
				CanvasHeight: 128,
				ColorMode:    ColorModeRGB,
				CompressRLE:  rle,
				MergedAlpha:  true,
			}, layers)
			if err != nil {
				t.Fatalf("WriteMinimalPSD: %v", err)
			}

			doc, err := ReadPSD(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("ReadPSD: %v", err)
			}
			if doc.CanvasWidth != 128 || doc.CanvasHeight != 128 {
				t.Fatalf("canvas = %dx%d, want 128x128", doc.CanvasWidth, doc.CanvasHeight)
			}
			if !doc.MergedAlpha {
				t.Fatalf("expected MergedAlpha=true for negative layer count")
			}
			if len(doc.Layers) != 2 {
				t.Fatalf("got %d layers, want 2", len(doc.Layers))
			}

			l0 := doc.Layers[0]
			if l0.Name != "torso" || l0.LayerID != 101 || !l0.Visible || l0.Opacity != 255 || l0.BlendMode != "norm" {
				t.Fatalf("unexpected layer 0 metadata: %+v", l0)
			}
			// Tight crop should have stripped the 4px transparent margin!
			if l0.Left != 14 || l0.Top != 24 || l0.Width != 16 || l0.Height != 12 {
				t.Fatalf("layer 0 tight crop = (%d,%d) %dx%d, want (14,24) 16x12", l0.Left, l0.Top, l0.Width, l0.Height)
			}
			for y := 0; y < 12; y++ {
				for x := 0; x < 16; x++ {
					got := l0.Image.NRGBAAt(x, y)
					want := padded.NRGBAAt(x+4, y+4)
					if got != want {
						t.Fatalf("layer 0 pixel (%d,%d) = %v, want %v", x, y, got, want)
					}
				}
			}

			l1 := doc.Layers[1]
			if l1.Name != "腮红_blush" || l1.LayerID != 102 || l1.Visible || l1.Opacity != 180 || l1.BlendMode != "mul " || !l1.Clipping {
				t.Fatalf("unexpected layer 1 metadata: %+v", l1)
			}
			if l1.Left != 30 || l1.Top != 40 || l1.Width != 20 || l1.Height != 10 {
				t.Fatalf("layer 1 bounds = (%d,%d) %dx%d, want (30,40) 20x10", l1.Left, l1.Top, l1.Width, l1.Height)
			}
			if got := l1.Image.NRGBAAt(7, 3); got != (color.NRGBA{R: 42, G: 128, B: 220, A: 180}) {
				t.Fatalf("layer 1 pixel = %v, want {42 128 220 180}", got)
			}
		})
	}
}

func TestReadPSD_Grayscale8(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 10, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 10; x++ {
			v := uint8(50 + x*10 + y*5)
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	var buf bytes.Buffer
	err := WriteMinimalPSD(&buf, WriteOptions{
		CanvasWidth:  32,
		CanvasHeight: 32,
		ColorMode:    ColorModeGrayscale,
		CompressRLE:  true,
	}, []WriteLayerSpec{{Name: "mask_gray", Left: 5, Top: 6, Image: img}})
	if err != nil {
		t.Fatalf("WriteMinimalPSD: %v", err)
	}

	doc, err := ReadPSD(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("ReadPSD grayscale: %v", err)
	}
	if doc.ColorMode != ColorModeGrayscale || len(doc.Layers) != 1 {
		t.Fatalf("unexpected doc: mode=%d layers=%d", doc.ColorMode, len(doc.Layers))
	}
	got := doc.Layers[0].Image.NRGBAAt(3, 2)
	want := uint8(50 + 3*10 + 2*5)
	if got.R != want || got.G != want || got.B != want || got.A != 255 {
		t.Fatalf("grayscale pixel = %v, want gray=%d alpha=255", got, want)
	}
}

func TestReadPSD_GroupsAndPilotFormat(t *testing.T) {
	// Emulate pilot/psd.go structure:
	// - Image resources with ICC profile block (1039)
	// - Negative layer count
	// - Bottom-to-top groups: SectionDivider ("</Layer group>") -> paint layers -> SectionClosedDir ("Head")
	// - Nested group inside Head: Eyes
	resources := binary.BigEndian.AppendUint16([]byte("8BIM"), 1039)
	resources = append(resources, 0, 0) // empty Pascal name
	fakeICC := make([]byte, 32)
	resources = binary.BigEndian.AppendUint32(resources, uint32(len(fakeICC)))
	resources = append(resources, fakeICC...)

	dot := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(dot.Pix); i += 4 {
		dot.Pix[i], dot.Pix[i+1], dot.Pix[i+2], dot.Pix[i+3] = 240, 200, 180, 255
	}

	layers := []WriteLayerSpec{
		// Bottom: torso outside group
		{Name: "body", LayerID: 1, Left: 20, Top: 60, Image: dot},
		// Group Head bottom divider
		{Name: "</Layer group>", LayerID: 2, Section: SectionDivider},
		{Name: "顔", LayerID: 3, Left: 20, Top: 20, Image: dot},
		// Nested group Eyes bottom divider
		{Name: "</Layer group>", LayerID: 4, Section: SectionDivider},
		{Name: "左目", LayerID: 5, Left: 24, Top: 24, Image: dot},
		{Name: "右目", LayerID: 6, Left: 32, Top: 24, Image: dot},
		// Nested group Eyes top folder
		{Name: "Eyes", LayerID: 7, Section: SectionOpenDir, BlendMode: "pass"},
		// Group Head top folder
		{Name: "Head", LayerID: 8, Section: SectionClosedDir, BlendMode: "norm"},
	}

	var buf bytes.Buffer
	err := WriteMinimalPSD(&buf, WriteOptions{
		CanvasWidth:  100,
		CanvasHeight: 100,
		ColorMode:    ColorModeRGB,
		CompressRLE:  true,
		MergedAlpha:  true,
		Resources:    resources,
	}, layers)
	if err != nil {
		t.Fatalf("WriteMinimalPSD: %v", err)
	}

	// Also test ReadPSDFile via temp dir.
	path := filepath.Join(t.TempDir(), "pilot_compat.psd")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write temp psd: %v", err)
	}
	doc, err := ReadPSDFile(path)
	if err != nil {
		t.Fatalf("ReadPSDFile: %v", err)
	}

	paint := doc.PaintLayers()
	if len(paint) != 4 {
		t.Fatalf("got %d paint layers, want 4", len(paint))
	}
	if len(doc.Groups) != 2 {
		t.Fatalf("got %d groups, want 2: %+v", len(doc.Groups), doc.Groups)
	}
	if doc.Groups[0].Name != "Head" || doc.Groups[0].Open {
		t.Fatalf("group 0 = %+v, want closed Head", doc.Groups[0])
	}
	if doc.Groups[1].Name != "Eyes" || !doc.Groups[1].Open || doc.Groups[1].Parent != "Head" {
		t.Fatalf("group 1 = %+v, want open Eyes with parent Head", doc.Groups[1])
	}

	// Verify nested group paths.
	byName := map[string]Layer{}
	for _, l := range paint {
		byName[l.Name] = l
	}
	if len(byName["body"].GroupPath) != 0 {
		t.Fatalf("body group path = %v, want empty", byName["body"].GroupPath)
	}
	if got := strings.Join(byName["顔"].GroupPath, "/"); got != "Head" {
		t.Fatalf("顔 group path = %q, want Head", got)
	}
	if got := strings.Join(byName["左目"].GroupPath, "/"); got != "Head/Eyes" {
		t.Fatalf("左目 group path = %q, want Head/Eyes", got)
	}
}

func TestReadPSD_ErrorCases(t *testing.T) {
	makeHeader := func(sig string, ver, ch uint16, h, w uint32, depth, mode uint16) []byte {
		be := binary.BigEndian
		var b []byte
		b = append(b, sig...)
		b = be.AppendUint16(b, ver)
		b = append(b, 0, 0, 0, 0, 0, 0)
		b = be.AppendUint16(b, ch)
		b = be.AppendUint32(b, h)
		b = be.AppendUint32(b, w)
		b = be.AppendUint16(b, depth)
		b = be.AppendUint16(b, mode)
		return b
	}

	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"bad_magic", makeHeader("XXXX", 1, 4, 16, 16, 8, 3), "invalid signature"},
		{"psb_v2", makeHeader("8BPS", 2, 4, 16, 16, 8, 3), "PSB (version 2)"},
		{"depth_16", makeHeader("8BPS", 1, 4, 16, 16, 16, 3), "unsupported bit depth 16"},
		{"cmyk_mode", makeHeader("8BPS", 1, 4, 16, 16, 8, 4), "unsupported color mode 4"},
		{"truncated", []byte("8BPS\x00\x01"), "truncated"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadPSD(bytes.NewReader(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestReadPSD_PackBitsNoOpAndTransparentAndLsdk(t *testing.T) {
	// 1. Direct PackBits -128 no-op decoding
	dst := make([]byte, 5)
	// [0x80 (-128 noop), 0x01 (2 literals: 10, 20), 0xFE (-2 => 3 repeats of 99)]
	if err := decodePackBits(dst, []byte{0x80, 0x01, 10, 20, 0xfe, 99}); err != nil {
		t.Fatalf("decodePackBits with noop: %v", err)
	}
	want := []byte{10, 20, 99, 99, 99}
	if !bytes.Equal(dst, want) {
		t.Fatalf("decodePackBits = %v, want %v", dst, want)
	}

	// 2. Transparent 1x1 layer (as emitted by pilot/psd.go)
	transparent1x1 := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	var buf bytes.Buffer
	if err := WriteMinimalPSD(&buf, WriteOptions{
		CanvasWidth:  32,
		CanvasHeight: 32,
		CompressRLE:  false,
	}, []WriteLayerSpec{{Name: "empty_layer", Image: transparent1x1}}); err != nil {
		t.Fatalf("WriteMinimalPSD transparent: %v", err)
	}
	doc, err := ReadPSD(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("ReadPSD transparent: %v", err)
	}
	if len(doc.Layers) != 1 || !doc.Layers[0].Transparent || doc.Layers[0].Image != nil {
		t.Fatalf("expected transparent layer with nil image, got %+v", doc.Layers[0])
	}

	// 3. Flat PSD with zero layer/mask info section
	be := binary.BigEndian
	var flat []byte
	flat = append(flat, "8BPS"...)
	flat = be.AppendUint16(flat, 1)
	flat = append(flat, 0, 0, 0, 0, 0, 0)
	flat = be.AppendUint16(flat, 3)
	flat = be.AppendUint32(flat, 16)
	flat = be.AppendUint32(flat, 16)
	flat = be.AppendUint16(flat, 8)
	flat = be.AppendUint16(flat, ColorModeRGB)
	flat = be.AppendUint32(flat, 0) // color mode
	flat = be.AppendUint32(flat, 0) // resources
	flat = be.AppendUint32(flat, 0) // empty layer/mask section
	fdoc, err := ReadPSD(bytes.NewReader(flat))
	if err != nil {
		t.Fatalf("ReadPSD flat: %v", err)
	}
	if len(fdoc.Layers) != 0 || fdoc.CanvasWidth != 16 || fdoc.CanvasHeight != 16 {
		t.Fatalf("unexpected flat doc: %+v", fdoc)
	}

	// 4. Verify lsdk tagged block is parsed identically to lsct & Pascal fallback when luni absent
	var lsdkBuf bytes.Buffer
	dot := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < len(dot.Pix); i += 4 {
		dot.Pix[i], dot.Pix[i+3] = 255, 255
	}
	if err := WriteMinimalPSD(&lsdkBuf, WriteOptions{CanvasWidth: 32, CanvasHeight: 32}, []WriteLayerSpec{
		{Name: "</Layer group>", Section: SectionDivider},
		{Name: "face", PascalName: "face_pascal", Left: 4, Top: 4, Image: dot},
		{Name: "Nested", Section: SectionOpenDir},
	}); err != nil {
		t.Fatalf("WriteMinimalPSD lsdk: %v", err)
	}
	// Replace "8BIMlsct" with "8BIMlsdk" and neutralize "8BIMluni" -> "8BIMxxxx" to test both!
	raw := bytes.ReplaceAll(lsdkBuf.Bytes(), []byte("8BIMlsct"), []byte("8BIMlsdk"))
	raw = bytes.ReplaceAll(raw, []byte("8BIMluni"), []byte("8BIMxxxx"))
	ldoc, err := ReadPSD(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadPSD lsdk+pascal: %v", err)
	}
	if len(ldoc.Groups) != 1 || ldoc.Groups[0].Name != "Nested" {
		t.Fatalf("expected lsdk group Nested, got %+v", ldoc.Groups)
	}
	paint := ldoc.PaintLayers()
	if len(paint) != 1 || paint[0].Name != "face_pascal" || len(paint[0].GroupPath) != 1 || paint[0].GroupPath[0] != "Nested" {
		t.Fatalf("unexpected paint layer with lsdk+pascal: %+v", paint)
	}
}
