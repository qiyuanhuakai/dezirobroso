package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestRunRefAuditOcclusionSafetyAndHygieneDetectors(t *testing.T) {
	dir := t.TempDir()
	opLeak := uint16(16384)
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{64, 64},
		Brief:  pilot.Brief{Title: "ref-audit-test", Prompt: "unit test"},
		Shapes: map[string]pilot.Shape{
			"bg-clip": {
				Path: "M 4 4 L 60 4 L 60 60 L 4 60 Z M 20 20 L 24 20 L 24 24 L 20 24 Z",
			},
			"fg-clip": {
				Path: "M 20 12 L 44 12 L 44 52 L 20 52 Z",
			},
		},
		Layers: []pilot.Layer{
			{
				ID:   "rear-hair",
				Name: "rear-hair",
				Marks: []pilot.Mark{
					{ID: "bg-0", Stage: pilot.Base, Clip: "bg-clip", Path: "M 0 0 L 64 0 L 64 64 L 0 64 Z", Color: "#80686c"},
					{ID: "bg-1", Stage: pilot.Shade, Clip: "bg-clip", Path: "M 0 12 L 64 12 L 64 64 L 0 64 Z", Color: "#60484c"},
					{ID: "bg-2", Stage: pilot.Shade, Clip: "bg-clip", Path: "M 0 24 L 64 24 L 64 64 L 0 64 Z", Color: "#987c80"},
					{ID: "bg-3", Stage: pilot.Shade, Clip: "bg-clip", Path: "M 0 36 L 64 36 L 64 64 L 0 64 Z", Color: "#5a4448"},
					{ID: "bg-4", Stage: pilot.Shade, Clip: "bg-clip", Path: "M 0 48 L 64 48 L 64 64 L 0 64 Z", Color: "#9a8082"},
				},
			},
			{
				ID:   "pink-skirt",
				Name: "pink-skirt",
				Marks: []pilot.Mark{
					{ID: "fg-base", Stage: pilot.Base, Clip: "fg-clip", Path: "M 0 0 L 64 0 L 64 64 L 0 64 Z", Color: "#f4b8c8"},
					// Simulated brown hair contamination blob on pink skirt
					{ID: "fg-leak", Stage: pilot.Shade, Clip: "fg-clip", Path: repeatSquarePath(1800), Color: "#5c4240", Opacity: &opLeak},
				},
			},
		},
	}
	planBytes, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}
	proj, err := pilot.ReadPlan(bytes.NewReader(planBytes))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	store, _ := setup(t, proj)
	projDir := store.Dir

	// Build reference PNG: rear-hair is warm brown (#967a78) where visible; pink-skirt is brighter pink (#fcc8d8).
	refImg := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 4; y < 60; y++ {
		for x := 4; x < 60; x++ {
			if x >= 20 && x < 44 && y >= 12 && y < 52 {
				refImg.SetNRGBA(x, y, color.NRGBA{252, 200, 216, 255})
			} else {
				refImg.SetNRGBA(x, y, color.NRGBA{150, 122, 120, 255})
			}
		}
	}
	refPath := filepath.Join(dir, "ref.png")
	f, err := os.Create(refPath)
	if err != nil {
		t.Fatalf("create ref: %v", err)
	}
	if err := png.Encode(f, refImg); err != nil {
		t.Fatalf("encode ref: %v", err)
	}
	_ = f.Close()

	outDir := filepath.Join(dir, "audit-out")
	proposePath := filepath.Join(dir, "propose.json")
	rep, err := RunRefAudit(context.Background(), projDir, RefAuditOptions{
		ReferencePath: refPath,
		OutDir:        outDir,
		ProposePath:   proposePath,
		MaxDelta:      18,
	})
	if err != nil {
		t.Fatalf("RunRefAudit: %v", err)
	}

	if rep.SilhouetteIoU < 0.95 {
		t.Fatalf("expected high IoU, got %.4f", rep.SilhouetteIoU)
	}
	kinds := map[string]bool{}
	for _, fd := range rep.Findings {
		kinds[fd.Kind] = true
	}
	if !kinds["occluded_color_leak"] {
		t.Errorf("expected occluded_color_leak finding on pink-skirt, got %+v", rep.Findings)
	}
	if !kinds["banded_gradient"] {
		t.Errorf("expected banded_gradient finding on rear-hair, got %+v", rep.Findings)
	}
	if !kinds["interior_hole"] {
		t.Errorf("expected interior_hole finding on bg-clip, got %+v", rep.Findings)
	}

	// Verify rear-hair visible median was NOT polluted by pink foreground skirt!
	for _, lr := range rep.Layers {
		if lr.LayerID == "rear-hair" {
			if lr.OccludedPx == 0 {
				t.Errorf("expected occluded pixels on rear-hair behind pink-skirt")
			}
			if lr.RefMedianRGB[0] > 180 {
				t.Errorf("rear-hair ref median polluted by pink foreground: %v", lr.RefMedianRGB)
			}
		}
	}

	// Verify board PNG and proposal JSON were generated cleanly.
	if _, err := os.Stat(rep.BoardPath); err != nil {
		t.Errorf("missing board PNG: %v", err)
	}
	raw, err := os.ReadFile(proposePath)
	if err != nil {
		t.Fatalf("read proposal: %v", err)
	}
	var req map[string]any
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatalf("invalid proposal JSON: %v", err)
	}
	if rep.ProposedOps == 0 {
		t.Errorf("expected non-zero occlusion-safe calibration ops")
	}
}

func repeatSquarePath(minLen int) string {
	s := "M 22 14"
	for len(s) < minLen {
		s += " L 24 14 L 24 16 L 22 16"
	}
	return s + " Z"
}
