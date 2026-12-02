package workspace

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

const fabricMask = "M 100 475 L 170 475 L 170 521 L 100 521 Z"

func TestHatchTransactionsPreserveSlotsAndRebindMask(t *testing.T) {
	store, head := setup(t, pilot.New())
	h := pilot.Hatch{
		Generator: pilot.HatchGenerator, CoordinateSpace: "document",
		Guide: []pilot.GuidePoint{{100, 502}, {127, 496}, {174, 498}}, BaseSpacing: 12,
		Subdivisions: 1, Angle: -60, LineLength: 28, LineWidth: 1.2,
	}
	add := geometryRequest(head, []string{"fabric-mask", "shading-layer", "cloth-hatching"},
		EditOperation{Op: "add_shape", PartID: "fabric-mask", Path: &PathEdit{Target: "shape", Value: fabricMask}},
		EditOperation{Op: "add_layer", PartID: "shading-layer", Layer: &LayerAddition{
			Name: "Shading", AfterLayerID: "coat", Marks: []pilot.Mark{
				{ID: "cloth-hatching", Stage: pilot.Shade, Clip: "fabric-mask", Color: "#99b9a8", Hatch: &h},
			},
		}})
	wire, err := json.Marshal(add)
	if err != nil {
		t.Fatal(err)
	}
	add, err = ReadRequest(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	coarse := preview(t, store, add)
	if _, _, err := store.Commit(t.Context(), coarse); err != nil {
		t.Fatal(err)
	}
	head, _, err = store.Read()
	if err != nil {
		t.Fatal(err)
	}
	record, err := store.record(head.ProjectID, head.Current)
	if err != nil || record.Hatches == "" {
		t.Fatalf("missing hatch generator lock: %v", err)
	}
	h.Subdivisions = 2
	denser := geometryRequest(head, []string{"cloth-hatching"},
		EditOperation{Op: "set_hatch", PartID: "cloth-hatching", Hatch: &h})
	denser.RequestID = "double-density"
	fine := preview(t, store, denser)
	old, more := findHatch(t, coarse.Candidate), findHatch(t, fine.Candidate)
	if len(more.HatchSlots) <= len(old.HatchSlots) || !slices.Equal(fine.ChangedIDs, []string{"cloth-hatching"}) {
		t.Fatalf("incorrect density writes: %v", fine.ChangedIDs)
	}
	fineLines := strings.Split(more.Path, "\n")
	for i, line := range strings.Split(old.Path, "\n") {
		at, ok := slices.BinarySearch(more.HatchSlots, old.HatchSlots[i])
		if !ok || fineLines[at] != line {
			t.Fatalf("shared stroke %d did not survive", old.HatchSlots[i])
		}
	}
	if _, _, err := store.Commit(t.Context(), fine); err != nil {
		t.Fatal(err)
	}
	head, _, err = store.Read()
	if err != nil {
		t.Fatal(err)
	}
	mask := "M 110 475 L 161 475 L 161 510 L 110 510 Z"
	change := geometryRequest(head, []string{"fabric-mask"},
		EditOperation{Op: "set_path", PartID: "fabric-mask", Path: &PathEdit{Target: "shape", Value: mask}})
	change.RequestID = "change-shading-region"
	_, err = store.Preview(t.Context(), change)
	expectCode(t, err, "E_WRITE_SCOPE")
	change.AllowedWriteIDs = append(change.AllowedWriteIDs, "cloth-hatching")
	clipped := preview(t, store, change)
	got := findHatch(t, clipped.Candidate)
	if got.Path != more.Path || got.HatchBinding != more.HatchBinding ||
		!slices.Equal(got.HatchSlots, more.HatchSlots) || got.ClipPath != mask {
		t.Fatal("mask update changed hatch identity or geometry")
	}
	if _, _, err := store.Commit(t.Context(), clipped); err != nil {
		t.Fatal(err)
	}
	_, loaded, err := store.Read()
	if err != nil || !reflect.DeepEqual(loaded.Revisions[3], clipped.Candidate) {
		t.Fatalf("cannot reopen masked hatch: %v", err)
	}
	if err := loaded.RetouchShade("cloth-hatching", "M 120 484 L 125 484 L 122 493 Z"); err != nil {
		t.Fatal(err)
	}
	manualStore, manualHead := setup(t, loaded)
	h.Subdivisions = 4
	manualChange := geometryRequest(manualHead, []string{"cloth-hatching"},
		EditOperation{Op: "set_hatch", PartID: "cloth-hatching", Hatch: &h})
	_, err = manualStore.Preview(t.Context(), manualChange)
	expectCode(t, err, "E_OVERRIDE_CONFLICT")
}

func findHatch(t *testing.T, rev pilot.Revision) pilot.Operation {
	t.Helper()
	for _, op := range rev.Frozen {
		if op.ID == "cloth-hatching" {
			return op
		}
	}
	t.Fatal("missing frozen hatch")
	return pilot.Operation{}
}

func TestBandHatchResolvesShapeChangesWithinWriteScope(t *testing.T) {
	store, head := setup(t, pilot.New())
	clip := "M 100 477 C 120 471 151 474 169 480 L 170 521 C 146 516 125 514 101 517 Z"
	h := pilot.Hatch{Generator: pilot.HatchBandGenerator, CoordinateSpace: "document",
		Subdivisions: 1, LineWidth: 1.1, Band: &pilot.HatchBand{Count: 12, Bow: 1.7}}
	add := geometryRequest(head, []string{"cover-band", "shading-layer", "cloth-hatching"},
		EditOperation{Op: "add_shape", PartID: "cover-band", Path: &PathEdit{Target: "shape", Value: clip}},
		EditOperation{Op: "add_layer", PartID: "shading-layer", Layer: &LayerAddition{
			Name: "Shading", AfterLayerID: "coat", Marks: []pilot.Mark{
				{ID: "cloth-hatching", Stage: pilot.Shade, Clip: "cover-band", Color: "#99b9a8", Hatch: &h},
			},
		}})
	first := preview(t, store, add)
	if _, _, err := store.Commit(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	head, _, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	change := geometryRequest(head, []string{"cover-band"}, EditOperation{
		Op: "set_path", PartID: "cover-band", Path: &PathEdit{Target: "shape",
			Value: strings.Replace(clip, "120 471 151 474", "119 460 152 466", 1)},
	})
	change.RequestID = "reshape-cover-band"
	_, err = store.Preview(t.Context(), change)
	expectCode(t, err, "E_WRITE_SCOPE")
	change.AllowedWriteIDs = append(change.AllowedWriteIDs, "cloth-hatching")
	revised := preview(t, store, change)
	a, b := findHatch(t, first.Candidate), findHatch(t, revised.Candidate)
	if a.Path == b.Path || a.HatchBinding == b.HatchBinding || a.ClipPath == b.ClipPath ||
		!slices.Equal(a.HatchSlots, b.HatchSlots) {
		t.Fatal("clip deformation should reflow the lines while preserving their slots")
	}
	if _, _, err := store.Commit(t.Context(), revised); err != nil {
		t.Fatal(err)
	}
	head, saved, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !a.Equal(findHatch(t, saved.Revisions[1])) || !b.Equal(findHatch(t, saved.Revisions[2])) {
		t.Fatal("reopening changed frozen band geometry")
	}
	h.Subdivisions = 2
	density := geometryRequest(head, []string{"cloth-hatching"},
		EditOperation{Op: "set_hatch", PartID: "cloth-hatching", Hatch: &h})
	density.RequestID = "densify-cover-band"
	wire, err := json.Marshal(density)
	if err != nil {
		t.Fatal(err)
	}
	density, err = ReadRequest(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	dense := preview(t, store, density)
	if got := len(findHatch(t, dense.Candidate).HatchSlots); got != 25 {
		t.Fatalf("request did not produce 25 lines: %d", got)
	}
	h.Band = &pilot.HatchBand{Bow: 1.7, Stations: []pilot.GuidePoint{{.18, .27}, {.62, .58}}}
	stations := geometryRequest(head, []string{"cloth-hatching"},
		EditOperation{Op: "set_hatch", PartID: "cloth-hatching", Hatch: &h})
	stations.RequestID = "place-cover-band-stations"
	wire, err = json.Marshal(stations)
	if err != nil {
		t.Fatal(err)
	}
	stations, err = ReadRequest(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	stationed := preview(t, store, stations)
	if got := len(findHatch(t, stationed.Candidate).HatchSlots); got != 5 {
		t.Fatalf("request did not accept and subdivide authored stations: %d", got)
	}
	bad := geometryRequest(head, change.AllowedWriteIDs, EditOperation{
		Op: "set_path", PartID: "cover-band", Path: &PathEdit{Target: "shape", Value: fabricMask},
	})
	bad.RequestID = "invalid-cover-band"
	_, err = store.Preview(t.Context(), bad)
	expectCode(t, err, "E_GEOMETRY")
	current, _, err := store.Read()
	if err != nil || !reflect.DeepEqual(current, head) {
		t.Fatalf("invalid contour modified head: %v", err)
	}
}
