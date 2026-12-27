package pilot

import (
	"bytes"
	"dezirobroso/internal/rigreview"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tier1TestRevision(t *testing.T) (Revision, string, string) {
	t.Helper()
	rev := New().Revisions[0]
	rev, err := rev.RebuildDrawing(map[string]Shape{
		"body": {Path: "M 10 10 L 50 10 L 50 50 L 10 50 Z"},
		"gem":  {Path: "M 20 20 L 40 20 L 40 40 L 20 40 Z"},
	}, []Layer{{ID: "paint", Name: "Paint", Marks: []Mark{
		fill("body-mark", "body", "#d0b0a0"),
		fill("gem-mark", "gem", "#4080ff"),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	const bodyID = "11111111-1111-4111-8111-111111111111"
	const gemID = "22222222-2222-4222-8222-222222222222"
	rev.MotionParts = []MotionPart{
		{ID: bodyID, Name: "Body", ExportEnabled: true, Marks: []string{"body-mark"}},
		{ID: gemID, Name: "Gem", ExportEnabled: true, Marks: []string{"gem-mark"}},
	}
	return rev, bodyID, gemID
}

func writeTestPNG(t *testing.T, dir, name string, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.SetRGBA(x, y, c)
		}
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func parseINPForTest(t *testing.T, data []byte) (map[string]any, [][]byte, map[string][]byte) {
	t.Helper()
	if len(data) < 20 || string(data[:8]) != "TRNSRTS\x00" {
		t.Fatalf("invalid INP header")
	}
	payloadLen := int(binary.BigEndian.Uint32(data[8:12]))
	var payload map[string]any
	if err := json.Unmarshal(data[12:12+payloadLen], &payload); err != nil {
		t.Fatalf("invalid INP JSON: %v", err)
	}
	off := 12 + payloadLen
	if string(data[off:off+8]) != "TEX_SECT" {
		t.Fatalf("missing TEX_SECT")
	}
	texCount := int(binary.BigEndian.Uint32(data[off+8 : off+12]))
	off += 12
	texs := make([][]byte, 0, texCount)
	for range texCount {
		sz := int(binary.BigEndian.Uint32(data[off : off+4]))
		if data[off+4] != 0 {
			t.Fatalf("expected PNG format byte 0, got %d", data[off+4])
		}
		texs = append(texs, data[off+5:off+5+sz])
		off += 5 + sz
	}
	exts := map[string][]byte{}
	if off < len(data) {
		if string(data[off:off+8]) != "EXT_SECT" {
			t.Fatalf("expected EXT_SECT")
		}
		extCount := int(binary.BigEndian.Uint32(data[off+8 : off+12]))
		off += 12
		for range extCount {
			klen := int(binary.BigEndian.Uint32(data[off : off+4]))
			off += 4
			k := string(data[off : off+klen])
			off += klen
			vlen := int(binary.BigEndian.Uint32(data[off : off+4]))
			off += 4
			exts[k] = data[off : off+vlen]
			off += vlen
		}
	}
	return payload, texs, exts
}

func findNodeByName(node map[string]any, name string) map[string]any {
	if node["name"] == name {
		return node
	}
	if children, ok := node["children"].([]any); ok {
		for _, ch := range children {
			if m, ok := ch.(map[string]any); ok {
				if found := findNodeByName(m, name); found != nil {
					return found
				}
			}
		}
	}
	return nil
}

func TestTier1MergeInterpolateChannelsAndPartStyles(t *testing.T) {
	rev, bodyID, gemID := tier1TestRevision(t)
	tmp := t.TempDir()
	emPath := writeTestPNG(t, tmp, "emissive.png", color.RGBA{255, 200, 50, 255})
	bumpPath := writeTestPNG(t, tmp, "bump.png", color.RGBA{128, 128, 255, 255})

	tint := [3]float64{0.9, 0.8, 0.7}
	screenTint := [3]float64{0.1, 0.2, 0.3}
	emission := 2.5
	alphaThresh := 0.35
	opacity := 0.85

	rig := InochiRig{
		PartStyles: []InochiPartStyle{{
			PartID:           gemID,
			BlendMode:        "AddGlow",
			Opacity:          &opacity,
			Tint:             &tint,
			ScreenTint:       &screenTint,
			EmissionStrength: &emission,
			AlphaThreshold:   &alphaThresh,
			EmissivePNG:      emPath,
			BumpPNG:          bumpPath,
		}},
		Parameters: []InochiParameter{
			{
				ID:              "glow",
				Name:            "Glow",
				MergeMode:       "Weighted",
				InterpolateMode: "Cubic",
				Keys:            []float32{0, 0.5, 1},
				Channels: []InochiChannel{
					{PartID: gemID, Property: "tint_r", Values: []float32{1, 0.8, 0.5}},
					{PartID: gemID, Property: "tint_g", Values: []float32{1, 0.9, 0.6}},
					{PartID: gemID, Property: "tint_b", Values: []float32{1, 0.7, 0.4}},
					{PartID: gemID, Property: "screen_tint_r", Values: []float32{0, 0.2, 0.4}},
					{PartID: gemID, Property: "screen_tint_g", Values: []float32{0, 0.1, 0.3}},
					{PartID: gemID, Property: "screen_tint_b", Values: []float32{0, 0.3, 0.6}},
					{PartID: gemID, Property: "emission_strength", Values: []float32{0, 1, 3}},
					{PartID: gemID, Property: "alpha_threshold", Values: []float32{0.2, 0.5, 0.8}, InterpolateMode: "Stepped"},
					{PartID: bodyID, Property: "z_sort", Values: []float32{-10, 0, 10}, InterpolateMode: "Nearest"},
					{PartID: bodyID, Property: "rotate_x", Values: []float32{-0.2, 0, 0.2}},
					{PartID: bodyID, Property: "rotate_y", Values: []float32{-0.3, 0, 0.3}},
					{PartID: bodyID, Property: "translate_z", Values: []float32{-5, 0, 5}},
				},
			},
		},
	}

	// Verify strict JSON round-trip with ReadInochiRig (DisallowUnknownFields).
	rawRig, err := json.Marshal(rig)
	if err != nil {
		t.Fatal(err)
	}
	roundTripped, err := ReadInochiRig(bytes.NewReader(rawRig))
	if err != nil {
		t.Fatalf("ReadInochiRig failed: %v", err)
	}

	var out bytes.Buffer
	report, err := WriteInochiAtScale(t.Context(), &out, rev, roundTripped, 2, 1)
	if err != nil {
		t.Fatalf("WriteInochiAtScale failed: %v", err)
	}
	if report.Parameters != 1 {
		t.Fatalf("expected 1 parameter, got %d", report.Parameters)
	}

	doc, texs, _ := parseINPForTest(t, out.Bytes())
	// 2 albedo + 1 emissive + 1 bump = 4 textures.
	if len(texs) != 4 {
		t.Fatalf("expected 4 textures in TEX_SECT, got %d", len(texs))
	}
	for i, blob := range texs {
		if _, err := png.DecodeConfig(bytes.NewReader(blob)); err != nil {
			t.Fatalf("texture %d invalid PNG: %v", i, err)
		}
	}

	root := doc["nodes"].(map[string]any)
	gem := findNodeByName(root, "Gem")
	if gem == nil {
		t.Fatal("Gem node missing")
	}
	if gem["blend_mode"] != "AddGlow" {
		t.Fatalf("gem blend_mode = %v, want AddGlow", gem["blend_mode"])
	}
	if math.Abs(gem["emissionStrength"].(float64)-2.5) > 1e-6 {
		t.Fatalf("gem emissionStrength = %v", gem["emissionStrength"])
	}
	if math.Abs(gem["mask_threshold"].(float64)-0.35) > 1e-5 {
		t.Fatalf("gem mask_threshold = %v", gem["mask_threshold"])
	}
	if math.Abs(gem["opacity"].(float64)-0.85) > 1e-5 {
		t.Fatalf("gem opacity = %v", gem["opacity"])
	}
	gemTexs := gem["textures"].([]any)
	if int(gemTexs[0].(float64)) != 1 || int(gemTexs[1].(float64)) != 2 || int(gemTexs[2].(float64)) != 3 {
		t.Fatalf("unexpected gem texture slots: %v", gemTexs)
	}
	gemTint := gem["tint"].([]any)
	if len(gemTint) != 3 || gemTint[0].(float64) != 0.9 {
		t.Fatalf("unexpected gem tint: %v", gemTint)
	}
	gemScreen := gem["screenTint"].([]any)
	if len(gemScreen) != 3 || gemScreen[2].(float64) != 0.3 {
		t.Fatalf("unexpected gem screenTint: %v", gemScreen)
	}

	params := doc["param"].([]any)
	p0 := params[0].(map[string]any)
	if p0["merge_mode"] != "Weighted" {
		t.Fatalf("merge_mode = %v, want Weighted", p0["merge_mode"])
	}
	bindings := p0["bindings"].([]any)
	byProp := map[string]map[string]any{}
	for _, b := range bindings {
		bm := b.(map[string]any)
		byProp[bm["param_name"].(string)] = bm
	}
	wantProps := []string{
		"tint.r", "tint.g", "tint.b",
		"screenTint.r", "screenTint.g", "screenTint.b",
		"emissionStrength", "alphaThreshold",
		"zSort", "transform.r.x", "transform.r.y", "transform.t.z",
	}
	for _, prop := range wantProps {
		if byProp[prop] == nil {
			t.Fatalf("missing binding for stock v0.8.7 property %q", prop)
		}
	}
	if byProp["tint.r"]["interpolate_mode"] != "Cubic" {
		t.Fatalf("tint.r interpolate_mode = %v, want Cubic", byProp["tint.r"]["interpolate_mode"])
	}
	// Stock Inochi2D v0.8.7 parameter bindings only support Nearest/Linear/Cubic
	// (binding.d assert(0) on Stepped); pilot maps Stepped -> Nearest on export.
	if byProp["alphaThreshold"]["interpolate_mode"] != "Nearest" {
		t.Fatalf("alphaThreshold interpolate_mode = %v, want Nearest", byProp["alphaThreshold"]["interpolate_mode"])
	}
	if byProp["zSort"]["interpolate_mode"] != "Nearest" {
		t.Fatalf("zSort interpolate_mode = %v, want Nearest", byProp["zSort"]["interpolate_mode"])
	}
	// Verify translate_z scaled by 2x.
	tzVals := byProp["transform.t.z"]["values"].([]any)
	if tzVals[0].([]any)[0].(float64) != -10 || tzVals[2].([]any)[0].(float64) != 10 {
		t.Fatalf("transform.t.z did not scale by 2x: %v", tzVals)
	}
}

func TestTier1BlendModesValidation(t *testing.T) {
	all19 := []string{
		"Normal", "Multiply", "Screen", "Overlay", "Darken", "Lighten",
		"ColorDodge", "LinearDodge", "AddGlow", "ColorBurn", "HardLight",
		"SoftLight", "Difference", "Exclusion", "Subtract", "Inverse",
		"DestinationIn", "ClipToLower", "SliceFromLower",
	}
	for _, mode := range all19 {
		if !ValidInochiBlendMode(mode) {
			t.Fatalf("expected stock BlendMode %q to be valid", mode)
		}
	}
	if ValidInochiBlendMode("NotABlendMode") || ValidInochiBlendMode("") {
		t.Fatal("invalid blend modes must be rejected")
	}
}

func TestTier1CompositeAndMeshGroupEmission(t *testing.T) {
	rev, bodyID, gemID := tier1TestRevision(t)
	const compID = "33333333-3333-4333-8333-333333333333"
	const meshGroupID = "44444444-4444-4444-8444-444444444444"

	compOpacity := 0.75
	compTint := [3]float64{0.95, 0.9, 0.85}
	compScreen := [3]float64{0.05, 0.05, 0.1}

	rig := InochiRig{
		Groups: []InochiGroup{
			{
				ID:         compID,
				Name:       "GemComp",
				Kind:       "Composite",
				Pivot:      []float32{30, 30},
				Parts:      []string{gemID},
				BlendMode:  "Screen",
				Opacity:    &compOpacity,
				Tint:       &compTint,
				ScreenTint: &compScreen,
				Masks:      []InochiMaskSource{{Part: bodyID, Mode: "Mask"}},
			},
			{
				ID:                 meshGroupID,
				Name:               "BodyCage",
				Kind:               "MeshGroup",
				Pivot:              []float32{30, 30},
				Parts:              []string{bodyID},
				Grid:               &InochiGrid{Columns: 2, Rows: 2},
				DynamicDeformation: true,
			},
		},
		Parameters: []InochiParameter{
			{
				ID:   "comp_fade",
				Name: "Comp Fade",
				Keys: []float32{0, 1},
				Channels: []InochiChannel{
					// Target Composite by group Name!
					{PartID: "GemComp", Property: "opacity", Values: []float32{1, 0.2}},
					{PartID: "GemComp", Property: "tint_r", Values: []float32{1, 0.5}},
				},
			},
			{
				ID:   "cage_warp",
				Name: "Cage Warp",
				Keys: []float32{0, 1},
				Deformations: []InochiDeformation{{
					// Target MeshGroup by group Name!
					PartID: "BodyCage",
					Offsets: [][][]float32{
						{{0, 0}, {0, 0}, {0, 0}, {0, 0}},
						{{-2, -2}, {2, -2}, {-2, 2}, {2, 2}},
					},
				}},
			},
		},
	}

	rawRig, err := json.Marshal(rig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadInochiRig(bytes.NewReader(rawRig)); err != nil {
		t.Fatalf("ReadInochiRig failed: %v", err)
	}

	var out bytes.Buffer
	report, err := WriteInochi(t.Context(), &out, rev, rig)
	if err != nil {
		t.Fatalf("WriteInochi failed: %v", err)
	}
	if len(report.Groups) != 2 || report.Groups[0].Kind != "Composite" || report.Groups[1].Kind != "MeshGroup" {
		t.Fatalf("unexpected group report: %+v", report.Groups)
	}

	doc, _, _ := parseINPForTest(t, out.Bytes())
	root := doc["nodes"].(map[string]any)
	comp := findNodeByName(root, "GemComp")
	if comp == nil || comp["type"] != "Composite" || comp["blend_mode"] != "Screen" {
		t.Fatalf("invalid Composite node: %v", comp)
	}
	if math.Abs(comp["opacity"].(float64)-0.75) > 1e-5 {
		t.Fatalf("composite opacity = %v", comp["opacity"])
	}
	if masks, ok := comp["masks"].([]any); !ok || len(masks) != 1 {
		t.Fatalf("composite masks missing: %v", comp["masks"])
	}

	mg := findNodeByName(root, "BodyCage")
	if mg == nil || mg["type"] != "MeshGroup" {
		t.Fatalf("invalid MeshGroup node: %v", mg)
	}
	if mg["dynamic_deformation"] != true || mg["translate_children"] != true {
		t.Fatalf("unexpected MeshGroup flags: %v", mg)
	}
	mesh := mg["mesh"].(map[string]any)
	if len(mesh["verts"].([]any)) != 8 || len(mesh["indices"].([]any)) != 6 {
		t.Fatalf("unexpected MeshGroup mesh: %v", mesh)
	}

	// Verify channel on Composite rejected for Part-only property (emission_strength).
	badRig := rig
	badRig.Parameters = []InochiParameter{{
		Name: "Bad", Keys: []float32{0, 1},
		Channels: []InochiChannel{{PartID: compID, Property: "emission_strength", Values: []float32{0, 1}}},
	}}
	if _, err := WriteInochi(t.Context(), &bytes.Buffer{}, rev, badRig); err == nil {
		t.Fatal("expected emission_strength on Composite to be rejected")
	}
}

func TestTier1FullSimplePhysicsAndAnimationsAndTracking(t *testing.T) {
	rev, bodyID, gemID := tier1TestRevision(t)

	outScale := [2]float64{1.25, -0.75}
	inMin, inMax := float32(0.1), float32(0.9)
	outMin, outMax := float32(-0.5), float32(0.5)

	rig := InochiRig{
		Parameters: []InochiParameter{
			{
				ID:    "hair_sway",
				Name:  "Hair Sway",
				Keys:  []float32{-1, 0, 1},
				KeysY: []float32{-1, 0, 1},
				Channels: []InochiChannel{
					{PartID: bodyID, Property: "translate_x", Values: []float32{-5, -5, -5, 0, 0, 0, 5, 5, 5}},
					{PartID: bodyID, Property: "translate_y", Values: []float32{-4, 0, 4, -4, 0, 4, -4, 0, 4}},
				},
				Tracking: &InochiTracking{
					Source:      "jawOpen",
					Kind:        "blendshape",
					Axis:        1,
					DampenLevel: 3,
					InMin:       &inMin,
					InMax:       &inMax,
					OutMin:      &outMin,
					OutMax:      &outMax,
					Invert:      true,
				},
			},
			{
				ID:        "blink",
				Name:      "Blink",
				MergeMode: "Forced",
				Keys:      []float32{0, 1},
				Channels: []InochiChannel{
					{PartID: gemID, Property: "opacity", Values: []float32{1, 0}},
				},
			},
		},
		Pendulums: []InochiPendulum{
			{
				ID:            "spring-1",
				Name:          "Spring Hair",
				Parent:        "root",
				Parameter:     "hair_sway",
				Anchor:        []float32{30, 20},
				Length:        40,
				Damping:       0.4,
				Gain:          1,
				Model:         "SpringPendulum",
				MapMode:       "XY",
				Gravity:       1.5,
				Frequency:     2.2,
				LengthDamping: 0.35,
				OutputScale:   &outScale,
				LocalOnly:     true,
			},
			{
				ID:        "default-1",
				Name:      "Default Blink Phys",
				Parent:    "root",
				Parameter: "blink",
				Anchor:    []float32{30, 30},
				Length:    20,
				Damping:   0.5,
				Gain:      2.0,
			},
		},
		Animations: []InochiAnimation{
			{
				Name:            "IdleBounce",
				Timestep:        0.02,
				Additive:        true,
				AnimationWeight: 0.8,
				Length:          60,
				LeadIn:          5,
				LeadOut:         50,
				Lanes: []InochiAnimationLane{
					{
						Param:         "hair_sway",
						Axis:          1,
						Interpolation: "Bezier",
						MergeMode:     "Additive",
						Frames: []InochiAnimationFrame{
							{Frame: 0, Value: 0, Tension: 0.4},
							{Frame: 30, Value: 1, Tension: 0.6},
							{Frame: 60, Value: 0},
						},
					},
					{
						Param: "Blink",
						Frames: []InochiAnimationFrame{
							{Frame: 0, Value: 0},
							{Frame: 10, Value: 1},
						},
					},
				},
			},
		},
	}

	rawRig, err := json.Marshal(rig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadInochiRig(bytes.NewReader(rawRig)); err != nil {
		t.Fatalf("ReadInochiRig failed: %v", err)
	}

	var out bytes.Buffer
	report, err := WriteInochi(t.Context(), &out, rev, rig)
	if err != nil {
		t.Fatalf("WriteInochi failed: %v", err)
	}
	if report.Physics != 2 || report.Animations != 1 || report.Tracking != 1 {
		t.Fatalf("unexpected report counts: %+v", report)
	}

	doc, _, exts := parseINPForTest(t, out.Bytes())
	root := doc["nodes"].(map[string]any)

	spring := findNodeByName(root, "Spring Hair")
	if spring == nil || spring["type"] != "SimplePhysics" {
		t.Fatalf("missing Spring Hair node: %v", spring)
	}
	if spring["model_type"] != "SpringPendulum" || spring["map_mode"] != "XY" || spring["local_only"] != true {
		t.Fatalf("unexpected spring config: %v", spring)
	}
	if spring["gravity"].(float64) != 1.5 || spring["frequency"].(float64) != 2.2 {
		t.Fatalf("unexpected spring gravity/freq: %v", spring)
	}
	if math.Abs(spring["length_damping"].(float64)-0.35) > 1e-5 {
		t.Fatalf("unexpected length_damping: %v", spring["length_damping"])
	}
	osArr := spring["output_scale"].([]any)
	if osArr[0].(float64) != 1.25 || osArr[1].(float64) != -0.75 {
		t.Fatalf("unexpected output_scale: %v", osArr)
	}

	// Verify omitted SimplePhysics fields keep exact legacy defaults.
	defPhys := findNodeByName(root, "Default Blink Phys")
	if defPhys["model_type"] != "Pendulum" || defPhys["map_mode"] != "AngleLength" ||
		defPhys["gravity"].(float64) != 1 || defPhys["frequency"].(float64) != 1 ||
		math.Abs(defPhys["length_damping"].(float64)-0.7) > 1e-5 || defPhys["local_only"] != false {
		t.Fatalf("legacy SimplePhysics defaults broken: %v", defPhys)
	}
	defOS := defPhys["output_scale"].([]any)
	if defOS[0].(float64) != 2 || defOS[1].(float64) != 0 {
		t.Fatalf("legacy output_scale default broken: %v", defOS)
	}

	// Verify top-level animations JSON matches stock Inochi2D v0.8.7 animation.d.
	anims := doc["animations"].(map[string]any)
	idle := anims["IdleBounce"].(map[string]any)
	if math.Abs(idle["timestep"].(float64)-0.02) > 1e-5 || idle["additive"] != true ||
		math.Abs(idle["animationWeight"].(float64)-0.8) > 1e-5 ||
		int(idle["length"].(float64)) != 60 || int(idle["leadIn"].(float64)) != 5 || int(idle["leadOut"].(float64)) != 50 {
		t.Fatalf("unexpected animation fields: %v", idle)
	}
	lanes := idle["lanes"].([]any)
	if len(lanes) != 2 {
		t.Fatalf("expected 2 lanes, got %d", len(lanes))
	}
	l0 := lanes[0].(map[string]any)
	if l0["interpolation"] != "Bezier" || l0["merge_mode"] != "Additive" || int(l0["target"].(float64)) != 1 {
		t.Fatalf("unexpected lane 0: %v", l0)
	}
	kfs := l0["keyframes"].([]any)
	if len(kfs) != 3 || math.Abs(kfs[2].(map[string]any)["tension"].(float64)-0.5) > 1e-6 {
		t.Fatalf("unexpected lane 0 keyframes: %v", kfs)
	}
	l1 := lanes[1].(map[string]any)
	if l1["interpolation"] != "Linear" || l1["merge_mode"] != "Forced" || int(l1["target"].(float64)) != 0 {
		t.Fatalf("unexpected lane 1 defaults: %v", l1)
	}

	// Verify EXT_SECT tracking binding fields.
	rawBindings := exts["com.inochi2d.inochi-session.bindings"]
	var bindings []map[string]any
	if err := json.Unmarshal(rawBindings, &bindings); err != nil {
		t.Fatal(err)
	}
	if len(bindings) != 1 {
		t.Fatalf("expected 1 tracking binding, got %d", len(bindings))
	}
	b := bindings[0]
	if int(b["axis"].(float64)) != 1 || int(b["dampenLevel"].(float64)) != 3 || b["inverse"] != true {
		t.Fatalf("unexpected tracking binding: %v", b)
	}
	inR := b["inRange"].([]any)
	outR := b["outRange"].([]any)
	if math.Abs(inR[0].(float64)-0.1) > 1e-5 || math.Abs(inR[1].(float64)-0.9) > 1e-5 ||
		math.Abs(outR[0].(float64)-(-0.5)) > 1e-5 || math.Abs(outR[1].(float64)-0.5) > 1e-5 {
		t.Fatalf("unexpected tracking ranges: in=%v out=%v", inR, outR)
	}
}

func TestTier1ARKit52PresetsLimitsAndProfiles(t *testing.T) {
	presets := ARKit52TrackingPresets()
	if len(presets) != 52 {
		t.Fatalf("expected 52 ARKit presets, got %d", len(presets))
	}
	for name, tr := range presets {
		if tr.Source != name || tr.Kind != "blendshape" || len(tr.InputRange) != 2 || tr.InMin == nil || tr.InMax == nil || tr.OutMin == nil || tr.OutMax == nil {
			t.Fatalf("malformed ARKit preset %q: %+v", name, tr)
		}
	}
	for _, mustHave := range []string{"eyeBlinkLeft", "eyeBlinkRight", "jawOpen", "mouthSmileLeft", "mouthFunnel", "browInnerUp", "cheekPuff", "tongueOut"} {
		if _, ok := presets[mustHave]; !ok {
			t.Fatalf("missing required ARKit blendshape %q", mustHave)
		}
	}

	if MaxInochiRigBytes != 64<<20 {
		t.Fatalf("MaxInochiRigBytes = %d, want %d", MaxInochiRigBytes, 64<<20)
	}
	// Verify >1 MiB rig JSON is accepted by ReadInochiRig.
	padding := strings.Repeat(" ", 1500*1024)
	bigRig := `{"parameters":[{"name":"P","channels":[{"part_id":"a","property":"opacity","values":[1,1,0]}]}]}` + padding
	if _, err := ReadInochiRig(strings.NewReader(bigRig)); err != nil {
		t.Fatalf("expected >1 MiB rig to succeed under 64 MiB limit: %v", err)
	}

	if ProfileNijiliveExt != "nijilive-ext" {
		t.Fatalf("ProfileNijiliveExt = %q", ProfileNijiliveExt)
	}
	if !ValidInochiProfile("") || !ValidInochiProfile(InochiProfile) || !ValidInochiProfile(ProfileNijiliveExt) || ValidInochiProfile("unknown") {
		t.Fatal("ValidInochiProfile returned unexpected result")
	}
}

func TestTier1ExportPassesRigReviewAndRejectsInvalidConfigs(t *testing.T) {
	rev, bodyID, gemID := tier1TestRevision(t)
	const compID = "55555555-5555-4555-8555-555555555555"
	const mgID = "66666666-6666-4666-8666-666666666666"

	topo := &InochiTopology{
		XY:      []float64{0, 0, 1, 0, 0, 1, 1, 1},
		UV:      []float64{0, 0, 1, 0, 0, 1, 1, 1},
		Indices: []int{0, 2, 1, 1, 2, 3},
	}
	rig := InochiRig{
		Groups: []InochiGroup{
			{ID: compID, Name: "GlowGroup", Kind: "Composite", BlendMode: "Multiply", Pivot: []float32{30, 30}, Parts: []string{gemID}},
			{ID: mgID, Name: "TopoCage", Kind: "MeshGroup", Pivot: []float32{30, 30}, Parts: []string{bodyID}, Topology: topo},
		},
		Parameters: []InochiParameter{
			{
				ID:              "warp",
				Name:            "Warp",
				MergeMode:       "Multiplicative",
				InterpolateMode: "Cubic",
				Keys:            []float32{0, 0.5, 1},
				Deformations: []InochiDeformation{{
					PartID: mgID,
					Offsets: [][][]float32{
						{{0, 0}, {0, 0}, {0, 0}, {0, 0}},
						{{1, 0}, {1, 0}, {0, 0}, {0, 0}},
						{{2, 0}, {2, 0}, {0, 0}, {0, 0}},
					},
				}},
			},
		},
		Animations: []InochiAnimation{{
			Name: "Loop", Length: 30,
			Lanes: []InochiAnimationLane{{
				Param: "warp", Interpolation: "Cubic", MergeMode: "Passthrough",
				Frames: []InochiAnimationFrame{{Frame: 0, Value: 0}, {Frame: 30, Value: 1}},
			}},
		}},
	}
	var out bytes.Buffer
	if _, err := WriteInochi(t.Context(), &out, rev, rig); err != nil {
		t.Fatalf("WriteInochi failed: %v", err)
	}
	audit, err := rigreview.AuditReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatalf("rigreview.AuditReader failed on Tier-1 INP: %v", err)
	}
	if audit.Parts != 2 || audit.Checked != 1 || audit.Skipped != 0 || audit.Risks != 0 {
		t.Fatalf("unexpected audit on Tier-1 INP: %+v", audit)
	}

	// Negative validation cases.
	badCases := []struct {
		name string
		rig  InochiRig
	}{
		{
			name: "bad merge_mode",
			rig: InochiRig{Parameters: []InochiParameter{{
				Name: "P", MergeMode: "Bogus", Keys: []float32{0, 1},
				Channels: []InochiChannel{{PartID: bodyID, Property: "opacity", Values: []float32{1, 0}}},
			}}},
		},
		{
			name: "bad interpolate_mode",
			rig: InochiRig{Parameters: []InochiParameter{{
				Name: "P", InterpolateMode: "Bogus", Keys: []float32{0, 1},
				Channels: []InochiChannel{{PartID: bodyID, Property: "opacity", Values: []float32{1, 0}}},
			}}},
		},
		{
			name: "bad blend_mode on part_style",
			rig: InochiRig{
				PartStyles: []InochiPartStyle{{PartID: bodyID, BlendMode: "Bogus"}},
				Parameters: []InochiParameter{{
					Name: "P", Keys: []float32{0, 1},
					Channels: []InochiChannel{{PartID: bodyID, Property: "opacity", Values: []float32{1, 0}}},
				}},
			},
		},
		{
			name: "bad physics model",
			rig: InochiRig{
				Parameters: []InochiParameter{{
					ID: "p", Name: "P", Keys: []float32{0, 1},
					Channels: []InochiChannel{{PartID: bodyID, Property: "opacity", Values: []float32{1, 0}}},
				}},
				Pendulums: []InochiPendulum{{
					ID: "s", Name: "S", Parent: "root", Parameter: "p", Anchor: []float32{10, 10}, Length: 20, Damping: 0.5, Gain: 1, Model: "Fluid",
				}},
			},
		},
		{
			name: "bad animation axis on 1D param",
			rig: InochiRig{
				Parameters: []InochiParameter{{
					ID: "p", Name: "P", Keys: []float32{0, 1},
					Channels: []InochiChannel{{PartID: bodyID, Property: "opacity", Values: []float32{1, 0}}},
				}},
				Animations: []InochiAnimation{{
					Name: "A", Length: 10,
					Lanes: []InochiAnimationLane{{Param: "p", Axis: 1, Frames: []InochiAnimationFrame{{Frame: 0, Value: 0}}}},
				}},
			},
		},
	}
	for _, tc := range badCases {
		if _, err := WriteInochi(t.Context(), &bytes.Buffer{}, rev, tc.rig); err == nil {
			t.Fatalf("%s: expected validation error, got nil", tc.name)
		}
	}
}
