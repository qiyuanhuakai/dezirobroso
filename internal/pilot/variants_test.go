package pilot

import (
	"bytes"
	"strings"
	"testing"
)

func TestVariantSwapAndSVGMetadata(t *testing.T) {
	rev, err := New().Revisions[0].RebuildDrawing(map[string]Shape{}, []Layer{
		{
			ID: "hand-default", Name: "Default Hand",
			VariantGroup: "left-hand", VariantName: "default",
			Marks: []Mark{{ID: "palm-def", Stage: Base, Color: "#ff0000", Path: "M 10 10 L 30 10 L 30 30 L 10 30 Z"}},
		},
		{
			ID: "hand-heart", Name: "Heart Hand",
			Alternate: true, VariantGroup: "left-hand", VariantName: "heart",
			Marks: []Mark{{ID: "palm-heart", Stage: Base, Color: "#00ff00", Path: "M 50 10 L 70 10 L 70 30 L 50 30 Z"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := rev.ValidateVariants(); err != nil {
		t.Fatal(err)
	}
	cat := rev.VariantCatalog()
	if len(cat.Groups) != 1 || cat.Groups[0].Default != "default" || len(cat.Groups[0].Options) != 2 {
		t.Fatalf("unexpected catalog: %+v", cat)
	}

	// Default composite shows hand-default (red at 20,20) and hides hand-heart (60,20)
	imgDef, err := RenderDrawingAtScale(t.Context(), rev, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if imgDef.NRGBAAt(20, 20).A == 0 || imgDef.NRGBAAt(60, 20).A != 0 {
		t.Fatalf("default variant visibility wrong: defA=%d heartA=%d", imgDef.NRGBAAt(20, 20).A, imgDef.NRGBAAt(60, 20).A)
	}

	// Swapped composite shows hand-heart (green at 60,20) and hides hand-default (20,20)
	sel, err := ParseVariantSelection("left-hand=heart")
	if err != nil {
		t.Fatal(err)
	}
	swapped, err := rev.ApplyVariants(sel)
	if err != nil {
		t.Fatal(err)
	}
	imgHeart, err := RenderDrawingAtScale(t.Context(), swapped, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if imgHeart.NRGBAAt(20, 20).A != 0 || imgHeart.NRGBAAt(60, 20).A == 0 {
		t.Fatalf("swapped variant visibility wrong: defA=%d heartA=%d", imgHeart.NRGBAAt(20, 20).A, imgHeart.NRGBAAt(60, 20).A)
	}

	// SVG preserves variant metadata attributes and toggles display:none on the inactive option
	var svgBuf bytes.Buffer
	if _, err := WriteSVG(t.Context(), &svgBuf, swapped, "", SVGStrictVector); err != nil {
		t.Fatal(err)
	}
	svg := svgBuf.String()
	if !strings.Contains(svg, `data-variant-group="left-hand"`) || !strings.Contains(svg, `data-variant-name="heart"`) {
		t.Fatalf("SVG missing variant metadata attributes:\n%s", svg)
	}
	if !strings.Contains(svg, `data-layer-id="hand-default" aria-label="Default Hand" data-variant-group="left-hand" data-variant-name="default" style="display:none"`) {
		t.Fatalf("SVG did not hide swapped-out default layer:\n%s", svg)
	}
}
