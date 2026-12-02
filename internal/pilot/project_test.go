package pilot

import (
	"bytes"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFringeEditAfterReopen(t *testing.T) {
	p := New()
	initial := p.Revisions[0]
	start := renderTest(t, initial)
	path := filepath.Join(t.TempDir(), "project.json")
	if err := p.Save(path); err != nil {
		t.Fatal(err)
	}
	p, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetFringe(28); err != nil {
		t.Fatal(err)
	}
	current, err := p.Find("")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"fringe-fill", "fringe-crown-light", "fringe-side-shadow", "fringe-tip-shadow",
		"fringe-ribbon", "fringe-part-line", "fringe-sweep-line", "fringe-line"}
	if !slices.Equal(current.Edit.Recomputed, want) {
		t.Fatalf("dependents = %v, want %v", current.Edit.Recomputed, want)
	}
	for i, op := range initial.Frozen {
		if changed := !op.Equal(current.Frozen[i]); changed != slices.Contains(want, op.ID) {
			t.Errorf("unexpected change status %t for %s", changed, op.ID)
		}
		if op.ID == "fringe-tip-shadow" && op.Path == current.Frozen[i].Path {
			t.Error("shadow guide did not follow the new shape")
		}
	}
	end := renderTest(t, current)
	oldFringe, err := Render(initial, "full", "fringe")
	if err != nil {
		t.Fatal(err)
	}
	newFringe, err := Render(current, "full", "fringe")
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	editArea := image.Rect(225, 155, 392, 270)
	for y := range Height {
		for x := range Width {
			before, after := start.NRGBAAt(x, y), end.NRGBAAt(x, y)
			if before == after {
				continue
			}
			changed++
			if oldFringe.NRGBAAt(x, y).A == 0 && newFringe.NRGBAAt(x, y).A == 0 {
				t.Fatalf("pixel (%d, %d) changed outside fringe coverage", x, y)
			}
			if !image.Pt(x, y).In(editArea) &&
				(!withinOne(before.R, after.R) || !withinOne(before.G, after.G) ||
					!withinOne(before.B, after.B) || !withinOne(before.A, after.A)) {
				t.Fatalf("pixel (%d, %d) changed more than 1/255 outside the tips", x, y)
			}
		}
	}
	if changed == 0 {
		t.Fatal("edit had no visual effect")
	}
	if !bytes.Equal(start.Pix, renderTest(t, p.Revisions[0]).Pix) {
		t.Fatal("historical replay changed after editing")
	}
}

func withinOne(a, b uint8) bool {
	difference := int(a) - int(b)
	return difference >= -1 && difference <= 1
}

func TestStaleHistoryAndManualOverride(t *testing.T) {
	p := New()
	if err := p.RetouchShade("fringe-tip-shadow", "M 270 189 Q 300 205 352 231 L 335 244 L 270 222 Z"); err != nil {
		t.Fatal(err)
	}
	retouch := p.Revisions[1]
	if err := p.SetFringe(28); err == nil || !strings.Contains(err.Error(), "E_OVERRIDE_CONFLICT") {
		t.Fatalf("expected override conflict, got %v", err)
	}
	if p.Current != retouch.ID || len(p.Revisions) != 2 {
		t.Fatal("conflict committed a revision")
	}
	if err := p.SetIris("right", "#a15f44"); err != nil {
		t.Fatal(err)
	}
	current := p.Revisions[2]
	for i, op := range retouch.Frozen {
		if !op.Equal(current.Frozen[i]) && op.ID != "right-eye-iris" {
			t.Errorf("recolor changed %s", op.ID)
		}
	}
	p.Revisions[1].Frozen = slices.Clone(retouch.Frozen)
	p.Revisions[1].Frozen[0].Path = ""
	historical, err := p.Find(retouch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(historical, "full", ""); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale historical render returned %v", err)
	}
	renderTest(t, current)
}

func renderTest(t *testing.T, rev Revision) *image.NRGBA {
	t.Helper()
	img, err := Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	return img
}
