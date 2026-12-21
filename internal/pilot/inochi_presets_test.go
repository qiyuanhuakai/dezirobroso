package pilot

import (
	"bytes"
	"context"
	"testing"
)

func TestRigPresetsResolveAndMerge(t *testing.T) {
	base := New().Revisions[0]
	rev, err := base.RebuildDrawing(nil, []Layer{
		{ID: "head", Name: "Head", Marks: []Mark{{ID: "m-head", Stage: Base, Color: "#ffe0d4", Path: "M 40 20 L 120 20 L 120 100 L 40 100 Z"}}},
		{ID: "spring-dress", Name: "Spring Dress", Group: "outfit-spring", Marks: []Mark{{ID: "m-spring", Stage: Base, Color: "#f7a8b8", Path: "M 30 100 L 130 100 L 140 220 L 20 220 Z"}}},
		{ID: "summer-dress", Name: "Summer Dress", Group: "outfit-summer", Hidden: false, Marks: []Mark{{ID: "m-summer", Stage: Base, Color: "#a8d5ba", Path: "M 35 100 L 125 100 L 130 180 L 30 180 Z"}}},
	})
	if err != nil {
		t.Fatalf("RebuildDrawing: %v", err)
	}
	rev.Groups = []LayerGroup{
		{ID: "outfit-spring", Name: "春日花信"},
		{ID: "outfit-summer", Name: "桃溪夏露", Hidden: true},
	}
	headPart := "11111111-1111-4111-8111-111111111111"
	springPart := "22222222-2222-4222-8222-222222222222"
	summerPart := "33333333-3333-4333-8333-333333333333"

	rev.MotionParts = []MotionPart{
		{ID: headPart, Name: "head", ExportEnabled: true, Marks: []string{"m-head"}},
		{ID: springPart, Name: "spring-dress", ExportEnabled: true, Marks: []string{"m-spring"}},
	}
	rev.Rig = &InochiRig{
		Meshes: map[string]InochiGrid{headPart: {Rows: 2, Columns: 2}},
		Parameters: []InochiParameter{{
			ID:   "HeadYaw",
			Name: "HeadYaw",
			Keys: []float32{-1, 0, 1},
			Channels: []InochiChannel{{
				PartID:   headPart,
				Property: "translate_x",
				Values:   []float32{-10, 0, 10},
			}},
		}},
	}
	rev.RigPresets = map[string]InochiRigPreset{
		"spring": {
			Name:         "春日花信",
			Default:      true,
			ActiveGroups: []string{"outfit-spring"},
			HiddenGroups: []string{"outfit-summer"},
			InheritRig:   "default",
			MotionParts: []MotionPart{
				{ID: headPart, Name: "head", ExportEnabled: true, Marks: []string{"m-head"}},
				{ID: springPart, Name: "spring-dress", ExportEnabled: true, Marks: []string{"m-spring"}},
			},
			Rig: &InochiRig{
				Meshes: map[string]InochiGrid{springPart: {Rows: 2, Columns: 2}},
				Parameters: []InochiParameter{{
					ID:   "SkirtSway",
					Name: "SkirtSway",
					Keys: []float32{-1, 0, 1},
					Channels: []InochiChannel{{
						PartID:   springPart,
						Property: "rotate_z",
						Values:   []float32{-0.10, 0, 0.10},
					}},
				}},
			},
		},
		"summer": {
			Name:         "桃溪夏露",
			ActiveGroups: []string{"outfit-summer"},
			HiddenGroups: []string{"outfit-spring"},
			InheritRig:   "default",
			MotionParts: []MotionPart{
				{ID: headPart, Name: "head", ExportEnabled: true, Marks: []string{"m-head"}},
				{ID: summerPart, Name: "summer-dress", ExportEnabled: true, Marks: []string{"m-summer"}},
			},
			Rig: &InochiRig{
				Meshes: map[string]InochiGrid{summerPart: {Rows: 2, Columns: 2}},
				Parameters: []InochiParameter{{
					ID:   "SummerSkirtBreeze",
					Name: "SummerSkirtBreeze",
					Keys: []float32{-1, 0, 1},
					Channels: []InochiChannel{{
						PartID:   summerPart,
						Property: "rotate_z",
						Values:   []float32{-0.18, 0, 0.18},
					}},
				}},
			},
		},
	}

	if err := rev.ValidateRigPresets(); err != nil {
		t.Fatalf("ValidateRigPresets: %v", err)
	}
	list := rev.ListRigPresets()
	if len(list) != 2 || list[0].ID != "spring" || list[1].ID != "summer" {
		t.Fatalf("unexpected preset list: %+v", list)
	}

	// Resolve summer preset and verify group visibility + inherited & overlaid rig + INP export.
	sumRev, sumRig, err := rev.ResolveRigPreset("summer")
	if err != nil {
		t.Fatalf("ResolveRigPreset(summer): %v", err)
	}
	if !sumRev.IsGroupHidden("outfit-spring") || sumRev.IsGroupHidden("outfit-summer") {
		t.Fatalf("expected outfit-spring hidden and outfit-summer visible")
	}
	if sumRig == nil || len(sumRig.Parameters) != 2 {
		t.Fatalf("expected merged HeadYaw + SummerSkirtBreeze parameters, got %+v", sumRig)
	}
	if _, ok := sumRig.Meshes[headPart]; !ok {
		t.Fatalf("expected inherited head mesh")
	}
	if _, ok := sumRig.Meshes[summerPart]; !ok {
		t.Fatalf("expected overlaid summer mesh")
	}
	if _, ok := sumRig.Meshes[springPart]; ok {
		t.Fatalf("did not expect spring mesh in summer preset")
	}
	var buf bytes.Buffer
	rep, err := WriteInochi(context.Background(), &buf, sumRev, *sumRig)
	if err != nil {
		t.Fatalf("WriteInochi(summer): %v", err)
	}
	if len(rep.Parts) != 2 || rep.Parameters != 2 {
		t.Fatalf("unexpected summer INP report: parts=%d params=%d", len(rep.Parts), rep.Parameters)
	}
}
