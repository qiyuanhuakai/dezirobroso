package pilot

import (
	"math"
	"strings"
	"testing"
)

func TestFilletPathClosedSquareAndClamping(t *testing.T) {
	sq := "M 0 0 L 100 0 L 100 100 L 0 100 Z"
	out, err := FilletPath(sq, 20)
	if err != nil {
		t.Fatalf("FilletPath failed: %v", err)
	}
	if !strings.HasSuffix(out, "Z") {
		t.Fatalf("expected closed path ending in Z, got %q", out)
	}
	ep, err := ParseEditablePath(out)
	if err != nil {
		t.Fatalf("ParseEditablePath failed on filleted square: %v", err)
	}

	// Expect 4 circular arc C commands (one per 90-degree corner).
	var cubicCount int
	var cur vec2
	centers := []vec2{{20, 20}, {80, 20}, {80, 80}, {20, 80}}
	for _, cmd := range ep {
		switch cmd.Kind {
		case "M":
			cur = vec2{float64(cmd.Points[0].X), float64(cmd.Points[0].Y)}
		case "L":
			cur = vec2{float64(cmd.Points[0].X), float64(cmd.Points[0].Y)}
		case "C":
			cIdx := cubicCount
			cubicCount++
			p0 := cur
			p1 := vec2{float64(cmd.Points[0].X), float64(cmd.Points[0].Y)}
			p2 := vec2{float64(cmd.Points[1].X), float64(cmd.Points[1].Y)}
			p3 := vec2{float64(cmd.Points[2].X), float64(cmd.Points[2].Y)}
			edge := refineEdge{kind: "C", p0: p0, p1: p1, p2: p2, end: p3}
			// Sample arc and verify exact circular radius = 20 around the expected corner center.
			if cIdx < len(centers) {
				ctr := centers[cIdx]
				for _, u := range []float64{0, 0.25, 0.5, 0.75, 1.0} {
					pt := edge.eval(u)
					r := math.Hypot(pt.x-ctr.x, pt.y-ctr.y)
					if math.Abs(r-20.0) > 0.05 {
						t.Fatalf("corner %d at t=%g has radius %g, want 20.0", cIdx, u, r)
					}
				}
			}
			cur = p3
		}
	}
	if cubicCount != 4 {
		t.Fatalf("expected 4 fillet arcs on square, got %d (%q)", cubicCount, out)
	}

	// Oversized radius must clamp pullback to 0.49 * 100 = 49 and never self-invert.
	clamped, err := FilletPath(sq, 500)
	if err != nil {
		t.Fatalf("FilletPath oversized radius failed: %v", err)
	}
	epClamped, err := ParseEditablePath(clamped)
	if err != nil {
		t.Fatalf("ParseEditablePath failed on clamped square: %v", err)
	}
	for _, cmd := range epClamped {
		for _, pt := range cmd.Points {
			if pt.X < -1e-4 || pt.X > 100.0001 || pt.Y < -1e-4 || pt.Y > 100.0001 {
				t.Fatalf("clamped fillet escaped square bounds: (%g, %g)", pt.X, pt.Y)
			}
		}
	}
	// Flatten and verify positive area (no self-inversion) close to pi*49^2 (~7543..7900).
	segs, err := parseContours(clamped, false)
	if err != nil {
		t.Fatalf("parseContours failed on clamped closed square: %v", err)
	}
	sps := flattenStrokeSubpaths(segs)
	pts := dedupSubpathPoints(sps[0].pts, true)
	area := vec2SignedArea(pts)
	if area < 7000 || area > 8500 {
		t.Fatalf("clamped rounded square signed area = %g, expected ~7940 (no self-inversion)", area)
	}
}

func TestFilletPathOpenPolyline(t *testing.T) {
	open := "M 0 0 L 100 0 L 100 100 L 200 100"
	out, err := FilletPath(open, 15)
	if err != nil {
		t.Fatalf("FilletPath open failed: %v", err)
	}
	if strings.Contains(out, "Z") {
		t.Fatalf("open path should not be closed, got %q", out)
	}
	ep, err := ParseEditablePath(out)
	if err != nil {
		t.Fatalf("ParseEditablePath failed: %v", err)
	}
	if ep[0].Kind != "M" || ep[0].Points[0] != (PathPoint{0, 0}) {
		t.Fatalf("start point modified: %v", ep[0])
	}
	last := ep[len(ep)-1]
	lastPt := last.Points[len(last.Points)-1]
	if math.Hypot(float64(lastPt.X)-200, float64(lastPt.Y)-100) > 1e-4 {
		t.Fatalf("end point modified: %v", lastPt)
	}
	curves := 0
	for _, cmd := range ep {
		if cmd.Kind == "C" || cmd.Kind == "Q" {
			curves++
		}
	}
	if curves != 2 {
		t.Fatalf("expected 2 interior corner fillets, got %d (%q)", curves, out)
	}
}

func TestFilletPathAcuteCornerSplit(t *testing.T) {
	// Sharp 30-degree apex (sweep = 150 deg > 90 deg -> splits into 2 circular cubics).
	apex := "M 0 200 L 100 0 L 150 200 Z"
	out, err := FilletPath(apex, 12)
	if err != nil {
		t.Fatalf("FilletPath acute triangle failed: %v", err)
	}
	ep, err := ParseEditablePath(out)
	if err != nil {
		t.Fatalf("ParseEditablePath failed: %v", err)
	}
	curves := 0
	for _, cmd := range ep {
		if cmd.Kind == "C" {
			curves++
		}
	}
	if curves < 4 {
		t.Fatalf("expected >= 4 cubic arcs (split acute corner), got %d (%q)", curves, out)
	}
}

func TestFilletPathErrors(t *testing.T) {
	for _, r := range []float64{0, -5, math.NaN(), math.Inf(1)} {
		if _, err := FilletPath("M 0 0 L 10 0 L 10 10 Z", r); err == nil {
			t.Errorf("expected error for radius %v", r)
		}
	}
	if _, err := FilletPath("invalid path", 5); err == nil {
		t.Errorf("expected error for invalid SVG path")
	}
}

func assertC1Continuity(t *testing.T, pathData string, closed bool) {
	t.Helper()
	ep, err := ParseEditablePath(pathData)
	if err != nil {
		t.Fatalf("ParseEditablePath failed: %v", err)
	}
	type cubicSeg struct {
		p0, p1, p2, p3 vec2
	}
	var segs []cubicSeg
	var cur vec2
	hasZ := false
	for _, cmd := range ep {
		switch cmd.Kind {
		case "M":
			cur = vec2{float64(cmd.Points[0].X), float64(cmd.Points[0].Y)}
		case "C":
			s := cubicSeg{
				p0: cur,
				p1: vec2{float64(cmd.Points[0].X), float64(cmd.Points[0].Y)},
				p2: vec2{float64(cmd.Points[1].X), float64(cmd.Points[1].Y)},
				p3: vec2{float64(cmd.Points[2].X), float64(cmd.Points[2].Y)},
			}
			segs = append(segs, s)
			cur = s.p3
		case "Z":
			hasZ = true
		}
	}
	if hasZ != closed {
		t.Fatalf("closed topology mismatch: hasZ=%v, want %v (%q)", hasZ, closed, pathData)
	}
	if len(segs) < 2 {
		t.Fatalf("expected >= 2 cubic segments, got %d", len(segs))
	}

	checkJoint := func(a, b cubicSeg, idx int) {
		if d := math.Hypot(a.p3.x-b.p0.x, a.p3.y-b.p0.y); d > 1e-3 {
			t.Fatalf("joint %d discontinuous: dist=%g", idx, d)
		}
		tin := a.p3.sub(a.p2)
		tout := b.p1.sub(b.p0)
		lin := math.Hypot(tin.x, tin.y)
		lout := math.Hypot(tout.x, tout.y)
		if lin < 1e-5 || lout < 1e-5 {
			return
		}
		dot := (tin.x*tout.x + tin.y*tout.y) / (lin * lout)
		if dot < 0.999 {
			t.Fatalf("joint %d not C^1 tangent continuous: cos(angle)=%g", idx, dot)
		}
	}

	for i := 0; i < len(segs)-1; i++ {
		checkJoint(segs[i], segs[i+1], i)
	}
	if closed {
		checkJoint(segs[len(segs)-1], segs[0], len(segs)-1)
	}
}

func TestSmoothPathOpenAndClosedTopology(t *testing.T) {
	// Dense jagged open polyline (40 segments).
	var openB strings.Builder
	openB.WriteString("M 0 50")
	for i := 1; i <= 40; i++ {
		x := float64(i) * 5.0
		y := 50.0 + 25.0*math.Sin(float64(i)*0.25)
		if i%2 == 0 {
			y += 0.6 // small jitter to simplify away
		}
		openB.WriteString(" L ")
		openB.WriteString(EditablePath{{Kind: "M", Points: []PathPoint{{X: float32(x), Y: float32(y)}}}}.String()[2:])
	}

	smoothedOpen, err := SmoothPath(openB.String(), 1.5, 1)
	if err != nil {
		t.Fatalf("SmoothPath open failed: %v", err)
	}
	assertC1Continuity(t, smoothedOpen, false)

	// Endpoints must remain anchored for open curves.
	epOpen, err := ParseEditablePath(smoothedOpen)
	if err != nil {
		t.Fatalf("ParseEditablePath open failed: %v", err)
	}
	if math.Hypot(float64(epOpen[0].Points[0].X), float64(epOpen[0].Points[0].Y)-50) > 1e-3 {
		t.Fatalf("open start point drifted: %v", epOpen[0].Points[0])
	}
	lastCmd := epOpen[len(epOpen)-1]
	lastPt := lastCmd.Points[len(lastCmd.Points)-1]
	wantEndY := 50.0 + 25.0*math.Sin(40*0.25) + 0.6
	if math.Hypot(float64(lastPt.X)-200.0, float64(lastPt.Y)-wantEndY) > 1e-2 {
		t.Fatalf("open end point drifted: (%g,%g), want (200,%g)", lastPt.X, lastPt.Y, wantEndY)
	}

	// Closed noisy polygon -> smooth closed C^1 cubic loop including seam.
	closed := "M 50 10 L 90 15 L 120 45 L 118 88 L 85 115 L 40 112 L 15 80 L 18 35 Z"
	smoothedClosed, err := SmoothPath(closed, 2.0, 2)
	if err != nil {
		t.Fatalf("SmoothPath closed failed: %v", err)
	}
	assertC1Continuity(t, smoothedClosed, true)

	// Deterministic repeatability.
	again, err := SmoothPath(closed, 2.0, 2)
	if err != nil || again != smoothedClosed {
		t.Fatalf("SmoothPath not deterministic")
	}
}

func TestSmoothPathIterationsAndToleranceZero(t *testing.T) {
	poly := "M 0 0 L 100 0 L 100 100 L 0 100 Z"
	for iter := 0; iter <= MaxSmoothIterations; iter++ {
		out, err := SmoothPath(poly, 0, iter)
		if err != nil {
			t.Fatalf("SmoothPath iter=%d failed: %v", iter, err)
		}
		assertC1Continuity(t, out, true)
	}
}

func TestSmoothPathErrors(t *testing.T) {
	poly := "M 0 0 L 50 0 L 50 50 Z"
	if _, err := SmoothPath(poly, -1, 0); err == nil {
		t.Fatalf("expected error for negative tolerance")
	}
	if _, err := SmoothPath(poly, math.NaN(), 0); err == nil {
		t.Fatalf("expected error for NaN tolerance")
	}
	if _, err := SmoothPath(poly, 1, -1); err == nil {
		t.Fatalf("expected error for negative iterations")
	}
	if _, err := SmoothPath(poly, 1, 5); err == nil {
		t.Fatalf("expected error for iterations > 4")
	}
	if _, err := SmoothPath("not a path", 1, 0); err == nil {
		t.Fatalf("expected error for invalid path")
	}
}
