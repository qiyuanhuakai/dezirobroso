package petpack_test

import (
	"bytes"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pilot"
	"os"
	"path/filepath"
	"testing"
)

func TestMaskStack(t *testing.T) {
	const left = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	const cut = "ad7545fb-2ec7-4aed-ad81-4c4b6a8ba70d"
	const top = "aa7545fb-2ec7-4aed-ad81-4c4b6a8ba70f"
	rev, err := pilot.New().Revisions[0].RebuildDrawing(nil, []pilot.Layer{{ID: "bands", Marks: []pilot.Mark{
		{ID: "base", Stage: pilot.Base, Color: "#0000ff", Path: "M 10 10 L 80 10 L 80 90 L 10 90 Z"},
		{ID: "hole", Stage: pilot.Base, Color: "#00ff00", Path: "M 40 10 L 60 10 L 60 90 L 40 90 Z"},
		{ID: "paint", Stage: pilot.Base, Color: "#ff0000", Path: "M 10 10 L 90 10 L 90 90 L 10 90 Z"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{left, cut, top} {
		name := []string{"base", "hole", "paint"}[i]
		rev.MotionParts = append(rev.MotionParts, pilot.MotionPart{ID: id, Name: name, ExportEnabled: true, Marks: []string{name}})
	}
	rig := pilot.InochiRig{Parameters: []pilot.InochiParameter{{Name: "Slide", Translations: []pilot.InochiTranslation{{PartID: cut, Negative: []float32{-20, 0}, Positive: []float32{20, 0}}}}}}
	var out bytes.Buffer
	for _, bad := range [][]pilot.InochiMaskSource{
		{{Part: top, Mode: "Mask"}},
		{{Part: left, Mode: "bad"}},
		{{Part: cut, Mode: "DodgeMask"}, {Part: left, Mode: "Mask"}},
		{{Part: left, Mode: "Mask"}, {Part: left, Mode: "Mask"}},
		{{Part: "missing", Mode: "Mask"}},
	} {
		rig.Masks = map[string][]pilot.InochiMaskSource{top: bad}
		if _, err := pilot.WriteInochi(t.Context(), &out, rev, rig); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	rig.Masks = map[string][]pilot.InochiMaskSource{top: {{Part: left, Mode: "Mask"}, {Part: cut, Mode: "DodgeMask"}}}
	report, err := pilot.WriteInochi(t.Context(), &out, rev, rig)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Parts[2].Masks) != 2 {
		t.Fatal(report.Parts)
	}
	if os.Getenv("DEZIROBROSO_INOCHI_RUNTIME") == "" {
		return
	}
	path := filepath.Join(t.TempDir(), "mask.inp")
	if err = os.WriteFile(path, out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := inochi.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := inochi.Start(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b := r.Bounds
	t.Log(b, rev.Width, rev.Height)
	panX := 50 - float32(rev.Width)/2 - (b[0]+b[2])/2
	panY := 50 - float32(rev.Height)/2 - (b[1]+b[3])/2
	zoom := max(b[2]-b[0], b[3]-b[1]) / 80
	for _, v := range []float32{0, 1} {
		img, err := r.Render(inochi.Frame{Width: 240, Height: 240, PanX: panX, PanY: panY, Zoom: zoom, Pose: inochi.Pose{"Slide": {v, 0}}})
		if err != nil {
			t.Fatal(err)
		}
		mid := img.RGBAAt(120, 120)
		if img.RGBAAt(60, 120).R < 200 || img.RGBAAt(225, 120).A > 10 || v == 0 && mid.G < 200 || v == 1 && mid.R < 200 {
			t.Fatalf("Slide=%g pixels %v %v %v", v, img.RGBAAt(60, 120), mid, img.RGBAAt(225, 120))
		}
	}
}
