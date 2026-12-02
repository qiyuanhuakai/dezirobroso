package workspace

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestDryBrushEditAndReopen(t *testing.T) {
	project := pilot.New()
	store, head := setup(t, project)
	recipe := pilot.DryBrush{
		Generator: pilot.DryGenerator, Random: pilot.DryRandom, CoordinateSpace: "document",
		Seed: 77123, GrainsPerStamp: 16, Diameter: 1.4, Opacity: 21000,
		Centers: []pilot.DryCenter{{ID: "fold-a", X: 243.5, Y: 503.25, Spread: 9}},
	}
	add := EditOperation{Op: "add_layer", PartID: "coat-grain-layer", Layer: &LayerAddition{
		Name: "衣褶颗粒", AfterLayerID: "coat", Marks: []pilot.Mark{
			{ID: "coat-grain", Stage: pilot.Shade, Color: "#29413d", Clip: "coat", Dry: &recipe},
		},
	}}
	req := geometryRequest(head, []string{"coat-grain", "coat-grain-layer"}, add)
	wire, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	req, err = ReadRequest(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	commit := func(req Request) pilot.Revision {
		t.Helper()
		candidate := preview(t, store, req)
		if _, _, err := store.Commit(t.Context(), candidate); err != nil {
			t.Fatal(err)
		}
		var p pilot.Project
		head, p, err = store.Read()
		if err != nil {
			t.Fatal(err)
		}
		return p.Revisions[len(p.Revisions)-1]
	}
	grains := func(rev pilot.Revision) []pilot.DryGrain {
		t.Helper()
		for _, op := range rev.Frozen {
			if op.ID == "coat-grain" {
				return op.DryGrains
			}
		}
		t.Fatal("missing frozen dry brush")
		return nil
	}
	added := commit(req)
	if len(grains(added)) != 16 ||
		bytes.Equal(renderSnapshot(t, project.Revisions[0], "").Pix, renderSnapshot(t, added, "").Pix) {
		t.Fatal("dry layer did not paint its frozen grains")
	}

	writes := []string{"coat-grain"}
	update := EditOperation{Op: "set_dry_brush", PartID: "coat-grain", Dry: &recipe}
	recipe.Epoch = 1
	_, err = store.Plan(t.Context(), geometryRequest(head, writes, update))
	expectCode(t, err, "E_RANDOM_OWNER")
	recipe.Epoch = 0
	var old, next, stale uint32 = 0, 1, 2
	reseed := EditOperation{Op: "reseed", PartID: "coat-grain", ExpectedEpoch: &stale, NewEpoch: &next}
	_, err = store.Plan(t.Context(), geometryRequest(head, writes, reseed))
	expectCode(t, err, "E_EPOCH_CONFLICT")
	reseed.ExpectedEpoch = &old
	req = geometryRequest(head, writes, reseed)
	req.RequestID = "reseed-coat-grains"
	changed := commit(req)
	if slices.Equal(grains(added), grains(changed)) {
		t.Fatal("reseed produced the same samples")
	}

	recipe.Epoch = next
	recipe.GrainsPerStamp = 0
	req = geometryRequest(head, writes, update)
	req.RequestID = "disable-coat-grains"
	off := commit(req)
	if len(grains(off)) != 0 ||
		!bytes.Equal(renderSnapshot(t, project.Revisions[0], "").Pix, renderSnapshot(t, off, "").Pix) {
		t.Fatal("zero density did not reproduce the baseline")
	}
	recipe.GrainsPerStamp = 16
	req = geometryRequest(head, writes, update)
	req.RequestID = "restore-coat-grains"
	if !slices.Equal(grains(changed), grains(commit(req))) {
		t.Fatal("restoring density failed to reproduce the accepted samples")
	}
}
