package mcpserver

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/rigdoctor"
	"dezirobroso/internal/workspace"
)

func makeV0431MCPProject(t *testing.T, dir string, side bool) string {
	t.Helper()
	proj := pilot.New()
	facePath := "M 84 62 L 172 62 L 172 150 L 84 150 Z"
	nosePath := "M 124 102 L 132 102 L 132 114 L 124 114 Z"
	if side {
		facePath = "M 92 62 L 160 62 L 160 150 L 92 150 Z"
		nosePath = "M 156 102 L 172 110 L 156 118 Z"
	}
	layers := []pilot.Layer{
		{ID: "l-torso", Name: "torso", Marks: []pilot.Mark{{ID: "m-torso", Stage: pilot.Base, Path: "M 64 170 L 192 170 L 192 250 L 64 250 Z", Color: "#5a6b8c"}}},
		{ID: "l-face", Name: "face", Marks: []pilot.Mark{{ID: "m-face", Stage: pilot.Base, Path: facePath, Color: "#f7dcd0"}}},
		{ID: "l-nose", Name: "nose", Marks: []pilot.Mark{{ID: "m-nose", Stage: pilot.Base, Path: nosePath, Color: "#e8bfa8"}}},
	}
	parts := []pilot.MotionPart{
		{ID: "11111111-1111-4111-8111-111111111301", Name: "torso", Marks: []string{"m-torso"}, ExportEnabled: true},
		{ID: "11111111-1111-4111-8111-111111111302", Name: "face", Marks: []string{"m-face"}, ExportEnabled: true},
		{ID: "11111111-1111-4111-8111-111111111303", Name: "nose", Marks: []string{"m-nose"}, ExportEnabled: true},
	}
	if !side {
		layers = append(layers,
			pilot.Layer{ID: "l-eye-l", Name: "eye_L", Marks: []pilot.Mark{{ID: "m-eye-l", Stage: pilot.Base, Path: "M 98 92 L 116 92 L 116 108 L 98 108 Z", Color: "#304060"}}},
			pilot.Layer{ID: "l-eye-r", Name: "eye_R", Marks: []pilot.Mark{{ID: "m-eye-r", Stage: pilot.Base, Path: "M 140 92 L 158 92 L 158 108 L 140 108 Z", Color: "#304060"}}},
			pilot.Layer{ID: "l-hair", Name: "hair_side_L", Marks: []pilot.Mark{{ID: "m-hair", Stage: pilot.Base, Path: "M 66 74 L 84 74 L 84 166 L 66 166 Z", Color: "#3a2e54"}}},
		)
		parts = append(parts,
			pilot.MotionPart{ID: "11111111-1111-4111-8111-111111111304", Name: "eye_L", Marks: []string{"m-eye-l"}, ExportEnabled: true},
			pilot.MotionPart{ID: "11111111-1111-4111-8111-111111111305", Name: "eye_R", Marks: []string{"m-eye-r"}, ExportEnabled: true},
			pilot.MotionPart{ID: "11111111-1111-4111-8111-111111111306", Name: "hair_side_L", Marks: []string{"m-hair"}, ExportEnabled: true},
		)
	}
	rev, err := proj.Revisions[0].RebuildDrawing(nil, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Anchors = nil
	rev.MotionParts = parts

	const cols, rows = 5, 5
	var xy, uv []float64
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			u := float64(c) / float64(cols-1)
			v := float64(r) / float64(rows-1)
			xy = append(xy, u, v)
			uv = append(uv, u, v)
		}
	}
	var indices []int
	for r := 0; r < rows-1; r++ {
		for c := 0; c < cols-1; c++ {
			i0 := r*cols + c
			i1 := i0 + 1
			i2 := i0 + cols
			i3 := i2 + 1
			indices = append(indices, i0, i2, i1, i1, i2, i3)
		}
	}
	nVerts := cols * rows
	neutral := make([][]float32, nVerts)
	folded := make([][]float32, nVerts)
	for i := 0; i < nVerts; i++ {
		neutral[i] = []float32{0, 0}
		folded[i] = []float32{0, 0}
	}
	folded[12] = []float32{36, 36}

	rig := &pilot.InochiRig{
		Groups: []pilot.InochiGroup{
			{ID: "22222222-2222-4222-8222-222222222311", Name: "Head", Pivot: []float32{128, 110}, Parts: []string{"11111111-1111-4111-8111-111111111302", "11111111-1111-4111-8111-111111111303"}},
		},
		Meshes: map[string]pilot.InochiGrid{
			"11111111-1111-4111-8111-111111111302": {
				Topology: &pilot.InochiTopology{
					XY:      xy,
					UV:      uv,
					Indices: indices,
				},
			},
		},
		Parameters: []pilot.InochiParameter{
			{
				ID:   "p-face-warp",
				Name: "Face::Warp",
				Keys: []float32{0, 1},
				Deformations: []pilot.InochiDeformation{
					{
						PartID:  "11111111-1111-4111-8111-111111111302",
						Offsets: [][][]float32{neutral, folded},
					},
				},
			},
			{
				ID:   "p-eye-blink",
				Name: "Eye::BlinkL",
				Keys: []float32{0, 1},
				Channels: []pilot.InochiChannel{
					{PartID: "11111111-1111-4111-8111-111111111302", Property: "opacity", Values: []float32{1, 1}},
				},
			},
		},
	}
	if !side {
		rig.Parameters = append(rig.Parameters, pilot.InochiParameter{
			ID:   "p-hair-sway",
			Name: "Hair::SideL",
			Keys: []float32{-1, 0, 1},
			Channels: []pilot.InochiChannel{
				{PartID: "11111111-1111-4111-8111-111111111306", Property: "rotate_z", Values: []float32{-0.9, 0, 0.9}},
			},
		})
		rig.Pendulums = []pilot.InochiPendulum{
			{
				ID:          "pend-hair",
				Name:        "HairSideL",
				Parameter:   "p-hair-sway",
				Parent:      "22222222-2222-4222-8222-222222222311",
				Anchor:      []float32{75, 76},
				Gravity:     1.0,
				Length:      110,
				Frequency:   1.4,
				Damping:     0.45,
				Gain:        1.2,
				OutputScale: &[2]float64{1.2, 1.2},
			},
		}
	}
	bound, err := rev.BindInochiRig(context.Background(), *rig)
	if err != nil {
		t.Fatalf("BindInochiRig: %v", err)
	}
	rev.Rig = bound
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("workspace Init: %v", err)
	}
	return dir
}

func findDZI6BinaryForMCPTest(t *testing.T) string {
	t.Helper()
	if env := os.Getenv("DEZIROBROSO_INOCHI_RUNTIME"); env != "" {
		return env
	}
	cand := filepath.Join("..", "..", "out", "v0431-dzi6-check", "dezirobroso-inochi.exe")
	if abs, err := filepath.Abs(cand); err == nil {
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			return abs
		}
	}
	return ""
}

func TestV0431_MCP_AllSixToolsAndCapabilities(t *testing.T) {
	root, _, srv := makeTestServer(t)

	if ServerVersion != "0.4.65" {
		t.Fatalf("ServerVersion = %q, want 0.4.65", ServerVersion)
	}
	if got := len(srv.Tools()); got != 40 {
		t.Fatalf("registered tool count = %d, want 40", got)
	}

	caps, err := srv.CallTool("workbench_capabilities", nil)
	if err != nil {
		t.Fatalf("workbench_capabilities: %v", err)
	}
	engine := caps["engine"].(map[string]any)
	for _, key := range []string{"turnaround_compile", "side_guide", "correspondent_mesh", "dzi6_postfx", "adaptive_remesh", "rig_doctor"} {
		if caps[key] != true {
			t.Errorf("caps[%q] = %v, want true", key, caps[key])
		}
		if engine[key] != true {
			t.Errorf("caps.engine[%q] = %v, want true", key, engine[key])
		}
	}

	frontDir := makeV0431MCPProject(t, filepath.Join(root, "front"), false)
	sideDir := makeV0431MCPProject(t, filepath.Join(root, "side"), true)

	// 1. workbench_generate_side_guide
	sgRes, err := srv.CallTool("workbench_generate_side_guide", map[string]any{
		"project": frontDir,
		"facing":  "right",
	})
	if err != nil {
		t.Fatalf("workbench_generate_side_guide: %v", err)
	}
	if sgRes["status"] != "ok" {
		t.Fatalf("unexpected side_guide status: %+v", sgRes)
	}
	if _, err := os.Stat(asStr(sgRes["png_path"])); err != nil {
		t.Fatalf("missing side guide png: %v", err)
	}

	// 2. workbench_build_correspondent_mesh
	cmRes, err := srv.CallTool("workbench_build_correspondent_mesh", map[string]any{
		"src_project": frontDir,
		"dst_project": sideDir,
		"src_part":    "face",
		"dst_part":    "face",
		"morph_t":     0.5,
		"width":       128,
		"height":      128,
	})
	if err != nil {
		t.Fatalf("workbench_build_correspondent_mesh: %v", err)
	}
	if cmRes["status"] != "ok" || cmRes["dst_folds"] != 0 {
		t.Fatalf("unexpected corrmesh result: %+v", cmRes)
	}
	if _, err := os.Stat(asStr(cmRes["preview_path"])); err != nil {
		t.Fatalf("missing corrmesh preview: %v", err)
	}

	// 3. workbench_compile_turnaround (with write_inp=true)
	tcRes, err := srv.CallTool("workbench_compile_turnaround", map[string]any{
		"front_project":         frontDir,
		"side_project":          sideDir,
		"handoff_yaw_deg":       45,
		"stagger_spread_deg":    6,
		"mirror_right_for_left": true,
		"write_inp":             true,
		"commit":                false,
	})
	if err != nil {
		t.Fatalf("workbench_compile_turnaround: %v", err)
	}
	inpPath := asStr(tcRes["inp_path"])
	inpBytes, err := os.ReadFile(inpPath)
	if err != nil {
		t.Fatalf("read turnaround inp: %v", err)
	}
	vrep, err := inoverify.VerifyINPBytes(inpBytes)
	if err != nil {
		t.Fatalf("VerifyINPBytes: %v", err)
	}
	if vrep["runtime_profile"] != "stock-inochi-0.8" {
		t.Fatalf("expected stock-inochi-0.8, got %q", vrep["runtime_profile"])
	}

	// 4. workbench_adaptive_remesh
	arRes, err := srv.CallTool("workbench_adaptive_remesh", map[string]any{
		"project":      frontDir,
		"target_ratio": 0.6,
		"repair_folds": true,
		"commit":       false,
	})
	if err != nil {
		t.Fatalf("workbench_adaptive_remesh: %v", err)
	}
	if arRes["status"] != "ok" {
		t.Fatalf("unexpected adaptive_remesh response: %+v", arRes)
	}

	// 5. workbench_rig_doctor (detect & repair)
	rdRes, err := srv.CallTool("workbench_rig_doctor", map[string]any{
		"project":          frontDir,
		"fix":              true,
		"heal_arap":        true,
		"clamp_collisions": true,
		"fix_ghosting":     true,
		"commit":           true,
	})
	if err != nil {
		t.Fatalf("workbench_rig_doctor: %v", err)
	}
	docRep := rdRes["report"].(*rigdoctor.DoctorReport)
	if docRep.IssuesFound == 0 {
		t.Fatalf("expected rig_doctor to detect seeded fold/clipping issues, got %+v", docRep)
	}

	// 6. workbench_render_dzi6_postfx (live GPU test when DZI6 binary is available)
	if bin := findDZI6BinaryForMCPTest(t); bin != "" {
		t.Setenv("DEZIROBROSO_INOCHI_RUNTIME", bin)
		fxSrc := filepath.Join("..", "..", "art", "sky-whale", "out", "sky-whale-motion.inp")
		fxData, err := os.ReadFile(fxSrc)
		if err != nil {
			t.Skipf("sky-whale-motion.inp missing at %s", fxSrc)
		}
		fxModel := filepath.Join(root, "sky-whale-motion.inp")
		if err := os.WriteFile(fxModel, fxData, 0o644); err != nil {
			t.Fatal(err)
		}
		fxRes, err := srv.CallTool("workbench_render_dzi6_postfx", map[string]any{
			"artifact":        fxModel,
			"width":           128,
			"height":          128,
			"rim_strength":    0.6,
			"rim_width_px":    2.0,
			"light_x":         1.0,
			"light_y":         -0.5,
			"rim_color":       "#FFF0DC",
			"bloom_strength":  0.3,
			"bloom_threshold": 0.92,
			"bloom_radius_px": 3.0,
			"fxaa_strength":   0.0,
		})
		if err != nil {
			t.Fatalf("workbench_render_dzi6_postfx: %v", err)
		}
		if fxRes["protocol_version"] != 6 {
			t.Fatalf("expected protocol_version=6, got %v", fxRes["protocol_version"])
		}
		raw, err := os.ReadFile(asStr(fxRes["png_path"]))
		if err != nil {
			t.Fatalf("read postfx png: %v", err)
		}
		if img, err := png.Decode(bytes.NewReader(raw)); err != nil || img.Bounds().Dx() != 128 {
			t.Fatalf("invalid postfx png: err=%v bounds=%v", err, img.Bounds())
		}
	}
}
