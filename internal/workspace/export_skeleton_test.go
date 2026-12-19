package workspace

import (
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/skeleton"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportSkeletonMultiFormatAndProfiles(t *testing.T) {
	dir := t.TempDir()
	proj := pilot.New()
	rev := proj.Revisions[0]
	rev.Brief.Title = "Hero"
	var err error
	rev, err = rev.RebuildDrawing(map[string]pilot.Shape{
		"arm":    {Path: "M 10 10 L 35 10 L 35 50 L 10 50 Z"},
		"sleeve": {Path: "M 30 10 L 55 10 L 55 50 L 30 50 Z"},
	}, []pilot.Layer{{ID: "paint", Name: "Paint", Marks: []pilot.Mark{
		{ID: "arm-m", Stage: pilot.Base, Path: "M 10 10 L 35 10 L 35 50 L 10 50 Z", Color: "#d8b89c"},
		{ID: "slv-m", Stage: pilot.Base, Path: "M 30 10 L 55 10 L 55 50 L 30 50 Z", Color: "#3060c0"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	const armID = "11111111-1111-4111-8111-111111111111"
	const sleeveID = "22222222-2222-4222-8222-222222222222"
	rev.MotionParts = []pilot.MotionPart{
		{ID: armID, Name: "Arm", ExportEnabled: true, Marks: []string{"arm-m"}},
		{ID: sleeveID, Name: "Sleeve", ExportEnabled: true, Marks: []string{"slv-m"}},
	}
	skel := &skeleton.Skeleton{
		Name: "HeroSkel",
		Bones: []skeleton.Bone{
			{Name: "root", X: 20, Y: 30},
			{Name: "upper", Parent: "root", X: 0, Y: 0, Length: 20},
			{Name: "lower", Parent: "upper", X: 20, Y: 0, Length: 20},
		},
		Skin: map[string]skeleton.PartSkin{
			armID: {Vertices: []skeleton.VertexInfluence{
				{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 1}}},
			}},
			sleeveID: {Vertices: []skeleton.VertexInfluence{
				{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 0.7}, {Bone: "lower", Weight: 0.3}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 0.7}, {Bone: "lower", Weight: 0.3}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 0.3}, {Bone: "lower", Weight: 0.7}}},
				{Weights: []skeleton.BoneWeight{{Bone: "upper", Weight: 0.3}, {Bone: "lower", Weight: 0.7}}},
			}},
		},
		Paths: []skeleton.PathDeformerSpec{{
			Name:          "ribbon",
			Part:          sleeveID,
			ControlPoints: [][2]float64{{30, 30}, {42, 30}, {55, 30}},
		}},
		Welds: []skeleton.WeldConstraint{{
			PartA: armID, PartB: sleeveID,
			Pairs:     []skeleton.WeldPair{{VertA: 2, VertB: 0}},
			Stiffness: 0.8,
		}},
	}
	rig := pilot.InochiRig{
		Meshes: map[string]pilot.InochiGrid{
			armID:    {Columns: 2, Rows: 2},
			sleeveID: {Columns: 2, Rows: 2},
		},
		Parameters: []pilot.InochiParameter{{
			ID: "blink", Name: "Blink", PetRole: "Blink", Keys: []float32{0, 1},
			Channels: []pilot.InochiChannel{{PartID: armID, Property: "opacity", Values: []float32{1, 0}}},
		}},
		Skeleton: skel,
	}
	rev.Rig, err = rev.BindInochiRig(t.Context(), rig)
	if err != nil {
		t.Fatalf("BindInochiRig failed: %v", err)
	}
	proj.Revisions[0] = rev
	store, _ := setup(t, proj)
	projDir := store.Dir

	// 1. Default INP export uses stock-inochi-0.8.
	stockINP := filepath.Join(dir, "hero_stock.inp")
	rep, err := ExportFile(t.Context(), projDir, ExportOptions{Format: "inp", Out: stockINP})
	if err != nil {
		t.Fatalf("stock INP export failed: %v", err)
	}
	if rep.Profile != pilot.InochiProfile {
		t.Fatalf("default INP profile = %q, want %q", rep.Profile, pilot.InochiProfile)
	}
	rawStock, err := os.ReadFile(stockINP)
	if err != nil {
		t.Fatal(err)
	}
	if capRep, err := inochi.ClassifyINP(rawStock); err != nil || capRep.Backend != inochi.BackendInochi08 {
		t.Fatalf("default INP should classify as stock inochi2d-0.8: %+v err=%v", capRep, err)
	}

	// 2. Explicit nijilive-ext INP export routes to nijilive.
	nijiINP := filepath.Join(dir, "hero_niji.inp")
	repNiji, err := ExportFile(t.Context(), projDir, ExportOptions{
		Format:        "inp",
		InochiProfile: pilot.ProfileNijiliveExt,
		Out:           nijiINP,
	})
	if err != nil {
		t.Fatalf("nijilive INP export failed: %v", err)
	}
	if repNiji.Profile != pilot.ProfileNijiliveExt {
		t.Fatalf("nijilive profile = %q", repNiji.Profile)
	}
	rawNiji, err := os.ReadFile(nijiINP)
	if err != nil {
		t.Fatal(err)
	}
	if capRep, err := inochi.ClassifyINP(rawNiji); err != nil || capRep.Backend != inochi.BackendNijilive {
		t.Fatalf("nijilive INP should classify as nijilive: %+v err=%v", capRep, err)
	}

	// 3. Spine 4.x export.
	spineOut := filepath.Join(dir, "spine")
	repSpine, err := ExportFile(t.Context(), projDir, ExportOptions{Format: "spine", Out: spineOut})
	if err != nil {
		t.Fatalf("spine export failed: %v", err)
	}
	if repSpine.SHA256 == "" {
		t.Fatal("spine export missing SHA256")
	}
	if _, err := os.Stat(filepath.Join(spineOut, "Hero.json")); err != nil {
		t.Fatalf("missing Hero.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(spineOut, "Hero.atlas")); err != nil {
		t.Fatalf("missing Hero.atlas: %v", err)
	}

	// 4. Godot 4.x export.
	godotOut := filepath.Join(dir, "godot")
	repGodot, err := ExportFile(t.Context(), projDir, ExportOptions{Format: "godot", Out: godotOut})
	if err != nil {
		t.Fatalf("godot export failed: %v", err)
	}
	if repGodot.SHA256 == "" {
		t.Fatal("godot export missing SHA256")
	}
	tscn, err := os.ReadFile(filepath.Join(godotOut, "Hero.tscn"))
	if err != nil || !strings.Contains(string(tscn), "Skeleton2D") {
		t.Fatalf("missing or invalid Hero.tscn: %v", err)
	}

	// 5. .dzpet export embeds Skeleton in manifest.json.
	dzpetPath := filepath.Join(dir, "hero.dzpet")
	if _, err := ExportFile(t.Context(), projDir, ExportOptions{Format: "dzpet", Out: dzpetPath}); err != nil {
		t.Fatalf("dzpet export failed: %v", err)
	}
	m, roles, controls, err := petpack.OpenWithControls(dzpetPath)
	if err != nil {
		t.Fatalf("petpack.OpenWithControls failed: %v", err)
	}
	if m == nil || roles["Blink"] != "Blink" || controls.Skeleton == nil || controls.Skeleton.Name != "HeroSkel" || len(controls.Skeleton.Bones) != 3 {
		t.Fatalf("dzpet manifest missing Skeleton: roles=%v controls=%+v", roles, controls)
	}
}
