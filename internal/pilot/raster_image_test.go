package pilot

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func makeTestPNGBase64(t *testing.T, img image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestRasterImageValidateDecodeAndRender(t *testing.T) {
	// 2x2 test image: top-left red, top-right green, bottom-left blue, bottom-right transparent.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	src.SetNRGBA(1, 0, color.NRGBA{0, 255, 0, 255})
	src.SetNRGBA(0, 1, color.NRGBA{0, 0, 255, 255})
	src.SetNRGBA(1, 1, color.NRGBA{255, 255, 255, 0})

	b64 := makeTestPNGBase64(t, src)
	spec := &RasterImageSpec{
		DataBase64: b64,
		X:          10,
		Y:          10,
		Width:      20,
		Height:     20,
		Filter:     ImageFilterNearest,
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("validate failed: %v", err)
	}
	cp := spec.Clone()
	if !spec.Equal(cp) {
		t.Fatal("clone should equal original")
	}

	decoded, err := spec.Decode()
	if err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if decoded.Rect.Dx() != 2 || decoded.Rect.Dy() != 2 {
		t.Fatalf("unexpected decoded size: %v", decoded.Rect)
	}

	// Render nearest neighbor.
	dst := image.NewRGBA64(image.Rect(0, 0, 40, 40))
	if err := spec.RenderInto(context.Background(), dst, nil, 65535, BlendNormal, ColorSpaceSRGB, 1); err != nil {
		t.Fatalf("RenderInto nearest failed: %v", err)
	}
	if p := dst.RGBA64At(12, 12); p.R != 65535 || p.G != 0 || p.B != 0 || p.A != 65535 {
		t.Fatalf("top-left should be red, got %+v", p)
	}
	if p := dst.RGBA64At(28, 12); p.R != 0 || p.G != 65535 || p.B != 0 || p.A != 65535 {
		t.Fatalf("top-right should be green, got %+v", p)
	}
	if p := dst.RGBA64At(12, 28); p.R != 0 || p.G != 0 || p.B != 65535 || p.A != 65535 {
		t.Fatalf("bottom-left should be blue, got %+v", p)
	}
	if p := dst.RGBA64At(28, 28); p.A != 0 {
		t.Fatalf("bottom-right should be transparent, got %+v", p)
	}

	// Render bilinear produces smooth intermediate blend between red and green at horizontal center.
	bi := spec.Clone()
	bi.Filter = ImageFilterBilinear
	dstBi := image.NewRGBA64(image.Rect(0, 0, 40, 40))
	if err := bi.RenderInto(context.Background(), dstBi, nil, 65535, BlendNormal, ColorSpaceSRGB, 1); err != nil {
		t.Fatalf("RenderInto bilinear failed: %v", err)
	}
	mid := dstBi.RGBA64At(20, 12)
	if mid.R < 20000 || mid.G < 20000 {
		t.Fatalf("expected blended red+green at center under bilinear, got %+v", mid)
	}

	// Render rotated 90 degrees clockwise: top-left red moves to top-right!
	rot := spec.Clone()
	rot.Angle = 90
	dstRot := image.NewRGBA64(image.Rect(0, 0, 40, 40))
	if err := rot.RenderInto(context.Background(), dstRot, nil, 65535, BlendNormal, ColorSpaceSRGB, 1); err != nil {
		t.Fatalf("RenderInto rotated failed: %v", err)
	}
	tr := dstRot.RGBA64At(28, 12)
	if tr.R != 65535 || tr.G != 0 || tr.B != 0 || tr.A != 65535 {
		t.Fatalf("after 90deg CW rotation, top-right should be red, got %+v", tr)
	}

	// Render with clip mask zeros outside clip.
	clip := image.NewAlpha16(image.Rect(0, 0, 40, 40))
	clip.SetAlpha16(12, 12, color.Alpha16{A: 32768})
	dstClip := image.NewRGBA64(image.Rect(0, 0, 40, 40))
	if err := spec.RenderInto(context.Background(), dstClip, clip, 65535, BlendNormal, ColorSpaceLinear, 1); err != nil {
		t.Fatalf("RenderInto clipped failed: %v", err)
	}
	if dstClip.RGBA64At(12, 12).A != 32768 || dstClip.RGBA64At(28, 12).A != 0 {
		t.Fatalf("clip mask not respected: (12,12)=%+v (28,12)=%+v", dstClip.RGBA64At(12, 12), dstClip.RGBA64At(28, 12))
	}

	// Validation errors.
	bad := []*RasterImageSpec{
		{DataBase64: "", X: 0, Y: 0, Width: 10, Height: 10},
		{DataBase64: b64, X: 0, Y: 0, Width: 0, Height: 10},
		{DataBase64: b64, X: 0, Y: 0, Width: 10, Height: 10, Filter: "bicubic"},
		{DataBase64: b64, X: 0, Y: 0, Width: 10, Height: 10, Angle: 9999},
	}
	for i, bs := range bad {
		if err := bs.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, bs)
		}
	}
}
