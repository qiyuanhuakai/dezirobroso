package inochi

import (
	"bytes"
	"dezirobroso/internal/pilot"
	"os"
	"testing"
)

// Exercise the real authoring -> INP -> edit -> official SDK path without private assets.
func TestWorkbenchRoundtrip(t *testing.T) {
	rev, err := pilot.New().Revisions[0].RebuildDrawing(nil, []pilot.Layer{{ID: "cloth", Marks: []pilot.Mark{{ID: "panel", Stage: pilot.Base, Color: "#c87e90", Path: "M 25 25 L 125 25 L 125 145 L 25 145 Z"}}}})
	if err != nil {
		t.Fatal(err)
	}
	const uuid = "50cb0e99-01f8-5fb3-bfda-3b5248490eb3"
	rev.MotionParts = []pilot.MotionPart{{ID: uuid, Name: "衣片", ExportEnabled: true, Marks: []string{"panel"}}}
	var b bytes.Buffer
	rig := pilot.InochiRig{Parameters: []pilot.InochiParameter{{Name: "Slide", Translations: []pilot.InochiTranslation{{PartID: uuid, Negative: []float32{-15, 0}, Positive: []float32{15, 0}}}}}}
	if _, err = pilot.WriteInochi(t.Context(), &b, rev, rig); err != nil {
		t.Fatal(err)
	}
	m, err := Decode(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tree, err := m.Tree()
	if err != nil {
		t.Fatal(err)
	}
	var part *Node
	for _, n := range tree.Flatten() {
		if n.Type == "Part" {
			part = n
			break
		}
	}
	if part == nil {
		t.Fatal("no mesh")
	}
	candidate, err := m.CheckedApply(Recipe{Base: m.Hash, Changes: []Change{{Node: part.ID, Field: "grid", Grid: [2]int{4, 5}}}})
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DEZIROBROSO_INOCHI_RUNTIME") == "" {
		return
	}
	var initial []byte
	for _, model := range []*Model{m, candidate} {
		r, err := Start(t.Context(), model)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		f := Frame{Width: 512, Height: 512, Delta: 1.0 / 60}
		neutral, err := r.Render(f)
		if err != nil {
			t.Fatal(err)
		}
		if initial != nil {
			changed := 0
			for i, x := range initial {
				if d := int(x) - int(neutral.Pix[i]); d > 2 || d < -2 {
					changed++
				}
			}
			if changed > len(initial)/100 {
				t.Fatalf("grid changed reference appearance: %d", changed)
			}
		}
		initial = neutral.Pix
		f.Pose = Pose{"Slide": {1, 0}}
		moved, err := r.Render(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(neutral.Pix, moved.Pix) {
			t.Fatal("exported binding had no effect")
		}
	}
}
