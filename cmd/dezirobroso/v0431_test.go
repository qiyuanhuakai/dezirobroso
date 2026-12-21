package main

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/inoverify"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func makeV0431CLIProject(t *testing.T, dir string, side bool) string {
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
		{ID: "11111111-1111-4111-8111-111111111201", Name: "torso", Marks: []string{"m-torso"}, ExportEnabled: true},
		{ID: "11111111-1111-4111-8111-111111111202", Name: "face", Marks: []string{"m-face"}, ExportEnabled: true},
		{ID: "11111111-1111-4111-8111-111111111203", Name: "nose", Marks: []string{"m-nose"}, ExportEnabled: true},
	}
	if !side {
		layers = append(layers,
			pilot.Layer{ID: "l-eye-l", Name: "eye_L", Marks: []pilot.Mark{{ID: "m-eye-l", Stage: pilot.Base, Path: "M 98 92 L 116 92 L 116 108 L 98 108 Z", Color: "#304060"}}},
			pilot.Layer{ID: "l-eye-r", Name: "eye_R", Marks: []pilot.Mark{{ID: "m-eye-r", Stage: pilot.Base, Path: "M 140 92 L 158 92 L 158 108 L 140 108 Z", Color: "#304060"}}},
			pilot.Layer{ID: "l-hair", Name: "hair_side_L", Marks: []pilot.Mark{{ID: "m-hair", Stage: pilot.Base, Path: "M 66 74 L 84 74 L 84 166 L 66 166 Z", Color: "#3a2e54"}}},
		)
		parts = append(parts,
			pilot.MotionPart{ID: "11111111-1111-4111-8111-111111111204", Name: "eye_L", Marks: []string{"m-eye-l"}, ExportEnabled: true},
			pilot.MotionPart{ID: "11111111-1111-4111-8111-111111111205", Name: "eye_R", Marks: []string{"m-eye-r"}, ExportEnabled: true},
			pilot.MotionPart{ID: "11111111-1111-4111-8111-111111111206", Name: "hair_side_L", Marks: []string{"m-hair"}, ExportEnabled: true},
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

	// Build a dense 4x4 grid on the face part with a localized bend/fold for adaptive-remesh & rig-doctor tests.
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
	// Fold center vertex strongly down-right to trigger both hotspot strain and FOLDED_MESH.
	folded[12] = []float32{36, 36}

	rig := &pilot.InochiRig{
		Groups: []pilot.InochiGroup{
			{ID: "22222222-2222-4222-8222-222222222211", Name: "Head", Pivot: []float32{128, 110}, Parts: []string{"11111111-1111-4111-8111-111111111202", "11111111-1111-4111-8111-111111111203"}},
		},
		Meshes: map[string]pilot.InochiGrid{
			"11111111-1111-4111-8111-111111111202": {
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
						PartID:  "11111111-1111-4111-8111-111111111202",
						Offsets: [][][]float32{neutral, folded},
					},
				},
			},
			{
				ID:   "p-eye-blink",
				Name: "Eye::BlinkL",
				Keys: []float32{0, 1},
				Channels: []pilot.InochiChannel{
					{PartID: "11111111-1111-4111-8111-111111111202", Property: "opacity", Values: []float32{1, 1}},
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
				{PartID: "11111111-1111-4111-8111-111111111206", Property: "rotate_z", Values: []float32{-0.9, 0, 0.9}},
			},
		})
		rig.Pendulums = []pilot.InochiPendulum{
			{
				ID:          "pend-hair",
				Name:        "HairSideL",
				Parameter:   "p-hair-sway",
				Parent:      "22222222-2222-4222-8222-222222222211",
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

func findDZI6BinaryForTest(t *testing.T) string {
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

func TestV0431_CLISubcommands(t *testing.T) {
	tmp := t.TempDir()
	frontDir := makeV0431CLIProject(t, filepath.Join(tmp, "front"), false)
	sideDir := makeV0431CLIProject(t, filepath.Join(tmp, "side"), true)

	// 1. side-guide
	guidePNG := filepath.Join(tmp, "side-guide.png")
	guideJSON := filepath.Join(tmp, "side-guide.json")
	if err := run([]string{"side-guide", "-project", frontDir, "-facing", "right", "-out-png", guidePNG, "-out-json", guideJSON}); err != nil {
		t.Fatalf("side-guide: %v", err)
	}
	if _, err := os.Stat(guidePNG); err != nil {
		t.Fatalf("missing side-guide png: %v", err)
	}
	if _, err := os.Stat(guideJSON); err != nil {
		t.Fatalf("missing side-guide json: %v", err)
	}

	// 2. correspondent-mesh
	corrJSON := filepath.Join(tmp, "corr.json")
	corrPNG := filepath.Join(tmp, "corr.png")
	if err := run([]string{
		"correspondent-mesh",
		"-src", frontDir, "-dst", sideDir,
		"-src-part", "face", "-dst-part", "face",
		"-morph-t", "0.5", "-width", "128", "-height", "128",
		"-out-json", corrJSON, "-out-preview", corrPNG,
	}); err != nil {
		t.Fatalf("correspondent-mesh: %v", err)
	}
	if _, err := os.Stat(corrJSON); err != nil {
		t.Fatalf("missing correspondent mesh json: %v", err)
	}
	if raw, err := os.ReadFile(corrPNG); err != nil {
		t.Fatalf("read corr preview: %v", err)
	} else if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
		t.Fatalf("decode corr preview png: %v", err)
	}

	// 3. turnaround-compile (with -out-inp and -out-rig)
	turnRig := filepath.Join(tmp, "turnaround-rig.json")
	turnINP := filepath.Join(tmp, "turnaround.inp")
	if err := run([]string{
		"turnaround-compile",
		"-front", frontDir, "-side", sideDir,
		"-handoff-yaw", "45", "-spread", "6", "-mirror-left=true",
		"-out-rig", turnRig, "-out-inp", turnINP,
	}); err != nil {
		t.Fatalf("turnaround-compile: %v", err)
	}
	inpBytes, err := os.ReadFile(turnINP)
	if err != nil {
		t.Fatalf("read turnaround.inp: %v", err)
	}
	vrep, err := inoverify.VerifyINPBytes(inpBytes)
	if err != nil {
		t.Fatalf("VerifyINPBytes: %v", err)
	}
	if vrep["runtime_profile"] != "stock-inochi-0.8" {
		t.Fatalf("expected stock-inochi-0.8 profile, got %q", vrep["runtime_profile"])
	}

	// 4. adaptive-remesh
	remeshRig := filepath.Join(tmp, "remeshed-rig.json")
	if err := run([]string{
		"adaptive-remesh",
		"-project", frontDir,
		"-target-ratio", "0.6",
		"-repair-folds=true",
		"-out-rig", remeshRig,
	}); err != nil {
		t.Fatalf("adaptive-remesh: %v", err)
	}
	if _, err := os.Stat(remeshRig); err != nil {
		t.Fatalf("missing remeshed rig: %v", err)
	}

	// 5. rig-doctor
	doctorRig := filepath.Join(tmp, "doctor-rig.json")
	if err := run([]string{
		"rig-doctor",
		"-project", frontDir,
		"-fix=true", "-heal-arap=true", "-clamp-collisions=true", "-fix-ghosting=true",
		"-out-rig", doctorRig, "-apply",
	}); err != nil {
		t.Fatalf("rig-doctor: %v", err)
	}
	if _, err := os.Stat(doctorRig); err != nil {
		t.Fatalf("missing doctor rig: %v", err)
	}

	// 6. render-postfx (live GPU check when DZI6 binary is available)
	if bin := findDZI6BinaryForTest(t); bin != "" {
		t.Setenv("DEZIROBROSO_INOCHI_RUNTIME", bin)
		fxModel := filepath.Join("..", "..", "art", "sky-whale", "out", "sky-whale-motion.inp")
		if _, err := os.Stat(fxModel); err != nil {
			t.Skipf("sky-whale-motion.inp missing at %s", fxModel)
		}
		fxPNG := filepath.Join(tmp, "postfx.png")
		if err := run([]string{
			"render-postfx",
			"-model", fxModel,
			"-out", fxPNG,
			"-width", "128", "-height", "128",
			"-rim-strength", "0.6", "-rim-width", "2.0",
			"-light-x", "1", "-light-y", "-0.5",
			"-rim-color", "#FFF0DC",
			"-bloom-strength", "0.3", "-bloom-threshold", "0.92", "-bloom-radius", "3.0",
			"-fxaa", "0",
		}); err != nil {
			t.Fatalf("render-postfx: %v", err)
		}
		if raw, err := os.ReadFile(fxPNG); err != nil {
			t.Fatalf("read postfx png: %v", err)
		} else if img, err := png.Decode(bytes.NewReader(raw)); err != nil || img.Bounds().Dx() != 128 {
			t.Fatalf("invalid postfx png: err=%v bounds=%v", err, img.Bounds())
		}
	}
}
