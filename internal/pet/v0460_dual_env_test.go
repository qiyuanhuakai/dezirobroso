package pet

import (
	"image"
	"image/color"
	"math"
	"testing"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pixelcompile"
	"dezirobroso/internal/skeleton"
)

func TestDualModeControllerLoadToggleAutoSwitchAndRender(t *testing.T) {
	dir := t.TempDir()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 4; y < 14; y++ {
		for x := 4; x < 12; x++ {
			img.SetNRGBA(x, y, color.NRGBA{240, 120, 150, 255})
		}
	}
	seq, err := pixelcompile.CompileSequence([]pixelcompile.SequenceFrame{
		{Name: "idle_0", DurationMS: 200, Layers: []pixelcompile.LayerFrame{{Name: "body", Image: img, ZOrder: 0}}},
	}, pixelcompile.Options{TargetWidth: 16, TargetHeight: 16, MaxColors: 4})
	if err != nil {
		t.Fatal(err)
	}
	seq.ActionName = "idle"
	seq.Loop = true
	if _, err := pixelcompile.WritePixelScene(seq, dir); err != nil {
		t.Fatal(err)
	}

	dm := NewDualModeController()
	if err := dm.LoadPixelScene(dir); err != nil {
		t.Fatalf("LoadPixelScene: %v", err)
	}
	if !dm.HasPixelScene() {
		t.Fatal("expected HasPixelScene=true")
	}
	if dm.ToggleMode() != ModePixelSprite {
		t.Fatal("expected toggle to pixel mode")
	}
	frame := dm.RenderPixelFrame("idle", 0.05, 1, 64, 64)
	if frame == nil || frame.Bounds().Dx() != 64 || frame.Bounds().Dy() != 64 {
		t.Fatalf("unexpected pixel frame: %v", frame)
	}
	nonZero := 0
	for i := 3; i < len(frame.Pix); i += 4 {
		if frame.Pix[i] > 0 {
			nonZero++
		}
	}
	if nonZero == 0 {
		t.Fatal("expected non-empty rendered pixel frame")
	}

	// Auto-switch hysteresis test.
	dm.SetMode(ModeHighResDZI6)
	dm.Policy = AutoSwitchPolicy{AutoSwitchToPixel: true, HighLoadThreshold: 0.85}
	if !dm.UpdateAutoLoad(0.90) || dm.Mode != ModePixelSprite {
		t.Fatalf("expected auto switch to pixel at 0.90 load, got %s", dm.Mode)
	}
	if dm.UpdateAutoLoad(0.80) || dm.Mode != ModePixelSprite {
		t.Fatalf("expected hysteresis to keep pixel mode at 0.80, got %s", dm.Mode)
	}
	if !dm.UpdateAutoLoad(0.70) || dm.Mode != ModeHighResDZI6 {
		t.Fatalf("expected auto switch back to high_res at 0.70, got %s", dm.Mode)
	}
}

func TestEnvIKDriverCursorAndClimb(t *testing.T) {
	skel := &skeleton.Skeleton{
		Name: "pet_ik",
		Bones: []skeleton.Bone{
			{Name: "arm_R", X: 0, Y: 0, Length: 60},
			{Name: "fore_R", Parent: "arm_R", X: 60, Y: 0, Length: 60},
		},
		IK: []skeleton.IKConstraint{
			{Name: "reach_R", Bones: []string{"arm_R", "fore_R"}, Solver: skeleton.IKSolverTwoBone, Mix: 1.0, Softness: 15},
		},
	}
	model := &inochi.Model{
		Parameters: []inochi.Parameter{
			{Name: "Bone::arm_R", Min: [2]float32{-180, 0}, Max: [2]float32{180, 0}, Defaults: [2]float32{0, 0}},
			{Name: "Bone::fore_R", Min: [2]float32{-180, 0}, Max: [2]float32{180, 0}, Defaults: [2]float32{0, 0}},
			{Name: "BodyLean", Min: [2]float32{-1, 0}, Max: [2]float32{1, 0}, Defaults: [2]float32{0, 0}},
			{Name: "ClimbReach", Min: [2]float32{-1, 0}, Max: [2]float32{1, 0}, Defaults: [2]float32{0, 0}},
		},
	}
	drv := NewEnvIKDriver(skel)
	drv.ReachIK = "reach_R"
	pose := inochi.Pose{}
	target := [2]float64{60, 60}
	drv.Step(model, 0.05, EnvContext{
		CursorNorm:           [2]float64{0.6, 0.3},
		WindowEdgeHeightNorm: 0.75,
		WindowEdgeSide:       1,
		TargetReach:          &target,
		Climbing:             true,
	}, pose)
	if math.Abs(float64(pose["Bone::arm_R"][0])) < 1.0 {
		t.Fatalf("expected non-zero Bone::arm_R IK angle, got %+v", pose)
	}
	if math.Abs(float64(pose["BodyLean"][0])) < 0.05 || math.Abs(float64(pose["ClimbReach"][0])) < 0.05 {
		t.Fatalf("expected climbing BodyLean/ClimbReach overrides, got %+v", pose)
	}
}
