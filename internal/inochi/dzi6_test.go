package inochi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildMultiTexINP(t *testing.T, payload map[string]any, textures []*image.RGBA) []byte {
	t.Helper()
	rawJSON, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var out bytes.Buffer
	out.WriteString("TRNSRTS\x00")
	var u32 [4]byte
	binary.BigEndian.PutUint32(u32[:], uint32(len(rawJSON)))
	out.Write(u32[:])
	out.Write(rawJSON)
	out.WriteString("TEX_SECT")
	binary.BigEndian.PutUint32(u32[:], uint32(len(textures)))
	out.Write(u32[:])
	for _, tex := range textures {
		var texBuf bytes.Buffer
		if err := png.Encode(&texBuf, tex); err != nil {
			t.Fatalf("encode png: %v", err)
		}
		binary.BigEndian.PutUint32(u32[:], uint32(texBuf.Len()))
		out.Write(u32[:])
		out.WriteByte(0) // PNG
		out.Write(texBuf.Bytes())
	}
	return out.Bytes()
}

func solidRGBA(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func makeQuadPart(uuid uint32, name string, texID uint32, zsort float64, tx, ty, halfW, halfH float64) map[string]any {
	return map[string]any{
		"uuid":           uuid,
		"name":           name,
		"type":           "Part",
		"enabled":        true,
		"zsort":          zsort,
		"lockToRoot":     false,
		"opacity":        1.0,
		"mask_threshold": 0.5,
		"blend_mode":     "Normal",
		"transform":      map[string]any{"trans": []float64{tx, ty, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
		"textures":       []uint32{texID, 4294967295, 4294967295},
		"mesh": map[string]any{
			"verts":   []float64{-halfW, -halfH, halfW, -halfH, halfW, halfH, -halfW, halfH},
			"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
			"indices": []int{0, 1, 2, 0, 2, 3},
			"origin":  []float64{0, 0},
		},
	}
}

func makeSimpleModelPayload(name string, preservePixels bool, children []any) map[string]any {
	return map[string]any{
		"meta": map[string]any{
			"name":           name,
			"version":        "1.0-alpha",
			"preservePixels": preservePixels,
		},
		"physics": map[string]any{"pixelsPerMeter": 1000.0, "gravity": 9.8},
		"nodes": map[string]any{
			"uuid":       uint32(1),
			"name":       "Root",
			"type":       "Node",
			"enabled":    true,
			"zsort":      0.0,
			"lockToRoot": false,
			"transform":  map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"children":   children,
		},
		"param":      []any{},
		"automation": []any{},
		"animations": map[string]any{},
	}
}

func TestDefaultPostFXConfigAndLightStateSync(t *testing.T) {
	def := DefaultPostFXConfig()
	if def.BloomThreshold != 0.92 {
		t.Fatalf("expected BloomThreshold 0.92, got %v", def.BloomThreshold)
	}
	if def.FXAAStrength != 0 {
		t.Fatalf("expected FXAAStrength 0 (pixel art crisp), got %v", def.FXAAStrength)
	}
	if def.RimStrength != 0 || def.BloomStrength != 0 {
		t.Fatalf("expected default rim/bloom strengths 0, got rim=%v bloom=%v", def.RimStrength, def.BloomStrength)
	}

	ls := SyncLightState([2]float32{3, -4}, [3]float32{1.5, 0.8, -0.2}, 0.75)
	if math.Abs(float64(ls.LightDir[0]-0.6)) > 1e-5 || math.Abs(float64(ls.LightDir[1]+0.8)) > 1e-5 {
		t.Fatalf("expected normalized dir (0.6, -0.8), got %v", ls.LightDir)
	}
	if ls.LightX != ls.LightDir[0] || ls.LightY != ls.LightDir[1] {
		t.Fatalf("castshadow LightX/Y mismatch: (%v,%v) vs dir %v", ls.LightX, ls.LightY, ls.LightDir)
	}
	if ls.PostFX.LightDirX != ls.LightDir[0] || ls.PostFX.LightDirY != ls.LightDir[1] {
		t.Fatalf("PostFX light dir mismatch: %+v vs dir %v", ls.PostFX, ls.LightDir)
	}
	if ls.LightRGB != [3]float32{1, 0.8, 0} {
		t.Fatalf("expected clamped RGB [1, 0.8, 0], got %v", ls.LightRGB)
	}
	if ls.PostFX.RimR != 1 || ls.PostFX.RimG != 0.8 || ls.PostFX.RimB != 0 || ls.PostFX.RimStrength != 0.75 {
		t.Fatalf("PostFX rim fields mismatch: %+v", ls.PostFX)
	}
	if ls.PostFX.BloomThreshold != 0.92 || ls.PostFX.FXAAStrength != 0 {
		t.Fatalf("unexpected PostFX defaults in SyncLightState: %+v", ls.PostFX)
	}
	for i := 0; i < 3; i++ {
		if ls.Tint[i] < 0 || ls.Tint[i] > 1 || ls.ScreenTint[i] < 0 || ls.ScreenTint[i] > 1 {
			t.Fatalf("tint out of [0,1]: Tint=%v ScreenTint=%v", ls.Tint, ls.ScreenTint)
		}
	}
	if !(ls.Tint[0] >= ls.Tint[2] && ls.ScreenTint[0] >= ls.ScreenTint[2]) {
		t.Fatalf("expected warm light to bias R >= B: Tint=%v ScreenTint=%v", ls.Tint, ls.ScreenTint)
	}

	zero := SyncLightState([2]float32{0, 0}, [3]float32{0, 0, 0}, float32(math.NaN()))
	if zero.LightDir != [2]float32{0, 0} || zero.RimStrength != 0 {
		t.Fatalf("unexpected zero/NaN SyncLightState: %+v", zero)
	}
	// Luminance floor should prevent crushing Tint to pure black.
	if zero.Tint[0] < 0.5 || zero.Tint[1] < 0.5 || zero.Tint[2] < 0.5 {
		t.Fatalf("expected non-crushing Multiply Tint for black light, got %v", zero.Tint)
	}
}

func TestDZI6WireRoundTripAndBackwardCompat(t *testing.T) {
	m, err := Decode(buildTestINP(t, stockPayload(nil, nil)))
	if err != nil {
		t.Fatal(err)
	}

	// Verify DZI2..DZI5 are still accepted cleanly and reject DZI6 calls clearly.
	for _, tc := range []struct {
		magic string
		ver   int
	}{
		{"DZI2", 2},
		{"DZI3", 3},
		{"DZI4", 4},
		{"DZI5", 5},
	} {
		t.Run("reject_on_"+tc.magic, func(t *testing.T) {
			r, errCh := startMockSidecar(t, m, BackendInochi08, tc.magic, func(pkt mockFramePacket, _ []mockParamValue, _ []capturedOverride) []byte {
				return make([]byte, pkt.W*pkt.H*4)
			})
			defer r.Close()
			if r.ProtocolVersion != tc.ver || r.SupportsDZI6() {
				t.Fatalf("unexpected %s state: ver=%d supportsDZI6=%v", tc.magic, r.ProtocolVersion, r.SupportsDZI6())
			}
			if _, err := r.Render(Frame{Width: 2, Height: 2}); err != nil {
				t.Fatalf("%s plain Render failed: %v", tc.magic, err)
			}
			if _, err := r.RenderWithDZI6(context.Background(), Frame{Width: 2, Height: 2}, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "DZI6") {
				t.Fatalf("expected DZI6 error on %s, got %v", tc.magic, err)
			}
			r.Close()
			if srvErr := <-errCh; srvErr != nil {
				t.Fatalf("mock server error: %v", srvErr)
			}
		})
	}

	t.Run("roundtrip_DZI6", func(t *testing.T) {
		clientToSrvR, clientToSrvW := io.Pipe()
		srvToClientR, srvToClientW := io.Pipe()
		errCh := make(chan error, 1)
		var gotFlags uint32
		var gotNodes []NodeOverride
		var gotFX PostFXConfig
		var hasFX bool

		go func() {
			defer clientToSrvR.Close()
			defer srvToClientW.Close()
			var inpLen uint32
			if err := binary.Read(clientToSrvR, binary.LittleEndian, &inpLen); err != nil {
				errCh <- err
				return
			}
			inp := make([]byte, inpLen)
			if _, err := io.ReadFull(clientToSrvR, inp); err != nil {
				errCh <- err
				return
			}
			if _, err := srvToClientW.Write([]byte("DZI6")); err != nil {
				errCh <- err
				return
			}
			if err := binary.Write(srvToClientW, binary.LittleEndian, [4]float32{-10, -10, 10, 10}); err != nil {
				errCh <- err
				return
			}
			var pkt mockFramePacket
			if err := binary.Read(clientToSrvR, binary.LittleEndian, &pkt); err != nil {
				errCh <- err
				return
			}
			gotFlags = pkt.Flags
			if pkt.Flags&frameFlagNodeOverrides != 0 {
				var count uint32
				if err := binary.Read(clientToSrvR, binary.LittleEndian, &count); err != nil {
					errCh <- err
					return
				}
				gotNodes = make([]NodeOverride, count)
				for i := range gotNodes {
					var uuid, mask uint32
					var vals [9]float32
					if err := binary.Read(clientToSrvR, binary.LittleEndian, &uuid); err != nil {
						errCh <- err
						return
					}
					if err := binary.Read(clientToSrvR, binary.LittleEndian, &mask); err != nil {
						errCh <- err
						return
					}
					if err := binary.Read(clientToSrvR, binary.LittleEndian, &vals); err != nil {
						errCh <- err
						return
					}
					gotNodes[i] = NodeOverride{
						UUID:  uuid,
						Mask:  mask,
						Trans: [3]float32{vals[0], vals[1], vals[2]},
						Rot:   [3]float32{vals[3], vals[4], vals[5]},
						Scale: [2]float32{vals[6], vals[7]},
						ZSort: vals[8],
					}
				}
			}
			if pkt.Flags&frameFlagPostFX != 0 {
				hasFX = true
				var fx [12]float32
				if err := binary.Read(clientToSrvR, binary.LittleEndian, &fx); err != nil {
					errCh <- err
					return
				}
				gotFX = PostFXConfig{
					LightDirX: fx[0], LightDirY: fx[1],
					RimR: fx[2], RimG: fx[3], RimB: fx[4], RimStrength: fx[5], RimWidthPx: fx[6],
					BloomThreshold: fx[7], BloomStrength: fx[8], BloomRadiusPx: fx[9],
					FXAAStrength: fx[10], Reserved: fx[11],
				}
			}
			pix := make([]byte, pkt.W*pkt.H*4)
			if _, err := srvToClientW.Write(pix); err != nil {
				errCh <- err
				return
			}
			errCh <- nil
		}()

		r, err := startWithPipes(m, BackendInochi08, clientToSrvW, srvToClientR, func() {
			_ = clientToSrvW.Close()
			_ = srvToClientR.Close()
		})
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if r.ProtocolVersion != 6 || !r.SupportsDZI6() || !r.SupportsDeformOverrides() {
			t.Fatalf("unexpected DZI6 state: ver=%d dzi6=%v dzi5=%v", r.ProtocolVersion, r.SupportsDZI6(), r.SupportsDeformOverrides())
		}
		wantNode := NodeOverride{
			UUID:  2,
			Mask:  NodeMaskTrans | NodeMaskRot | NodeMaskScale | NodeMaskZSort,
			Trans: [3]float32{1.5, -2.5, 3.0},
			Rot:   [3]float32{0.1, 0.2, 0.3},
			Scale: [2]float32{1.25, 0.75},
			ZSort: -12.5,
		}
		wantFX := PostFXConfig{
			LightDirX: 1, LightDirY: 0,
			RimR: 0.9, RimG: 0.8, RimB: 0.7, RimStrength: 0.6, RimWidthPx: 2.5,
			BloomThreshold: 0.92, BloomStrength: 0.5, BloomRadiusPx: 3.0,
			FXAAStrength: 0.8, Reserved: 0,
		}
		// Reject non-finite values before hitting wire.
		badFX := wantFX
		badFX.BloomStrength = float32(math.Inf(1))
		if _, err := r.RenderWithDZI6(context.Background(), Frame{Width: 2, Height: 2}, nil, nil, &badFX); err == nil {
			t.Fatal("expected error for non-finite PostFXConfig")
		}
		if _, err := r.RenderWithDZI6(context.Background(), Frame{Width: 2, Height: 2, NoPhysics: true}, nil, []NodeOverride{wantNode}, &wantFX); err != nil {
			t.Fatalf("RenderWithDZI6: %v", err)
		}
		if err := <-errCh; err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("mock server error: %v", err)
		}
		if gotFlags != (frameFlagNodeOverrides | frameFlagPostFX) {
			t.Fatalf("expected flags=%d, got %d", frameFlagNodeOverrides|frameFlagPostFX, gotFlags)
		}
		if len(gotNodes) != 1 || gotNodes[0] != wantNode {
			t.Fatalf("node override mismatch: got %+v want %+v", gotNodes, wantNode)
		}
		if !hasFX || gotFX != wantFX {
			t.Fatalf("postFX mismatch: hasFX=%v got %+v want %+v", hasFX, gotFX, wantFX)
		}
	})
}

func runLiveDZI6Suite(t *testing.T, label string, envVar string) {
	t.Helper()
	bin := os.Getenv(envVar)
	if bin == "" {
		t.Skipf("set %s to run live %s DZI6 GPU tests", envVar, label)
	}
	absBin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	// Route stock Start() to the requested sidecar binary inside this test only.
	t.Setenv("DEZIROBROSO_INOCHI_RUNTIME", absBin)

	// 1. zSort swap + transform override + zero leakage on both backends.
	t.Run("zsort_and_transform_override", func(t *testing.T) {
		redTex := solidRGBA(8, 8, color.RGBA{220, 40, 40, 255})
		blueTex := solidRGBA(8, 8, color.RGBA{40, 80, 230, 255})
		payload := makeSimpleModelPayload("ZSortTest", true, []any{
			makeQuadPart(2, "RedPart", 0, 10.0, 0, 0, 20, 20),  // higher zSort => behind
			makeQuadPart(3, "BluePart", 1, -10.0, 0, 0, 20, 20), // lower zSort => front
		})
		m, err := Decode(buildMultiTexINP(t, payload, []*image.RGBA{redTex, blueTex}))
		if err != nil {
			t.Fatal(err)
		}
		r, err := Start(context.Background(), m)
		if err != nil {
			t.Fatalf("Start %s: %v", label, err)
		}
		defer r.Close()
		if r.ProtocolVersion != 6 || !r.SupportsDZI6() {
			t.Fatalf("expected DZI6 handshake on %s, got DZI%d supports=%v", label, r.ProtocolVersion, r.SupportsDZI6())
		}

		base, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, Reset: true, NoPhysics: true})
		if err != nil {
			t.Fatalf("base Render: %v", err)
		}
		cBase := base.RGBAAt(32, 32)
		if !(cBase.B > cBase.R+100 && cBase.A == 255) {
			t.Fatalf("expected blue part in front at baseline, got center=%v", cBase)
		}

		// Swap zSort so red is in front.
		swapped, err := r.RenderWithDZI6(context.Background(), Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true}, nil, []NodeOverride{
			{UUID: 2, Mask: NodeMaskZSort, ZSort: -20.0},
			{UUID: 3, Mask: NodeMaskZSort, ZSort: 20.0},
		}, nil)
		if err != nil {
			t.Fatalf("zSort swap RenderWithDZI6: %v", err)
		}
		cSwap := swapped.RGBAAt(32, 32)
		if !(cSwap.R > cSwap.B+100 && cSwap.A == 255) {
			t.Fatalf("expected red part in front after zSort swap, got center=%v", cSwap)
		}

		// Next frame without override must revert bit-for-bit cleanly.
		reverted, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true})
		if err != nil {
			t.Fatalf("reverted Render: %v", err)
		}
		if !bytes.Equal(base.Pix, reverted.Pix) {
			t.Fatalf("expected zero state leakage after zSort override; center base=%v reverted=%v", base.RGBAAt(32, 32), reverted.RGBAAt(32, 32))
		}

		// Transform override (translate blue part right) must change pixels and revert cleanly.
		moved, err := r.RenderWithDZI6(context.Background(), Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true}, nil, []NodeOverride{
			{UUID: 3, Mask: NodeMaskTrans, Trans: [3]float32{25, 0, 0}},
		}, nil)
		if err != nil {
			t.Fatalf("trans override RenderWithDZI6: %v", err)
		}
		if bytes.Equal(base.Pix, moved.Pix) {
			t.Fatal("expected NodeMaskTrans override to visibly move rendered pixels")
		}
		reverted2, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true})
		if err != nil {
			t.Fatalf("reverted2 Render: %v", err)
		}
		if !bytes.Equal(base.Pix, reverted2.Pix) {
			t.Fatal("expected zero state leakage after transform override")
		}
	})

	// 2. Outer-silhouette Rim Light: brightens ONLY light-facing edge, NEVER darkens interior.
	t.Run("rim_light_outer_edge_only", func(t *testing.T) {
		tex := solidRGBA(8, 8, color.RGBA{90, 100, 120, 255})
		payload := makeSimpleModelPayload("RimTest", true, []any{
			makeQuadPart(2, "Block", 0, 0, 0, 0, 20, 20),
		})
		m, err := Decode(buildMultiTexINP(t, payload, []*image.RGBA{tex}))
		if err != nil {
			t.Fatal(err)
		}
		r, err := Start(context.Background(), m)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()

		// Zoom < 1 so there is guaranteed transparent padding around all 4 silhouette edges.
		base, err := r.Render(Frame{Width: 96, Height: 96, Zoom: 0.5, Fit: true, Reset: true, NoPhysics: true})
		if err != nil {
			t.Fatal(err)
		}
		fx := DefaultPostFXConfig()
		fx.LightDirX = 1.0
		fx.LightDirY = 0.0
		fx.RimR, fx.RimG, fx.RimB = 1.0, 0.95, 0.85
		fx.RimStrength = 0.85
		fx.RimWidthPx = 2.0

		lit, err := r.RenderWithDZI6(context.Background(), Frame{Width: 96, Height: 96, Zoom: 0.5, Fit: true, NoPhysics: true}, nil, nil, &fx)
		if err != nil {
			t.Fatal(err)
		}

		// Find horizontal bounds of opaque block on middle row y=48.
		minX, maxX := 96, -1
		for x := 0; x < 96; x++ {
			if base.RGBAAt(x, 48).A >= 200 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
			}
		}
		if maxX-minX < 20 {
			t.Fatalf("unexpected block span on row 48: [%d, %d]", minX, maxX)
		}

		// Right edge (facing +X light) must brighten significantly.
		rBase := base.RGBAAt(maxX, 48)
		rLit := lit.RGBAAt(maxX, 48)
		if !(rLit.R > rBase.R+25 && rLit.G > rBase.G+20 && rLit.B > rBase.B+15) {
			t.Fatalf("expected right outer silhouette edge (x=%d) to brighten: base=%v lit=%v", maxX, rBase, rLit)
		}
		// Left edge (facing -X, away from light) must remain unchanged.
		lBase := base.RGBAAt(minX, 48)
		lLit := lit.RGBAAt(minX, 48)
		if lLit != lBase {
			t.Fatalf("expected shadowed left edge (x=%d) untouched: base=%v lit=%v", minX, lBase, lLit)
		}
		// Interior pixels must remain bit-for-bit untouched (and NO pixel anywhere may darken).
		midX := (minX + maxX) / 2
		for y := 44; y <= 52; y++ {
			for x := midX - 4; x <= midX + 4; x++ {
				if base.RGBAAt(x, y) != lit.RGBAAt(x, y) {
					t.Fatalf("interior pixel (%d,%d) modified by rim light: base=%v lit=%v", x, y, base.RGBAAt(x, y), lit.RGBAAt(x, y))
				}
			}
		}
		for i := 0; i < len(base.Pix); i += 4 {
			if lit.Pix[i] < base.Pix[i] || lit.Pix[i+1] < base.Pix[i+1] || lit.Pix[i+2] < base.Pix[i+2] {
				px := (i / 4) % 96
				py := (i / 4) / 96
				t.Fatalf("rim light darkened pixel (%d,%d): base=%v lit=%v", px, py, base.RGBAAt(px, py), lit.RGBAAt(px, py))
			}
		}
	})

	// 3. High-Threshold Bloom: zero washout on mid-tone peach skin, visible glow on ultra-bright pixels.
	t.Run("high_threshold_bloom", func(t *testing.T) {
		// Peach skin mid-tone: (235, 195, 175) -> luminance ~0.79 < 0.92 threshold.
		peachTex := solidRGBA(8, 8, color.RGBA{235, 195, 175, 255})
		peachPayload := makeSimpleModelPayload("PeachSkinTest", true, []any{
			makeQuadPart(2, "Skin", 0, 0, 0, 0, 20, 20),
		})
		mPeach, err := Decode(buildMultiTexINP(t, peachPayload, []*image.RGBA{peachTex}))
		if err != nil {
			t.Fatal(err)
		}
		rPeach, err := Start(context.Background(), mPeach)
		if err != nil {
			t.Fatal(err)
		}
		defer rPeach.Close()

		fx := DefaultPostFXConfig()
		fx.BloomThreshold = 0.92
		fx.BloomStrength = 1.0
		fx.BloomRadiusPx = 4.0

		peachBase, err := rPeach.Render(Frame{Width: 64, Height: 64, Zoom: 0.5, Fit: true, Reset: true, NoPhysics: true})
		if err != nil {
			t.Fatal(err)
		}
		peachBloom, err := rPeach.RenderWithDZI6(context.Background(), Frame{Width: 64, Height: 64, Zoom: 0.5, Fit: true, NoPhysics: true}, nil, nil, &fx)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(peachBase.Pix, peachBloom.Pix) {
			t.Fatal("expected high-threshold bloom (0.92) to NOT wash out mid-tone peach skin")
		}

		// Ultra-bright core (255, 255, 255) must bloom softly into adjacent transparent pixels.
		brightTex := solidRGBA(8, 8, color.RGBA{255, 255, 255, 255})
		brightPayload := makeSimpleModelPayload("BrightTest", true, []any{
			makeQuadPart(2, "Spark", 0, 0, 0, 0, 12, 12),
		})
		mBright, err := Decode(buildMultiTexINP(t, brightPayload, []*image.RGBA{brightTex}))
		if err != nil {
			t.Fatal(err)
		}
		rBright, err := Start(context.Background(), mBright)
		if err != nil {
			t.Fatal(err)
		}
		defer rBright.Close()

		brightBase, err := rBright.Render(Frame{Width: 64, Height: 64, Zoom: 0.4, Fit: true, Reset: true, NoPhysics: true})
		if err != nil {
			t.Fatal(err)
		}
		brightBloom, err := rBright.RenderWithDZI6(context.Background(), Frame{Width: 64, Height: 64, Zoom: 0.4, Fit: true, NoPhysics: true}, nil, nil, &fx)
		if err != nil {
			t.Fatal(err)
		}
		haloPixels := 0
		for i := 0; i < len(brightBase.Pix); i += 4 {
			if brightBase.Pix[i+3] == 0 && brightBloom.Pix[i] > 0 {
				haloPixels++
			}
		}
		if haloPixels == 0 {
			t.Fatal("expected high-threshold bloom to produce visible glow halo around ultra-bright pixels")
		}
	})

	// 4. Premultiplied-Alpha FXAA: exact no-op when 0, smooths jagged contrast edge when enabled.
	t.Run("premultiplied_fxaa", func(t *testing.T) {
		tex := solidRGBA(8, 8, color.RGBA{255, 255, 255, 255})
		payload := makeSimpleModelPayload("FXAATest", true, []any{
			makeQuadPart(2, "Diag", 0, 0, 0, 0, 20, 20),
		})
		m, err := Decode(buildMultiTexINP(t, payload, []*image.RGBA{tex}))
		if err != nil {
			t.Fatal(err)
		}
		r, err := Start(context.Background(), m)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()

		// Rotate 30 deg to create crisp jagged diagonal edges against transparent background.
		rotOv := []NodeOverride{{UUID: 2, Mask: NodeMaskRot, Rot: [3]float32{0, 0, 0.52}}}
		base, err := r.RenderWithDZI6(context.Background(), Frame{Width: 64, Height: 64, Zoom: 0.6, Fit: true, Reset: true, NoPhysics: true}, nil, rotOv, nil)
		if err != nil {
			t.Fatal(err)
		}

		fxOff := DefaultPostFXConfig()
		fxOff.FXAAStrength = 0
		offImg, err := r.RenderWithDZI6(context.Background(), Frame{Width: 64, Height: 64, Zoom: 0.6, Fit: true, NoPhysics: true}, nil, rotOv, &fxOff)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(base.Pix, offImg.Pix) {
			t.Fatal("expected FXAAStrength=0 to be an exact bit-for-bit no-op")
		}

		fxOn := DefaultPostFXConfig()
		fxOn.FXAAStrength = 1.0
		onImg, err := r.RenderWithDZI6(context.Background(), Frame{Width: 64, Height: 64, Zoom: 0.6, Fit: true, NoPhysics: true}, nil, rotOv, &fxOn)
		if err != nil {
			t.Fatal(err)
		}
		changed := 0
		for i := 0; i < len(base.Pix); i += 4 {
			if base.Pix[i] != onImg.Pix[i] || base.Pix[i+1] != onImg.Pix[i+1] || base.Pix[i+2] != onImg.Pix[i+2] || base.Pix[i+3] != onImg.Pix[i+3] {
				changed++
			}
			// Premultiplied-alpha invariant must always hold.
			if onImg.Pix[i] > onImg.Pix[i+3] || onImg.Pix[i+1] > onImg.Pix[i+3] || onImg.Pix[i+2] > onImg.Pix[i+3] {
				px := (i / 4) % 64
				py := (i / 4) / 64
				t.Fatalf("FXAA violated premultiplied-alpha invariant at (%d,%d): %v", px, py, onImg.RGBAAt(px, py))
			}
		}
		if changed == 0 {
			t.Fatal("expected FXAAStrength=1.0 to smooth jagged rotated contrast edge")
		}
	})
}

func TestDZI6LiveInochi08(t *testing.T) {
	runLiveDZI6Suite(t, "inochi2d", "DEZIROBROSO_INOCHI_RUNTIME")
}

func TestDZI6LiveNijilive(t *testing.T) {
	runLiveDZI6Suite(t, "nijilive", "DEZIROBROSO_NIJILIVE_RUNTIME")
}
