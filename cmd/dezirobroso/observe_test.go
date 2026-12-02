package main

import (
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func TestObservationUsesHistoricalOriginForNewLayer(t *testing.T) {
	dir := t.TempDir()
	p := pilot.New()
	root := p.Revisions[0]
	store := workspace.Store{Dir: filepath.Join(dir, "project")}
	head, err := store.Init(p)
	if err != nil {
		t.Fatal(err)
	}
	const layerID = "test-layer"
	req := workspace.Request{ProtocolVersion: "0.1", RequestID: "add-tiny-layer",
		ProjectID: head.ProjectID, BaseRevision: head.Current.Number, AllowedWriteIDs: []string{layerID, "test-mark"},
		Ops: []workspace.EditOperation{{Op: "add_layer", PartID: layerID, Layer: &workspace.LayerAddition{
			Name: "Test", AfterLayerID: "collar", Marks: []pilot.Mark{{
				ID: "test-mark", Stage: pilot.Base, Path: "M 2 3 L 8 3 L 8 9 L 2 9 Z", Color: "#ff0000",
			}},
		}}},
	}
	proposal, err := store.Preview(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "observation")
	if err := observe(t.Context(), store, "", "r001", "layer:"+layerID, 5, out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "observation.json"))
	if err != nil {
		t.Fatal(err)
	}
	var info observationResult
	if err := json.Unmarshal(data, &info); err != nil {
		t.Fatal(err)
	}
	if info.ProjectID != head.ProjectID || info.Revision.Number != 2 || info.Comparison == nil ||
		info.Comparison.Revision != head.Current || info.Context == nil || info.Context.XYWH != [4]int{0, 0, 13, 14} ||
		info.Comparison.ContextDiff == nil || *info.Comparison.ContextDiff != (pilot.PixelDiff{Changed: 36, Bounds: [4]int{2, 3, 6, 6}}) {
		t.Fatalf("wrong saved refs or crop mapping: %s", data)
	}
	for _, c := range []struct {
		path string
		rev  pilot.Revision
	}{{info.Context.Composite, proposal.Candidate}, {info.Comparison.CompositePath, root}} {
		verifyObservationCrop(t, c.path, c.rev, info.Context.XYWH)
	}
}

func verifyObservationCrop(t *testing.T, path string, rev pilot.Revision, xywh [4]int) {
	t.Helper()
	data, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	cropped, err := png.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	full, err := pilot.Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if cropped.Bounds() != image.Rect(0, 0, xywh[2], xywh[3]) {
		t.Fatalf("invalid crop size: %v", cropped.Bounds())
	}
	for y := range xywh[3] {
		for x := range xywh[2] {
			a, b, c, d := cropped.At(x, y).RGBA()
			r, g, bl, alpha := full.At(x+xywh[0], y+xywh[1]).RGBA()
			if a != r || b != g || c != bl || d != alpha {
				t.Fatalf("crop pixel (%d,%d) differs from the document", x, y)
			}
		}
	}
}
