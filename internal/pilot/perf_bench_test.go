package pilot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"testing"
	"time"
)

// buildHeavyRev builds a deterministic v0.4.1-style many-layer artwork that
// exercises every layer-level effect: blur, opacity, non-normal blend modes,
// procedural textures, gradients, clip-to-below, erase marks, strokes and
// pressure strokes. Coordinates are expressed in a 2048 design space and
// scaled to w x h.
func buildHeavyRev(tb testing.TB, w, h, layerCount int) Revision {
	tb.Helper()
	sx := float64(w) / 2048
	sy := float64(h) / 2048
	pt := func(x, y float64) string { return fmt.Sprintf("%.2f %.2f", x*sx, y*sy) }
	rect := func(x0, y0, x1, y1 float64) string {
		return "M " + pt(x0, y0) + " L " + pt(x1, y0) + " L " + pt(x1, y1) + " L " + pt(x0, y1) + " Z"
	}
	blends := []string{BlendMultiply, BlendScreen, BlendOverlay, BlendSoftLight, "", BlendHardLight, BlendAdd, BlendDarken}
	textures := []string{TexturePaperGrain, TextureNoise, TextureHalftone}
	shapes := map[string]Shape{
		"stage": {Path: rect(96, 96, 1952, 1952)},
	}
	layers := make([]Layer, 0, layerCount)
	for li := range layerCount {
		cx := 300 + float64((li*397)%1450)
		cy := 300 + float64((li*613)%1450)
		r := 180 + float64((li*71)%260)
		layer := Layer{ID: fmt.Sprintf("layer-%02d", li), Name: fmt.Sprintf("Layer %02d", li)}
		if li > 0 {
			layer.BlendMode = blends[li%len(blends)]
			op := uint16(36000 + (li*2711)%29000)
			layer.Opacity = &op
			layer.BlurRadius = float32(8 + (li*5)%17) // 8..24
			if li%3 == 0 {
				layer.Texture = &TextureOverlay{Kind: textures[li%len(textures)], Scale: float64(4 + li%9), Strength: 0.35, Seed: uint32(li * 31)}
			}
			if li%7 == 6 {
				layer.ClipToBelow = true
			}
		}
		marks := []Mark{
			{
				ID:    fmt.Sprintf("fill-%02d", li),
				Stage: Base,
				Path:  ellipse(cx*sx, cy*sy, r*sx, r*0.8*sy),
				Gradient: &Gradient{
					Kind:  GradientLinear,
					Start: [2]float64{(cx - r) * sx, (cy - r) * sy},
					End:   [2]float64{(cx + r) * sx, (cy + r) * sy},
					Stops: []GradientStop{{Offset: 0, Color: "#4a90d9"}, {Offset: 1, Color: "#f6b28b"}},
				},
			},
			{
				ID:    fmt.Sprintf("shade-%02d", li),
				Stage: Shade,
				Path:  rect(cx-r*0.6, cy-r*0.2, cx+r*0.7, cy+r*0.9),
				Color: "#7a3048",
				Clip:  "stage",
			},
			{
				ID:     fmt.Sprintf("line-%02d", li),
				Stage:  Lineart,
				Path:   "M " + pt(cx-r, cy) + " C " + pt(cx-r*0.4, cy-r*1.2) + " " + pt(cx+r*0.4, cy+r*1.2) + " " + pt(cx+r, cy),
				Color:  "#2a1e24",
				Stroke: float32(3 + li%5),
			},
			{
				ID:    fmt.Sprintf("press-%02d", li),
				Stage: Lineart,
				Color: "#202040",
				Pressure: &PressureStroke{
					Brush:           PressureBrush,
					CoordinateSpace: "document",
					PressureMode:    "explicit",
					Sampling:        PressureCubic,
					MaxWidth:        14,
					Samples: []PressureSample{
						{(cx - r) * sx, (cy + r*0.5) * sy, 0.2},
						{cx * sx, (cy + r*0.7) * sy, 1.0},
						{(cx + r*0.6) * sx, (cy + r*0.3) * sy, 0.6},
						{(cx + r) * sx, (cy + r*0.4) * sy, 0.3},
					},
				},
			},
		}
		if li%5 == 4 {
			marks = append(marks, Mark{
				ID:        fmt.Sprintf("erase-%02d", li),
				Stage:     Shade,
				Path:      ellipse(cx*sx, cy*sy, r*0.25*sx, r*0.25*sy),
				BlendMode: BlendErase,
			})
		}
		layer.Marks = marks
		layers = append(layers, layer)
	}
	rev := Revision{
		ID:      "r-perf",
		Width:   w,
		Height:  h,
		Profile: RenderProfile,
		Brief:   Brief{Title: "perf", Prompt: "perf benchmark"},
		Shapes:  shapes,
		Layers:  layers,
	}
	if err := rev.freezeAll(); err != nil {
		tb.Fatalf("freezeAll: %v", err)
	}
	if err := rev.Validate(); err != nil {
		tb.Fatalf("Validate: %v", err)
	}
	return rev
}

func pixDigest(pix []byte) string {
	sum := sha256.Sum256(pix)
	return hex.EncodeToString(sum[:8])
}

// perfGoldenDigests were recorded with the v0.4.1 (c1d60f1) single-threaded
// renderer. Every optimization must keep these frames bit-for-bit identical.
var perfGoldenDigests = map[string]string{
	"static-s1":     "a85cc2198b20074b",
	"static-s2":     "25521d08fef67d1b",
	"lineart-s1":    "973dbdd1cd86734a",
	"lineart-s2":    "50de7fbceb803b43",
	"base-s1":       "a7f547fe2f4aefe0",
	"base-s2":       "5e3cb16752266068",
	"layer09-s1":    "3dc989b3fd9ee8fa",
	"layer09-s2":    "c48988d0115bc5c1",
	"prog-s1-p0.10": "5be3ac643cd381cd",
	"prog-s1-p0.30": "a3eb842fca43ff94",
	"prog-s1-p0.31": "5b35613e73070981",
	"prog-s1-p0.55": "31695ebf1f2eba0c",
	"prog-s1-p0.80": "60f4f0b82a1a265c",
	"prog-s1-p1.00": "a85cc2198b20074b",
	"prog-s2-p0.10": "960ec4297f425d5d",
	"prog-s2-p0.30": "1752292b559b9bd1",
	"prog-s2-p0.31": "f73a75979e15cc91",
	"prog-s2-p0.55": "e9091f0785e38ab1",
	"prog-s2-p0.80": "5702443cca2e4284",
	"prog-s2-p1.00": "25521d08fef67d1b",
}

func perfGoldenFrames(t *testing.T) map[string]string {
	t.Helper()
	ctx := context.Background()
	out := map[string]string{}
	rev := buildHeavyRev(t, 384, 384, 24)
	for _, scale := range []int{1, 2} {
		img, err := RenderAtScale(ctx, rev, "full", "", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(%d): %v", scale, err)
		}
		out[fmt.Sprintf("static-s%d", scale)] = pixDigest(img.Pix)
		for _, mode := range []string{"lineart", "base"} {
			img, err := RenderAtScale(ctx, rev, mode, "", scale)
			if err != nil {
				t.Fatalf("RenderAtScale(%s,%d): %v", mode, scale, err)
			}
			out[fmt.Sprintf("%s-s%d", mode, scale)] = pixDigest(img.Pix)
		}
		img, err = RenderAtScale(ctx, rev, "full", "layer-09", scale)
		if err != nil {
			t.Fatalf("RenderAtScale(layer): %v", err)
		}
		out[fmt.Sprintf("layer09-s%d", scale)] = pixDigest(img.Pix)
		sess, err := NewProgressiveSession(rev.Width, rev.Height, scale)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []float64{0.1, 0.3, 0.31, 0.55, 0.8, 0.3, 1.0} {
			frame, err := sess.RenderFrame(ctx, ProgressiveFrameFromRevision(rev, scale, p))
			if err != nil {
				t.Fatalf("RenderFrame(%g): %v", p, err)
			}
			out[fmt.Sprintf("prog-s%d-p%.2f", scale, p)] = pixDigest(frame.Pix)
		}
	}
	return out
}

func TestPerfGoldenBitExact(t *testing.T) {
	prev := GPUMode()
	_ = SetGPUMode("off")
	defer func() { _ = SetGPUMode(prev) }()

	got := perfGoldenFrames(t)
	if os.Getenv("DEZIROBROSO_PRINT_GOLDEN") != "" || len(perfGoldenDigests) == 0 {
		for k, v := range got {
			t.Logf("%q: %q,", k, v)
		}
		if len(perfGoldenDigests) == 0 {
			t.Skip("no golden digests recorded")
		}
	}
	for k, want := range perfGoldenDigests {
		if got[k] != want {
			t.Errorf("%s: digest %s, want %s", k, got[k], want)
		}
	}
}

// TestPerfGoldenGPUParity verifies that with GPU acceleration enabled ("auto"
// and "on"), RenderAtScale and ProgressiveSession at t=1.0 remain 0-pixel
// identical to each other, and match the bit-exact CPU reference within <= 1
// LSB per 8-bit channel.
func TestPerfGoldenGPUParity(t *testing.T) {
	prev := GPUMode()
	defer func() { _ = SetGPUMode(prev) }()

	ctx := context.Background()
	rev := buildHeavyRev(t, 512, 512, 12)

	_ = SetGPUMode("off")
	cpuRef, err := RenderAtScale(ctx, rev, "full", "", 1)
	if err != nil {
		t.Fatalf("CPU RenderAtScale: %v", err)
	}

	for _, mode := range []string{"auto", "on"} {
		if err := SetGPUMode(mode); err != nil {
			t.Fatalf("SetGPUMode(%q): %v", mode, err)
		}
		got, err := RenderAtScale(ctx, rev, "full", "", 1)
		if err != nil {
			t.Fatalf("GPU(%s) RenderAtScale: %v", mode, err)
		}
		var maxDiff int
		for i := range cpuRef.Pix {
			d := int(got.Pix[i]) - int(cpuRef.Pix[i])
			if d < 0 {
				d = -d
			}
			if d > maxDiff {
				maxDiff = d
			}
		}
		if maxDiff > 1 {
			t.Fatalf("GPU(%s) vs CPU max 8-bit channel diff = %d (> 1)", mode, maxDiff)
		}
		sess, err := NewProgressiveSession(rev.Width, rev.Height, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []float64{0.35, 0.7, 1.0} {
			frame, err := sess.RenderFrame(ctx, ProgressiveFrameFromRevision(rev, 1, p))
			if err != nil {
				t.Fatalf("GPU(%s) RenderFrame(%g): %v", mode, p, err)
			}
			if p == 1.0 && !bytes.Equal(got.Pix, frame.Pix) {
				t.Fatalf("GPU(%s) Progressive t=1.0 differed from RenderAtScale", mode)
			}
		}
	}
}

// progressiveSequentialFrame simulates a realistic painting replay at frame f
// out of totalFrames: layers complete one by one (with 1-2 active layers per
// frame), exercising ProgressiveSession's finished-layer cache & checkpoints.
func progressiveSequentialFrame(rev Revision, scale, f, totalFrames int) ProgressiveFrame {
	frame := ProgressiveFrame{
		Width:  rev.Width,
		Height: rev.Height,
		Scale:  scale,
		Layers: make(map[string]Layer, len(rev.Layers)),
	}
	tNorm := float64(f) / float64(max(1, totalFrames-1))
	nLayers := float64(len(rev.Layers))
	pos := tNorm * nLayers
	index := 0
	for li, layer := range rev.Layers {
		ops := rev.Frozen[index : index+len(layer.Marks)]
		index += len(layer.Marks)
		if layer.ReferenceOnly || layer.Alternate || layer.Hidden {
			continue
		}
		frame.Layers[layer.ID] = layer
		lp := clamp01(pos - float64(li))
		for j, mark := range layer.Marks {
			frame.Entries = append(frame.Entries, ProgressiveEntry{
				Key:      rev.ID + ":" + mark.ID,
				LayerID:  layer.ID,
				Mark:     mark,
				Op:       ops[j],
				Progress: lp,
			})
		}
	}
	return frame
}

// TestPerfReport prints wall-clock timings for the heavy scene when
// DEZIROBROSO_PERF=1 (skipped otherwise so CI stays fast).
func TestPerfReport(t *testing.T) {
	if os.Getenv("DEZIROBROSO_PERF") == "" {
		t.Skip("set DEZIROBROSO_PERF=1")
	}
	prev := GPUMode()
	defer func() { _ = SetGPUMode(prev) }()

	ctx := context.Background()
	rev := buildHeavyRev(t, 2048, 2048, 24)
	t.Logf("GPUStatus: %s", GPUStatus())

	for _, mode := range []string{"off", "auto", "on"} {
		_ = SetGPUMode(mode)
		// Warm up once for GPU init outside timed call when mode != off.
		if mode != "off" {
			_, _ = RenderAtScale(ctx, rev, "full", "", 1)
		}
		start := time.Now()
		if _, err := RenderAtScale(ctx, rev, "full", "", 1); err != nil {
			t.Fatal(err)
		}
		t.Logf("[gpu=%s] RenderAtScale 2048x2048 24 layers: %v", mode, time.Since(start))

		start = time.Now()
		if err := WriteORAContext(ctx, io.Discard, rev); err != nil {
			t.Fatal(err)
		}
		t.Logf("[gpu=%s] WriteORA 2048x2048 24 layers: %v", mode, time.Since(start))

		start = time.Now()
		if _, err := WritePSD(ctx, io.Discard, rev); err != nil {
			t.Fatal(err)
		}
		t.Logf("[gpu=%s] WritePSD 2048x2048 24 layers: %v", mode, time.Since(start))

		sess, err := NewProgressiveSession(rev.Width, rev.Height, 1)
		if err != nil {
			t.Fatal(err)
		}
		start = time.Now()
		for i := range 60 {
			if _, err := sess.RenderFrame(ctx, progressiveSequentialFrame(rev, 1, i, 60)); err != nil {
				t.Fatal(err)
			}
		}
		el := time.Since(start)
		t.Logf("[gpu=%s] ProgressiveSession 60-frame sequential replay (cached): %v (%.1f ms/frame)", mode, el, float64(el.Milliseconds())/60)

		sess2, err := NewProgressiveSession(rev.Width, rev.Height, 1)
		if err != nil {
			t.Fatal(err)
		}
		start = time.Now()
		for i := range 60 {
			if _, err := sess2.RenderFrame(ctx, ProgressiveFrameFromRevision(rev, 1, float64(i)/59)); err != nil {
				t.Fatal(err)
			}
		}
		el2 := time.Since(start)
		t.Logf("[gpu=%s] ProgressiveSession 60-frame uniform sweep (all 24 layers active): %v (%.1f ms/frame)", mode, el2, float64(el2.Milliseconds())/60)
	}
}
