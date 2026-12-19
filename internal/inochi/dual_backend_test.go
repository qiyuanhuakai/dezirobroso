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

func buildTestINP(t *testing.T, payload map[string]any) []byte {
	t.Helper()
	var texBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 0, color.RGBA{255, 128, 64, 255})
	if err := png.Encode(&texBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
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
	binary.BigEndian.PutUint32(u32[:], 1)
	out.Write(u32[:])
	binary.BigEndian.PutUint32(u32[:], uint32(texBuf.Len()))
	out.Write(u32[:])
	out.WriteByte(0) // PNG
	out.Write(texBuf.Bytes())
	return out.Bytes()
}

func stockPayload(extraChildren []map[string]any, extraBindings []map[string]any) map[string]any {
	children := []any{
		map[string]any{
			"uuid":           uint32(2),
			"name":           "Body",
			"type":           "Part",
			"enabled":        true,
			"zsort":          0.0,
			"lockToRoot":     false,
			"opacity":        1.0,
			"mask_threshold": 0.5,
			"blend_mode":     "Normal",
			"transform":      map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"textures":       []uint32{0, 4294967295, 4294967295},
			"mesh": map[string]any{
				"verts":   []float64{-10, -10, 10, -10, 10, 10, -10, 10},
				"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
				"indices": []int{0, 1, 2, 0, 2, 3},
				"origin":  []float64{0, 0},
			},
			// Empty welded array should NOT falsely trigger nijilive-ext.
			"welded": []any{},
		},
	}
	for _, ch := range extraChildren {
		children = append(children, ch)
	}
	bindings := []any{
		map[string]any{
			"node":             uint32(2),
			"param_name":       "transform.t.x",
			"values":           [][]float64{{-10}, {10}},
			"isSet":            [][]bool{{true}, {true}},
			"interpolate_mode": "Linear",
		},
	}
	for _, b := range extraBindings {
		bindings = append(bindings, b)
	}
	return map[string]any{
		"meta": map[string]any{
			"name":           "TestPuppet",
			"version":        "1.0-alpha",
			"preservePixels": false,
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
		"param": []any{
			map[string]any{
				"uuid":        uint32(100),
				"name":        "HeadYaw",
				"is_vec2":     false,
				"min":         []float64{-1, 0},
				"max":         []float64{1, 0},
				"defaults":    []float64{0, 0},
				"axis_points": [][]float64{{0, 1}, {0}},
				"bindings":    bindings,
			},
		},
		"automation": []any{},
		"animations": map[string]any{},
	}
}

func TestClassifyStockInochi08(t *testing.T) {
	extra := []map[string]any{
		{"uuid": uint32(3), "name": "PuppetNode", "type": "Puppet", "transform": map[string]any{"trans": []float64{0, 0, 0}}},
		{"uuid": uint32(4), "name": "MaskNode", "type": "Mask", "transform": map[string]any{"trans": []float64{0, 0, 0}}},
		{"uuid": uint32(5), "name": "CompNode", "type": "Composite", "transform": map[string]any{"trans": []float64{0, 0, 0}}},
		{"uuid": uint32(6), "name": "MeshGrp", "type": "MeshGroup", "transform": map[string]any{"trans": []float64{0, 0, 0}}},
		{"uuid": uint32(7), "name": "PhysNode", "type": "SimplePhysics", "transform": map[string]any{"trans": []float64{0, 0, 0}}},
		{"uuid": uint32(8), "name": "CamNode", "type": "Camera", "transform": map[string]any{"trans": []float64{0, 0, 0}}},
	}
	raw := buildTestINP(t, stockPayload(extra, nil))
	m, err := Decode(raw)
	if err != nil {
		t.Fatalf("Decode failed: %v", err)
	}
	if m.Backend != BackendInochi08 {
		t.Fatalf("expected BackendInochi08, got %q", m.Backend)
	}
	if m.RuntimeProfile != RuntimeProfileStockInochi08 {
		t.Fatalf("expected RuntimeProfileStockInochi08, got %q", m.RuntimeProfile)
	}
	if len(m.NijiliveReasons) != 0 {
		t.Fatalf("expected no nijilive reasons, got %v", m.NijiliveReasons)
	}
	rep, err := m.ImportProfile(nil)
	if err != nil {
		t.Fatalf("ImportProfile failed: %v", err)
	}
	if rep.RequiredBackend != BackendInochi08 || rep.RuntimeProfile != RuntimeProfileStockInochi08 {
		t.Fatalf("unexpected import profile: backend=%q profile=%q", rep.RequiredBackend, rep.RuntimeProfile)
	}
	for _, w := range rep.Warnings {
		if strings.Contains(w, "nijilive-ext") {
			t.Fatalf("unexpected nijilive warning on stock model: %q", w)
		}
	}
}

func TestClassifyNijiliveNodeTypes(t *testing.T) {
	for _, nodeType := range []string{"PathDeformer", "GridDeformer", "DynamicComposite", "DepthBone", "DepthRigRoot"} {
		t.Run(nodeType, func(t *testing.T) {
			raw := buildTestINP(t, stockPayload([]map[string]any{
				{
					"uuid":      uint32(50),
					"name":      "Ext_" + nodeType,
					"type":      nodeType,
					"transform": map[string]any{"trans": []float64{0, 0, 0}},
				},
			}, nil))
			m, err := Decode(raw)
			if err != nil {
				t.Fatalf("Decode failed: %v", err)
			}
			if m.Backend != BackendNijilive {
				t.Fatalf("expected BackendNijilive for %s, got %q", nodeType, m.Backend)
			}
			if m.RuntimeProfile != RuntimeProfileNijiliveExt {
				t.Fatalf("expected RuntimeProfileNijiliveExt for %s, got %q", nodeType, m.RuntimeProfile)
			}
			joined := strings.Join(m.NijiliveReasons, "; ")
			if !strings.Contains(joined, nodeType) {
				t.Fatalf("expected NijiliveReasons to mention %s, got %v", nodeType, m.NijiliveReasons)
			}
			rep, err := m.ImportProfile(nil)
			if err != nil {
				t.Fatalf("ImportProfile failed: %v", err)
			}
			if rep.RequiredBackend != BackendNijilive || rep.RuntimeProfile != RuntimeProfileNijiliveExt {
				t.Fatalf("unexpected ImportProfile: %+v", rep)
			}
			warns := strings.Join(rep.Warnings, "\n")
			if !strings.Contains(warns, "nijilive-ext") || !strings.Contains(warns, nodeType) {
				t.Fatalf("expected nijilive-ext warning mentioning %s, got:\n%s", nodeType, warns)
			}
		})
	}
}

func TestClassifyNijiliveWeldingAndParamLink(t *testing.T) {
	t.Run("node_welded", func(t *testing.T) {
		payload := stockPayload(nil, nil)
		root := payload["nodes"].(map[string]any)
		part := root["children"].([]any)[0].(map[string]any)
		part["welded"] = []any{map[string]any{"target": uint32(9), "indices": []int{0, 1}}}
		m, err := Decode(buildTestINP(t, payload))
		if err != nil {
			t.Fatal(err)
		}
		if m.Backend != BackendNijilive || !strings.Contains(strings.Join(m.NijiliveReasons, ","), "welded") {
			t.Fatalf("expected nijilive due to welded, got backend=%q reasons=%v", m.Backend, m.NijiliveReasons)
		}
	})

	t.Run("node_weldedLinks_only", func(t *testing.T) {
		// Empty weldedLinks must NOT falsely trigger nijilive-ext.
		emptyPayload := stockPayload(nil, nil)
		emptyPart := emptyPayload["nodes"].(map[string]any)["children"].([]any)[0].(map[string]any)
		emptyPart["weldedLinks"] = []any{}
		emptyModel, err := Decode(buildTestINP(t, emptyPayload))
		if err != nil {
			t.Fatal(err)
		}
		if emptyModel.Backend != BackendInochi08 || emptyModel.RuntimeProfile != RuntimeProfileStockInochi08 {
			t.Fatalf("expected empty weldedLinks to stay stock-inochi-0.8, got backend=%q profile=%q reasons=%v", emptyModel.Backend, emptyModel.RuntimeProfile, emptyModel.NijiliveReasons)
		}

		// Non-empty real nijilive Drawable.weldedLinks without PathDeformer/GridDeformer must route to nijilive-ext.
		payload := stockPayload(nil, nil)
		root := payload["nodes"].(map[string]any)
		part := root["children"].([]any)[0].(map[string]any)
		part["weldedLinks"] = []any{
			map[string]any{"targetUUID": uint32(9), "indices": []int{0, 1, -1, -1}, "weight": 0.5},
		}
		m, err := Decode(buildTestINP(t, payload))
		if err != nil {
			t.Fatal(err)
		}
		if m.Backend != BackendNijilive || m.RuntimeProfile != RuntimeProfileNijiliveExt || !strings.Contains(strings.Join(m.NijiliveReasons, ","), "weldedLinks") {
			t.Fatalf("expected nijilive-ext due to weldedLinks, got backend=%q profile=%q reasons=%v", m.Backend, m.RuntimeProfile, m.NijiliveReasons)
		}
	})

	t.Run("node_weld", func(t *testing.T) {
		payload := stockPayload(nil, nil)
		root := payload["nodes"].(map[string]any)
		part := root["children"].([]any)[0].(map[string]any)
		part["weld"] = map[string]any{"target": uint32(9)}
		m, err := Decode(buildTestINP(t, payload))
		if err != nil {
			t.Fatal(err)
		}
		if m.Backend != BackendNijilive || !strings.Contains(strings.Join(m.NijiliveReasons, ","), "weld") {
			t.Fatalf("expected nijilive due to weld, got backend=%q reasons=%v", m.Backend, m.NijiliveReasons)
		}
	})

	t.Run("binding_param_link", func(t *testing.T) {
		payload := stockPayload(nil, []map[string]any{
			{
				"node":       uint32(2),
				"param_name": "transform.t.y",
				"param-link": map[string]any{"source": uint32(100), "weight": 0.5},
				"values":     [][]float64{{0}, {1}},
				"isSet":      [][]bool{{true}, {true}},
			},
		})
		m, err := Decode(buildTestINP(t, payload))
		if err != nil {
			t.Fatal(err)
		}
		if m.Backend != BackendNijilive || !strings.Contains(strings.Join(m.NijiliveReasons, ","), "param-link") {
			t.Fatalf("expected nijilive due to param-link, got backend=%q reasons=%v", m.Backend, m.NijiliveReasons)
		}
	})
}

func TestRuntimePathForAndMissingNijiliveFailFast(t *testing.T) {
	dir := t.TempDir()
	fakeInochi := filepath.Join(dir, sidecarBinaryName(BackendInochi08))
	fakeNijilive := filepath.Join(dir, sidecarBinaryName(BackendNijilive))
	missingNijilive := filepath.Join(dir, "does-not-exist", sidecarBinaryName(BackendNijilive))

	if err := os.WriteFile(fakeInochi, []byte("stub"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEZIROBROSO_INOCHI_RUNTIME", fakeInochi)

	gotInochi, err := RuntimePathFor(BackendInochi08)
	if err != nil || gotInochi != fakeInochi {
		t.Fatalf("RuntimePathFor(inochi) = (%q, %v), want (%q, nil)", gotInochi, err, fakeInochi)
	}

	// Missing nijilive sidecar must fail fast with ErrNijiliveNotInstalled.
	t.Setenv("DEZIROBROSO_NIJILIVE_RUNTIME", missingNijilive)
	if _, err := RuntimePathFor(BackendNijilive); !errors.Is(err, ErrNijiliveNotInstalled) {
		t.Fatalf("expected ErrNijiliveNotInstalled, got %v", err)
	}

	// Start() on a nijilive-ext model MUST NOT silently fall back to fakeInochi!
	raw := buildTestINP(t, stockPayload([]map[string]any{
		{
			"uuid":      uint32(77),
			"name":      "RibbonDeformer",
			"type":      "PathDeformer",
			"transform": map[string]any{"trans": []float64{0, 0, 0}},
			"welded":    []any{map[string]any{"target": uint32(2)}},
		},
	}, nil))
	m, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Start(context.Background(), m); err == nil {
		t.Fatal("expected Start to fail when nijilive sidecar is missing")
	} else {
		if !errors.Is(err, ErrNijiliveNotInstalled) {
			t.Fatalf("expected ErrNijiliveNotInstalled, got %v", err)
		}
		msg := err.Error()
		for _, want := range []string{"PathDeformer", "welded", "dezirobroso-nijilive", "build-nijilive.ps1"} {
			if !strings.Contains(msg, want) {
				t.Errorf("missing %q in error message: %s", want, msg)
			}
		}
	}

	// When installed, RuntimePathFor(BackendNijilive) returns the sidecar path.
	if err := os.WriteFile(fakeNijilive, []byte("stub"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEZIROBROSO_NIJILIVE_RUNTIME", fakeNijilive)
	gotNijilive, err := RuntimePathFor(BackendNijilive)
	if err != nil || gotNijilive != fakeNijilive {
		t.Fatalf("RuntimePathFor(nijilive) = (%q, %v), want (%q, nil)", gotNijilive, err, fakeNijilive)
	}

	if _, err := RuntimePathFor(Backend("unknown-backend")); err == nil {
		t.Fatal("expected error for unknown backend")
	}
}

type mockFramePacket struct {
	W, H         uint32
	X, Y, Scale  float32
	Delta        float32
	Flags, Count uint32
}

type mockParamValue struct {
	ID   uint32
	X, Y float32
}

type capturedOverride struct {
	PartUUID uint32
	Deltas   [][2]float32
}

func startMockSidecar(t *testing.T, m *Model, backend Backend, magic string, onFrame func(pkt mockFramePacket, vals []mockParamValue, overrides []capturedOverride) []byte) (*Renderer, <-chan error) {
	t.Helper()
	clientToSrvR, clientToSrvW := io.Pipe()
	srvToClientR, srvToClientW := io.Pipe()
	errCh := make(chan error, 1)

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
		if _, err := srvToClientW.Write([]byte(magic)); err != nil {
			errCh <- err
			return
		}
		bounds := [4]float32{-100, -100, 100, 100}
		if err := binary.Write(srvToClientW, binary.LittleEndian, bounds); err != nil {
			errCh <- err
			return
		}

		for {
			var pkt mockFramePacket
			if err := binary.Read(clientToSrvR, binary.LittleEndian, &pkt); err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
					errCh <- nil
					return
				}
				errCh <- err
				return
			}
			vals := make([]mockParamValue, pkt.Count)
			for i := range vals {
				if err := binary.Read(clientToSrvR, binary.LittleEndian, &vals[i]); err != nil {
					errCh <- err
					return
				}
			}
			var overrides []capturedOverride
			if pkt.Flags&frameFlagDeformOverrides != 0 {
				var ovCount uint32
				if err := binary.Read(clientToSrvR, binary.LittleEndian, &ovCount); err != nil {
					errCh <- err
					return
				}
				overrides = make([]capturedOverride, ovCount)
				for i := range overrides {
					var partUUID, vertCount uint32
					if err := binary.Read(clientToSrvR, binary.LittleEndian, &partUUID); err != nil {
						errCh <- err
						return
					}
					if err := binary.Read(clientToSrvR, binary.LittleEndian, &vertCount); err != nil {
						errCh <- err
						return
					}
					deltas := make([][2]float32, vertCount)
					if vertCount > 0 {
						if err := binary.Read(clientToSrvR, binary.LittleEndian, deltas); err != nil {
							errCh <- err
							return
						}
					}
					overrides[i] = capturedOverride{PartUUID: partUUID, Deltas: deltas}
				}
			}
			pix := onFrame(pkt, vals, overrides)
			if _, err := srvToClientW.Write(pix); err != nil {
				errCh <- err
				return
			}
		}
	}()

	r, err := startWithPipes(m, backend, clientToSrvW, srvToClientR, func() {
		_ = clientToSrvW.Close()
		_ = srvToClientR.Close()
	})
	if err != nil {
		t.Fatalf("startWithPipes(%s): %v", magic, err)
	}
	return r, errCh
}

func TestDZI4BackwardCompatibilityAndOverrideRejection(t *testing.T) {
	m, err := Decode(buildTestINP(t, stockPayload(nil, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var gotFlags uint32
	var gotVals []mockParamValue
	r, errCh := startMockSidecar(t, m, BackendInochi08, "DZI4", func(pkt mockFramePacket, vals []mockParamValue, _ []capturedOverride) []byte {
		gotFlags = pkt.Flags
		gotVals = vals
		pix := make([]byte, pkt.W*pkt.H*4)
		pix[0], pix[1], pix[2], pix[3] = 42, 84, 126, 255
		return pix
	})
	defer r.Close()

	if r.ProtocolVersion != 4 || r.Backend() != BackendInochi08 || r.SupportsDeformOverrides() {
		t.Fatalf("unexpected DZI4 state: ver=%d backend=%q supports=%v", r.ProtocolVersion, r.Backend(), r.SupportsDeformOverrides())
	}
	if !r.geometry || !r.pick {
		t.Fatalf("expected geometry=true pick=true on DZI4")
	}

	img, err := r.Render(Frame{Width: 4, Height: 4, Delta: 1.0 / 60, Pose: Pose{"HeadYaw": {0.5, 0}}})
	if err != nil {
		t.Fatalf("DZI4 Render failed: %v", err)
	}
	if img.RGBAAt(0, 0) != (color.RGBA{42, 84, 126, 255}) {
		t.Fatalf("unexpected rendered pixel: %v", img.RGBAAt(0, 0))
	}
	if gotFlags != frameFlagDrivers || len(gotVals) != 1 || gotVals[0].ID != 100 || gotVals[0].X != 0.5 {
		t.Fatalf("unexpected DZI4 wire frame: flags=%d vals=%+v", gotFlags, gotVals)
	}

	// Sending non-empty overrides to a DZI4 runtime must fail clearly without crashing the pipe.
	_, err = r.RenderWithDeforms(context.Background(), Frame{Width: 4, Height: 4}, []VertexOverride{
		{PartUUID: 2, Deltas: [][2]float32{{1, 2}, {3, 4}, {5, 6}, {7, 8}}},
	})
	if err == nil || !strings.Contains(err.Error(), "DZI5") || !strings.Contains(err.Error(), "rebuild") {
		t.Fatalf("expected clear DZI5 rebuild error on DZI4 runtime, got: %v", err)
	}

	r.Close()
	if srvErr := <-errCh; srvErr != nil {
		t.Fatalf("mock server error: %v", srvErr)
	}
}

func TestDZI5WireRoundTripWithLiveDeformOverrides(t *testing.T) {
	m, err := Decode(buildTestINP(t, stockPayload(nil, nil)))
	if err != nil {
		t.Fatal(err)
	}
	type frameRecord struct {
		pkt       mockFramePacket
		vals      []mockParamValue
		overrides []capturedOverride
	}
	var records []frameRecord
	r, errCh := startMockSidecar(t, m, BackendNijilive, "DZI5", func(pkt mockFramePacket, vals []mockParamValue, overrides []capturedOverride) []byte {
		records = append(records, frameRecord{pkt: pkt, vals: vals, overrides: overrides})
		pix := make([]byte, pkt.W*pkt.H*4)
		if len(overrides) > 0 {
			pix[0], pix[1], pix[2], pix[3] = 200, 100, 50, 255
		} else {
			pix[0], pix[1], pix[2], pix[3] = 10, 20, 30, 255
		}
		return pix
	})
	defer r.Close()

	if r.ProtocolVersion != 5 || r.Backend() != BackendNijilive || !r.SupportsDeformOverrides() {
		t.Fatalf("unexpected DZI5 state: ver=%d backend=%q supports=%v", r.ProtocolVersion, r.Backend(), r.SupportsDeformOverrides())
	}

	// 1. Plain frame without overrides must NOT set FLAG_DEFORM_OVERRIDES.
	img0, err := r.Render(Frame{Width: 2, Height: 2, Delta: 1.0 / 60, Reset: true})
	if err != nil {
		t.Fatalf("DZI5 plain Render failed: %v", err)
	}
	if img0.RGBAAt(0, 0) != (color.RGBA{10, 20, 30, 255}) {
		t.Fatalf("unexpected plain pixel: %v", img0.RGBAAt(0, 0))
	}

	// 2. Frame with live overrides via RenderWithDeforms sets FLAG_DEFORM_OVERRIDES and round-trips exact deltas.
	wantOverrides := []VertexOverride{
		{PartUUID: 2, Deltas: [][2]float32{{1.25, -2.5}, {0, 3.5}, {-4.0, 0.5}, {2.0, -1.0}}},
		{PartUUID: 9, Deltas: [][2]float32{{0.125, 0.25}}},
	}
	img1, err := r.RenderWithDeforms(context.Background(), Frame{
		Width:     2,
		Height:    2,
		NoPhysics: true,
		Pose:      Pose{"HeadYaw": {-0.25, 0}},
	}, wantOverrides)
	if err != nil {
		t.Fatalf("DZI5 RenderWithDeforms failed: %v", err)
	}
	if img1.RGBAAt(0, 0) != (color.RGBA{200, 100, 50, 255}) {
		t.Fatalf("unexpected override pixel: %v", img1.RGBAAt(0, 0))
	}

	// 3. Non-finite override delta must be rejected before hitting the wire.
	_, err = r.RenderWithDeforms(context.Background(), Frame{Width: 2, Height: 2}, []VertexOverride{
		{PartUUID: 2, Deltas: [][2]float32{{float32(math.NaN()), 0}}},
	})
	if err == nil || !strings.Contains(err.Error(), "non-finite") {
		t.Fatalf("expected non-finite override error, got %v", err)
	}

	r.Close()
	if srvErr := <-errCh; srvErr != nil {
		t.Fatalf("mock server error: %v", srvErr)
	}

	if len(records) != 2 {
		t.Fatalf("expected 2 wire frames, got %d", len(records))
	}
	if records[0].pkt.Flags != (frameFlagDrivers|frameFlagReset) || len(records[0].overrides) != 0 {
		t.Fatalf("unexpected frame 0: %+v", records[0])
	}
	if records[1].pkt.Flags != frameFlagDeformOverrides {
		t.Fatalf("expected flags=%d on frame 1, got %d", frameFlagDeformOverrides, records[1].pkt.Flags)
	}
	if len(records[1].vals) != 1 || records[1].vals[0].ID != 100 || records[1].vals[0].X != -0.25 {
		t.Fatalf("unexpected frame 1 params: %+v", records[1].vals)
	}
	if len(records[1].overrides) != len(wantOverrides) {
		t.Fatalf("override count mismatch: got %d want %d", len(records[1].overrides), len(wantOverrides))
	}
	for i, want := range wantOverrides {
		got := records[1].overrides[i]
		if got.PartUUID != want.PartUUID || len(got.Deltas) != len(want.Deltas) {
			t.Fatalf("override[%d] header mismatch: got %+v want %+v", i, got, want)
		}
		for j := range want.Deltas {
			if got.Deltas[j] != want.Deltas[j] {
				t.Fatalf("override[%d].Deltas[%d] = %v, want %v", i, j, got.Deltas[j], want.Deltas[j])
			}
		}
	}
}

func TestDZI5LiveNativeSidecar(t *testing.T) {
	bin := os.Getenv("TEST_DZI5_NATIVE_BIN")
	if bin == "" {
		t.Skip("set TEST_DZI5_NATIVE_BIN to run live native DZI5 sidecar test")
	}
	absBin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEZIROBROSO_INOCHI_RUNTIME", absBin)

	m, err := Decode(buildTestINP(t, stockPayload(nil, nil)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Start(context.Background(), m)
	if err != nil {
		t.Fatalf("Start native DZI5 sidecar: %v", err)
	}
	defer r.Close()

	if r.ProtocolVersion != 5 || r.Backend() != BackendInochi08 || !r.SupportsDeformOverrides() {
		t.Fatalf("unexpected native DZI5 handshake: ver=%d backend=%q supports=%v", r.ProtocolVersion, r.Backend(), r.SupportsDeformOverrides())
	}

	baseImg, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, Reset: true, NoPhysics: true})
	if err != nil {
		t.Fatalf("base Render: %v", err)
	}
	ovImg, err := r.RenderWithDeforms(context.Background(), Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true}, []VertexOverride{
		{PartUUID: 2, Deltas: [][2]float32{{8, 0}, {8, 0}, {8, 0}, {8, 0}}},
	})
	if err != nil {
		t.Fatalf("RenderWithDeforms: %v", err)
	}
	if bytes.Equal(baseImg.Pix, ovImg.Pix) {
		t.Fatal("expected live DZI5 vertex override to visibly change rendered pixels")
	}
	// Next frame without overrides must revert cleanly (no sticky drift).
	revertedImg, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true})
	if err != nil {
		t.Fatalf("reverted Render: %v", err)
	}
	if !bytes.Equal(baseImg.Pix, revertedImg.Pix) {
		t.Fatal("expected frame after override to revert to base pose cleanly")
	}
}

func countVisiblePixels(img *image.RGBA) int {
	if img == nil {
		return 0
	}
	visible := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] >= 16 {
			visible++
		}
	}
	return visible
}

func buildRealNijiliveExtPayload() map[string]any {
	makePart := func(uuid uint32, name string, xOff float64, weldTarget uint32) map[string]any {
		return map[string]any{
			"uuid":           uuid,
			"name":           name,
			"type":           "Part",
			"enabled":        true,
			"zsort":          0.0,
			"lockToRoot":     false,
			"opacity":        1.0,
			"mask_threshold": 0.5,
			"blend_mode":     "Normal",
			"transform":      map[string]any{"trans": []float64{xOff, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
			"textures":       []uint32{0, 4294967295, 4294967295},
			"mesh": map[string]any{
				"verts":   []float64{-10, -10, 10, -10, 10, 10, -10, 10},
				"uvs":     []float64{0, 0, 1, 0, 1, 1, 0, 1},
				"indices": []int{0, 1, 2, 0, 2, 3},
				"origin":  []float64{0, 0},
			},
			// Real nijilive Drawable.WeldingLink schema (reciprocal links).
			"weldedLinks": []any{
				map[string]any{
					"targetUUID": weldTarget,
					"indices":    []int{0, 1, -1, -1},
					"weight":     0.5,
				},
			},
		}
	}

	pathDeformer := map[string]any{
		"uuid":                uint32(50),
		"name":                "RibbonPath",
		"type":                "PathDeformer",
		"enabled":             true,
		"zsort":               0.0,
		"lockToRoot":          false,
		"transform":           map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
		"curve_type":          "Spline",
		"vertices":            []float64{-12, 0, 0, 0, 12, 0},
		"dynamic_deformation": false,
		"children":            []any{makePart(2, "LeftWing", -6, 3)},
	}

	gridDeformer := map[string]any{
		"uuid":        uint32(51),
		"name":        "WarpGrid",
		"type":        "GridDeformer",
		"enabled":     true,
		"zsort":       0.0,
		"lockToRoot":  false,
		"transform":   map[string]any{"trans": []float64{0, 0, 0}, "rot": []float64{0, 0, 0}, "scale": []float64{1, 1}},
		"grid_axis_x": []float64{-14, 0, 14},
		"grid_axis_y": []float64{-14, 0, 14},
		"formation":   "Bilinear",
		"dynamic":     false,
		"children":    []any{makePart(3, "RightWing", 6, 2)},
	}

	return map[string]any{
		"meta": map[string]any{
			"name":           "NijiliveExtPuppet",
			"version":        "1.0-alpha",
			"preservePixels": false,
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
			"children":   []any{pathDeformer, gridDeformer},
		},
		"param": []any{
			map[string]any{
				"uuid":        uint32(100),
				"name":        "HeadYaw",
				"is_vec2":     false,
				"min":         []float64{-1, 0},
				"max":         []float64{1, 0},
				"defaults":    []float64{0, 0},
				"axis_points": [][]float64{{0, 1}, {0}},
				"bindings": []any{
					map[string]any{
						"node":             uint32(50),
						"param_name":       "transform.t.x",
						"values":           [][]float64{{-4}, {4}},
						"isSet":            [][]bool{{true}, {true}},
						"interpolate_mode": "Linear",
					},
				},
			},
		},
		"automation": []any{},
		"animations": map[string]any{},
	}
}

func TestLiveDualBackendStockInochi08(t *testing.T) {
	if os.Getenv("DEZIROBROSO_INOCHI_RUNTIME") == "" {
		t.Skip("set DEZIROBROSO_INOCHI_RUNTIME to run live stock Inochi2D v0.8.7 GPU test")
	}

	t.Run("synthetic_stock", func(t *testing.T) {
		m, err := Decode(buildTestINP(t, stockPayload(nil, nil)))
		if err != nil {
			t.Fatalf("Decode synthetic stock: %v", err)
		}
		if m.Backend != BackendInochi08 || m.RuntimeProfile != RuntimeProfileStockInochi08 {
			t.Fatalf("expected stock inochi08 routing, got backend=%q profile=%q", m.Backend, m.RuntimeProfile)
		}
		r, err := Start(context.Background(), m)
		if err != nil {
			t.Fatalf("Start stock runtime: %v", err)
		}
		defer r.Close()
		if r.Backend() != BackendInochi08 || r.ProtocolVersion != 5 || !r.SupportsDeformOverrides() {
			t.Fatalf("unexpected stock handshake: backend=%q ver=%d supports=%v", r.Backend(), r.ProtocolVersion, r.SupportsDeformOverrides())
		}
		baseImg, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, Reset: true, NoPhysics: true})
		if err != nil {
			t.Fatalf("stock Render: %v", err)
		}
		if vis := countVisiblePixels(baseImg); vis == 0 {
			t.Fatal("expected non-empty RGBA frame from stock runtime")
		}
		ovImg, err := r.RenderWithDeforms(context.Background(), Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true}, []VertexOverride{
			{PartUUID: 2, Deltas: [][2]float32{{8, 0}, {8, 0}, {8, 0}, {8, 0}}},
		})
		if err != nil {
			t.Fatalf("stock RenderWithDeforms: %v", err)
		}
		if bytes.Equal(baseImg.Pix, ovImg.Pix) {
			t.Fatal("expected RenderWithDeforms to visibly change stock frame")
		}
		reverted, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true})
		if err != nil {
			t.Fatalf("stock reverted Render: %v", err)
		}
		if !bytes.Equal(baseImg.Pix, reverted.Pix) {
			t.Fatal("expected stock runtime to revert cleanly after deform override")
		}
	})

	t.Run("sky_whale_motion", func(t *testing.T) {
		inpPath := filepath.Join("..", "..", "art", "sky-whale", "out", "sky-whale-motion.inp")
		if _, err := os.Stat(inpPath); err != nil {
			t.Skipf("sky-whale-motion.inp not present at %s", inpPath)
		}
		m, err := Open(inpPath)
		if err != nil {
			t.Fatalf("Open sky-whale-motion.inp: %v", err)
		}
		if m.Backend != BackendInochi08 || m.RuntimeProfile != RuntimeProfileStockInochi08 {
			t.Fatalf("expected sky-whale to route to BackendInochi08, got backend=%q profile=%q reasons=%v", m.Backend, m.RuntimeProfile, m.NijiliveReasons)
		}
		r, err := Start(context.Background(), m)
		if err != nil {
			t.Fatalf("Start sky-whale on stock runtime: %v", err)
		}
		defer r.Close()
		if r.Backend() != BackendInochi08 || r.ProtocolVersion != 5 || !r.SupportsDeformOverrides() {
			t.Fatalf("unexpected sky-whale handshake: backend=%q ver=%d supports=%v", r.Backend(), r.ProtocolVersion, r.SupportsDeformOverrides())
		}
		baseImg, err := r.Render(Frame{Width: 128, Height: 128, Fit: true, Reset: true, NoPhysics: true})
		if err != nil {
			t.Fatalf("sky-whale Render: %v", err)
		}
		vis := countVisiblePixels(baseImg)
		if vis == 0 {
			t.Fatal("expected non-empty RGBA frame from sky-whale-motion.inp")
		}
		root, err := m.Tree()
		if err != nil {
			t.Fatalf("sky-whale Tree: %v", err)
		}
		var overrides []VertexOverride
		for _, n := range root.Flatten() {
			if n.Type != "Part" || len(n.Mesh.Verts) == 0 {
				continue
			}
			deltas := make([][2]float32, len(n.Mesh.Verts)/2)
			for i := range deltas {
				deltas[i] = [2]float32{32, 0}
			}
			overrides = append(overrides, VertexOverride{PartUUID: n.ID, Deltas: deltas})
		}
		if len(overrides) == 0 {
			t.Fatal("expected at least one Part in sky-whale-motion.inp")
		}
		ovImg, err := r.RenderWithDeforms(context.Background(), Frame{Width: 128, Height: 128, Fit: true, NoPhysics: true}, overrides)
		if err != nil {
			t.Fatalf("sky-whale RenderWithDeforms: %v", err)
		}
		if bytes.Equal(baseImg.Pix, ovImg.Pix) {
			t.Fatal("expected RenderWithDeforms to visibly shift sky-whale-motion.inp")
		}
		reverted, err := r.Render(Frame{Width: 128, Height: 128, Fit: true, NoPhysics: true})
		if err != nil {
			t.Fatalf("sky-whale reverted Render: %v", err)
		}
		if !bytes.Equal(baseImg.Pix, reverted.Pix) {
			t.Fatal("expected sky-whale-motion.inp to revert cleanly after RenderWithDeforms")
		}
		t.Logf("sky-whale-motion.inp stock DZI%d OK: visible_pixels=%d parts=%d bounds=%v", r.ProtocolVersion, vis, len(overrides), r.Bounds)
	})
}

func TestLiveDualBackendNijiliveExt(t *testing.T) {
	if os.Getenv("DEZIROBROSO_NIJILIVE_RUNTIME") == "" {
		t.Skip("set DEZIROBROSO_NIJILIVE_RUNTIME to run live nijilive-ext GPU test")
	}

	m, err := Decode(buildTestINP(t, buildRealNijiliveExtPayload()))
	if err != nil {
		t.Fatalf("Decode nijilive-ext payload: %v", err)
	}
	if m.Backend != BackendNijilive || m.RuntimeProfile != RuntimeProfileNijiliveExt {
		t.Fatalf("expected BackendNijilive routing, got backend=%q profile=%q reasons=%v", m.Backend, m.RuntimeProfile, m.NijiliveReasons)
	}

	r, err := Start(context.Background(), m)
	if err != nil {
		t.Fatalf("Start nijilive sidecar: %v", err)
	}
	defer r.Close()

	if r.Backend() != BackendNijilive || r.ProtocolVersion != 5 || !r.SupportsDeformOverrides() {
		t.Fatalf("unexpected nijilive handshake: backend=%q ver=%d supports=%v", r.Backend(), r.ProtocolVersion, r.SupportsDeformOverrides())
	}

	baseImg, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, Reset: true, NoPhysics: true})
	if err != nil {
		t.Fatalf("nijilive base Render: %v", err)
	}
	vis := countVisiblePixels(baseImg)
	if vis == 0 {
		t.Fatal("expected non-empty RGBA frame from nijilive-ext model")
	}

	posedImg, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true, Pose: Pose{"HeadYaw": {1, 0}}})
	if err != nil {
		t.Fatalf("nijilive posed Render: %v", err)
	}
	if bytes.Equal(baseImg.Pix, posedImg.Pix) {
		t.Fatal("expected PathDeformer parameter pose to visibly move nijilive-ext render")
	}

	ovImg, err := r.RenderWithDeforms(context.Background(), Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true}, []VertexOverride{
		{PartUUID: 2, Deltas: [][2]float32{{8, 0}, {8, 0}, {8, 0}, {8, 0}}},
	})
	if err != nil {
		t.Fatalf("nijilive RenderWithDeforms: %v", err)
	}
	if bytes.Equal(baseImg.Pix, ovImg.Pix) {
		t.Fatal("expected RenderWithDeforms to visibly change nijilive-ext frame")
	}

	revertedImg, err := r.Render(Frame{Width: 64, Height: 64, Fit: true, NoPhysics: true})
	if err != nil {
		t.Fatalf("nijilive reverted Render: %v", err)
	}
	if !bytes.Equal(baseImg.Pix, revertedImg.Pix) {
		t.Fatal("expected nijilive-ext frame after override to revert cleanly to base pose")
	}
	t.Logf("nijilive-ext DZI%d OK: visible_pixels=%d reasons=%v bounds=%v", r.ProtocolVersion, vis, m.NijiliveReasons, r.Bounds)
}

func TestLiveNijiliveDirectStockINP(t *testing.T) {
	nijiliveBin := os.Getenv("DEZIROBROSO_NIJILIVE_RUNTIME")
	if nijiliveBin == "" {
		t.Skip("set DEZIROBROSO_NIJILIVE_RUNTIME to run direct nijilive stock-INP compatibility test")
	}
	absBin, err := filepath.Abs(nijiliveBin)
	if err != nil {
		t.Fatal(err)
	}
	// Route stock Start() directly to dezirobroso-nijilive.exe within this test only.
	t.Setenv("DEZIROBROSO_INOCHI_RUNTIME", absBin)

	inpPath := filepath.Join("..", "..", "art", "sky-whale", "out", "sky-whale-motion.inp")
	var m *Model
	var label string
	if _, statErr := os.Stat(inpPath); statErr == nil {
		m, err = Open(inpPath)
		label = "sky-whale-motion.inp"
	} else {
		m, err = Decode(buildTestINP(t, stockPayload(nil, nil)))
		label = "synthetic-stock"
	}
	if err != nil {
		t.Fatalf("load %s: %v", label, err)
	}

	r, err := Start(context.Background(), m)
	if err != nil {
		t.Fatalf("direct nijilive Start(%s): %v", label, err)
	}
	defer r.Close()

	if r.ProtocolVersion != 5 || !r.SupportsDeformOverrides() {
		t.Fatalf("unexpected direct nijilive handshake on %s: ver=%d supports=%v", label, r.ProtocolVersion, r.SupportsDeformOverrides())
	}
	img, err := r.Render(Frame{Width: 128, Height: 128, Fit: true, Reset: true, NoPhysics: true})
	if err != nil {
		t.Fatalf("direct nijilive Render(%s): %v", label, err)
	}
	vis := countVisiblePixels(img)
	if vis == 0 {
		t.Fatalf("expected non-empty RGBA frame from dezirobroso-nijilive.exe on %s", label)
	}
	t.Logf("direct nijilive on %s DZI%d OK: visible_pixels=%d bounds=%v", label, r.ProtocolVersion, vis, r.Bounds)
}
