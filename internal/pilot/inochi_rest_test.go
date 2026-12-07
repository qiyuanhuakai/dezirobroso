package pilot

import (
	"bytes"
	"testing"
)

func TestRigRegistrationAndStableIDs(t *testing.T) {
	const id = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	rev := New().Revisions[0]
	rev.MotionParts = []MotionPart{{ID: id, Name: "Eye", ExportEnabled: true, Marks: []string{"left-eye-white"}}}
	rig := InochiRig{Parameters: []InochiParameter{
		{Name: "Blink", Channels: []InochiChannel{{PartID: id, Property: "opacity", Values: []float32{1, 1, 0}}}},
		{Name: "Sway", Channels: []InochiChannel{{PartID: id, Property: "rotate_z", Values: []float32{-.1, 0, .1}}}},
	}, Pendulums: []InochiPendulum{{ID: "swing", Name: "test", Parent: "root", Parameter: "Sway", Anchor: []float32{10, 20}, Length: 30, Damping: .5, Gain: 2}}}
	saved, err := rev.BindInochiRig(t.Context(), rig)
	if err != nil {
		t.Fatal(err)
	}
	layout, _ := rev.resolveMotion()
	a, err := rev.compileScene(layout, *saved, 1)
	if err != nil {
		t.Fatal(err)
	}
	saved.Parameters[1].Name = "Rename"
	saved.Parameters[1], saved.Parameters[0] = saved.Parameters[0], saved.Parameters[1]
	b, err := rev.compileScene(layout, *saved, 2)
	if err != nil {
		t.Fatal(err)
	}
	if a.parameters[1].ID != b.parameters[0].ID || b.root.Children[0].Param != a.parameters[1].ID || b.root.Children[0].Length != 60 {
		t.Fatal("unstable IDs or physics")
	}
	for i := range rev.Layers {
		for j, m := range rev.Layers[i].Marks {
			if m.ID == "left-eye-white" {
				rev.Layers[i].Marks[j].Color = "#ccffff"
			}
		}
	}
	rev, err = rev.RebuildDrawing(rev.Shapes, rev.Layers)
	if err != nil {
		t.Fatal(err)
	}
	rev.Rig = saved
	if err = rev.Validate(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	report, err := WriteInochiAtScale(t.Context(), &out, rev, *saved, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	bounds := saved.Rest[id].rect(2)
	if report.Parts[0].Bounds != [4]int{bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()} {
		t.Fatal("crop drift")
	}
	rev.Frozen[layout.drawings[0].indices[0]].Path += " "
	if rev.checkRest(layout, *saved) == nil {
		t.Fatal("geometry change was accepted")
	}
}
