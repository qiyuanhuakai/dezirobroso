package pilot

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

func f64ptr(v float64) *float64 { return &v }

func TestV0415DryPathBrushFeaturesDeterminismAndValidation(t *testing.T) {
	if MaxDryGrains != 8192 {
		t.Fatalf("MaxDryGrains = %d, want 8192", MaxDryGrains)
	}
	if DryPathGenerator != "dry-path.v1" {
		t.Fatalf("DryPathGenerator = %q, want dry-path.v1", DryPathGenerator)
	}

	// Horizontal line with TangentAlign, FiberAspect, PressureWidth, HueJitter, ValueJitter.
	brush := DryBrush{
		Generator:       DryPathGenerator,
		Random:          DryRandom,
		CoordinateSpace: "document",
		Seed:            4242,
		Epoch:           1,
		GrainsPerStamp:  4,
		Diameter:        2.0,
		Opacity:         40000,
		Path:            "M 10 20 L 90 20",
		Spacing:         8.0,
		Spread:          4.0,
		TangentAlign:    true,
		FiberAspect:     2.5,
		PressureWidth:   []float64{0.2, 1.4, 0.2},
		HueJitter:       30.0,
		ValueJitter:     0.25,
	}
	if !brush.Available() {
		t.Fatal("dry-path.v1 must report Available() == true")
	}
	grains, err := brush.freeze("stroke-1")
	if err != nil {
		t.Fatalf("freeze dry-path.v1: %v", err)
	}
	// Length = 80, spacing = 8 => 11 stations * 4 grains = 44 grains.
	if len(grains) != 44 {
		t.Fatalf("expected 44 grains, got %d", len(grains))
	}
	// Determinism: freezing again produces bit-for-bit identical grains.
	grains2, err := brush.freeze("stroke-1")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(grains, grains2) {
		t.Fatal("dry-path.v1 freeze is not deterministic")
	}
	if err := brush.checkFrozen(grains); err != nil {
		t.Fatalf("checkFrozen rejected valid dry-path grains: %v", err)
	}

	// Verify PressureWidth modulation: middle station (station 5, t=0.5, mult=1.4)
	// must have larger mean grain radius than start/end stations (mult=0.2).
	meanRadius := func(station int) float64 {
		var sum float64
		for s := range brush.GrainsPerStamp {
			sum += float64(grains[station*brush.GrainsPerStamp+s].Radius)
		}
		return sum / float64(brush.GrainsPerStamp)
	}
	rStart, rMid, rEnd := meanRadius(0), meanRadius(5), meanRadius(10)
	if !(rMid > rStart*3 && rMid > rEnd*3) {
		t.Fatalf("PressureWidth did not modulate diameter: start=%.1f mid=%.1f end=%.1f", rStart, rMid, rEnd)
	}

	// Verify TangentAlign on horizontal path (angle=0) and vertical path (angle=90) with FiberAngle offset.
	for _, g := range grains {
		if g.Angle != 0 {
			t.Fatalf("horizontal path grain angle = %d, want 0", g.Angle)
		}
		wantRX := int32(math.Round(float64(g.Radius) * brush.FiberAspect))
		if g.RadiusX != wantRX || g.RadiusY != 0 {
			t.Fatalf("fiber radii mismatch: got (%d, %d) want (%d, 0)", g.RadiusX, g.RadiusY, wantRX)
		}
	}
	// Verify HueJitter and ValueJitter produced non-zero shifts within configured bounds.
	hasHue, hasVal := false, false
	for _, g := range grains {
		if g.HueShift != 0 {
			hasHue = true
		}
		if g.ValShift != 0 {
			hasVal = true
		}
		if math.Abs(float64(g.HueShift)/16.0) > brush.HueJitter+0.1 {
			t.Fatalf("HueShift %d exceeds jitter %g deg", g.HueShift, brush.HueJitter)
		}
		if math.Abs(float64(g.ValShift)/256.0) > brush.ValueJitter+0.01 {
			t.Fatalf("ValShift %d exceeds jitter %g", g.ValShift, brush.ValueJitter)
		}
	}
	if !hasHue || !hasVal {
		t.Fatalf("expected non-zero jitter values across 44 grains: hasHue=%v hasVal=%v", hasHue, hasVal)
	}

	// Vertical path + FiberAngle offset of -15 deg => 90 - 15 = 75 deg.
	vert := brush
	vert.Path = "M 20 10 L 20 50"
	vert.FiberAngle = f64ptr(-15.0)
	vGrains, err := vert.freeze("stroke-v")
	if err != nil {
		t.Fatal(err)
	}
	if vGrains[0].Angle != 75*dryGrid {
		t.Fatalf("vertical path + -15 offset angle = %d, want %d", vGrains[0].Angle, 75*dryGrid)
	}

	// Closed cubic Bézier path with default spacing (max(1.0, Diameter*1.25)) and Spread=0.
	closedBrush := DryBrush{
		Generator:       DryPathGenerator,
		Random:          DryRandom,
		CoordinateSpace: "document",
		Seed:            99,
		GrainsPerStamp:  1,
		Diameter:        1.6, // default spacing = 2.0
		Opacity:         32000,
		Path:            "M 20 20 C 40 10 60 30 80 20 L 80 50 Z",
		Spread:          0,
		TangentAlign:    true,
		FiberAspect:     2.0,
	}
	cGrains, err := closedBrush.freeze("closed")
	if err != nil {
		t.Fatalf("closed cubic path freeze failed: %v", err)
	}
	if len(cGrains) < 50 {
		t.Fatalf("expected many stations along closed cubic path, got %d", len(cGrains))
	}
	if err := closedBrush.checkFrozen(cGrains); err != nil {
		t.Fatalf("closed path checkFrozen failed: %v", err)
	}

	// End-to-end Revision build, Validate, Render, and retired generator replay.
	rev := Revision{
		ID:      "r001",
		Width:   120,
		Height:  80,
		Profile: RenderProfile,
		Brief:   Brief{Title: "dry-path", Prompt: "test dry-path"},
	}
	mark := Mark{ID: "dry-stroke", Stage: Shade, Color: "#335577", Dry: &brush}
	rev, err = rev.RebuildDrawing(nil, []Layer{{ID: "l1", Name: "DryPath", Marks: []Mark{mark}}})
	if err != nil {
		t.Fatalf("RebuildDrawing dry-path: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("Validate dry-path: %v", err)
	}
	img1, err := Render(rev, "full", "")
	if err != nil {
		t.Fatalf("Render dry-path: %v", err)
	}
	nonZero := 0
	for i := 3; i < len(img1.Pix); i += 4 {
		if img1.Pix[i] > 0 {
			nonZero++
		}
	}
	if nonZero < 50 {
		t.Fatalf("dry-path rendered too few pixels: %d", nonZero)
	}

	// Retired path generator replays frozen grains identically.
	retiredBrush := brush
	retiredBrush.Generator = "dry-path.retired"
	rev.Layers[0].Marks[0].Dry = &retiredBrush
	rev.Frozen[0], err = bindOperation(rev, rev.Layers[0].Marks[0], rev.Frozen[0])
	if err != nil {
		t.Fatalf("bindOperation retired dry-path: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("Validate retired dry-path: %v", err)
	}
	imgRetired, err := Render(rev, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(img1.Pix, imgRetired.Pix) {
		t.Fatal("retired dry-path generator changed rendered pixels")
	}

	// Validation error cases.
	badCases := []struct {
		name string
		mod  func(*DryBrush)
	}{
		{"empty path", func(b *DryBrush) { b.Path = "" }},
		{"bad path syntax", func(b *DryBrush) { b.Path = "X 1 2" }},
		{"zero length path", func(b *DryBrush) { b.Path = "M 10 10 L 10 10" }},
		{"centers mixed", func(b *DryBrush) { b.Centers = []DryCenter{{ID: "a", X: 1, Y: 1, Spread: 2}} }},
		{"grains 0", func(b *DryBrush) { b.GrainsPerStamp = 0 }},
		{"grains 65", func(b *DryBrush) { b.GrainsPerStamp = 65 }},
		{"spacing too small", func(b *DryBrush) { b.Spacing = 0.25 }},
		{"spacing too big", func(b *DryBrush) { b.Spacing = 65 }},
		{"spread negative", func(b *DryBrush) { b.Spread = -1 }},
		{"spread too big", func(b *DryBrush) { b.Spread = 65 }},
		{"fiber axis set", func(b *DryBrush) { b.FiberAxis = "horizontal" }},
		{"fiber aspect too small", func(b *DryBrush) { b.FiberAspect = 1.1 }},
		{"fiber angle out of range", func(b *DryBrush) { b.FiberAngle = f64ptr(181) }},
		{"pressure width len 1", func(b *DryBrush) { b.PressureWidth = []float64{1.0} }},
		{"pressure width out of range", func(b *DryBrush) { b.PressureWidth = []float64{0.01, 1.0} }},
		{"hue jitter too high", func(b *DryBrush) { b.HueJitter = 61 }},
		{"value jitter too high", func(b *DryBrush) { b.ValueJitter = 0.5 }},
		{"over 8192 budget", func(b *DryBrush) {
			b.Path = "M 0 0 L 1000 0"
			b.Spacing = 0.5
			b.GrainsPerStamp = 10
		}},
		{"path field on dry-grain.v1", func(b *DryBrush) {
			b.Generator = DryGenerator
			b.Centers = []DryCenter{{ID: "c", X: 10, Y: 10, Spread: 2}}
		}},
	}
	for _, tc := range badCases {
		b := brush
		tc.mod(&b)
		if err := b.ValidateForEditing(); err == nil {
			t.Fatalf("bad case %q unexpectedly passed ValidateForEditing", tc.name)
		}
	}

	// checkFrozen rejects tampered grain metadata.
	tampered := slices.Clone(grains)
	tampered[0].HueShift = 3000
	if err := brush.checkFrozen(tampered); err == nil {
		t.Fatal("checkFrozen accepted out-of-range HueShift")
	}
	tampered = slices.Clone(grains)
	tampered[0].CenterID = "wrong"
	if err := brush.checkFrozen(tampered); err == nil {
		t.Fatal("checkFrozen accepted wrong CenterID")
	}
}

func TestV0415ApplyDryGrainJitter(t *testing.T) {
	// Zero shift is an exact no-op.
	r, g, b := ApplyDryGrainJitter(12345, 23456, 34567, DryGrain{})
	if r != 12345 || g != 23456 || b != 34567 {
		t.Fatalf("zero jitter mutated RGB: got (%d, %d, %d)", r, g, b)
	}

	// +120 deg hue shift turns pure red into pure green.
	r, g, b = ApplyDryGrainJitter(65535, 0, 0, DryGrain{HueShift: 120 * 16})
	if r != 0 || g != 65535 || b != 0 {
		t.Fatalf("+120 deg red = (%d, %d, %d), want (0, 65535, 0)", r, g, b)
	}

	// -120 deg hue shift turns pure red into pure blue.
	r, g, b = ApplyDryGrainJitter(65535, 0, 0, DryGrain{HueShift: -120 * 16})
	if r != 0 || g != 0 || b != 65535 {
		t.Fatalf("-120 deg red = (%d, %d, %d), want (0, 0, 65535)", r, g, b)
	}

	// Value shift -0.5 halves white to mid-gray.
	r, g, b = ApplyDryGrainJitter(65535, 65535, 65535, DryGrain{ValShift: -128})
	if math.Abs(float64(r)-32768) > 2 || r != g || g != b {
		t.Fatalf("-0.5 val on white = (%d, %d, %d), want ~32768", r, g, b)
	}

	// Value shift clamps cleanly at 0 and 65535.
	r, g, b = ApplyDryGrainJitter(65535, 65535, 65535, DryGrain{ValShift: 100})
	if r != 65535 || g != 65535 || b != 65535 {
		t.Fatalf("upper clamp failed: (%d, %d, %d)", r, g, b)
	}
	r, g, b = ApplyDryGrainJitter(0, 0, 0, DryGrain{ValShift: -100})
	if r != 0 || g != 0 || b != 0 {
		t.Fatalf("lower clamp failed: (%d, %d, %d)", r, g, b)
	}
}

func TestV0415TransformDryBrush(t *testing.T) {
	if out, err := TransformDryBrush(nil, nil, 1, 0, ""); out != nil || err != nil {
		t.Fatalf("nil transform = (%v, %v), want (nil, nil)", out, err)
	}

	// Transform dry-path.v1 with translation + scaling + rotation + flip.
	b := &DryBrush{
		Generator:       DryPathGenerator,
		Random:          DryRandom,
		CoordinateSpace: "document",
		Seed:            7,
		GrainsPerStamp:  2,
		Diameter:        1.5,
		Opacity:         30000,
		Path:            "M 10 20 L 30 20",
		Spacing:         4,
		Spread:          3,
		TangentAlign:    true,
		FiberAspect:     2.0,
		FiberAngle:      f64ptr(15.0),
		PressureWidth:   []float64{0.5, 1.0},
	}
	// Translate (+5, +10) and scale x2.
	tr, err := TransformDryBrush(b, func(x, y float64) (float64, float64) {
		return x*2 + 5, y*2 + 10
	}, 2.0, 0, "")
	if err != nil {
		t.Fatalf("TransformDryBrush path scale: %v", err)
	}
	if tr.Diameter != 3.0 || tr.Spacing != 8.0 || tr.Spread != 6.0 {
		t.Fatalf("scaled dry-path dims = (d=%g, sp=%g, spr=%g), want (3, 8, 6)", tr.Diameter, tr.Spacing, tr.Spread)
	}
	if *tr.FiberAngle != 15.0 {
		t.Fatalf("relative FiberAngle changed on scale: %g", *tr.FiberAngle)
	}
	if tr.Path != "M 25 50 L 65 50" {
		t.Fatalf("transformed path = %q, want M 25 50 L 65 50", tr.Path)
	}

	// Flip horizontally: TangentAlign relative FiberAngle negates (+15 -> -15).
	flipped, err := TransformDryBrush(b, func(x, y float64) (float64, float64) {
		return 100 - x, y
	}, 1.0, 0, "horizontal")
	if err != nil {
		t.Fatal(err)
	}
	if *flipped.FiberAngle != -15.0 {
		t.Fatalf("flipped tangent-aligned FiberAngle = %g, want -15", *flipped.FiberAngle)
	}

	// Angled fiber brush rotated by +45 deg and flipped vertically.
	af := &DryBrush{
		Generator:       DryAngledFiberGenerator,
		Random:          DryRandom,
		CoordinateSpace: "document",
		Seed:            1,
		GrainsPerStamp:  2,
		Diameter:        1.0,
		Opacity:         20000,
		Centers:         []DryCenter{{ID: "c1", X: 10, Y: 20, Spread: 4}},
		FiberAspect:     2.0,
		FiberAngle:      f64ptr(30.0),
	}
	afRot, err := TransformDryBrush(af, func(x, y float64) (float64, float64) { return x, y }, 1.0, 45.0, "")
	if err != nil {
		t.Fatal(err)
	}
	if *afRot.FiberAngle != 75.0 {
		t.Fatalf("rotated FiberAngle = %g, want 75", *afRot.FiberAngle)
	}
	afFlip, err := TransformDryBrush(af, func(x, y float64) (float64, float64) { return x, 100 - y }, 1.0, 0, "vertical")
	if err != nil {
		t.Fatal(err)
	}
	if *afFlip.FiberAngle != -30.0 {
		t.Fatalf("vertically flipped FiberAngle = %g, want -30", *afFlip.FiberAngle)
	}

	// Axis-aligned dry-fiber.v1 rotated by 90 deg swaps axis; rotated by 45 deg promotes to angled fiber.
	axisBrush := &DryBrush{
		Generator:       DryFiberGenerator,
		Random:          DryRandom,
		CoordinateSpace: "document",
		Seed:            1,
		GrainsPerStamp:  2,
		Diameter:        1.0,
		Opacity:         20000,
		Centers:         []DryCenter{{ID: "c1", X: 10, Y: 20, Spread: 4}},
		FiberAxis:       "horizontal",
		FiberAspect:     2.0,
	}
	rot90, err := TransformDryBrush(axisBrush, func(x, y float64) (float64, float64) { return x, y }, 1, 90, "")
	if err != nil || rot90.Generator != DryFiberGenerator || rot90.FiberAxis != "vertical" {
		t.Fatalf("90 deg fiber rotation = (%+v, %v)", rot90, err)
	}
	rot45, err := TransformDryBrush(axisBrush, func(x, y float64) (float64, float64) { return x, y }, 1, 45, "")
	if err != nil || rot45.Generator != DryAngledFiberGenerator || rot45.FiberAngle == nil || *rot45.FiberAngle != 45.0 {
		t.Fatalf("45 deg fiber rotation = (%+v, %v)", rot45, err)
	}
}

func TestV0415TaperedAndCrossHatch(t *testing.T) {
	base := Hatch{
		Generator:       HatchGenerator,
		CoordinateSpace: "document",
		Guide:           []GuidePoint{{10, 50}, {90, 50}},
		BaseSpacing:     20,
		Subdivisions:    1,
		Angle:           45,
		LineLength:      30,
		LineWidth:       4,
	}

	// 1. Both TaperStart and TaperEnd > 0 -> 6-vertex spindle polygon per line.
	spindle := base
	spindle.TaperStart = 0.25
	spindle.TaperEnd = 0.25
	path, slots, err := spindle.outline()
	if err != nil {
		t.Fatalf("tapered hatch outline: %v", err)
	}
	if len(slots) != 5 {
		t.Fatalf("expected 5 lines, got %d", len(slots))
	}
	lines := strings.Split(path, "\n")
	for i, ln := range lines {
		ep, err := ParseEditablePath(ln)
		if err != nil {
			t.Fatalf("parse tapered line %d: %v", i, err)
		}
		// 1 M + 5 L + 1 Z = 7 commands (6 vertices).
		if len(ep) != 7 {
			t.Fatalf("line %d expected 7 path commands (6-vertex spindle), got %d: %s", i, len(ep), ln)
		}
	}

	// Diamond when TaperStart == 0.5 && TaperEnd == 0.5 (4 vertices, no duplicate shoulders).
	diamond := base
	diamond.TaperStart = 0.5
	diamond.TaperEnd = 0.5
	dPath, _, err := diamond.outline()
	if err != nil {
		t.Fatal(err)
	}
	ep, err := ParseEditablePath(strings.Split(dPath, "\n")[0])
	if err != nil || len(ep) != 5 {
		t.Fatalf("diamond expected 5 commands (4 vertices), got len=%d err=%v", len(ep), err)
	}

	// Single-sided tapers: 5 vertices (6 commands).
	for _, tc := range []struct {
		name string
		ts   float64
		te   float64
	}{
		{"start only", 0.3, 0},
		{"end only", 0, 0.3},
	} {
		h := base
		h.TaperStart, h.TaperEnd = tc.ts, tc.te
		p, _, err := h.outline()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ep, err := ParseEditablePath(strings.Split(p, "\n")[0])
		if err != nil || len(ep) != 6 {
			t.Fatalf("%s expected 6 commands (5 vertices), got len=%d err=%v", tc.name, len(ep), err)
		}
	}

	// 2. Cross-hatch with custom CrossSpacing and Subdivision lattice stability.
	cross := spindle
	cross.CrossAngle = f64ptr(-45)
	cross.CrossSpacing = 40
	cPath, cSlots, err := cross.outline()
	if err != nil {
		t.Fatalf("cross hatch outline: %v", err)
	}
	// Pass 1 (spacing 20 over 80): 5 lines. Pass 2 (spacing 40 over 80): 3 lines. Total = 8.
	if len(cSlots) != 8 {
		t.Fatalf("expected 8 cross-hatch slots, got %d (%v)", len(cSlots), cSlots)
	}
	if err := validateHatchSlots(cPath, cSlots); err != nil {
		t.Fatalf("validateHatchSlots failed on cross hatch: %v", err)
	}

	// Increasing subdivisions preserves ALL shared slots across both passes!
	fineCross := cross
	fineCross.Subdivisions = 4
	fPath, fSlots, err := fineCross.outline()
	if err != nil {
		t.Fatal(err)
	}
	cLines := strings.Split(cPath, "\n")
	fLines := strings.Split(fPath, "\n")
	for i, s := range cSlots {
		k, ok := slices.BinarySearch(fSlots, s)
		if !ok || fLines[k] != cLines[i] {
			t.Fatalf("cross-hatch slot %d was not preserved at higher subdivision", s)
		}
	}

	// End-to-end Revision + Render for tapered cross-hatch.
	rev := Revision{
		ID:      "r001",
		Width:   120,
		Height:  100,
		Profile: RenderProfile,
		Brief:   Brief{Title: "cross-hatch", Prompt: "test tapered cross-hatch"},
	}
	shapes := map[string]Shape{"box": {Path: "M 5 5 L 115 5 L 115 95 L 5 95 Z"}}
	layers := []Layer{{
		ID: "h", Name: "CrossHatch",
		Marks: []Mark{{ID: "m1", Stage: Shade, Color: "#223344", Clip: "box", Hatch: &cross}},
	}}
	rev, err = rev.RebuildDrawing(shapes, layers)
	if err != nil {
		t.Fatalf("RebuildDrawing cross-hatch: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("Validate cross-hatch: %v", err)
	}
	img, err := Render(rev, "full", "")
	if err != nil {
		t.Fatalf("Render cross-hatch: %v", err)
	}
	painted := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 0 {
			painted++
		}
	}
	if painted < 100 {
		t.Fatalf("tapered cross-hatch rendered too few pixels: %d", painted)
	}

	// Validation errors.
	badHatches := []struct {
		name string
		mod  func(*Hatch)
	}{
		{"taper_start negative", func(h *Hatch) { h.TaperStart = -0.1 }},
		{"taper_start > 0.5", func(h *Hatch) { h.TaperStart = 0.6 }},
		{"taper_end > 0.5", func(h *Hatch) { h.TaperEnd = 0.51 }},
		{"cross_angle > 180", func(h *Hatch) { h.CrossAngle = f64ptr(181) }},
		{"cross_spacing without cross_angle", func(h *Hatch) { h.CrossSpacing = 10 }},
		{"cross_spacing < 2", func(h *Hatch) { h.CrossAngle = f64ptr(30); h.CrossSpacing = 1 }},
		{"cross_spacing > 128", func(h *Hatch) { h.CrossAngle = f64ptr(30); h.CrossSpacing = 200 }},
		{"cross budget exceeded", func(h *Hatch) {
			h.Guide = []GuidePoint{{0, 0}, {600, 0}}
			h.BaseSpacing = 2
			h.Subdivisions = 1
			h.CrossAngle = f64ptr(-45)
			h.CrossSpacing = 2
		}},
		{"taper on band hatch", func(h *Hatch) {
			*h = Hatch{
				Generator: HatchBandGenerator, CoordinateSpace: "document",
				Subdivisions: 1, LineWidth: 1, Band: &HatchBand{Count: 3},
				TaperStart: 0.2,
			}
		}},
	}
	for _, tc := range badHatches {
		h := base
		tc.mod(&h)
		if err := h.ValidateForEditing(); err == nil {
			t.Fatalf("bad hatch %q unexpectedly validated", tc.name)
		}
	}
}

func TestV0415TransformHatch(t *testing.T) {
	if out, err := TransformHatch(nil, nil, 1, 0, ""); out != nil || err != nil {
		t.Fatalf("nil transform = (%v, %v)", out, err)
	}
	h := &Hatch{
		Generator:       HatchGenerator,
		CoordinateSpace: "document",
		Guide:           []GuidePoint{{10, 20}, {50, 20}},
		BaseSpacing:     10,
		Subdivisions:    1,
		Angle:           30,
		LineLength:      20,
		LineWidth:       2,
		TaperStart:      0.2,
		TaperEnd:        0.2,
		CrossAngle:      f64ptr(-60),
		CrossSpacing:    16,
	}
	// Rotate by 90 deg: guide rotates, relative Angle and CrossAngle stay unchanged!
	rot, err := TransformHatch(h, func(x, y float64) (float64, float64) {
		return -y + 100, x
	}, 1.0, 90.0, "")
	if err != nil {
		t.Fatal(err)
	}
	if rot.Angle != 30 || *rot.CrossAngle != -60 {
		t.Fatalf("rotation mutated relative hatch angles: angle=%g cross=%g", rot.Angle, *rot.CrossAngle)
	}
	if rot.Guide[0] != (GuidePoint{80, 10}) || rot.Guide[1] != (GuidePoint{80, 50}) {
		t.Fatalf("unexpected rotated guide: %v", rot.Guide)
	}

	// Scale x2 + horizontal flip: lengths scale, relative angles negate.
	scFlip, err := TransformHatch(h, func(x, y float64) (float64, float64) {
		return 200 - x*2, y * 2
	}, 2.0, 0, "horizontal")
	if err != nil {
		t.Fatal(err)
	}
	if scFlip.BaseSpacing != 20 || scFlip.CrossSpacing != 32 || scFlip.LineLength != 40 || scFlip.LineWidth != 4 {
		t.Fatalf("scaled hatch dims mismatch: %+v", scFlip)
	}
	if scFlip.Angle != -30 || *scFlip.CrossAngle != 60 {
		t.Fatalf("flipped relative angles = (%g, %g), want (-30, 60)", scFlip.Angle, *scFlip.CrossAngle)
	}

	// Band hatch scales LineWidth and Bow, and flips Bow sign on mirror.
	band := &Hatch{
		Generator: HatchBandGenerator, CoordinateSpace: "document",
		Subdivisions: 1, LineWidth: 2, Band: &HatchBand{Count: 4, Bow: 3},
	}
	bandT, err := TransformHatch(band, func(x, y float64) (float64, float64) { return x, y }, 2.0, 0, "horizontal")
	if err != nil {
		t.Fatal(err)
	}
	if bandT.LineWidth != 4 || bandT.Band.Bow != -6 {
		t.Fatalf("transformed band hatch = width %g bow %g, want 4, -6", bandT.LineWidth, bandT.Band.Bow)
	}
}

func TestV0415ConicMeshAndColorSpaceGradients(t *testing.T) {
	// 1. Conic gradient sampling at 0, 90, 180, 270 degrees and rotated start Angle.
	conic := &Gradient{
		Kind:  GradientConic,
		Start: [2]float64{50, 50},
		Angle: 0,
		Stops: []GradientStop{
			{Offset: 0.0, Color: "#ff0000"},
			{Offset: 0.25, Color: "#00ff00"},
			{Offset: 0.5, Color: "#0000ff"},
			{Offset: 0.75, Color: "#ffffff"},
			{Offset: 1.0, Color: "#ff0000"},
		},
	}
	pg, err := prepareGradient(conic, 1)
	if err != nil {
		t.Fatalf("prepare conic: %v", err)
	}
	r0, g0, b0, _ := pg.sample(70, 50) // +X = 0 deg -> red
	if r0 < 65000 || g0 > 100 || b0 > 100 {
		t.Fatalf("conic 0 deg = (%d, %d, %d), want red", r0, g0, b0)
	}
	r90, g90, b90, _ := pg.sample(50, 70) // +Y = 90 deg -> green
	if r90 > 100 || g90 < 65000 || b90 > 100 {
		t.Fatalf("conic 90 deg = (%d, %d, %d), want green", r90, g90, b90)
	}
	r180, g180, b180, _ := pg.sample(30, 50) // -X = 180 deg -> blue
	if r180 > 100 || g180 > 100 || b180 < 65000 {
		t.Fatalf("conic 180 deg = (%d, %d, %d), want blue", r180, g180, b180)
	}

	// Shift conic start Angle to 90 deg: now +Y is red (0%) and -X is green (25%).
	conic90 := conic.Clone()
	conic90.Angle = 90
	pg90, err := prepareGradient(conic90, 1)
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := pg90.sample(50, 70)
	if r < 65000 || g > 100 || b > 100 {
		t.Fatalf("conic Angle=90 at +Y = (%d, %d, %d), want red", r, g, b)
	}
	r, g, b, _ = pg90.sample(30, 50)
	if r > 100 || g < 65000 || b > 100 {
		t.Fatalf("conic Angle=90 at -X = (%d, %d, %d), want green", r, g, b)
	}

	// 2. Mesh gradient Shepard IDW power-2 interpolation, weights, opacity, palette resolution, scale=2.
	half := uint16(32768)
	mesh := &Gradient{
		Kind: GradientMesh,
		Points: []MeshPoint{
			{X: 10, Y: 50, Color: "$red", Weight: 1.0},
			{X: 90, Y: 50, Color: "$blue", Opacity: &half, Weight: 1.0},
		},
	}
	resolvedMesh, err := mesh.ResolvePalette(map[string]string{"red": "#ff0000", "blue": "#0000ff"})
	if err != nil {
		t.Fatalf("ResolvePalette mesh: %v", err)
	}
	pm, err := prepareGradient(resolvedMesh, 1)
	if err != nil {
		t.Fatalf("prepare mesh: %v", err)
	}
	// Exact hit at point 0 and point 1.
	r, g, b, a := pm.sample(10, 50)
	if r != 65535 || g != 0 || b != 0 || a != 65535 {
		t.Fatalf("mesh point 0 exact hit = (%d,%d,%d,%d)", r, g, b, a)
	}
	r, g, b, a = pm.sample(90, 50)
	if r != 0 || g != 0 || b != 65535 || a != 32768 {
		t.Fatalf("mesh point 1 exact hit = (%d,%d,%d,%d)", r, g, b, a)
	}
	// Exact midpoint (50, 50) with equal weights -> 50/50 blend.
	mr, _, mb, ma := pm.sample(50, 50)
	if math.Abs(float64(mr)-32768) > 2 || math.Abs(float64(mb)-32768) > 2 || math.Abs(float64(ma)-49152) > 2 {
		t.Fatalf("mesh equal midpoint = (%d, %d, a=%d), want (~32768, ~32768, ~49152)", mr, mb, ma)
	}
	// Increasing point 0 Weight to 4.0 shifts midpoint to 80% red / 20% blue.
	weighted := resolvedMesh.Clone()
	weighted.Points[0].Weight = 4.0
	pmW, err := prepareGradient(weighted, 1)
	if err != nil {
		t.Fatal(err)
	}
	wr, _, wb, _ := pmW.sample(50, 50)
	if wr < 50000 || wb > 15000 {
		t.Fatalf("weighted mesh midpoint = (r=%d, b=%d), expected ~80%% red", wr, wb)
	}
	// Scale=2 consistency.
	pm2, err := prepareGradient(resolvedMesh, 2)
	if err != nil {
		t.Fatal(err)
	}
	mr2, _, mb2, _ := pm2.sample(100, 100)
	if mr2 != mr || mb2 != mb {
		t.Fatalf("mesh scale=2 mismatch: got (%d,%d) want (%d,%d)", mr2, mb2, mr, mb)
	}

	// 3. ColorSpace: srgb vs linear vs oklab.
	bwGrad := func(space string) (uint16, uint16, uint16) {
		g := &Gradient{
			Kind:       GradientLinear,
			Start:      [2]float64{0, 0},
			End:        [2]float64{100, 0},
			ColorSpace: space,
			Stops: []GradientStop{
				{Offset: 0, Color: "#000000"},
				{Offset: 1, Color: "#ffffff"},
			},
		}
		pg, err := prepareGradient(g, 1)
		if err != nil {
			t.Fatalf("prepare space %q: %v", space, err)
		}
		r, gr, b, _ := pg.sample(50, 0)
		return r, gr, b
	}
	srgbDef, _, _ := bwGrad("")
	srgbExp, _, _ := bwGrad(GradientSpaceSRGB)
	linMid, _, _ := bwGrad(GradientSpaceLinear)
	oklMid, _, _ := bwGrad(GradientSpaceOKLab)
	if srgbDef != srgbExp {
		t.Fatalf("default space (%d) != srgb (%d)", srgbDef, srgbExp)
	}
	// In linear RGB, 0.5 linear encodes to ~0.735 sRGB (~48194), significantly brighter than sRGB 0.5 (~32768).
	if !(linMid > 47000 && linMid < 49500) {
		t.Fatalf("linear black-white midpoint = %d, want ~48194", linMid)
	}
	// In OKLab, L=0.5 corresponds to linear 0.125 -> sRGB ~0.39 (~25500), distinct from both sRGB and linear!
	if oklMid == srgbExp || oklMid == linMid {
		t.Fatalf("oklab midpoint (%d) should differ from srgb (%d) and linear (%d)", oklMid, srgbExp, linMid)
	}

	// OKLab red->green midpoint is brighter/cleaner than sRGB (higher green/red luminance without dark dip).
	rgGrad := func(space string) (uint16, uint16, uint16) {
		g := &Gradient{
			Kind: GradientLinear, Start: [2]float64{0, 0}, End: [2]float64{100, 0}, ColorSpace: space,
			Stops: []GradientStop{{Offset: 0, Color: "#ff0000"}, {Offset: 1, Color: "#00ff00"}},
		}
		pg, err := prepareGradient(g, 1)
		if err != nil {
			t.Fatal(err)
		}
		r, gr, b, _ := pg.sample(50, 0)
		return r, gr, b
	}
	srR, srG, _ := rgGrad(GradientSpaceSRGB)
	okR, okG, _ := rgGrad(GradientSpaceOKLab)
	if !(okR > srR+8000 && okG > srG+8000) {
		t.Fatalf("OKLab red-green midpoint (%d,%d) should be perceptually brighter than sRGB (%d,%d)", okR, okG, srR, srG)
	}

	// Render end-to-end with conic and mesh gradients.
	rev := Revision{
		ID: "r001", Width: 100, Height: 100, Profile: RenderProfile,
		Brief: Brief{
			Title: "conic-mesh", Prompt: "test conic and mesh render",
			Palette: map[string]string{"red": "#ff0000", "blue": "#0000ff"},
		},
	}
	conicOK := conic.Clone()
	conicOK.ColorSpace = GradientSpaceOKLab
	meshLin := mesh.Clone()
	meshLin.ColorSpace = GradientSpaceLinear
	rev, err = rev.RebuildDrawing(nil, []Layer{{
		ID: "g", Name: "Grads",
		Marks: []Mark{
			{ID: "conic-mark", Stage: Base, Path: "M 0 0 L 100 0 L 100 50 L 0 50 Z", Gradient: conicOK},
			{ID: "mesh-mark", Stage: Base, Path: "M 0 50 L 100 50 L 100 100 L 0 100 Z", Gradient: meshLin},
		},
	}})
	if err != nil {
		t.Fatalf("RebuildDrawing conic/mesh: %v", err)
	}
	if err := rev.Validate(); err != nil {
		t.Fatalf("Validate conic/mesh: %v", err)
	}
	img, err := Render(rev, "full", "")
	if err != nil {
		t.Fatalf("Render conic/mesh: %v", err)
	}
	if img.NRGBAAt(70, 25).A != 255 || img.NRGBAAt(10, 75).R < 200 {
		t.Fatalf("unexpected rendered pixels: conic=%v mesh=%v", img.NRGBAAt(70, 25), img.NRGBAAt(10, 75))
	}

	// Clone, Equal, CacheKey.
	if !conicOK.Equal(conicOK.Clone()) || conicOK.Equal(conic) {
		t.Fatal("Gradient.Equal failed to distinguish ColorSpace")
	}
	if !resolvedMesh.Equal(resolvedMesh.Clone()) || resolvedMesh.Equal(weighted) {
		t.Fatal("Gradient.Equal failed to distinguish MeshPoint Weight")
	}
	if gradientCacheKey(conicOK) == gradientCacheKey(conic) || gradientCacheKey(resolvedMesh) == gradientCacheKey(weighted) {
		t.Fatal("gradientCacheKey collided across ColorSpace or MeshPoint Weight")
	}

	// Validation errors.
	badGrads := []*Gradient{
		{Kind: "spiral", Stops: conic.Stops},
		{Kind: GradientLinear, ColorSpace: "lab", Start: [2]float64{0, 0}, End: [2]float64{10, 0}, Stops: conic.Stops},
		{Kind: GradientConic, Angle: 400, Stops: conic.Stops},
		{Kind: GradientConic, Stops: conic.Stops, Points: resolvedMesh.Points},
		{Kind: GradientMesh, Points: resolvedMesh.Points[:1]},
		{Kind: GradientMesh, Points: resolvedMesh.Points, Stops: conic.Stops},
		{Kind: GradientMesh, Points: []MeshPoint{{X: 0, Y: 0, Color: "#ff0000", Weight: 0.01}, {X: 10, Y: 0, Color: "#0000ff"}}},
		{Kind: GradientMesh, Points: []MeshPoint{{X: 0, Y: 0, Color: "#ff0000", Weight: 20}, {X: 10, Y: 0, Color: "#0000ff"}}},
		{Kind: GradientLinear, Angle: 10, Start: [2]float64{0, 0}, End: [2]float64{10, 0}, Stops: conic.Stops},
	}
	for i, bg := range badGrads {
		if err := bg.Validate(); err == nil {
			t.Fatalf("badGrad[%d] unexpectedly validated", i)
		}
	}
}

func TestV0415TransformGradient(t *testing.T) {
	if TransformGradient(nil, nil, 1, 0, "") != nil {
		t.Fatal("TransformGradient(nil) must return nil")
	}

	// Conic flip must mirror every sampled pixel identically!
	conic := &Gradient{
		Kind:  GradientConic,
		Start: [2]float64{40, 30},
		Angle: 20,
		Stops: []GradientStop{
			{Offset: 0.0, Color: "#ff0000"},
			{Offset: 0.3, Color: "#00ff00"},
			{Offset: 0.7, Color: "#0000ff"},
			{Offset: 1.0, Color: "#ffff00"},
		},
	}
	origPG, err := prepareGradient(conic, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Horizontal flip around X = 50: x' = 100 - x, y' = y.
	hFlip := TransformGradient(conic, func(x, y float64) (float64, float64) { return 100 - x, y }, 1, 0, "horizontal")
	if err := hFlip.Validate(); err != nil {
		t.Fatalf("hFlip Validate: %v", err)
	}
	hFlipPG, err := prepareGradient(hFlip, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range [][2]float64{{55, 42}, {12, 80}, {40, 10}, {70, 30}} {
		r1, g1, b1, a1 := origPG.sample(pt[0], pt[1])
		r2, g2, b2, a2 := hFlipPG.sample(100-pt[0], pt[1])
		if absDiffU16(r1, r2) > 2 || absDiffU16(g1, g2) > 2 || absDiffU16(b1, b2) > 2 || absDiffU16(a1, a2) > 2 {
			t.Fatalf("horizontal conic flip mismatch at %v: orig=(%d,%d,%d,%d) flipped=(%d,%d,%d,%d)",
				pt, r1, g1, b1, a1, r2, g2, b2, a2)
		}
	}

	// Vertical flip around Y = 50: x' = x, y' = 100 - y.
	vFlip := TransformGradient(conic, func(x, y float64) (float64, float64) { return x, 100 - y }, 1, 0, "vertical")
	vFlipPG, err := prepareGradient(vFlip, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range [][2]float64{{55, 42}, {12, 80}, {40, 10}, {70, 30}} {
		r1, g1, b1, a1 := origPG.sample(pt[0], pt[1])
		r2, g2, b2, a2 := vFlipPG.sample(pt[0], 100-pt[1])
		if absDiffU16(r1, r2) > 2 || absDiffU16(g1, g2) > 2 || absDiffU16(b1, b2) > 2 || absDiffU16(a1, a2) > 2 {
			t.Fatalf("vertical conic flip mismatch at %v: orig=(%d,%d,%d,%d) flipped=(%d,%d,%d,%d)",
				pt, r1, g1, b1, a1, r2, g2, b2, a2)
		}
	}

	// Mesh transform moves every point.
	mesh := &Gradient{
		Kind: GradientMesh,
		Points: []MeshPoint{
			{X: 10, Y: 20, Color: "#ff0000"},
			{X: 30, Y: 40, Color: "#00ff00"},
		},
	}
	mTr := TransformGradient(mesh, func(x, y float64) (float64, float64) { return x + 5, y * 2 }, 2, 0, "")
	if mTr.Points[0].X != 15 || mTr.Points[0].Y != 40 || mTr.Points[1].X != 35 || mTr.Points[1].Y != 80 {
		t.Fatalf("transformed mesh points = %+v", mTr.Points)
	}

	// Radial transform scales radius.
	rad := &Gradient{
		Kind: GradientRadial, Start: [2]float64{10, 10}, Radius: 20,
		Stops: []GradientStop{{Offset: 0, Color: "#000000"}, {Offset: 1, Color: "#ffffff"}},
	}
	rTr := TransformGradient(rad, func(x, y float64) (float64, float64) { return x * 2, y * 2 }, 2.0, 0, "")
	if rTr.Start != [2]float64{20, 20} || rTr.Radius != 40 {
		t.Fatalf("transformed radial = %+v", rTr)
	}
}

func TestV0415BackwardCompatibilityJSONAndBindings(t *testing.T) {
	// Existing DryBrush with no new fields must not serialize any new keys,
	// preserving exact binding hash and frozen grains.
	db := DryBrush{
		Generator: DryGenerator, Random: DryRandom, CoordinateSpace: "document",
		Seed: 77123, GrainsPerStamp: 2, Diameter: 1.4, Opacity: 21000,
		Centers: []DryCenter{{ID: "fold-a", X: 243.5, Y: 503.25, Spread: 9}},
	}
	rawDry, err := json.Marshal(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"\"path\"", "spacing_px", "tangent_align", "pressure_width", "hue_jitter_deg", "value_jitter"} {
		if strings.Contains(string(rawDry), forbidden) {
			t.Fatalf("legacy DryBrush JSON leaked new field %s: %s", forbidden, rawDry)
		}
	}
	grains, err := db.freeze("coat-grain")
	if err != nil {
		t.Fatal(err)
	}
	wantGrain := DryGrain{CenterID: "fold-a", Slot: 0, X: 63026, Y: 130747, Radius: 120, Opacity: 7498}
	if grains[0] != wantGrain {
		t.Fatalf("legacy DryGrain drifted: got %+v want %+v", grains[0], wantGrain)
	}
	rawGrain, err := json.Marshal(grains[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawGrain), "hue_shift_q4") || strings.Contains(string(rawGrain), "val_shift_q8") {
		t.Fatalf("legacy DryGrain JSON leaked jitter fields: %s", rawGrain)
	}

	// Existing Hatch with no new fields must not serialize any new keys.
	h := hatchFixture()
	rawHatch, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"taper_start", "taper_end", "cross_angle_degrees", "cross_spacing_px"} {
		if strings.Contains(string(rawHatch), forbidden) {
			t.Fatalf("legacy Hatch JSON leaked new field %s: %s", forbidden, rawHatch)
		}
	}

	// Existing linear Gradient must not serialize new keys.
	g := Gradient{
		Kind: GradientLinear, Start: [2]float64{0, 0}, End: [2]float64{10, 10},
		Stops: []GradientStop{{Offset: 0, Color: "#000000"}, {Offset: 1, Color: "#ffffff"}},
	}
	rawGrad, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"angle_degrees", "\"points\"", "color_space"} {
		if strings.Contains(string(rawGrad), forbidden) {
			t.Fatalf("legacy Gradient JSON leaked new field %s: %s", forbidden, rawGrad)
		}
	}
}

func absDiffU16(a, b uint16) uint16 {
	if a > b {
		return a - b
	}
	return b - a
}
