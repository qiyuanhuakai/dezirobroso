package workspace

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestPressureStrokeRoundTripAndEdit(t *testing.T) {
	store, head := setup(t, pilot.New())
	recipe := testPressure(6)
	add := EditOperation{Op: "add_layer", PartID: "coat-seam", Layer: &LayerAddition{
		Name: "Cloth seam", AfterLayerID: "coat", Marks: []pilot.Mark{
			{ID: "seam-pressure", Stage: pilot.Shade, Clip: "coat", Color: "#243a37", Pressure: &recipe},
		},
	}}
	req := geometryRequest(head, []string{"coat-seam", "seam-pressure"}, add)
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	req, err = ReadRequest(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	draft := preview(t, store, req)
	if _, _, err := store.Commit(t.Context(), draft); err != nil {
		t.Fatal(err)
	}
	head, accepted, err := store.Read()
	if err != nil || !reflect.DeepEqual(accepted.Revisions[1], draft.Candidate) {
		t.Fatalf("reopening changed stroke source or frozen result: %v", err)
	}
	record, err := store.record(head.ProjectID, head.Current)
	if err != nil || record.Brushes == "" {
		t.Fatalf("missing pressure brush lock: %v", err)
	}
	wider := testPressure(9)
	change := EditOperation{Op: "set_pressure_stroke", PartID: "seam-pressure", Pressure: &wider}
	second := geometryRequest(head, []string{"seam-pressure"}, change)
	second.RequestID = "increase-pressure-width"
	proposal := preview(t, store, second)
	if !reflect.DeepEqual(proposal.ChangedIDs, []string{"seam-pressure"}) ||
		!reflect.DeepEqual(proposal.Candidate.Edit.StrokeIDs, []string{"seam-pressure"}) {
		t.Fatalf("pressure edit affected unrelated IDs: %v", proposal.ChangedIDs)
	}
	if _, _, err := store.Commit(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	_, p, err := store.Read()
	if err != nil || !reflect.DeepEqual(p.Revisions[1], draft.Candidate) ||
		!reflect.DeepEqual(p.Revisions[2], proposal.Candidate) {
		t.Fatalf("pressure edit failed to preserve history: %v", err)
	}
}

func TestPressureStrokeRespectsManualOverride(t *testing.T) {
	p := pilot.New()
	rev := p.Revisions[0]
	recipe := testPressure(6)
	layers := append(rev.Layers, pilot.Layer{ID: "seam", Name: "Seam", Marks: []pilot.Mark{
		{ID: "seam-pressure", Stage: pilot.Shade, Color: "#556655", Clip: "coat", Pressure: &recipe},
	}})
	rev, err := rev.RebuildDrawing(rev.Shapes, layers)
	if err != nil {
		t.Fatal(err)
	}
	p.Revisions[0] = rev
	if err := p.RetouchShade("seam-pressure", "M 161 485 L 165 487 L 165 489 L 161 489 Z"); err != nil {
		t.Fatal(err)
	}
	store, head := setup(t, p)
	wider := testPressure(9)
	change := EditOperation{Op: "set_pressure_stroke", PartID: "seam-pressure", Pressure: &wider}
	_, err = store.Preview(t.Context(), geometryRequest(head, []string{"seam-pressure"}, change))
	expectCode(t, err, "E_OVERRIDE_CONFLICT")
}

func testPressure(width float64) pilot.PressureStroke {
	return pilot.PressureStroke{Brush: pilot.PressureBrush, CoordinateSpace: "document", PressureMode: "explicit",
		Sampling: pilot.PressureSampling, MaxWidth: width, Samples: []pilot.PressureSample{
			{147, 493, 0}, {157, 487, 0.8}, {173, 486, 0.5}, {190, 493, 0},
		}}
}
