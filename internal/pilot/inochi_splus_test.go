package pilot

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image/png"
	"strings"
	"testing"
)

func TestInochiSPlusExtensions(t *testing.T) {
	rev, bodyID, gemID := tier1TestRevision(t)

	// 1. VertsPx (both CW and CCW allowed, exact pixel coordinates scaled by raster scale).
	// 2. CropPx on an empty/partial crop (exact crop bounds, allows empty textures).
	// 3. Explicit fractional ZSort on Part, Group, and SimplePhysics.
	// 4. Physics-only Node group containing SimplePhysics targetable by parameter binding.
	// 5. Node opacity binding.
	// 6. AllowEmpty tracking stub parameter.
	// 7. Acyclic chained masks (gem -> body, and body has its own mask? Use 3 parts? Here verify cycle rejection + valid chain via separate test below).
	const physGroupID = "aaaaaaaa-1111-4111-8111-111111111111"
	const physID = "bbbbbbbb-2222-4222-8222-222222222222"
	const nodeID = "cccccccc-3333-4333-8333-333333333333"
	const partChildGroupID = "dddddddd-4444-4444-8444-444444444444"

	zPart := -13.04
	zGroup := 2.5
	zPhys := 0.25
	crop := [4]int{0, 0, 8, 8} // Corner crop with zero ink!
	defZero := float32(0)

	topo := &InochiTopology{
		// Deliberately CW + asymmetric pixel coordinates (not matching 8x8 crop).
		VertsPx: []float64{-20, -15, 25, -15, -20, 30, 25, 30},
		UV:      []float64{0, 0, 1, 0, 0, 1, 1, 1},
		Indices: []int{0, 1, 2, 2, 1, 3},
	}
	if err := topo.validate(); err != nil {
		t.Fatalf("VertsPx validate failed: %v", err)
	}

	rig := InochiRig{
		Groups: []InochiGroup{
			{ID: nodeID, Name: "AttachNode", Pivot: []float32{32, 32}, Parts: []string{bodyID}, ZSort: &zGroup},
			{ID: physGroupID, Name: "PhysicsOnly", Pivot: []float32{32, 32}},
		},
		PartStyles: []InochiPartStyle{
			{PartID: gemID, ZSort: &zPart, CropPx: &crop},
		},
		Meshes: map[string]InochiGrid{
			gemID: {Topology: topo},
		},
		Pendulums: []InochiPendulum{
			{
				ID:        physID,
				Name:      "HairPendulum",
				Parent:    physGroupID,
				Parameter: "PendOut",
				Anchor:    []float32{32, 16},
				Length:    20,
				Damping:   0.5,
				Gain:      1.0,
				ZSort:     &zPhys,
			},
		},
		Parameters: []InochiParameter{
			{Name: "PendOut", AllowEmpty: true},
			{Name: "StubARKit", AllowEmpty: true},
			{
				Name:    "DrivePhysicsAndNode",
				Keys:    []float32{0, 1},
				Default: &defZero,
				Channels: []InochiChannel{
					{PartID: physID, Property: "translate_x", Values: []float32{0, 10}},
					{PartID: nodeID, Property: "opacity", Values: []float32{0, 1}},
				},
			},
		},
	}

	var buf bytes.Buffer
	_, err := WriteInochiWithOptions(context.Background(), &buf, rev, rig, InochiWriteOptions{Scale: 2, StageZoom: 2})
	if err != nil {
		t.Fatalf("WriteInochiWithOptions failed: %v", err)
	}
	data := buf.Bytes()
	plen := binary.BigEndian.Uint32(data[8:12])
	var doc map[string]any
	if err := json.Unmarshal(data[12:12+plen], &doc); err != nil {
		t.Fatalf("unmarshal exported INP JSON: %v", err)
	}
	root := doc["nodes"].(map[string]any)
	if root["name"] != "Session Stage" {
		t.Fatalf("expected Session Stage root, got %v", root["name"])
	}
	gem := findNodeByName(root, "Gem")
	if gem == nil {
		t.Fatal("Gem node missing")
	}
	if gem["zsort"].(float64) != zPart {
		t.Fatalf("Gem zsort = %v, want %v", gem["zsort"], zPart)
	}
	mesh := gem["mesh"].(map[string]any)
	verts := mesh["verts"].([]any)
	if verts[0].(float64) != -40 || verts[1].(float64) != -30 {
		t.Fatalf("Gem scaled VertsPx[0:2] = (%v,%v), want (-40,-30)", verts[0], verts[1])
	}
	phys := findNodeByName(root, "HairPendulum")
	if phys == nil || phys["type"] != "SimplePhysics" {
		t.Fatalf("HairPendulum missing or wrong type: %+v", phys)
	}
	if phys["zsort"].(float64) != zPhys {
		t.Fatalf("HairPendulum zsort = %v, want %v", phys["zsort"], zPhys)
	}
	attach := findNodeByName(root, "AttachNode")
	if attach == nil || attach["zsort"].(float64) != zGroup {
		t.Fatalf("AttachNode missing or wrong zsort: %+v", attach)
	}

	// Verify StubARKit empty param and DrivePhysicsAndNode bindings survived.
	params := doc["param"].([]any)
	if len(params) != 3 {
		t.Fatalf("got %d params, want 3", len(params))
	}
	drive := params[2].(map[string]any)
	bindings := drive["bindings"].([]any)
	if len(bindings) != 2 {
		t.Fatalf("got %d bindings on DrivePhysicsAndNode, want 2", len(bindings))
	}
	physBind := bindings[0].(map[string]any)
	if uint32(physBind["node"].(float64)) != uint32(phys["uuid"].(float64)) || physBind["param_name"] != "transform.t.x" {
		t.Fatalf("unexpected physics binding: %+v", physBind)
	}
	nodeBind := bindings[1].(map[string]any)
	if uint32(nodeBind["node"].(float64)) != uint32(attach["uuid"].(float64)) || nodeBind["param_name"] != "opacity" {
		t.Fatalf("unexpected node opacity binding: %+v", nodeBind)
	}

	// Verify empty param without AllowEmpty still fails.
	badRig := rig
	badRig.Parameters = []InochiParameter{{Name: "EmptyNoFlag"}}
	badRig.Pendulums = nil
	badRig.Groups = nil
	if _, err := WriteInochiWithOptions(context.Background(), &bytes.Buffer{}, rev, badRig, InochiWriteOptions{}); err == nil || !strings.Contains(err.Error(), "no active channels") {
		t.Fatalf("expected empty param without allow_empty to fail, got %v", err)
	}

	// Verify cyclic mask is rejected.
	cycleRig := InochiRig{
		Masks: map[string][]InochiMaskSource{
			bodyID: {{Part: gemID, Mode: "Mask"}},
			gemID:  {{Part: bodyID, Mode: "Mask"}},
		},
		Parameters: []InochiParameter{{Name: "Stub", AllowEmpty: true}},
	}
	if _, err := WriteInochiWithOptions(context.Background(), &bytes.Buffer{}, rev, cycleRig, InochiWriteOptions{}); err == nil || !strings.Contains(err.Error(), "cyclic mask") {
		t.Fatalf("expected cyclic mask to fail, got %v", err)
	}

	// Verify acyclic chained mask is accepted (rev has body + gem; test via validate with manual 3-part layout).
	chainLayout := motionLayout{drawings: []motionDrawing{
		{part: MotionPart{ID: "a", ExportEnabled: true}},
		{part: MotionPart{ID: "b", ExportEnabled: true}},
		{part: MotionPart{ID: "c", ExportEnabled: true}},
	}}
	chainRig := InochiRig{
		Masks: map[string][]InochiMaskSource{
			"a": {{Part: "b", Mode: "Mask"}},
			"b": {{Part: "c", Mode: "Mask"}},
		},
	}
	if err := chainRig.checkMasks(chainLayout); err != nil {
		t.Fatalf("expected acyclic chained mask to pass, got %v", err)
	}

	// Verify group parented under an enabled Part node (e.g. PropRig under a prop Part).
	partChildRig := InochiRig{
		Groups: []InochiGroup{
			{ID: nodeID, Name: "Outer", Pivot: []float32{32, 32}, Parts: []string{bodyID}},
			{ID: partChildGroupID, Name: "UnderGem", Parent: gemID, Pivot: []float32{32, 32}, Parts: []string{}},
		},
		Pendulums: []InochiPendulum{
			{ID: physID, Name: "GemPhys", Parent: partChildGroupID, Parameter: "PendOut", Anchor: []float32{32, 32}, Length: 12, Damping: 0.5, Gain: 1.0},
		},
		Parameters: []InochiParameter{{Name: "PendOut", AllowEmpty: true}},
	}
	var pcBuf bytes.Buffer
	if _, err := WriteInochiWithOptions(context.Background(), &pcBuf, rev, partChildRig, InochiWriteOptions{}); err != nil {
		t.Fatalf("group parented under Part failed: %v", err)
	}
	pcData := pcBuf.Bytes()
	pcLen := binary.BigEndian.Uint32(pcData[8:12])
	var pcDoc map[string]any
	if err := json.Unmarshal(pcData[12:12+pcLen], &pcDoc); err != nil {
		t.Fatalf("unmarshal part-child INP: %v", err)
	}
	gemNode := findNodeByName(pcDoc["nodes"].(map[string]any), "Gem")
	if gemNode == nil || findNodeByName(gemNode, "UnderGem") == nil {
		t.Fatalf("expected UnderGem reparented under Gem, got %+v", gemNode)
	}
}

func TestInochiExportSkipsPartStyleOwnedLayerCompositing(t *testing.T) {
	op45 := uint16(29491)
	partOp := 0.45
	scleraID := "11111111-1111-4111-8111-111111111111"
	shadowID := "22222222-2222-4222-8222-222222222222"
	shapes := map[string]Shape{
		"s-sclera": {Path: "M 16 16 L 48 16 L 48 48 L 16 48 Z"},
	}
	layers := []Layer{
		{
			ID:   "sclera",
			Name: "Sclera",
			Marks: []Mark{
				{ID: "m-sclera", Stage: Base, Source: "s-sclera", Color: "#ffffff"},
			},
		},
		{
			ID:        "shadow",
			Name:      "Shadow",
			BlendMode: BlendMultiply,
			Opacity:   &op45,
			Mask:      &AlphaMask{Kind: MaskShape, Shape: "s-sclera"},
			Marks: []Mark{
				{ID: "m-shadow", Stage: Shade, Path: "M 4 4 L 60 4 L 60 60 L 4 60 Z", Color: "#808080"},
			},
		},
	}
	rev, err := (Revision{
		ID:      "r001",
		Profile: RenderProfile,
		Width:   64,
		Height:  64,
		Brief:   Brief{Title: "StyleParity", Prompt: "test"},
		MotionParts: []MotionPart{
			{ID: scleraID, Name: "sclera", ExportEnabled: true, Marks: []string{"m-sclera"}},
			{ID: shadowID, Name: "shadow", ExportEnabled: true, Marks: []string{"m-shadow"}},
		},
	}).RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}

	// 1. Flat Render applies Multiply + 45% opacity + MaskShape("s-sclera").
	flat, err := Render(rev, "full", "")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	outside := flat.NRGBAAt(8, 8)
	if outside.A != 0 {
		t.Fatalf("expected pixel outside s-sclera mask to stay transparent, got %+v", outside)
	}
	inside := flat.NRGBAAt(32, 32)
	if inside.A != 255 || inside.R < 180 || inside.R > 215 {
		t.Fatalf("expected pixel inside s-sclera darkened by ~45%% multiply, got %+v", inside)
	}

	// 2. WriteInochi skips layer-level opacity/blend/mask owned by PartStyle / rig.Masks.
	rig := InochiRig{
		PartStyles: []InochiPartStyle{
			{PartID: shadowID, BlendMode: "Multiply", Opacity: &partOp},
		},
		Masks: map[string][]InochiMaskSource{
			shadowID: {{Part: scleraID, Mode: "Mask"}},
		},
		Parameters: []InochiParameter{{Name: "Stub", AllowEmpty: true}},
	}
	var buf bytes.Buffer
	rep, err := WriteInochiWithOptions(context.Background(), &buf, rev, rig, InochiWriteOptions{Scale: 1, StageZoom: 1})
	if err != nil {
		t.Fatalf("WriteInochiWithOptions: %v", err)
	}
	var shadowBounds [4]int
	var shadowTexIdx = -1
	for _, p := range rep.Parts {
		if p.PartID == shadowID {
			shadowBounds = p.Bounds
		}
	}
	if shadowBounds[2] < 50 || shadowBounds[3] < 50 {
		t.Fatalf("expected unmasked shadow texture bounds (~56x56), got %v", shadowBounds)
	}
	data := buf.Bytes()
	plen := binary.BigEndian.Uint32(data[8:12])
	var doc map[string]any
	if err := json.Unmarshal(data[12:12+plen], &doc); err != nil {
		t.Fatalf("unmarshal INP JSON: %v", err)
	}
	shadowNode := findNodeByName(doc["nodes"].(map[string]any), "shadow")
	if shadowNode == nil {
		t.Fatal("shadow node missing")
	}
	if shadowNode["blend_mode"] != "Multiply" {
		t.Fatalf("shadow blend_mode = %v, want Multiply", shadowNode["blend_mode"])
	}
	if shadowNode["opacity"].(float64) < 0.44 || shadowNode["opacity"].(float64) > 0.46 {
		t.Fatalf("shadow opacity = %v, want ~0.45", shadowNode["opacity"])
	}
	shadowTexIdx = int(shadowNode["textures"].([]any)[0].(float64))
	texOff := 12 + int(plen)
	if string(data[texOff:texOff+8]) != "TEX_SECT" {
		t.Fatalf("missing TEX_SECT at offset %d", texOff)
	}
	texCount := int(binary.BigEndian.Uint32(data[texOff+8 : texOff+12]))
	cur := texOff + 12
	var shadowPNG []byte
	for i := range texCount {
		tlen := int(binary.BigEndian.Uint32(data[cur : cur+4]))
		cur += 5 // length + encoding byte
		if i == shadowTexIdx {
			shadowPNG = data[cur : cur+tlen]
		}
		cur += tlen
	}
	img, err := png.Decode(bytes.NewReader(shadowPNG))
	if err != nil {
		t.Fatalf("decode shadow texture PNG: %v", err)
	}
	b := img.Bounds()
	_, _, _, a := img.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2).RGBA()
	if a>>8 < 250 {
		t.Fatalf("expected un-premultiplied-by-layer-opacity shadow alpha ~255, got %d", a>>8)
	}
}
