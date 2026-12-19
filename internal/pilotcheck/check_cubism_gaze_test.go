package pilotcheck

import (
	"strings"
	"testing"
)

var testEyes = map[string][3]string{
	"left":  {"left-iris", "left-highlight", "left-mask"},
	"right": {"right-iris", "right-highlight", "right-mask"},
}

var testAxes = [5]string{GazeX, GazeY, LeftOpen, RightOpen, "Sway"}

func gazeMesh(id string, x, y, height float64, mask string, opacity float64) map[string]any {
	masks := []any{}
	if mask != "" {
		masks = []any{mask}
	}
	return map[string]any{
		"id":               id,
		"vertices_xy":      []any{x, y, x + 2, y, x, y + height},
		"triangle_indices": []any{0, 1, 2},
		"mask_ids":         masks,
		"opacity":          opacity,
	}
}

func buildPoseGrid() map[string]any {
	pos := []any{-1.0, -0.5, 0.0, 0.5, 1.0}
	open := []any{0.0, 0.5, 1.0}
	swayVals := []any{-1.0, 0.0, 1.0}
	allVals := [5][]any{pos, pos, open, open, swayVals}
	defaults := [5]float64{0, 0, 1, 1, 0}
	axes := make([]any, 5)
	for i := 0; i < 5; i++ {
		axes[i] = map[string]any{
			"id":      testAxes[i],
			"minimum": allVals[i][0],
			"maximum": allVals[i][len(allVals[i])-1],
			"default": defaults[i],
			"samples": allVals[i],
		}
	}
	poses := make([]any, 0, 675)
	for _, x := range pos {
		xf := x.(float64)
		for _, y := range pos {
			yf := y.(float64)
			for _, lo := range open {
				lof := lo.(float64)
				for _, ro := range open {
					rof := ro.(float64)
					for _, sw := range swayVals {
						swf := sw.(float64)
						meshes := []any{gazeMesh("curl", 5*swf, 0, 3, "", 1)}
						for _, spec := range []struct {
							side string
							op   float64
							base float64
						}{{"left", lof, 0}, {"right", rof, 20}} {
							eye := testEyes[spec.side]
							opacity := 0.0
							if spec.op > 0 {
								opacity = 1.0
							}
							meshes = append(meshes,
								gazeMesh(eye[2], spec.base, 0, 0.5+spec.op*4, "", 1),
								gazeMesh(eye[0], spec.base+xf*4, -yf*3, 3, eye[2], opacity),
								gazeMesh(eye[1], spec.base+xf*4+1, -yf*3-1, 1, eye[2], opacity),
							)
						}
						poses = append(poses, map[string]any{
							"parameters": map[string]any{
								testAxes[0]: xf,
								testAxes[1]: yf,
								testAxes[2]: lof,
								testAxes[3]: rof,
								testAxes[4]: swf,
							},
							"meshes": meshes,
						})
					}
				}
			}
		}
	}
	return map[string]any{"model_sha256": "fixture", "axes": axes, "poses": poses}
}

func TestCheckGazePassesForSynchronizedGazeAndBlinks(t *testing.T) {
	opts := DefaultGazeOptions()
	opts.RequireClosedOpacity = true
	report, err := CheckGaze(buildPoseGrid(), testEyes, "Sway", "curl", opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if report["status"] != "pass" {
		t.Fatalf("status = %v, issues = %v", report["status"], report["issues"])
	}
	if report["pose_count"] != 675 {
		t.Fatalf("pose_count = %v, want 675", report["pose_count"])
	}
	wantExt := []float64{5, 5}
	if !jsonEqual(report["sway"].(map[string]any)["endpoint_max_displacements_px"], wantExt) {
		t.Fatalf("sway extents = %v, want %v", report["sway"], wantExt)
	}
}

func TestCheckGazeCatchesMixedPoseIssues(t *testing.T) {
	data := buildPoseGrid()
	key := map[string]any{testAxes[0]: -0.5, testAxes[1]: 1.0, testAxes[2]: 0.0, testAxes[3]: 0.5, testAxes[4]: 1.0}
	for _, p := range data["poses"].([]any) {
		pm := p.(map[string]any)
		if jsonEqual(pm["parameters"], key) {
			meshes := pm["meshes"].([]any)
			for i, m := range meshes {
				mm := m.(map[string]any)
				switch mm["id"] {
				case "left-iris":
					meshes[i] = gazeMesh("left-iris", -6, -3, 3, "left-mask", 1)
				case "right-highlight":
					mm["mask_ids"] = []any{"left-mask"}
				case "curl":
					mm["vertices_xy"].([]any)[5] = -3.0
				}
			}
			break
		}
	}
	report, err := CheckGaze(data, testEyes, "Sway", "curl", DefaultGazeOptions())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if report["status"] != "fail" {
		t.Fatalf("expected fail, got %v", report["status"])
	}
	issues := report["issues"].(map[string]map[string]any)
	for _, code := range []string{"left_highlight_tracking", "right_wrong_mask", "mesh_winding_or_topology"} {
		ex := issues[code]["examples"].([]map[string]any)
		if !jsonEqual(ex[0]["parameters"], key) {
			t.Fatalf("%s example params = %v, want %v", code, ex[0]["parameters"], key)
		}
	}
	if _, ok := issues["left_ParamEyeBallX_reversal"]; !ok {
		t.Fatalf("expected left_ParamEyeBallX_reversal in %v", issues)
	}
}

func TestCheckGazeDetectsClosedIrisStillOpaque(t *testing.T) {
	data := buildPoseGrid()
	first := data["poses"].([]any)[0].(map[string]any)
	for _, m := range first["meshes"].([]any) {
		mm := m.(map[string]any)
		if mm["id"] == "left-iris" {
			mm["opacity"] = 1.0
		}
	}
	passRep, err := CheckGaze(data, testEyes, "Sway", "curl", DefaultGazeOptions())
	if err != nil || passRep["status"] != "pass" {
		t.Fatalf("expected pass without RequireClosedOpacity, got %v err=%v", passRep, err)
	}
	opts := DefaultGazeOptions()
	opts.RequireClosedOpacity = true
	failRep, err := CheckGaze(data, testEyes, "Sway", "curl", opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	issues := failRep["issues"].(map[string]map[string]any)
	want := map[string]any{
		"left_nonzero_closed_opacity": map[string]any{
			"count": 1,
			"examples": []map[string]any{
				{"artmesh": "left-iris", "parameters": first["parameters"]},
			},
		},
	}
	if !jsonEqual(issues, want) {
		t.Fatalf("issues = %v, want %v", issues, want)
	}
}

func TestCheckGazePartialGridRejected(t *testing.T) {
	data := buildPoseGrid()
	poses := data["poses"].([]any)
	data["poses"] = poses[:len(poses)-1]
	_, err := CheckGaze(data, testEyes, "Sway", "curl", DefaultGazeOptions())
	if err == nil || !strings.Contains(err.Error(), "missing 1 combinations") {
		t.Fatalf("expected missing 1 combinations error, got %v", err)
	}
}

func BenchmarkCheckGaze(b *testing.B) {
	grid := buildPoseGrid()
	opts := DefaultGazeOptions()
	opts.RequireClosedOpacity = true
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := CheckGaze(grid, testEyes, "Sway", "curl", opts); err != nil {
			b.Fatal(err)
		}
	}
}
