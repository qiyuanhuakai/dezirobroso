package pilot

import (
	"math"
	"strings"
	"testing"
)

func TestArtBrushSpecLifecycleAndValidation(t *testing.T) {
	spec := &ArtBrushSpec{
		Path:          "M 10 80 Q 110 20 210 80",
		SymbolID:      "leaf-motif",
		Mode:          ArtBrushRepeat,
		Width:         24,
		FlipNormal:    true,
		PressureWidth: []float64{0.4, 1.0, 0.4},
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	cp := spec.Clone()
	if !spec.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	cp.PressureWidth[0] = 0.8
	if spec.Equal(cp) {
		t.Fatal("Clone must deep-copy PressureWidth")
	}
	tr, err := spec.Transform(func(x, y float64) (float64, float64) { return x + 20, y + 10 }, 1.5)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if tr.Width != 36 {
		t.Fatalf("expected scaled Width=36, got %g", tr.Width)
	}

	bad := []*ArtBrushSpec{
		{Path: "", SymbolID: "s"},
		{Path: "BAD", SymbolID: "s"},
		{Path: "M 0 0 L 10 0", SymbolID: ""},
		{Path: "M 0 0 L 10 0", SymbolID: "s", Mode: "mirror"},
		{Path: "M 0 0 L 10 0", SymbolID: "s", Width: -5},
		{Path: "M 0 0 L 10 0", SymbolID: "s", PressureWidth: []float64{1}},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestCompileArtBrushPathsStretchAndRepeat(t *testing.T) {
	// Diamond leaf symbol + center vein inside [0,40] x [0,20].
	symPaths := []string{
		"M 0 10 L 20 0 L 40 10 L 20 20 Z",
		"M 4 10 L 36 10",
	}
	b0, err := PathBounds(symPaths[0])
	if err != nil {
		t.Fatal(err)
	}

	// Stretch mode along an upward arch curve.
	stretchSpec := &ArtBrushSpec{
		Path:     "M 20 120 Q 120 20 220 120",
		SymbolID: "leaf",
		Mode:     ArtBrushStretch,
		Width:    24,
	}
	outStretch, err := CompileArtBrushPaths(stretchSpec, symPaths, b0)
	if err != nil {
		t.Fatalf("CompileArtBrushPaths stretch failed: %v", err)
	}
	if len(outStretch) != len(symPaths) {
		t.Fatalf("expected %d output paths, got %d", len(symPaths), len(outStretch))
	}
	if !strings.HasSuffix(outStretch[0], " Z") {
		t.Fatalf("expected closed leaf outline in stretch output")
	}
	if strings.Contains(outStretch[1], " Z") {
		t.Fatalf("expected open vein path in stretch output")
	}
	bentBounds, err := PathBounds(outStretch[0])
	if err != nil {
		t.Fatal(err)
	}
	// Arch peak rises to ~y=70, so deformed leaf must bend well above y=95 and span ~200px wide.
	if bentBounds.MinY >= 85 || bentBounds.Width < 180 {
		t.Fatalf("expected leaf to stretch and bend along arch, got bounds %+v", bentBounds)
	}

	// Repeat mode along a 240px straight horizontal line with 20px width -> natural tile width = 40px -> 6 tiles!
	repeatSpec := &ArtBrushSpec{
		Path:     "M 0 50 L 240 50",
		SymbolID: "leaf",
		Mode:     ArtBrushRepeat,
		Width:    20,
	}
	outRepeat, err := CompileArtBrushPaths(repeatSpec, symPaths, b0)
	if err != nil {
		t.Fatalf("CompileArtBrushPaths repeat failed: %v", err)
	}
	if got := strings.Count(outRepeat[0], " Z"); got != 6 {
		t.Fatalf("expected 6 repeated closed tiles along 240px path, got %d", got)
	}
	repBounds, err := PathBounds(outRepeat[0])
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(repBounds.MinX-0) > 1.5 || math.Abs(repBounds.MaxX-240) > 1.5 || math.Abs(repBounds.Height-20) > 1.5 {
		t.Fatalf("unexpected repeat bounds: %+v", repBounds)
	}

	// FlipNormal mirrors asymmetric symbol across the spine.
	asymSym := []string{"M 0 0 L 40 0 L 40 10 L 0 10 Z"}
	asymBounds := BoundsInfo{MinX: 0, MinY: 0, MaxX: 40, MaxY: 20, Width: 40, Height: 20}
	normSpec := &ArtBrushSpec{Path: "M 0 100 L 100 100", SymbolID: "asym", Mode: ArtBrushStretch, Width: 20}
	flipSpec := normSpec.Clone()
	flipSpec.FlipNormal = true
	pNorm, err := CompileArtBrushPaths(normSpec, asymSym, asymBounds)
	if err != nil {
		t.Fatal(err)
	}
	pFlip, err := CompileArtBrushPaths(flipSpec, asymSym, asymBounds)
	if err != nil {
		t.Fatal(err)
	}
	bNorm, _ := PathBounds(pNorm[0])
	bFlip, _ := PathBounds(pFlip[0])
	if !(bNorm.Centroid[1] < 100 && bFlip.Centroid[1] > 100) {
		t.Fatalf("FlipNormal should mirror across y=100: norm=%g flip=%g", bNorm.Centroid[1], bFlip.Centroid[1])
	}
}
