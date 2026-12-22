package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/windtunnel"
	"dezirobroso/internal/workspace"
)

func makeV0435CLIProject(t *testing.T, dir string) string {
	t.Helper()
	proj := pilot.New()
	layers := []pilot.Layer{
		{ID: "l-torso", Name: "torso", Marks: []pilot.Mark{{ID: "m-torso", Stage: pilot.Base, Path: "M 88 150 L 168 150 L 168 240 L 88 240 Z", Color: "#5a6b8c"}}},
		{ID: "l-head", Name: "head", Marks: []pilot.Mark{{ID: "m-head", Stage: pilot.Base, Path: "M 88 52 L 168 52 L 168 138 L 88 138 Z", Color: "#f7dcd0"}}},
		{ID: "l-hair-l", Name: "twintail_L", Marks: []pilot.Mark{{ID: "m-hair-l", Stage: pilot.Base, Path: "M 54 62 L 78 62 L 74 206 L 56 206 Z", Color: "#4a3b72"}}},
		{ID: "l-hair-l-sh", Name: "twintail_L_shadow", Marks: []pilot.Mark{{ID: "m-hair-l-sh", Stage: pilot.Base, Path: "M 58 84 L 74 84 L 72 196 L 60 196 Z", Color: "#30244e"}}},
		{ID: "l-hair-l-hl", Name: "twintail_L_highlight", Marks: []pilot.Mark{{ID: "m-hair-l-hl", Stage: pilot.Base, Path: "M 58 92 L 74 92 L 74 106 L 58 106 Z", Color: "#d8ccff"}}},
		{ID: "l-hair-r", Name: "twintail_R", Marks: []pilot.Mark{{ID: "m-hair-r", Stage: pilot.Base, Path: "M 178 62 L 202 62 L 200 206 L 182 206 Z", Color: "#4a3b72"}}},
	}
	parts := []pilot.MotionPart{
		{ID: "33333333-3333-4333-8333-333333330001", Name: "torso", Marks: []string{"m-torso"}, ExportEnabled: true},
		{ID: "33333333-3333-4333-8333-333333330002", Name: "head", Marks: []string{"m-head"}, ExportEnabled: true},
		{ID: "33333333-3333-4333-8333-333333330003", Name: "twintail_L", Marks: []string{"m-hair-l"}, ExportEnabled: true},
		{ID: "33333333-3333-4333-8333-333333330004", Name: "twintail_L_shadow", Marks: []string{"m-hair-l-sh"}, ExportEnabled: true},
		{ID: "33333333-3333-4333-8333-333333330005", Name: "twintail_L_highlight", Marks: []string{"m-hair-l-hl"}, ExportEnabled: true},
		{ID: "33333333-3333-4333-8333-333333330006", Name: "twintail_R", Marks: []string{"m-hair-r"}, ExportEnabled: true},
	}
	rev, err := proj.Revisions[0].RebuildDrawing(nil, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Width = 256
	rev.Height = 256
	rev.Brief.Anchors = nil
	rev.MotionParts = parts
	proj.Revisions[0] = rev
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("workspace Init: %v", err)
	}
	return dir
}

func TestV0435_CLISubcommands(t *testing.T) {
	tmp := t.TempDir()
	projDir := makeV0435CLIProject(t, filepath.Join(tmp, "proj"))

	// 1. ribbon-mesh with skeleton + apply
	ribbonRigPath := filepath.Join(tmp, "ribbon-rig.json")
	if err := run([]string{
		"ribbon-mesh",
		"-project", projDir,
		"-parts", "twintail_L,twintail_R",
		"-segments", "6",
		"-cols", "3",
		"-tip-bias", "1.5",
		"-root", "top",
		"-skeleton",
		"-bones", "4",
		"-out-rig", ribbonRigPath,
		"-apply",
	}); err != nil {
		t.Fatalf("ribbon-mesh: %v", err)
	}
	ribbonRig, err := loadRigOrFromRev(ribbonRigPath, pilot.Revision{})
	if err != nil {
		t.Fatalf("load ribbon rig: %v", err)
	}
	if ribbonRig.Skeleton == nil || len(ribbonRig.Skeleton.Bones) == 0 {
		t.Fatalf("expected ribbon-mesh -skeleton to emit bones")
	}
	if ribbonRig.Meshes["33333333-3333-4333-8333-333333330003"].Topology == nil {
		t.Fatalf("expected custom ribbon topology on twintail_L")
	}

	// 2a. physics-preset -list
	if err := run([]string{"physics-preset", "-list"}); err != nil {
		t.Fatalf("physics-preset -list: %v", err)
	}

	// 2b. physics-preset apply
	physRigPath := filepath.Join(tmp, "physics-rig.json")
	if err := run([]string{
		"physics-preset",
		"-project", projDir,
		"-preset", "long_hair",
		"-parts", "twintail_L,twintail_R",
		"-stages", "3",
		"-detune", "0.12",
		"-gravity-scale", "1.0",
		"-frequency-scale", "1.0",
		"-damping-scale", "1.0",
		"-gain-scale", "1.0",
		"-out-rig", physRigPath,
		"-apply",
	}); err != nil {
		t.Fatalf("physics-preset: %v", err)
	}
	physRig, err := loadRigOrFromRev(physRigPath, pilot.Revision{})
	if err != nil {
		t.Fatalf("load physics rig: %v", err)
	}
	if len(physRig.Pendulums) < 6 {
		t.Fatalf("expected >= 6 pendulums for 2 3-stage twintails, got %d", len(physRig.Pendulums))
	}

	// 3. wind-tunnel (sheet PNG + JSON report)
	sheetPNG := filepath.Join(tmp, "wind-sheet.png")
	reportJSON := filepath.Join(tmp, "wind-report.json")
	if err := run([]string{
		"wind-tunnel",
		"-project", projDir,
		"-impulse", "head_flick_stop",
		"-duration", "1.0",
		"-fps", "30",
		"-amplitude", "1.0",
		"-preset", "long_hair",
		"-out-sheet", sheetPNG,
		"-out-json", reportJSON,
	}); err != nil {
		t.Fatalf("wind-tunnel: %v", err)
	}
	rawPNG, err := os.ReadFile(sheetPNG)
	if err != nil {
		t.Fatalf("read wind sheet png: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(rawPNG)); err != nil {
		t.Fatalf("decode wind sheet png: %v", err)
	}
	rawJSON, err := os.ReadFile(reportJSON)
	if err != nil {
		t.Fatalf("read wind report json: %v", err)
	}
	var wtReport windtunnel.Report
	if err := json.Unmarshal(rawJSON, &wtReport); err != nil {
		t.Fatalf("decode wind report json: %v", err)
	}
	if wtReport.FrameCount <= 0 || len(wtReport.Parts) == 0 {
		t.Fatalf("unexpected wind-tunnel report: frames=%d parts=%d", wtReport.FrameCount, len(wtReport.Parts))
	}

	// 4. fold-shading (auto-paired shadow & highlight layers + AddGlow + apply)
	foldRigPath := filepath.Join(tmp, "fold-rig.json")
	if err := run([]string{
		"fold-shading",
		"-project", projDir,
		"-parts", "twintail_L",
		"-shadow-base", "0.08",
		"-shadow-max", "0.70",
		"-highlight-blend", "AddGlow",
		"-slide-gain", "0.60",
		"-max-slide", "16",
		"-out-rig", foldRigPath,
		"-apply",
	}); err != nil {
		t.Fatalf("fold-shading: %v", err)
	}
	foldRig, err := loadRigOrFromRev(foldRigPath, pilot.Revision{})
	if err != nil {
		t.Fatalf("load fold rig: %v", err)
	}
	var sawShadow, sawHL bool
	for _, st := range foldRig.PartStyles {
		if st.PartID == "33333333-3333-4333-8333-333333330004" && st.BlendMode == "Multiply" {
			sawShadow = true
		}
		if st.PartID == "33333333-3333-4333-8333-333333330005" && st.BlendMode == "AddGlow" {
			sawHL = true
		}
	}
	if !sawShadow || !sawHL {
		t.Fatalf("expected Multiply shadow and AddGlow highlight styles, got %+v", foldRig.PartStyles)
	}

	// Verify the latest revision actually committed the fold-shading rig.
	_, snaps, err := (workspace.Store{Dir: projDir}).ReadSnapshots(context.Background(), "")
	if err != nil {
		t.Fatalf("ReadSnapshots: %v", err)
	}
	if snaps[0].Revision.Rig == nil || len(snaps[0].Revision.Rig.PartStyles) < 2 {
		t.Fatalf("expected committed revision to contain fold-shading styles")
	}
}
