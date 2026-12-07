package pilot

import (
	"bytes"
	"strings"
	"testing"
)

func TestAlternateLayer(t *testing.T) {
	rev, err := New().Revisions[0].RebuildDrawing(map[string]Shape{}, []Layer{
		{ID: "hand", Name: "Hand", Marks: []Mark{{ID: "palm", Stage: Base, Color: "#123456", Path: "M 10 10 L 30 10 L 30 30 L 10 30 Z"}}},
		{ID: "wave", Name: "Wave", Alternate: true, Marks: []Mark{{ID: "fingers", Stage: Base, Color: "#ff6600", Path: "M 40 10 L 60 10 L 60 30 L 40 30 Z"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "wave"} {
		img, err := RenderDrawingAtScale(t.Context(), rev, id, 1)
		if err != nil {
			t.Fatal(err)
		}
		if (img.NRGBAAt(50, 20).A > 0) != (id == "wave") || (img.NRGBAAt(20, 20).A > 0) != (id == "") {
			t.Fatal("composite or individual visibility", id)
		}
		var out bytes.Buffer
		if _, err = WriteSVG(t.Context(), &out, rev, id, SVGStrictVector); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), `data-mark-id="fingers"`) || strings.Contains(out.String(), `style="display:none"`) != (id == "") {
			t.Fatal("SVG lost alternate art or visibility")
		}
	}
}
