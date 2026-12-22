package pilot

import (
	"math"
	"testing"
)

func TestBrushTextureSpecLifecycleAndValidation(t *testing.T) {
	spec := &BrushTextureSpec{
		Kind:          BrushTexPencil,
		GrainScale:    3.5,
		ToothStrength: 0.8,
		BristleCount:  14,
		StreakFade:    0.5,
		Seed:          42,
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	cp := spec.Clone()
	if !spec.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	cp.Seed = 99
	if spec.Equal(cp) {
		t.Fatal("Equal should detect Seed change")
	}
	if (*BrushTextureSpec)(nil).Validate() != nil {
		t.Fatal("nil Validate should return nil")
	}
	if (*BrushTextureSpec)(nil).EvaluateCoverage(10, 10, 5, 0, 1, 0) != 1.0 {
		t.Fatal("nil EvaluateCoverage should return 1.0")
	}

	bad := []*BrushTextureSpec{
		{Kind: "oil"},
		{Kind: BrushTexPencil, GrainScale: 0.1},
		{Kind: BrushTexPencil, GrainScale: 100},
		{Kind: BrushTexPencil, ToothStrength: -0.1},
		{Kind: BrushTexPencil, ToothStrength: 1.5},
		{Kind: BrushTexPencil, BristleCount: 1},
		{Kind: BrushTexPencil, BristleCount: 100},
		{Kind: BrushTexPencil, StreakFade: -0.2},
		{Kind: BrushTexPencil, StreakFade: 1.2},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestBrushTextureEvaluateCoverageAllKindsAndPhysics(t *testing.T) {
	kinds := []string{
		BrushTexPencil,
		BrushTexCharcoal,
		BrushTexDryBristle,
		BrushTexCrayon,
		BrushTexChalk,
	}
	means := make(map[string]float64, len(kinds))

	for _, kind := range kinds {
		spec := &BrushTextureSpec{
			Kind:          kind,
			GrainScale:    3.0,
			ToothStrength: 0.85,
			BristleCount:  12,
			StreakFade:    0.85,
			Seed:          1234,
		}
		if err := spec.Validate(); err != nil {
			t.Fatalf("kind %s validate failed: %v", kind, err)
		}

		// Determinism & bounds check + higher pressure yields higher mean coverage.
		var sumLowP, sumHighP, sumStart, sumEnd float64
		const samples = 400
		for i := range samples {
			x := float64(i%20) * 2.3
			y := float64(i/20) * 2.3
			u := float64(i) * 0.75
			v := -0.9 + 1.8*float64(i%20)/19.0

			cLow := spec.EvaluateCoverage(x, y, u, v, 0.25, 0.1)
			cHigh := spec.EvaluateCoverage(x, y, u, v, 0.92, 0.1)
			cAgain := spec.EvaluateCoverage(x, y, u, v, 0.92, 0.1)
			if cHigh != cAgain {
				t.Fatalf("kind %s EvaluateCoverage not deterministic", kind)
			}
			if cLow < 0 || cLow > 1 || math.IsNaN(cLow) || cHigh < 0 || cHigh > 1 || math.IsNaN(cHigh) {
				t.Fatalf("kind %s coverage out of [0,1]: low=%g high=%g", kind, cLow, cHigh)
			}
			sumLowP += cLow
			sumHighP += cHigh

			cStart := spec.EvaluateCoverage(x, y, u, v, 0.75, 0.05)
			cEnd := spec.EvaluateCoverage(x, y, u, v, 0.75, 0.95)
			sumStart += cStart
			sumEnd += cEnd
		}
		meanLow := sumLowP / samples
		meanHigh := sumHighP / samples
		if !(meanHigh > meanLow+0.15) {
			t.Fatalf("kind %s expected high pressure mean (%g) > low pressure mean (%g) + 0.15", kind, meanHigh, meanLow)
		}
		meanStart := sumStart / samples
		meanEnd := sumEnd / samples
		if !(meanStart > meanEnd+0.10) {
			t.Fatalf("kind %s expected streak fade start (%g) > end (%g) + 0.10", kind, meanStart, meanEnd)
		}
		means[kind] = meanHigh
	}

	// Longitudinal coherence check for dry-bristle: consecutive steps along uPx vary less
	// than steps across vNorm (distinct bristle lanes).
	bristle := &BrushTextureSpec{
		Kind:          BrushTexDryBristle,
		GrainScale:    3.0,
		ToothStrength: 0.9,
		BristleCount:  10,
		Seed:          77,
	}
	var diffAlong, diffAcross float64
	for i := range 200 {
		u := float64(i) * 1.5
		v := -0.7 + 1.4*float64(i%10)/9.0
		c0 := bristle.EvaluateCoverage(50, 50, u, v, 0.65, 0.2)
		cU := bristle.EvaluateCoverage(50, 50, u+1.5, v, 0.65, 0.2)
		cV := bristle.EvaluateCoverage(50, 50, u, v+0.1, 0.65, 0.2)
		diffAlong += math.Abs(cU - c0)
		diffAcross += math.Abs(cV - c0)
	}
	if !(diffAlong*2.0 < diffAcross) {
		t.Fatalf("dry-bristle should be strongly coherent along uPx: diffAlong=%g diffAcross=%g", diffAlong, diffAcross)
	}
}

func TestPressureStrokeBrushTextureAndSpanLocalUV(t *testing.T) {
	ps := &PressureStroke{
		Brush:           PressureBrush,
		CoordinateSpace: "document",
		PressureMode:    "explicit",
		Sampling:        PressureSampling,
		MaxWidth:        20,
		BrushTexture: &BrushTextureSpec{
			Kind:          BrushTexCharcoal,
			GrainScale:    4.0,
			ToothStrength: 0.75,
			StreakFade:    0.5,
			Seed:          11,
		},
		Samples: []PressureSample{
			{10, 50, 0.5},
			{110, 50, 1.0},
		},
	}
	if err := ps.Validate(); err != nil {
		t.Fatalf("PressureStroke Validate failed: %v", err)
	}
	cp := ps.Clone()
	if !ps.Equal(cp) {
		t.Fatal("PressureStroke Clone should equal original")
	}
	cp.BrushTexture.Seed = 999
	if ps.Equal(cp) {
		t.Fatal("PressureStroke Equal must detect BrushTexture change")
	}

	// BrushTexture automatically generates along-stroke spans with UV axis metadata.
	path, spans, err := ps.outlineWithSpans()
	if err != nil {
		t.Fatalf("outlineWithSpans failed: %v", err)
	}
	if path == "" || len(spans) < 16 {
		t.Fatalf("expected valid path and along-stroke spans, got len=%d", len(spans))
	}
	first := spans[0]
	last := spans[len(spans)-1]
	if !(first.T == 0 && last.T == 1 && last.ArcStart > first.ArcStart && last.Pressure > first.Pressure) {
		t.Fatalf("unexpected span metadata: first=%+v last=%+v", first, last)
	}

	// Verify LocalUV along horizontal span (y=50, +x direction).
	mid := spans[len(spans)/2]
	cx := 0.5 * (mid.Start[0] + mid.End[0])
	cy := 0.5 * (mid.Start[1] + mid.End[1])
	uCenter, vCenter := mid.LocalUV(cx, cy)
	if math.Abs(vCenter) > 1e-6 {
		t.Fatalf("expected vNorm=0 on centerline, got %g", vCenter)
	}
	if uCenter <= mid.ArcStart {
		t.Fatalf("expected uPx > ArcStart (%g), got %g", mid.ArcStart, uCenter)
	}
	_, vEdge := mid.LocalUV(cx, cy+mid.HalfWidth)
	if math.Abs(vEdge-1.0) > 1e-6 {
		t.Fatalf("expected vNorm=1 at +HalfWidth, got %g", vEdge)
	}
	_, vNegEdge := mid.LocalUV(cx, cy-mid.HalfWidth)
	if math.Abs(vNegEdge+1.0) > 1e-6 {
		t.Fatalf("expected vNorm=-1 at -HalfWidth, got %g", vNegEdge)
	}

	// Invalid BrushTexture fails PressureStroke validation.
	bad := ps.Clone()
	bad.BrushTexture.Kind = "invalid"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for invalid PressureStroke.BrushTexture")
	}
}

func TestPatternFillDirectionalScreentoneRamp(t *testing.T) {
	// Zero ramp preserves exact existing behavior.
	plain := &PatternFill{
		Kind:       PatternScreentone,
		TileWidth:  8,
		TileHeight: 8,
		Foreground: "#000000",
		Background: "#ffffff",
		Density:    0.5,
	}
	ppPlain, err := plain.PreparePattern(nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ppPlain.rampEnabled {
		t.Fatal("expected rampEnabled=false when RampStart==0 && RampEnd==0")
	}

	// Screentone, dots, and stripes graduate density cleanly from RampStart (high) to RampEnd (low) along +X.
	for _, kind := range []string{PatternScreentone, PatternDots, PatternStripes} {
		p := &PatternFill{
			Kind:       kind,
			TileWidth:  8,
			TileHeight: 8,
			Foreground: "#000000",
			Background: "#ffffff",
			RampStart:  0.85,
			RampEnd:    0.08,
			RampSpan:   128,
			RampAngle:  0,
		}
		if err := p.Validate(); err != nil {
			t.Fatalf("kind %s ramp validate failed: %v", kind, err)
		}
		cp := p.Clone()
		if !p.Equal(cp) {
			t.Fatalf("kind %s Clone should preserve ramp fields", kind)
		}
		cp.RampEnd = 0.2
		if p.Equal(cp) {
			t.Fatalf("kind %s Equal must detect ramp field change", kind)
		}

		pp, err := p.PreparePattern(nil, 1)
		if err != nil {
			t.Fatalf("kind %s PreparePattern failed: %v", kind, err)
		}
		if !pp.rampEnabled {
			t.Fatalf("kind %s expected rampEnabled=true", kind)
		}

		// Measure average ink darkness in left band (x=0..23) vs middle (x=52..75) vs right (x=104..127).
		avgInk := func(x0, x1 int) float64 {
			var sum float64
			var count int
			for y := range 32 {
				for x := x0; x < x1; x++ {
					c := pp.Sample(x, y)
					// Foreground is black (0), background is white (65535), so ink = 1 - R/65535.
					sum += 1.0 - float64(c.R)/65535.0
					count++
				}
			}
			return sum / float64(count)
		}
		left := avgInk(0, 24)
		mid := avgInk(52, 76)
		right := avgInk(104, 128)
		if !(left > mid+0.15 && mid > right+0.15) {
			t.Fatalf("kind %s expected monotonic ramp left(%g) > mid(%g) > right(%g)", kind, left, mid, right)
		}
	}

	// Default RampSpan = TileHeight * 4 and Transform updates RampSpan & RampAngle.
	pDef := &PatternFill{
		Kind:       PatternScreentone,
		TileWidth:  10,
		TileHeight: 10,
		RampStart:  0.8,
		RampEnd:    0.1,
		RampAngle:  90,
	}
	tr := pDef.Transform(nil, 2.0, 45, "")
	if tr.RampAngle != 135 {
		t.Fatalf("expected transformed RampAngle=135, got %g", tr.RampAngle)
	}
	if _, err := pDef.PreparePattern(nil, 1); err != nil {
		t.Fatalf("default RampSpan PreparePattern failed: %v", err)
	}

	// Invalid ramp parameters rejected.
	if err := (&PatternFill{Kind: PatternScreentone, TileWidth: 8, TileHeight: 8, RampStart: 1.5}).Validate(); err == nil {
		t.Fatal("expected error for RampStart > 1")
	}
	if err := (&PatternFill{Kind: PatternScreentone, TileWidth: 8, TileHeight: 8, RampEnd: -0.1}).Validate(); err == nil {
		t.Fatal("expected error for RampEnd < 0")
	}
	if err := (&PatternFill{Kind: PatternScreentone, TileWidth: 8, TileHeight: 8, RampAngle: 500}).Validate(); err == nil {
		t.Fatal("expected error for RampAngle out of range")
	}
}
