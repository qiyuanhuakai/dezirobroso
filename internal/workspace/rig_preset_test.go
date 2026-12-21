package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestWorkspaceRigPresetTransactionsAndExport(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	base := pilot.New()
	rev, err := base.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "head", Name: "Head", Marks: []pilot.Mark{{ID: "m-head", Stage: pilot.Base, Color: "#ffe0d4", Path: "M 40 20 L 120 20 L 120 100 L 40 100 Z"}}},
		{ID: "spring-dress", Name: "Spring Dress", Group: "outfit-spring", Marks: []pilot.Mark{{ID: "m-spring", Stage: pilot.Base, Color: "#f7a8b8", Path: "M 30 100 L 130 100 L 140 220 L 20 220 Z"}}},
		{ID: "summer-dress", Name: "Summer Dress", Group: "outfit-summer", Marks: []pilot.Mark{{ID: "m-summer", Stage: pilot.Base, Color: "#a8d5ba", Path: "M 35 100 L 125 100 L 130 180 L 30 180 Z"}}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Groups = []pilot.LayerGroup{
		{ID: "outfit-spring", Name: "春日花信"},
		{ID: "outfit-summer", Name: "桃溪夏露", Hidden: true},
	}
	base.Revisions[0] = rev
	store, head := setup(t, base)

	headPart := "11111111-1111-4111-8111-111111111111"
	summerPart := "33333333-3333-4333-8333-333333333333"
	preset := pilot.InochiRigPreset{
		Name:         "桃溪夏露",
		ActiveGroups: []string{"outfit-summer"},
		HiddenGroups: []string{"outfit-spring"},
		MotionParts: []pilot.MotionPart{
			{ID: headPart, Name: "head", ExportEnabled: true, Marks: []string{"m-head"}},
			{ID: summerPart, Name: "summer-dress", ExportEnabled: true, Marks: []string{"m-summer"}},
		},
		Rig: &pilot.InochiRig{
			Meshes: map[string]pilot.InochiGrid{summerPart: {Rows: 2, Columns: 2}},
			Parameters: []pilot.InochiParameter{{
				ID:   "SummerBreeze",
				Name: "SummerBreeze",
				Keys: []float32{-1, 0, 1},
				Channels: []pilot.InochiChannel{{
					PartID:   summerPart,
					Property: "rotate_z",
					Values:   []float32{-0.14, 0, 0.14},
				}},
			}},
		},
	}
	req := geometryRequest(head, []string{RigMappingID}, EditOperation{
		Op:        "set_rig_preset",
		PartID:    RigMappingID,
		PresetID:  "summer",
		RigPreset: &preset,
	})
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	req, err = ReadRequest(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadRequest(set_rig_preset): %v", err)
	}
	prop := preview(t, store, req)
	if !prop.Candidate.Edit.RigChanged {
		t.Fatalf("expected RigChanged=true")
	}
	if prop.Candidate.RigPresets["summer"].Rig.Rest[summerPart].Geometry == "" {
		t.Fatalf("expected BindRigPreset to populate rest_v1 for summer preset")
	}
	if _, _, err := store.Commit(ctx, prop); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// Export both PNG and INP using -rig-preset summer.
	pngOut := filepath.Join(tmp, "summer.png")
	pngRep, err := ExportFile(ctx, store.Dir, ExportOptions{Format: "png", RigPreset: "summer", Out: pngOut})
	if err != nil {
		t.Fatalf("ExportFile(png, summer): %v", err)
	}
	if pngRep.RigPreset != "summer" {
		t.Fatalf("pngRep.RigPreset = %q, want summer", pngRep.RigPreset)
	}
	inpOut := filepath.Join(tmp, "summer.inp")
	inpRep, err := ExportFile(ctx, store.Dir, ExportOptions{Format: "inp", RigPreset: "summer", Out: inpOut})
	if err != nil {
		t.Fatalf("ExportFile(inp, summer): %v", err)
	}
	if inpRep.RigPreset != "summer" || inpRep.Inochi == nil || len(inpRep.Inochi.Parts) != 2 || inpRep.Inochi.Parameters != 1 {
		t.Fatalf("unexpected summer INP export report: %+v", inpRep)
	}

	// Remove the preset transactionally.
	savedHead, _, err := store.Read()
	if err != nil {
		t.Fatalf("store.Read: %v", err)
	}
	rmReq := geometryRequest(savedHead, []string{RigMappingID}, EditOperation{
		Op:       "remove_rig_preset",
		PartID:   RigMappingID,
		PresetID: "summer",
	})
	rawRm, _ := json.Marshal(rmReq)
	rmReq, err = ReadRequest(bytes.NewReader(rawRm))
	if err != nil {
		t.Fatalf("ReadRequest(remove_rig_preset): %v", err)
	}
	rmProp := preview(t, store, rmReq)
	if len(rmProp.Candidate.RigPresets) != 0 {
		t.Fatalf("expected rig_presets empty after removal")
	}
}
