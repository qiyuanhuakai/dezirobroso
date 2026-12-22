package main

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

	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/tieraudit"
	"dezirobroso/internal/workspace"
)

func makeV0440CLIProject(t *testing.T, dir string, outfitPrefix string) string {
	t.Helper()
	proj := pilot.New()
	layers := []pilot.Layer{
		// Hand / finger parts (right side)
		{ID: "l-palm-r", Name: "palm_R", Marks: []pilot.Mark{{ID: "m-palm-r", Stage: pilot.Base, Path: "M 180 150 L 210 150 L 210 190 L 180 190 Z", Color: "#f7dcd0"}}},
		{ID: "l-thumb-r", Name: "thumb_R", Marks: []pilot.Mark{{ID: "m-thumb-r", Stage: pilot.Base, Path: "M 172 155 L 182 155 L 182 180 L 172 180 Z", Color: "#f7dcd0"}}},
		{ID: "l-index-r", Name: "index_R", Marks: []pilot.Mark{{ID: "m-index-r", Stage: pilot.Base, Path: "M 182 122 L 190 122 L 190 152 L 182 152 Z", Color: "#f7dcd0"}}},
		{ID: "l-middle-r", Name: "middle_R", Marks: []pilot.Mark{{ID: "m-middle-r", Stage: pilot.Base, Path: "M 192 118 L 200 118 L 200 152 L 192 152 Z", Color: "#f7dcd0"}}},
		// Mouth parts
		{ID: "l-mouth-cav", Name: "mouth_cavity", Marks: []pilot.Mark{{ID: "m-mouth-cav", Stage: pilot.Base, Path: "M 110 100 L 146 100 L 146 122 L 110 122 Z", Color: "#8b3a4a"}}},
		{ID: "l-mouth-sh", Name: "mouth_shadow_upper", Marks: []pilot.Mark{{ID: "m-mouth-sh", Stage: pilot.Base, Path: "M 112 100 L 144 100 L 144 108 L 112 108 Z", Color: "#5a202c"}}},
		{ID: "l-teeth-up", Name: "teeth_upper", Marks: []pilot.Mark{{ID: "m-teeth-up", Stage: pilot.Base, Path: "M 114 102 L 142 102 L 142 109 L 114 109 Z", Color: "#ffffff"}}},
		{ID: "l-lip-up", Name: "lip_upper", Marks: []pilot.Mark{{ID: "m-lip-up", Stage: pilot.Base, Path: "M 108 98 L 148 98 L 148 103 L 108 103 Z", Color: "#cc6677"}}},
		{ID: "l-lip-lo", Name: "lip_lower", Marks: []pilot.Mark{{ID: "m-lip-lo", Stage: pilot.Base, Path: "M 108 119 L 148 119 L 148 124 L 108 124 Z", Color: "#cc6677"}}},
		{ID: "l-tongue", Name: "tongue_base", Marks: []pilot.Mark{{ID: "m-tongue", Stage: pilot.Base, Path: "M 118 112 L 138 112 L 138 122 L 118 122 Z", Color: "#e07080"}}},
		// Eye parts (left)
		{ID: "l-sclera-l", Name: "eye_sclera_L", Marks: []pilot.Mark{{ID: "m-sclera-l", Stage: pilot.Base, Path: "M 86 64 L 116 64 L 116 86 L 86 86 Z", Color: "#ffffff"}}},
		{ID: "l-iris-l", Name: "eye_iris_base_L", Marks: []pilot.Mark{{ID: "m-iris-l", Stage: pilot.Base, Path: "M 94 66 L 108 66 L 108 84 L 94 84 Z", Color: "#4a6fa5"}}},
		{ID: "l-pupil-l", Name: "eye_pupil_L", Marks: []pilot.Mark{{ID: "m-pupil-l", Stage: pilot.Base, Path: "M 98 70 L 104 70 L 104 80 L 98 80 Z", Color: "#1c2a44"}}},
		{ID: "l-hi-l", Name: "eye_hi_main_L", Marks: []pilot.Mark{{ID: "m-hi-l", Stage: pilot.Base, Path: "M 96 68 L 101 68 L 101 73 L 96 73 Z", Color: "#ffffff"}}},
		{ID: "l-lash-l", Name: "eye_lash_upper_L", Marks: []pilot.Mark{{ID: "m-lash-l", Stage: pilot.Base, Path: "M 84 62 L 118 62 L 118 67 L 84 67 Z", Color: "#222222"}}},
		// Limb for joint-cap
		{ID: "l-arm-r", Name: "arm_R", Marks: []pilot.Mark{{ID: "m-arm-r", Stage: pilot.Base, Path: "M 40 40 L 68 40 L 68 180 L 40 180 Z", Color: "#f0d0c0"}}},
		// Outfit-specific torso
		{ID: "l-torso", Name: outfitPrefix + "torso", Marks: []pilot.Mark{{ID: "m-torso", Stage: pilot.Base, Path: "M 90 140 L 166 140 L 166 230 L 90 230 Z", Color: func() string {
			if outfitPrefix == "winter_" {
				return "#334466"
			}
			return "#885577"
		}()}}},
	}
	parts := []pilot.MotionPart{
		{ID: "55555555-5555-4555-8555-555555550001", Name: "palm_R", Marks: []string{"m-palm-r"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550002", Name: "thumb_R", Marks: []string{"m-thumb-r"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550003", Name: "index_R", Marks: []string{"m-index-r"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550004", Name: "middle_R", Marks: []string{"m-middle-r"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550005", Name: "mouth_cavity", Marks: []string{"m-mouth-cav"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550006", Name: "mouth_shadow_upper", Marks: []string{"m-mouth-sh"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550007", Name: "teeth_upper", Marks: []string{"m-teeth-up"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550008", Name: "lip_upper", Marks: []string{"m-lip-up"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550009", Name: "lip_lower", Marks: []string{"m-lip-lo"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550010", Name: "tongue_base", Marks: []string{"m-tongue"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550011", Name: "eye_sclera_L", Marks: []string{"m-sclera-l"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550012", Name: "eye_iris_base_L", Marks: []string{"m-iris-l"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550013", Name: "eye_pupil_L", Marks: []string{"m-pupil-l"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550014", Name: "eye_hi_main_L", Marks: []string{"m-hi-l"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550015", Name: "eye_lash_upper_L", Marks: []string{"m-lash-l"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550016", Name: "arm_R", Marks: []string{"m-arm-r"}, ExportEnabled: true},
		{ID: "55555555-5555-4555-8555-555555550017", Name: outfitPrefix + "torso", Marks: []string{"m-torso"}, ExportEnabled: true},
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

func makeSyntheticLimbPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 80, 160))
	c := color.NRGBA{R: 240, G: 205, B: 185, A: 255}
	for y := 16; y < 144; y++ {
		for x := 26; x < 54; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode limb png: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
		t.Fatalf("write limb png: %v", err)
	}
}

func TestV0440_CLISubcommands(t *testing.T) {
	tmp := t.TempDir()
	projA := makeV0440CLIProject(t, filepath.Join(tmp, "proj_summer"), "summer_")
	projB := makeV0440CLIProject(t, filepath.Join(tmp, "proj_winter"), "winter_")

	// 1. hand-rig
	handRigPath := filepath.Join(tmp, "hand-rig.json")
	if err := run([]string{
		"hand-rig",
		"-project", projA,
		"-side", "right",
		"-flip=true",
		"-socket-z", "-72.5",
		"-max-curl", "75",
		"-out-rig", handRigPath,
		"-apply",
	}); err != nil {
		t.Fatalf("hand-rig: %v", err)
	}
	handRig, err := loadRigOrFromRev(handRigPath, pilot.Revision{})
	if err != nil {
		t.Fatalf("load hand rig: %v", err)
	}
	if handRig.Skeleton == nil || len(handRig.Skeleton.Bones) == 0 {
		t.Fatalf("expected hand-rig to emit skeleton bones")
	}

	// 2. vbridger-mouth
	mouthRigPath := filepath.Join(tmp, "mouth-rig.json")
	if err := run([]string{
		"vbridger-mouth",
		"-project", projA,
		"-cols", "3",
		"-rows", "3",
		"-max-open", "28",
		"-vbridger=true",
		"-out-rig", mouthRigPath,
		"-apply",
	}); err != nil {
		t.Fatalf("vbridger-mouth: %v", err)
	}
	mouthRig, err := loadRigOrFromRev(mouthRigPath, pilot.Revision{})
	if err != nil {
		t.Fatalf("load mouth rig: %v", err)
	}
	if len(mouthRig.Parameters) <= len(handRig.Parameters) {
		t.Fatalf("expected vbridger-mouth to add parameters (before=%d after=%d)", len(handRig.Parameters), len(mouthRig.Parameters))
	}

	// 3. jelly-eye
	eyeRigPath := filepath.Join(tmp, "eye-rig.json")
	if err := run([]string{
		"jelly-eye",
		"-project", projA,
		"-wave-lag", "0.18",
		"-jelly-freq", "3.2",
		"-jelly-damping", "0.32",
		"-detune", "0.15",
		"-out-rig", eyeRigPath,
		"-apply",
	}); err != nil {
		t.Fatalf("jelly-eye: %v", err)
	}
	eyeRig, err := loadRigOrFromRev(eyeRigPath, pilot.Revision{})
	if err != nil {
		t.Fatalf("load eye rig: %v", err)
	}
	if len(eyeRig.Pendulums) == 0 {
		t.Fatalf("expected jelly-eye to emit SpringPendulum nodes")
	}

	// 4a. joint-cap from PNG
	limbPNG := filepath.Join(tmp, "limb.png")
	makeSyntheticLimbPNG(t, limbPNG)
	capOutPNG := filepath.Join(tmp, "cap-png")
	if err := run([]string{
		"joint-cap",
		"-in", limbPNG,
		"-kind", "elbow",
		"-overlap", "0.58",
		"-bleed", "4",
		"-crease=true",
		"-out-dir", capOutPNG,
	}); err != nil {
		t.Fatalf("joint-cap (-in): %v", err)
	}
	for _, fn := range []string{"proximal.png", "distal.png", "crease.png", "report.json"} {
		if _, err := os.Stat(filepath.Join(capOutPNG, fn)); err != nil {
			t.Fatalf("missing joint-cap output %s: %v", fn, err)
		}
	}

	// 4b. joint-cap from project part
	capOutProj := filepath.Join(tmp, "cap-proj")
	if err := run([]string{
		"joint-cap",
		"-project", projA,
		"-part", "arm_R",
		"-kind", "elbow",
		"-crease=true",
		"-out-dir", capOutProj,
	}); err != nil {
		t.Fatalf("joint-cap (-project): %v", err)
	}
	if _, err := os.Stat(filepath.Join(capOutProj, "proximal.png")); err != nil {
		t.Fatalf("missing project joint-cap proximal.png: %v", err)
	}

	// 5. outfit-packer
	packJSON := filepath.Join(tmp, "outfit-pack.json")
	if err := run([]string{
		"outfit-packer",
		"-outfits", "summer=" + projA + ",winter=" + projB,
		"-switch-param", "Outfit::Select",
		"-dedup-hash=true",
		"-out-json", packJSON,
	}); err != nil {
		t.Fatalf("outfit-packer: %v", err)
	}
	rawPack, err := os.ReadFile(packJSON)
	if err != nil {
		t.Fatalf("read outfit pack json: %v", err)
	}
	var packRep outfitpacker.PackReport
	if err := json.Unmarshal(rawPack, &packRep); err != nil {
		t.Fatalf("unmarshal pack report: %v", err)
	}
	if packRep.OutfitCount != 2 || packRep.DeduplicatedParts == 0 {
		t.Fatalf("unexpected outfit pack report: outfits=%d dedup=%d", packRep.OutfitCount, packRep.DeduplicatedParts)
	}

	// 6. tier-audit (JSON + Markdown)
	auditJSON := filepath.Join(tmp, "tier-audit.json")
	auditMD := filepath.Join(tmp, "tier-audit.md")
	if err := run([]string{
		"tier-audit",
		"-project", projA,
		"-out-json", auditJSON,
		"-out-md", auditMD,
	}); err != nil {
		t.Fatalf("tier-audit: %v", err)
	}
	rawAudit, err := os.ReadFile(auditJSON)
	if err != nil {
		t.Fatalf("read tier audit json: %v", err)
	}
	var auditRep tieraudit.TierReport
	if err := json.Unmarshal(rawAudit, &auditRep); err != nil {
		t.Fatalf("unmarshal audit report: %v", err)
	}
	if auditRep.Grade == "" || len(auditRep.Categories) == 0 {
		t.Fatalf("unexpected tier audit report: %+v", auditRep)
	}
	mdBytes, err := os.ReadFile(auditMD)
	if err != nil || len(mdBytes) == 0 {
		t.Fatalf("expected non-empty tier-audit markdown report: err=%v len=%d", err, len(mdBytes))
	}

	// Verify latest committed revision on projA holds the accumulated rig.
	_, snaps, err := (workspace.Store{Dir: projA}).ReadSnapshots(context.Background(), "")
	if err != nil {
		t.Fatalf("ReadSnapshots: %v", err)
	}
	if snaps[0].Revision.Rig == nil || len(snaps[0].Revision.Rig.Pendulums) == 0 {
		t.Fatalf("expected committed revision to contain jelly-eye pendulums")
	}
}
