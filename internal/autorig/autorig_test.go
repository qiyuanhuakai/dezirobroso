package autorig

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"testing"

	"dezirobroso/internal/psdimport"
)

func paintEllipseOnLayer(w, h, cx, cy, rx, ry int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx := float64(x-cx) / float64(rx)
			dy := float64(y-cy) / float64(ry)
			if dx*dx+dy*dy <= 1.0 {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	return img
}

// buildSyntheticCharacterSpecs creates a realistic multi-layer character (256x320)
// with torso, back hair, neck, face, blush, nose, mouth, L/R eyes, L/R irises,
// L/R lashes, L/R brows, front hair, L/R side hair, arms, and accessory.
func buildSyntheticCharacterSpecs() (int, int, []psdimport.WriteLayerSpec) {
	const cw, ch = 256, 320
	specs := []psdimport.WriteLayerSpec{
		// Bottom-to-top draw order
		{Name: "hair_back", LayerID: 1, Left: 48, Top: 24, Image: paintEllipseOnLayer(160, 200, 80, 100, 76, 94, color.NRGBA{65, 50, 95, 255})},
		{Name: "arm_L", LayerID: 2, Left: 40, Top: 196, Image: paintEllipseOnLayer(36, 96, 18, 48, 15, 44, color.NRGBA{240, 210, 190, 255})},
		{Name: "arm_R", LayerID: 3, Left: 180, Top: 196, Image: paintEllipseOnLayer(36, 96, 18, 48, 15, 44, color.NRGBA{240, 210, 190, 255})},
		{Name: "torso", LayerID: 4, Left: 72, Top: 186, Image: paintEllipseOnLayer(112, 118, 56, 59, 52, 54, color.NRGBA{90, 130, 195, 255})},
		{Name: "neck", LayerID: 5, Left: 112, Top: 162, Image: paintEllipseOnLayer(32, 34, 16, 17, 13, 15, color.NRGBA{245, 215, 195, 255})},
		{Name: "face", LayerID: 6, Left: 68, Top: 52, Image: paintEllipseOnLayer(120, 126, 60, 63, 56, 60, color.NRGBA{255, 228, 206, 255})},
		{Name: "blush", LayerID: 7, Left: 84, Top: 122, Image: paintEllipseOnLayer(88, 18, 44, 9, 40, 7, color.NRGBA{255, 145, 155, 140})},
		{Name: "eye_L", LayerID: 8, Left: 84, Top: 96, Image: paintEllipseOnLayer(32, 24, 16, 12, 14, 10, color.NRGBA{250, 250, 255, 255})},
		{Name: "iris_L", LayerID: 9, Left: 92, Top: 100, Image: paintEllipseOnLayer(16, 16, 8, 8, 7, 7, color.NRGBA{60, 110, 220, 255})},
		{Name: "lash_L", LayerID: 10, Left: 82, Top: 92, Image: paintEllipseOnLayer(36, 10, 18, 5, 16, 4, color.NRGBA{30, 25, 40, 255})},
		{Name: "eye_R", LayerID: 11, Left: 140, Top: 96, Image: paintEllipseOnLayer(32, 24, 16, 12, 14, 10, color.NRGBA{250, 250, 255, 255})},
		{Name: "iris_R", LayerID: 12, Left: 148, Top: 100, Image: paintEllipseOnLayer(16, 16, 8, 8, 7, 7, color.NRGBA{60, 110, 220, 255})},
		{Name: "lash_R", LayerID: 13, Left: 138, Top: 92, Image: paintEllipseOnLayer(36, 10, 18, 5, 16, 4, color.NRGBA{30, 25, 40, 255})},
		{Name: "brow_L", LayerID: 14, Left: 84, Top: 80, Image: paintEllipseOnLayer(32, 8, 16, 4, 14, 3, color.NRGBA{55, 40, 70, 255})},
		{Name: "brow_R", LayerID: 15, Left: 140, Top: 80, Image: paintEllipseOnLayer(32, 8, 16, 4, 14, 3, color.NRGBA{55, 40, 70, 255})},
		{Name: "nose", LayerID: 16, Left: 123, Top: 118, Image: paintEllipseOnLayer(10, 14, 5, 7, 4, 6, color.NRGBA{220, 175, 155, 255})},
		{Name: "mouth", LayerID: 17, Left: 110, Top: 142, Image: paintEllipseOnLayer(36, 16, 18, 8, 16, 6, color.NRGBA{215, 95, 110, 255})},
		{Name: "hair_side_L", LayerID: 18, Left: 50, Top: 56, Image: paintEllipseOnLayer(28, 130, 14, 65, 12, 60, color.NRGBA{80, 62, 120, 255})},
		{Name: "hair_side_R", LayerID: 19, Left: 178, Top: 56, Image: paintEllipseOnLayer(28, 130, 14, 65, 12, 60, color.NRGBA{80, 62, 120, 255})},
		{Name: "hair_front", LayerID: 20, Left: 62, Top: 34, Image: paintEllipseOnLayer(132, 66, 66, 33, 62, 30, color.NRGBA{90, 70, 135, 255})},
		{Name: "accessory_ribbon", LayerID: 21, Left: 156, Top: 28, Image: paintEllipseOnLayer(34, 24, 17, 12, 15, 10, color.NRGBA{235, 70, 115, 255})},
	}
	return cw, ch, specs
}

func TestClassifyLayer_MultiLanguageAndOverrides(t *testing.T) {
	cases := []struct {
		name      string
		groupPath []string
		want      Role
	}{
		// iki English
		{"face", nil, RoleFace},
		{"eye_L", nil, RoleEyeL},
		{"eye_R", nil, RoleEyeR},
		{"iris_L", nil, RoleIrisL},
		{"iris_R", nil, RoleIrisR},
		{"lash_L", nil, RoleLashL},
		{"lash_R", nil, RoleLashR},
		{"brow_L", nil, RoleBrowL},
		{"brow_R", nil, RoleBrowR},
		{"mouth", nil, RoleMouth},
		{"nose", nil, RoleNose},
		{"blush", nil, RoleBlush},
		{"hair_front", nil, RoleHairFront},
		{"hair_side_L", nil, RoleHairSideL},
		{"hair_side_R", nil, RoleHairSideR},
		{"hair_back", nil, RoleHairBack},
		{"neck", nil, RoleNeck},
		{"torso", nil, RoleTorso},
		{"arm_L", nil, RoleArmL},
		{"arm_R", nil, RoleArmR},
		{"accessory", nil, RoleAccessory},

		// Live2D naming
		{"PartEyeL", nil, RoleEyeL},
		{"PartEyeR", nil, RoleEyeR},
		{"ArtMeshMouth", nil, RoleMouth},
		{"ArtMeshEyeBallR", nil, RoleIrisR},
		{"PartBrowL", nil, RoleBrowL},
		{"PartHairFront", nil, RoleHairFront},
		{"D_HAIR_BACK", nil, RoleHairBack},
		{"PartBody", nil, RoleTorso},

		// Chinese naming
		{"脸", nil, RoleFace},
		{"左眼", nil, RoleEyeL},
		{"右眼", nil, RoleEyeR},
		{"左瞳孔", nil, RoleIrisL},
		{"右瞳孔", nil, RoleIrisR},
		{"左眉毛", nil, RoleBrowL},
		{"右眉毛", nil, RoleBrowR},
		{"嘴", nil, RoleMouth},
		{"鼻子", nil, RoleNose},
		{"腮红", nil, RoleBlush},
		{"前发", nil, RoleHairFront},
		{"刘海", nil, RoleHairFront},
		{"左侧发", nil, RoleHairSideL},
		{"右侧发", nil, RoleHairSideR},
		{"后发", nil, RoleHairBack},
		{"脖子", nil, RoleNeck},
		{"身体", nil, RoleTorso},
		{"左臂", nil, RoleArmL},
		{"蝴蝶结", nil, RoleAccessory},

		// Japanese naming
		{"顔", nil, RoleFace},
		{"左目", nil, RoleEyeL},
		{"右目", nil, RoleEyeR},
		{"右瞳", nil, RoleIrisR},
		{"左眉", nil, RoleBrowL},
		{"口", nil, RoleMouth},
		{"鼻", nil, RoleNose},
		{"チーク", nil, RoleBlush},
		{"前髪", nil, RoleHairFront},
		{"左横髪", nil, RoleHairSideL},
		{"後ろ髪", nil, RoleHairBack},
		{"首", nil, RoleNeck},
		{"体", nil, RoleTorso},
		{"右腕", nil, RoleArmR},
		{"アクセ", nil, RoleAccessory},

		// Group path context
		{"Layer 1", []string{"Head", "Mouth"}, RoleMouth},
		{"sparkle_bg", nil, RoleUnknown},
	}

	for _, tc := range cases {
		got := ClassifyLayer(tc.name, tc.groupPath, nil)
		if got != tc.want {
			t.Errorf("ClassifyLayer(%q, %v) = %q, want %q", tc.name, tc.groupPath, got, tc.want)
		}
	}

	// Explicit RoleOverrides must win over automatic matching.
	overrides := map[string]Role{"custom_layer_42": RoleHairFront, "face": RoleAccessory}
	if got := ClassifyLayer("custom_layer_42", nil, overrides); got != RoleHairFront {
		t.Fatalf("override failed: got %q, want hair_front", got)
	}
	if got := ClassifyLayer("face", nil, overrides); got != RoleAccessory {
		t.Fatalf("override priority failed: got %q, want accessory", got)
	}
}

func TestEndToEnd_PSDToMeasureToMeshToRigPlan(t *testing.T) {
	for _, rle := range []bool{false, true} {
		mode := "raw"
		if rle {
			mode = "rle"
		}
		t.Run(mode, func(t *testing.T) {
			cw, ch, specs := buildSyntheticCharacterSpecs()
			var buf bytes.Buffer
			err := psdimport.WriteMinimalPSD(&buf, psdimport.WriteOptions{
				CanvasWidth:  cw,
				CanvasHeight: ch,
				ColorMode:    psdimport.ColorModeRGB,
				CompressRLE:  rle,
				MergedAlpha:  true,
			}, specs)
			if err != nil {
				t.Fatalf("WriteMinimalPSD: %v", err)
			}

			doc, err := psdimport.ReadPSD(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("ReadPSD: %v", err)
			}
			paintLayers := doc.PaintLayers()
			if len(paintLayers) != len(specs) {
				t.Fatalf("ReadPSD got %d paint layers, want %d", len(paintLayers), len(specs))
			}

			inputs := make([]LayerInput, len(paintLayers))
			for i, l := range paintLayers {
				inputs[i] = LayerInput{
					Name:      l.Name,
					GroupPath: l.GroupPath,
					Image:     l.Image,
					OffsetX:   l.Left,
					OffsetY:   l.Top,
					Hidden:    !l.Visible,
					Opacity:   float64(l.Opacity) / 255.0,
					BlendMode: l.BlendMode,
					ZOrder:    i,
				}
			}

			report, err := MeasureLayers(inputs, MeasureOptions{
				CanvasWidth:  doc.CanvasWidth,
				CanvasHeight: doc.CanvasHeight,
			})
			if err != nil {
				t.Fatalf("MeasureLayers: %v", err)
			}
			if len(report.Warnings) != 0 {
				t.Fatalf("expected 0 health warnings on clean synthetic character, got: %+v", report.Warnings)
			}

			rigOpts := RigOptions{
				EnableARKit52:  true,
				EnableVBridger: true,
				EnableSkeleton: true,
			}
			plan, err := BuildRigPlan(report, rigOpts)
			if err != nil {
				t.Fatalf("BuildRigPlan: %v", err)
			}

			// 1. Validate every part mesh (zero inverted/degenerate triangles, valid bounds).
			if len(plan.Parts) != len(specs) {
				t.Fatalf("got %d rigged parts, want %d", len(plan.Parts), len(specs))
			}
			partMap := make(map[string]PartPlan, len(plan.Parts))
			for _, part := range plan.Parts {
				if err := ValidateMesh(part.Mesh); err != nil {
					t.Fatalf("part %q invalid mesh: %v", part.Name, err)
				}
				partMap[part.ID] = part
			}

			// 2. Validate stencil masks: iris_L -> eye_L, iris_R -> eye_R.
			if len(plan.Masks) != 2 {
				t.Fatalf("expected 2 stencil masks (iris_L, iris_R), got %d: %+v", len(plan.Masks), plan.Masks)
			}
			if m := plan.Masks["iris_L"]; len(m) != 1 || m[0].Part != "eye_L" || m[0].Mode != "Mask" {
				t.Fatalf("iris_L mask = %+v, want eye_L Mask", m)
			}
			if m := plan.Masks["iris_R"]; len(m) != 1 || m[0].Part != "eye_R" || m[0].Mode != "Mask" {
				t.Fatalf("iris_R mask = %+v, want eye_R Mask", m)
			}

			// 3. Validate hierarchical groups (no empty groups, valid parent links).
			groupIDs := map[string]bool{"root": true}
			for _, g := range plan.Groups {
				groupIDs[g.ID] = true
			}
			for _, g := range plan.Groups {
				if !groupIDs[g.Parent] {
					t.Fatalf("group %q has unknown parent %q", g.Name, g.Parent)
				}
				if len(g.Pivot) != 2 || g.Pivot[0] < 0 || g.Pivot[0] > float32(cw) || g.Pivot[1] < 0 || g.Pivot[1] > float32(ch) {
					t.Fatalf("group %q pivot out of canvas: %v", g.Name, g.Pivot)
				}
			}

			// 4. Validate standard + ARKit52 + physics parameters & deformation vertex counts.
			paramNames := make(map[string]ParameterPlan, len(plan.Parameters))
			for _, p := range plan.Parameters {
				paramNames[p.Name] = p
				if len(p.Channels) == 0 && len(p.Deformations) == 0 {
					t.Fatalf("parameter %q has no channels or deformations", p.Name)
				}
				for _, ch := range p.Channels {
					if len(ch.Values) != len(p.Keys) {
						t.Fatalf("parameter %q channel %s.%s has %d values, want %d", p.Name, ch.PartID, ch.Property, len(ch.Values), len(p.Keys))
					}
				}
				for _, d := range p.Deformations {
					part, ok := partMap[d.PartID]
					if !ok {
						t.Fatalf("parameter %q deforms unknown part %q", p.Name, d.PartID)
					}
					if len(d.Offsets) != len(p.Keys) {
						t.Fatalf("parameter %q deform %s has %d frames, want %d", p.Name, d.PartID, len(d.Offsets), len(p.Keys))
					}
					for fi, frame := range d.Offsets {
						if len(frame) != part.Mesh.VertexCount {
							t.Fatalf("parameter %q deform %s frame %d has %d verts, want %d", p.Name, d.PartID, fi, len(frame), part.Mesh.VertexCount)
						}
					}
				}
			}

			requiredParams := []string{
				"Head::Yaw", "Head::Pitch", "Head::Roll",
				"Eye::BlinkL", "Eye::BlinkR", "Eye::GazeX", "Eye::GazeY",
				"Mouth::Open", "Mouth::Form",
				"Brow::YL", "Brow::YR",
				"Body::Breath",
				// ARKit-52 micro-expressions
				"ARKit::CheekPuff", "ARKit::MouthFunnel", "ARKit::MouthPucker",
				"ARKit::EyeSquintL", "ARKit::EyeSquintR", "ARKit::MouthSmileL", "ARKit::MouthSmileR",
			}
			for _, req := range requiredParams {
				if _, ok := paramNames[req]; !ok {
					t.Errorf("missing expected parameter %q", req)
				}
			}

			// 5. Validate physics pendulums (hair_front, hair_side_L, hair_side_R, hair_back, accessory = 5).
			if len(plan.Pendulums) != 5 {
				t.Fatalf("got %d pendulums, want 5", len(plan.Pendulums))
			}

			// 6. Validate Inochi Session tracking bindings & JSON output.
			if len(plan.SessionBindings) < 15 {
				t.Fatalf("expected >= 15 session bindings (standard + ARKit52), got %d", len(plan.SessionBindings))
			}
			if _, err := plan.SessionBindingsJSON(); err != nil {
				t.Fatalf("SessionBindingsJSON: %v", err)
			}

			// 7. Validate 2D skeleton plan (root, torso, neck, head, arm_L, arm_R).
			if len(plan.Skeleton) != 6 {
				t.Fatalf("expected 6 skeleton bones, got %d: %+v", len(plan.Skeleton), plan.Skeleton)
			}

			// 8. Validate determinism: running BuildRigPlan again yields byte-identical pilot JSON.
			jsonA, err := plan.ToInochiRigJSON()
			if err != nil {
				t.Fatalf("ToInochiRigJSON A: %v", err)
			}
			planB, err := BuildRigPlan(report, rigOpts)
			if err != nil {
				t.Fatalf("BuildRigPlan B: %v", err)
			}
			jsonB, err := planB.ToInochiRigJSON()
			if err != nil {
				t.Fatalf("ToInochiRigJSON B: %v", err)
			}
			if !bytes.Equal(jsonA, jsonB) {
				t.Fatalf("BuildRigPlan output is non-deterministic")
			}

			// Ensure valid JSON structure with expected top-level pilot.InochiRig keys.
			var parsed map[string]any
			if err := json.Unmarshal(jsonA, &parsed); err != nil {
				t.Fatalf("invalid ToInochiRigJSON: %v", err)
			}
			for _, key := range []string{"masks", "pendulums", "parameters", "pivots_xy_px", "groups", "meshes"} {
				if _, ok := parsed[key]; !ok {
					t.Errorf("ToInochiRigJSON missing key %q", key)
				}
			}
		})
	}
}

func TestMeasureLayers_HealthWarnings(t *testing.T) {
	// Deliberately craft a problematic character to trigger every warning:
	// - Missing mouth -> missing_required_role
	// - Empty layer -> empty_layer
	// - Tiny 2x2 layer -> tiny_layer
	// - Face touching top edge (y=0) -> cropped_at_canvas_edge
	// - iris_L extending outside eye_L -> iris_outside_eye
	// - eye_R much larger & lower than eye_L -> eye_asymmetry
	layers := []LayerInput{
		{Name: "face", OffsetX: 50, OffsetY: 0, Image: paintEllipseOnLayer(100, 100, 50, 50, 50, 50, color.NRGBA{255, 220, 200, 255})},
		{Name: "eye_L", OffsetX: 70, OffsetY: 35, Image: paintEllipseOnLayer(20, 16, 10, 8, 8, 6, color.NRGBA{255, 255, 255, 255})},
		{Name: "iris_L", OffsetX: 60, OffsetY: 32, Image: paintEllipseOnLayer(24, 24, 12, 12, 10, 10, color.NRGBA{40, 80, 200, 255})},
		{Name: "eye_R", OffsetX: 110, OffsetY: 55, Image: paintEllipseOnLayer(36, 28, 18, 14, 16, 12, color.NRGBA{255, 255, 255, 255})},
		{Name: "empty_acc", OffsetX: 10, OffsetY: 10, Image: image.NewNRGBA(image.Rect(0, 0, 16, 16))},
		{Name: "tiny_dot", OffsetX: 90, OffsetY: 80, Image: paintEllipseOnLayer(4, 4, 2, 2, 1, 1, color.NRGBA{200, 100, 100, 255})},
	}

	report, err := MeasureLayers(layers, MeasureOptions{CanvasWidth: 200, CanvasHeight: 200})
	if err != nil {
		t.Fatalf("MeasureLayers: %v", err)
	}

	codes := map[string]bool{}
	for _, w := range report.Warnings {
		codes[w.Code] = true
	}

	expected := []string{
		"missing_required_role",
		"empty_layer",
		"tiny_layer",
		"cropped_at_canvas_edge",
		"iris_outside_eye",
		"eye_asymmetry",
	}
	for _, code := range expected {
		if !codes[code] {
			t.Errorf("expected health warning %q, got warnings: %+v", code, report.Warnings)
		}
	}
}

func TestMeasureLayers_SpatialLRDisambiguation(t *testing.T) {
	// Two layers named just "瞳孔" and two named "Eye" without L/R suffixes.
	layers := []LayerInput{
		{Name: "脸", OffsetX: 50, OffsetY: 40, Image: paintEllipseOnLayer(100, 100, 50, 50, 45, 45, color.NRGBA{255, 220, 200, 255})},
		{Name: "Eye", OffsetX: 65, OffsetY: 75, Image: paintEllipseOnLayer(24, 18, 12, 9, 10, 7, color.NRGBA{255, 255, 255, 255})},
		{Name: "Eye", OffsetX: 112, OffsetY: 75, Image: paintEllipseOnLayer(24, 18, 12, 9, 10, 7, color.NRGBA{255, 255, 255, 255})},
		{Name: "瞳孔", OffsetX: 70, OffsetY: 78, Image: paintEllipseOnLayer(12, 12, 6, 6, 5, 5, color.NRGBA{50, 90, 210, 255})},
		{Name: "瞳孔", OffsetX: 117, OffsetY: 78, Image: paintEllipseOnLayer(12, 12, 6, 6, 5, 5, color.NRGBA{50, 90, 210, 255})},
		{Name: "嘴", OffsetX: 85, OffsetY: 115, Image: paintEllipseOnLayer(30, 12, 15, 6, 13, 5, color.NRGBA{220, 90, 100, 255})},
	}

	report, err := MeasureLayers(layers, MeasureOptions{CanvasWidth: 200, CanvasHeight: 200})
	if err != nil {
		t.Fatalf("MeasureLayers: %v", err)
	}
	if report.FirstByRole(RoleEyeL) == nil || report.FirstByRole(RoleEyeR) == nil {
		t.Fatalf("expected both eye_L and eye_R after spatial disambiguation, got %+v", report.ByRole)
	}
	if report.FirstByRole(RoleIrisL) == nil || report.FirstByRole(RoleIrisR) == nil {
		t.Fatalf("expected both iris_L and iris_R after spatial disambiguation, got %+v", report.ByRole)
	}
}

func isLowerUUID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, ch := range id {
		switch i {
		case 8, 13, 18, 23:
			if ch != '-' {
				return false
			}
		default:
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
				return false
			}
		}
	}
	return true
}

func TestBuildRigPlan_MinimalCharacterAndOptions(t *testing.T) {
	// Only required 4 roles (no torso, hair, irises, brows, arms)
	layers := []LayerInput{
		{Name: "face", OffsetX: 50, OffsetY: 40, Image: paintEllipseOnLayer(100, 110, 50, 55, 45, 50, color.NRGBA{255, 225, 205, 255})},
		{Name: "eye_L", OffsetX: 66, OffsetY: 74, Image: paintEllipseOnLayer(24, 18, 12, 9, 10, 7, color.NRGBA{255, 255, 255, 255})},
		{Name: "eye_R", OffsetX: 110, OffsetY: 74, Image: paintEllipseOnLayer(24, 18, 12, 9, 10, 7, color.NRGBA{255, 255, 255, 255})},
		{Name: "mouth", OffsetX: 84, OffsetY: 118, Image: paintEllipseOnLayer(32, 14, 16, 7, 14, 5, color.NRGBA{220, 90, 100, 255})},
	}

	report, err := MeasureLayers(layers, MeasureOptions{CanvasWidth: 200, CanvasHeight: 200})
	if err != nil {
		t.Fatalf("MeasureLayers: %v", err)
	}
	plan, err := BuildRigPlan(report, RigOptions{
		MeshMode:       MeshModeGrid,
		DisablePhysics: true,
	})
	if err != nil {
		t.Fatalf("BuildRigPlan minimal: %v", err)
	}
	if len(plan.Pendulums) != 0 {
		t.Fatalf("expected 0 pendulums with DisablePhysics=true, got %d", len(plan.Pendulums))
	}
	// Verify every group has either parts or children (pilot.InochiRig invariant) and valid UUIDs.
	childCount := map[string]int{}
	for _, g := range plan.Groups {
		if !isLowerUUID(g.ID) {
			t.Fatalf("group %q has non-UUID ID %q", g.Name, g.ID)
		}
		childCount[g.Parent]++
	}
	for _, g := range plan.Groups {
		if len(g.Parts) == 0 && childCount[g.ID] == 0 {
			t.Fatalf("empty group %q violates pilot.InochiRig invariant", g.Name)
		}
	}
	for _, p := range plan.Parameters {
		if !isLowerUUID(p.ID) {
			t.Fatalf("parameter %q has non-UUID ID %q", p.Name, p.ID)
		}
	}
	for _, part := range plan.Parts {
		if err := ValidateMesh(part.Mesh); err != nil {
			t.Fatalf("grid mesh for %q invalid: %v", part.Name, err)
		}
	}
}
