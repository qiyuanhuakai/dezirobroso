package pilot

import (
	"math"
	"testing"
)

func TestPerspectiveSpecCloneEqualValidateTransform(t *testing.T) {
	vp2 := [2]float64{1200, 300}
	vp3 := [2]float64{500, 1400}
	op := uint16(32768)
	spec := &PerspectiveSpec{
		Kind:          Perspective3Pt,
		HorizonY:      300,
		VP1:           [2]float64{-200, 300},
		VP2:           &vp2,
		VP3:           &vp3,
		GridDivisions: 16,
		Color:         "#3366FF",
		Opacity:       &op,
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("expected valid 3pt spec, got %v", err)
	}

	cp := spec.Clone()
	if !spec.Equal(cp) {
		t.Fatalf("cloned spec not equal to original")
	}
	// Mutating clone pointers must not affect original.
	cp.VP2[0] = 999
	cp.VP3[1] = 888
	*cp.Opacity = 100
	if spec.Equal(cp) {
		t.Fatalf("mutated clone should not equal original")
	}
	if spec.VP2[0] != 1200 || spec.VP3[1] != 1400 || *spec.Opacity != 32768 {
		t.Fatalf("original spec was mutated through clone")
	}

	// Nil safety.
	var nilSpec *PerspectiveSpec
	if nilSpec.Clone() != nil || nilSpec.Transform(10, 20, 2, 2) != nil {
		t.Fatalf("nil receiver should return nil")
	}
	if !nilSpec.Equal(nil) || nilSpec.Equal(spec) || spec.Equal(nil) {
		t.Fatalf("nil equality mismatch")
	}
	if err := nilSpec.Validate(); err != nil {
		t.Fatalf("nil Validate should return nil, got %v", err)
	}

	// Transform affine mapping: (x*sx + dx, y*sy + dy).
	tr := spec.Transform(50, -25, 2.0, 0.5)
	if tr.HorizonY != 300*0.5-25 {
		t.Fatalf("transformed HorizonY = %g, want %g", tr.HorizonY, 300*0.5-25)
	}
	if tr.VP1 != ([2]float64{-200*2 + 50, 300*0.5 - 25}) {
		t.Fatalf("transformed VP1 = %v", tr.VP1)
	}
	if *tr.VP2 != ([2]float64{1200*2 + 50, 300*0.5 - 25}) {
		t.Fatalf("transformed VP2 = %v", *tr.VP2)
	}
	if *tr.VP3 != ([2]float64{500*2 + 50, 1400*0.5 - 25}) {
		t.Fatalf("transformed VP3 = %v", *tr.VP3)
	}

	// Validation error cases.
	badVP := [2]float64{-200, 300}
	collinearVP3 := [2]float64{500, 300}
	badCases := []struct {
		name string
		spec PerspectiveSpec
	}{
		{"unknown kind", PerspectiveSpec{Kind: "4pt", HorizonY: 100}},
		{"1pt with vp2", PerspectiveSpec{Kind: Perspective1Pt, HorizonY: 100, VP1: [2]float64{100, 100}, VP2: &vp2}},
		{"2pt missing vp2", PerspectiveSpec{Kind: Perspective2Pt, HorizonY: 100, VP1: [2]float64{100, 100}}},
		{"2pt with vp3", PerspectiveSpec{Kind: Perspective2Pt, HorizonY: 100, VP1: [2]float64{100, 100}, VP2: &vp2, VP3: &vp3}},
		{"2pt duplicate vp", PerspectiveSpec{Kind: Perspective2Pt, HorizonY: 300, VP1: badVP, VP2: &badVP}},
		{"3pt missing vp3", PerspectiveSpec{Kind: Perspective3Pt, HorizonY: 300, VP1: badVP, VP2: &vp2}},
		{"3pt collinear vp3", PerspectiveSpec{Kind: Perspective3Pt, HorizonY: 300, VP1: badVP, VP2: &vp2, VP3: &collinearVP3}},
		{"bad divisions low", PerspectiveSpec{Kind: Perspective1Pt, HorizonY: 100, VP1: [2]float64{100, 100}, GridDivisions: 1}},
		{"bad divisions high", PerspectiveSpec{Kind: Perspective1Pt, HorizonY: 100, VP1: [2]float64{100, 100}, GridDivisions: 999}},
		{"bad color", PerspectiveSpec{Kind: Perspective1Pt, HorizonY: 100, VP1: [2]float64{100, 100}, Color: "blue"}},
		{"nan horizon", PerspectiveSpec{Kind: Perspective1Pt, HorizonY: math.NaN(), VP1: [2]float64{100, 100}}},
	}
	for _, tc := range badCases {
		if err := tc.spec.Validate(); err == nil {
			t.Errorf("expected Validate error for %s", tc.name)
		}
	}
}

func assertPointNear(t *testing.T, label string, got, want [2]float64, tol float64) {
	t.Helper()
	if d := math.Hypot(got[0]-want[0], got[1]-want[1]); d > tol {
		t.Fatalf("%s = (%g, %g), want (%g, %g) (dist %g > %g)", label, got[0], got[1], want[0], want[1], d, tol)
	}
}

func assertValidWarpQuad(t *testing.T, label string, quad [][2]float64) {
	t.Helper()
	ws := &WarpSpec{Kind: WarpPerspective, DstQuad: quad}
	if err := ws.Validate(); err != nil {
		t.Fatalf("%s quad %v failed WarpSpec.Validate(): %v", label, quad, err)
	}
}

func TestPerspectiveProjectPlaneQuad1Pt(t *testing.T) {
	vp1 := [2]float64{500, 300}
	spec := &PerspectiveSpec{
		Kind:     Perspective1Pt,
		HorizonY: 300,
		VP1:      vp1,
	}

	planes := []string{PlaneGround, PlaneCeiling, PlaneLeftWall, PlaneRightWall}
	for _, pl := range planes {
		quad, err := ProjectPlaneQuad(spec, PlaneProjectionSpec{Plane: pl}, 1000, 600)
		if err != nil {
			t.Fatalf("1pt %s failed: %v", pl, err)
		}
		assertValidWarpQuad(t, "1pt/"+pl, quad)

		// Verify receding edges intersect at exact VP1.
		var inter [2]float64
		var ok bool
		switch pl {
		case PlaneGround, PlaneCeiling:
			// Left edge (TL-BL) and right edge (TR-BR) recede to VP1; top/bottom stay horizontal.
			inter, ok = perspIntersectLines(quad[0], quad[3], quad[1], quad[2])
			if math.Abs(quad[0][1]-quad[1][1]) > 1e-6 || math.Abs(quad[3][1]-quad[2][1]) > 1e-6 {
				t.Fatalf("1pt %s horizontal edges not parallel: %v", pl, quad)
			}
		case PlaneLeftWall, PlaneRightWall:
			// Top edge (TL-TR) and bottom edge (BL-BR) recede to VP1; left/right stay vertical.
			inter, ok = perspIntersectLines(quad[0], quad[1], quad[3], quad[2])
			if math.Abs(quad[0][0]-quad[3][0]) > 1e-6 || math.Abs(quad[1][0]-quad[2][0]) > 1e-6 {
				t.Fatalf("1pt %s vertical edges not vertical: %v", pl, quad)
			}
		}
		if !ok {
			t.Fatalf("1pt %s receding edges failed to intersect", pl)
		}
		assertPointNear(t, "1pt/"+pl+" VP1 intersection", inter, vp1, 1e-4)
	}
}

func TestPerspectiveProjectPlaneQuad2Pt(t *testing.T) {
	vpL := [2]float64{-250, 280}
	vpR := [2]float64{1250, 280}
	// Pass VP2 before VP1 intentionally to verify order invariance.
	spec := &PerspectiveSpec{
		Kind:     Perspective2Pt,
		HorizonY: 280,
		VP1:      vpR,
		VP2:      &vpL,
	}

	for _, pl := range []string{PlaneGround, PlaneCeiling, PlaneLeftWall, PlaneRightWall} {
		quad, err := ProjectPlaneQuad(spec, PlaneProjectionSpec{
			Plane:  pl,
			Width:  400,
			Depth:  350,
			Height: 300,
		}, 1000, 600)
		if err != nil {
			t.Fatalf("2pt %s failed: %v", pl, err)
		}
		assertValidWarpQuad(t, "2pt/"+pl, quad)

		switch pl {
		case PlaneGround, PlaneCeiling:
			// Top/bottom edges (TL-TR, BL-BR) converge to vpR; left/right edges (TL-BL, TR-BR) converge to vpL.
			iR, okR := perspIntersectLines(quad[0], quad[1], quad[3], quad[2])
			iL, okL := perspIntersectLines(quad[0], quad[3], quad[1], quad[2])
			if !okR || !okL {
				t.Fatalf("2pt %s edges failed to intersect", pl)
			}
			assertPointNear(t, "2pt/"+pl+" vpR", iR, vpR, 1e-4)
			assertPointNear(t, "2pt/"+pl+" vpL", iL, vpL, 1e-4)
		case PlaneLeftWall:
			iL, okL := perspIntersectLines(quad[0], quad[1], quad[3], quad[2])
			if !okL {
				t.Fatalf("2pt left-wall horizontal edges failed to intersect")
			}
			assertPointNear(t, "2pt/left-wall vpL", iL, vpL, 1e-4)
			if math.Abs(quad[0][0]-quad[3][0]) > 1e-6 || math.Abs(quad[1][0]-quad[2][0]) > 1e-6 {
				t.Fatalf("2pt left-wall verticals not vertical: %v", quad)
			}
		case PlaneRightWall:
			iR, okR := perspIntersectLines(quad[0], quad[1], quad[3], quad[2])
			if !okR {
				t.Fatalf("2pt right-wall horizontal edges failed to intersect")
			}
			assertPointNear(t, "2pt/right-wall vpR", iR, vpR, 1e-4)
			if math.Abs(quad[0][0]-quad[3][0]) > 1e-6 || math.Abs(quad[1][0]-quad[2][0]) > 1e-6 {
				t.Fatalf("2pt right-wall verticals not vertical: %v", quad)
			}
		}
	}
}

func TestPerspectiveProjectPlaneQuad3Pt(t *testing.T) {
	vpL := [2]float64{-200, 260}
	vpR := [2]float64{1200, 260}

	for _, tc := range []struct {
		name string
		vp3  [2]float64
	}{
		{"birds-eye-nadir", [2]float64{500, 1500}},
		{"worms-eye-zenith", [2]float64{500, -900}},
	} {
		vp3 := tc.vp3
		spec := &PerspectiveSpec{
			Kind:     Perspective3Pt,
			HorizonY: 260,
			VP1:      vpL,
			VP2:      &vpR,
			VP3:      &vp3,
		}
		for _, pl := range []string{PlaneGround, PlaneCeiling, PlaneLeftWall, PlaneRightWall} {
			quad, err := ProjectPlaneQuad(spec, PlaneProjectionSpec{Plane: pl}, 1000, 600)
			if err != nil {
				t.Fatalf("3pt %s %s failed: %v", tc.name, pl, err)
			}
			assertValidWarpQuad(t, "3pt/"+tc.name+"/"+pl, quad)

			if pl == PlaneLeftWall || pl == PlaneRightWall {
				// Vertical edges (TL-BL and TR-BR) must converge to VP3!
				iV, okV := perspIntersectLines(quad[0], quad[3], quad[1], quad[2])
				if !okV {
					t.Fatalf("3pt %s %s vertical edges failed to intersect", tc.name, pl)
				}
				assertPointNear(t, "3pt/"+tc.name+"/"+pl+" VP3", iV, vp3, 1e-4)

				wantH := vpL
				if pl == PlaneRightWall {
					wantH = vpR
				}
				iH, okH := perspIntersectLines(quad[0], quad[1], quad[3], quad[2])
				if !okH {
					t.Fatalf("3pt %s %s horizontal edges failed to intersect", tc.name, pl)
				}
				assertPointNear(t, "3pt/"+tc.name+"/"+pl+" VPh", iH, wantH, 1e-4)
			}
		}
	}
}

func TestPerspectiveProjectPlaneQuadWarpIntegration(t *testing.T) {
	vp2 := [2]float64{1100, 240}
	spec := &PerspectiveSpec{
		Kind:     Perspective2Pt,
		HorizonY: 240,
		VP1:      [2]float64{-100, 240},
		VP2:      &vp2,
	}
	quad, err := ProjectPlaneQuad(spec, PlaneProjectionSpec{Plane: PlaneGround}, 1000, 600)
	if err != nil {
		t.Fatalf("ProjectPlaneQuad failed: %v", err)
	}
	warp := &WarpSpec{Kind: WarpPerspective, DstQuad: quad}
	warped, err := warp.WarpPath("M 0 0 L 100 0 L 100 100 L 0 100 Z", [4]float64{0, 0, 100, 100})
	if err != nil {
		t.Fatalf("WarpPath with projected quad failed: %v", err)
	}
	ep, err := ParseEditablePath(warped)
	if err != nil || len(ep) < 4 {
		t.Fatalf("warped path invalid: %v (%q)", err, warped)
	}
}

func TestPerspectiveCompileGridPath(t *testing.T) {
	vp2 := [2]float64{1300, 250}
	vp3 := [2]float64{500, 1500}
	cases := []struct {
		name string
		spec *PerspectiveSpec
	}{
		{
			name: "1pt-inside",
			spec: &PerspectiveSpec{Kind: Perspective1Pt, HorizonY: 300, VP1: [2]float64{500, 300}, GridDivisions: 12},
		},
		{
			name: "2pt-outside",
			spec: &PerspectiveSpec{Kind: Perspective2Pt, HorizonY: 250, VP1: [2]float64{-300, 250}, VP2: &vp2, GridDivisions: 8},
		},
		{
			name: "3pt-outside",
			spec: &PerspectiveSpec{Kind: Perspective3Pt, HorizonY: 250, VP1: [2]float64{-300, 250}, VP2: &vp2, VP3: &vp3, GridDivisions: 6},
		},
	}

	const w, h = 1000, 600
	for _, tc := range cases {
		pathData, err := CompilePerspectiveGridPath(tc.spec, w, h)
		if err != nil {
			t.Fatalf("%s CompilePerspectiveGridPath failed: %v", tc.name, err)
		}
		ep, err := ParseEditablePath(pathData)
		if err != nil {
			t.Fatalf("%s ParseEditablePath failed: %v", tc.name, err)
		}
		if len(ep) < 8 {
			t.Fatalf("%s expected multiple clipped guide lines, got %d commands", tc.name, len(ep))
		}
		for i, cmd := range ep {
			for _, pt := range cmd.Points {
				if pt.X < -1e-3 || pt.X > float32(w)+1e-3 || pt.Y < -1e-3 || pt.Y > float32(h)+1e-3 {
					t.Fatalf("%s command %d point (%g,%g) escaped canvas [0,%d]x[0,%d]", tc.name, i, pt.X, pt.Y, w, h)
				}
			}
		}
	}
}

func TestPerspectiveErrors(t *testing.T) {
	spec := &PerspectiveSpec{Kind: Perspective1Pt, HorizonY: 300, VP1: [2]float64{500, 300}}
	if _, err := ProjectPlaneQuad(nil, PlaneProjectionSpec{Plane: PlaneGround}, 100, 100); err == nil {
		t.Fatalf("expected error for nil spec")
	}
	if _, err := ProjectPlaneQuad(spec, PlaneProjectionSpec{Plane: "invalid"}, 100, 100); err == nil {
		t.Fatalf("expected error for invalid plane")
	}
	if _, err := ProjectPlaneQuad(spec, PlaneProjectionSpec{Plane: PlaneGround}, 0, 100); err == nil {
		t.Fatalf("expected error for zero canvas width")
	}
	if _, err := ProjectPlaneQuad(spec, PlaneProjectionSpec{Plane: PlaneGround, OriginX: 400, OriginY: 200}, 1000, 600); err == nil {
		t.Fatalf("expected error for ground plane above horizon")
	}
	if _, err := CompilePerspectiveGridPath(nil, 100, 100); err == nil {
		t.Fatalf("expected error for nil spec in CompilePerspectiveGridPath")
	}
	if _, err := CompilePerspectiveGridPath(spec, -10, 100); err == nil {
		t.Fatalf("expected error for negative canvas width")
	}
}
