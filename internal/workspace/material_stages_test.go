package workspace

import (
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestMaterialSlotsPreserveFrozenGeometryAndDrySamples(t *testing.T) {
	project := pilot.New()
	initial := project.Revisions[0]
	brush := pilot.DryBrush{
		Generator: pilot.DryGenerator, Random: pilot.DryRandom, CoordinateSpace: "document",
		Seed: 123, GrainsPerStamp: 12, Diameter: 2, Opacity: 24000,
		Centers: []pilot.DryCenter{{ID: "fold", X: 243.5, Y: 503.25, Spread: 9}},
	}
	before, err := initial.RebuildDrawing(initial.Shapes, []pilot.Layer{{ID: "swatches", Name: "Swatches", Marks: []pilot.Mark{
		{ID: "outline", Stage: pilot.Lineart, Color: "#325EAD", Path: "M 32 30 L 93 41 L 63 92 Z", Stroke: 1.5},
		{ID: "texture", Stage: pilot.Shade, Color: "#864D38", Clip: "coat", Dry: &brush},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = before
	store, head := setup(t, project)
	for i, mark := range before.Layers[0].Marks {
		t.Run(string(mark.Stage), func(t *testing.T) {
			op := EditOperation{Op: "set_material_rgb", PartID: mark.ID, Slot: string(mark.Stage), RGB: []int{255, 200, 95}}
			candidate := preview(t, store, geometryRequest(head, []string{mark.ID}, op))
			want := slices.Clone(before.Frozen)
			want[i].Color = "#ffc85f"
			if !slices.Equal(candidate.ChangedIDs, []string{mark.ID}) ||
				!slices.EqualFunc(candidate.Candidate.Frozen, want, pilot.Operation.Equal) {
				t.Fatal("recolor changed unrelated frozen data")
			}
			op.Slot = "base"
			_, err := store.Plan(t.Context(), geometryRequest(head, []string{mark.ID}, op))
			expectCode(t, err, "E_ID")
		})
	}
}
