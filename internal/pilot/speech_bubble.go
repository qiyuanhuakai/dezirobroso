package pilot

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	BubbleOval    = "oval"
	BubbleRounded = "rounded"
	BubbleCloud   = "cloud"
	BubbleShout   = "shout"
	BubbleFlash   = "flash"

	minBubbleSpikes = 4
	maxBubbleSpikes = 64
	minBubbleTailW  = 2.0
	maxBubbleTailW  = 256.0
	maxBubblePad    = 256.0
	maxBubbleOutW   = 64.0
)

// SpeechBubbleSpec defines a pure-vector manga speech, thought, shout, or flash bubble
// with an optional integrated speech tail or descending thought dots.
type SpeechBubbleSpec struct {
	Kind         string   `json:"kind"`
	X            float64  `json:"x"`
	Y            float64  `json:"y"`
	Width        float64  `json:"width"`
	Height       float64  `json:"height"`
	TailX        *float64 `json:"tail_x,omitempty"`
	TailY        *float64 `json:"tail_y,omitempty"`
	TailWidth    float64  `json:"tail_width_px,omitempty"`
	Spikes       int      `json:"spikes,omitempty"`
	Padding      float64  `json:"padding_px,omitempty"`
	FillColor    string   `json:"fill_color,omitempty"`
	OutlineColor string   `json:"outline_color,omitempty"`
	OutlineWidth float32  `json:"outline_width_px,omitempty"`
	Seed         uint32   `json:"seed,omitempty"`
}

// Clone returns a deep copy of SpeechBubbleSpec.
func (s *SpeechBubbleSpec) Clone() *SpeechBubbleSpec {
	if s == nil {
		return nil
	}
	cp := *s
	if s.TailX != nil {
		v := *s.TailX
		cp.TailX = &v
	}
	if s.TailY != nil {
		v := *s.TailY
		cp.TailY = &v
	}
	return &cp
}

// Equal reports whether two SpeechBubbleSpec values are structurally and numerically identical.
func (s *SpeechBubbleSpec) Equal(other *SpeechBubbleSpec) bool {
	if s == nil || other == nil {
		return s == other
	}
	txEq := (s.TailX == nil && other.TailX == nil) || (s.TailX != nil && other.TailX != nil && *s.TailX == *other.TailX)
	tyEq := (s.TailY == nil && other.TailY == nil) || (s.TailY != nil && other.TailY != nil && *s.TailY == *other.TailY)
	return s.Kind == other.Kind &&
		s.X == other.X &&
		s.Y == other.Y &&
		s.Width == other.Width &&
		s.Height == other.Height &&
		txEq && tyEq &&
		s.TailWidth == other.TailWidth &&
		s.Spikes == other.Spikes &&
		s.Padding == other.Padding &&
		s.FillColor == other.FillColor &&
		s.OutlineColor == other.OutlineColor &&
		s.OutlineWidth == other.OutlineWidth &&
		s.Seed == other.Seed
}

// Validate checks bubble kind, geometry, tail, spike count, padding, colors, and outline width.
func (s *SpeechBubbleSpec) Validate() error {
	if s == nil {
		return nil
	}
	switch s.Kind {
	case BubbleOval, BubbleRounded, BubbleCloud, BubbleShout, BubbleFlash:
	default:
		return fmt.Errorf("unsupported speech bubble kind %q", s.Kind)
	}
	if !finiteCoord(s.X) || !finiteCoord(s.Y) {
		return fmt.Errorf("speech bubble coordinates out of range")
	}
	if math.IsNaN(s.Width) || math.IsInf(s.Width, 0) || s.Width < 0 || s.Width > PathCoordinateLimit*2 {
		return fmt.Errorf("speech bubble width must be in [0, %d]", PathCoordinateLimit*2)
	}
	if math.IsNaN(s.Height) || math.IsInf(s.Height, 0) || s.Height < 0 || s.Height > PathCoordinateLimit*2 {
		return fmt.Errorf("speech bubble height must be in [0, %d]", PathCoordinateLimit*2)
	}
	if (s.Width == 0) != (s.Height == 0) {
		return fmt.Errorf("speech bubble width and height must both be positive or both 0 (auto-bounds)")
	}
	if (s.TailX == nil) != (s.TailY == nil) {
		return fmt.Errorf("speech bubble tail_x and tail_y must both be set or both omitted")
	}
	if s.TailX != nil && (!finiteCoord(*s.TailX) || !finiteCoord(*s.TailY)) {
		return fmt.Errorf("speech bubble tail coordinates out of range")
	}
	if math.IsNaN(s.TailWidth) || math.IsInf(s.TailWidth, 0) ||
		(s.TailWidth != 0 && (s.TailWidth < minBubbleTailW || s.TailWidth > maxBubbleTailW)) {
		return fmt.Errorf("speech bubble tail_width_px must be 0 or in [%g, %g]", minBubbleTailW, maxBubbleTailW)
	}
	if s.Spikes != 0 && (s.Spikes < minBubbleSpikes || s.Spikes > maxBubbleSpikes) {
		return fmt.Errorf("speech bubble spikes must be 0 or in [%d, %d]", minBubbleSpikes, maxBubbleSpikes)
	}
	if math.IsNaN(s.Padding) || math.IsInf(s.Padding, 0) || s.Padding < 0 || s.Padding > maxBubblePad {
		return fmt.Errorf("speech bubble padding_px must be in [0, %g]", maxBubblePad)
	}
	if s.FillColor != "" {
		if _, err := parseColor(s.FillColor); err != nil {
			return fmt.Errorf("speech bubble fill_color: %w", err)
		}
	}
	if s.OutlineColor != "" {
		if _, err := parseColor(s.OutlineColor); err != nil {
			return fmt.Errorf("speech bubble outline_color: %w", err)
		}
	}
	if math.IsNaN(float64(s.OutlineWidth)) || math.IsInf(float64(s.OutlineWidth), 0) ||
		s.OutlineWidth < 0 || s.OutlineWidth > maxBubbleOutW {
		return fmt.Errorf("speech bubble outline_width_px must be in [0, %g]", maxBubbleOutW)
	}
	return nil
}

// ResolvePalette returns a cloned SpeechBubbleSpec with "$token" fill/outline colors resolved.
func (s *SpeechBubbleSpec) ResolvePalette(palette map[string]string) (*SpeechBubbleSpec, error) {
	if s == nil {
		return nil, nil
	}
	out := s.Clone()
	if out.FillColor != "" {
		resolved, err := resolvePaletteColor(palette, out.FillColor)
		if err != nil {
			return nil, fmt.Errorf("speech bubble fill_color: %w", err)
		}
		out.FillColor = resolved
	}
	if out.OutlineColor != "" {
		resolved, err := resolvePaletteColor(palette, out.OutlineColor)
		if err != nil {
			return nil, fmt.Errorf("speech bubble outline_color: %w", err)
		}
		out.OutlineColor = resolved
	}
	return out, nil
}

// Transform returns a deep copy of s with its bounding box, tail, padding, and widths transformed deterministically.
func (s *SpeechBubbleSpec) Transform(fn func(x, y float64) (float64, float64), scaleFactor float64) (*SpeechBubbleSpec, error) {
	if s == nil {
		return nil, nil
	}
	out := s.Clone()
	if fn != nil {
		if s.Width > 0 && s.Height > 0 {
			corners := [4][2]float64{
				{s.X, s.Y},
				{s.X + s.Width, s.Y},
				{s.X + s.Width, s.Y + s.Height},
				{s.X, s.Y + s.Height},
			}
			minX, minY := math.Inf(1), math.Inf(1)
			maxX, maxY := math.Inf(-1), math.Inf(-1)
			for _, c := range corners {
				nx, ny := fn(c[0], c[1])
				if !validPathPoint(nx, ny) {
					return nil, fmt.Errorf("transformed speech bubble coordinates exceed ±%d px", PathCoordinateLimit)
				}
				minX = min(minX, nx)
				minY = min(minY, ny)
				maxX = max(maxX, nx)
				maxY = max(maxY, ny)
			}
			out.X = minX
			out.Y = minY
			out.Width = maxX - minX
			out.Height = maxY - minY
		} else {
			nx, ny := fn(s.X, s.Y)
			if !validPathPoint(nx, ny) {
				return nil, fmt.Errorf("transformed speech bubble coordinates exceed ±%d px", PathCoordinateLimit)
			}
			out.X, out.Y = nx, ny
		}
		if s.TailX != nil && s.TailY != nil {
			tx, ty := fn(*s.TailX, *s.TailY)
			if !validPathPoint(tx, ty) {
				return nil, fmt.Errorf("transformed speech bubble tail exceeds ±%d px", PathCoordinateLimit)
			}
			out.TailX = &tx
			out.TailY = &ty
		}
	} else if scaleFactor > 0 && scaleFactor != 1 {
		out.Width = min(float64(PathCoordinateLimit*2), out.Width*scaleFactor)
		out.Height = min(float64(PathCoordinateLimit*2), out.Height*scaleFactor)
	}
	if scaleFactor > 0 && scaleFactor != 1 {
		if out.TailWidth > 0 {
			out.TailWidth = dryClampFloat(out.TailWidth*scaleFactor, minBubbleTailW, maxBubbleTailW)
		}
		if out.Padding > 0 {
			out.Padding = dryClampFloat(out.Padding*scaleFactor, 0, maxBubblePad)
		}
		if out.OutlineWidth > 0 {
			out.OutlineWidth = float32(dryClampFloat(float64(out.OutlineWidth)*scaleFactor, 0.25, maxBubbleOutW))
		}
	}
	return out, nil
}

// CompilePath generates a deterministic pure-vector closed SVG contour for the speech bubble,
// optionally sizing from autoBounds when Width and Height are 0, and smoothly unioning the
// speech tail (or appending descending thought dots for BubbleCloud).
func (s *SpeechBubbleSpec) CompilePath(autoBounds *BoundsInfo) (string, error) {
	if s == nil {
		return "", fmt.Errorf("speech bubble spec is nil")
	}
	if err := s.Validate(); err != nil {
		return "", err
	}

	bx, by, bw, bh := s.X, s.Y, s.Width, s.Height
	if bw <= 0 || bh <= 0 {
		if autoBounds == nil || autoBounds.Empty {
			return "", fmt.Errorf("speech bubble with zero width/height requires non-empty autoBounds")
		}
		pad := s.Padding
		if pad == 0 {
			pad = max(14.0, 0.22*min(autoBounds.Width, autoBounds.Height))
		}
		extra := 1.0
		if s.Kind == BubbleShout || s.Kind == BubbleFlash || s.Kind == BubbleCloud {
			extra = 1.25
		}
		padX := pad * extra
		padY := pad * extra
		bx = autoBounds.MinX - padX
		by = autoBounds.MinY - padY
		bw = autoBounds.Width + 2*padX
		bh = autoBounds.Height + 2*padY
	}
	if bw < 2 || bh < 2 {
		return "", fmt.Errorf("speech bubble effective dimensions too small (%g x %g)", bw, bh)
	}

	cx := bx + 0.5*bw
	cy := by + 0.5*bh
	rx := 0.5 * bw
	ry := 0.5 * bh

	var body []vec2
	switch s.Kind {
	case BubbleOval:
		body = buildBubbleOval(cx, cy, rx, ry, 48)
	case BubbleRounded:
		body = buildBubbleRounded(bx, by, bw, bh)
	case BubbleCloud:
		puffs := s.Spikes
		if puffs == 0 {
			puffs = 12
		}
		body = buildBubbleCloud(cx, cy, rx, ry, puffs, s.Seed)
	case BubbleShout:
		spikes := s.Spikes
		if spikes == 0 {
			spikes = 16
		}
		body = buildBubbleShout(cx, cy, rx, ry, spikes, s.Seed)
	case BubbleFlash:
		spikes := s.Spikes
		if spikes == 0 {
			spikes = 24
		}
		body = buildBubbleFlash(cx, cy, rx, ry, spikes, s.Seed)
	}

	if vec2SignedArea(body) < 0 {
		slices.Reverse(body)
	}
	bodyPath, err := formatBubbleContours([][]vec2{body})
	if err != nil {
		return "", err
	}

	if s.TailX == nil || s.TailY == nil {
		return bodyPath, nil
	}

	tip := vec2{*s.TailX, *s.TailY}
	tw := s.TailWidth
	if tw == 0 {
		tw = dryClampFloat(0.18*min(bw, bh), 8.0, 42.0)
	}

	// Cloud thought bubbles use descending circular thought dots toward (TailX, TailY).
	if s.Kind == BubbleCloud {
		dots := buildThoughtTailDots(vec2{cx, cy}, rx, ry, tip, tw)
		if len(dots) == 0 {
			return bodyPath, nil
		}
		all := make([][]vec2, 0, 1+len(dots))
		all = append(all, body)
		all = append(all, dots...)
		return formatBubbleContours(all)
	}

	// Skip tail union if tip lies well inside the bubble body.
	if pointInContoursNonZero(tip, [][]vec2{body}) {
		return bodyPath, nil
	}

	tailPoly := buildSpeechTailPoly(vec2{cx, cy}, rx, ry, tip, tw)
	if len(tailPoly) < 3 {
		return bodyPath, nil
	}
	if vec2SignedArea(tailPoly) < 0 {
		slices.Reverse(tailPoly)
	}
	tailPath, err := formatBubbleContours([][]vec2{tailPoly})
	if err != nil {
		return "", err
	}
	unioned, err := BooleanPath(bodyPath, tailPath, BoolUnion)
	if err != nil || unioned == "" {
		return bodyPath, nil
	}
	return unioned, nil
}

func buildBubbleOval(cx, cy, rx, ry float64, steps int) []vec2 {
	pts := make([]vec2, steps)
	for i := range steps {
		ang := 2 * math.Pi * float64(i) / float64(steps)
		pts[i] = vec2{cx + rx*math.Cos(ang), cy + ry*math.Sin(ang)}
	}
	return pts
}

func buildBubbleRounded(x, y, w, h float64) []vec2 {
	cr := min(w, h) * 0.28
	cr = min(cr, min(w*0.48, h*0.48))
	const cornerSteps = 8
	corners := [4]struct {
		cx, cy, a0, a1 float64
	}{
		{x + w - cr, y + cr, -0.5 * math.Pi, 0},
		{x + w - cr, y + h - cr, 0, 0.5 * math.Pi},
		{x + cr, y + h - cr, 0.5 * math.Pi, math.Pi},
		{x + cr, y + cr, math.Pi, 1.5 * math.Pi},
	}
	pts := make([]vec2, 0, 4*(cornerSteps+1))
	for _, c := range corners {
		for i := 0; i <= cornerSteps; i++ {
			ang := c.a0 + (c.a1-c.a0)*float64(i)/float64(cornerSteps)
			p := vec2{c.cx + cr*math.Cos(ang), c.cy + cr*math.Sin(ang)}
			if len(pts) == 0 || distVec2(pts[len(pts)-1], p) > 1e-5 {
				pts = append(pts, p)
			}
		}
	}
	return pts
}

func buildBubbleCloud(cx, cy, rx, ry float64, puffs int, seed uint32) []vec2 {
	const arcSteps = 6
	pts := make([]vec2, 0, puffs*arcSteps)
	for k := range puffs {
		a0 := 2 * math.Pi * float64(k) / float64(puffs)
		a1 := 2 * math.Pi * float64(k+1) / float64(puffs)
		p0 := vec2{cx + rx*0.88*math.Cos(a0), cy + ry*0.88*math.Sin(a0)}
		p1 := vec2{cx + rx*0.88*math.Cos(a1), cy + ry*0.88*math.Sin(a1)}
		mid := p0.add(p1).mul(0.5)
		chord := p1.sub(p0)
		chordLen := math.Hypot(chord.x, chord.y)
		if chordLen <= 1e-6 {
			continue
		}
		// Outward normal for CW ellipse in Y-down: (chord.y, -chord.x) normalized.
		outNorm := vec2{chord.y / chordLen, -chord.x / chordLen}
		// Ensure outward relative to center.
		if dotVec2(outNorm, mid.sub(vec2{cx, cy})) < 0 {
			outNorm = outNorm.mul(-1)
		}
		bulgeScale := 0.42 + 0.16*speedlineUnit(seed, k, 0)
		bulge := chordLen * bulgeScale
		for s := range arcSteps {
			t := float64(s) / float64(arcSteps)
			base := vec2{p0.x + t*(p1.x-p0.x), p0.y + t*(p1.y-p0.y)}
			lift := math.Sin(math.Pi*t) * bulge
			p := base.add(outNorm.mul(lift))
			if len(pts) == 0 || distVec2(pts[len(pts)-1], p) > 1e-5 {
				pts = append(pts, p)
			}
		}
	}
	return pts
}

func buildBubbleShout(cx, cy, rx, ry float64, spikes int, seed uint32) []vec2 {
	// Concave inward scallops between sharp jagged outer spikes.
	pts := make([]vec2, 0, spikes*4)
	for k := range spikes {
		aTip := 2 * math.Pi * (float64(k) + (speedlineUnit(seed, k, 0)-0.5)*0.22) / float64(spikes)
		aNext := 2 * math.Pi * (float64(k+1) + (speedlineUnit(seed, (k+1)%spikes, 0)-0.5)*0.22) / float64(spikes)
		tipMult := 1.02 + 0.24*speedlineUnit(seed, k, 1)
		valMult := 0.74 + 0.10*speedlineUnit(seed, k, 2)

		tip := vec2{cx + rx*tipMult*math.Cos(aTip), cy + ry*tipMult*math.Sin(aTip)}
		aMid := 0.5 * (aTip + aNext)
		valley := vec2{cx + rx*valMult*math.Cos(aMid), cy + ry*valMult*math.Sin(aMid)}
		// Add subtle concave shoulder points between tip and valley for authentic comic burst curves.
		aQ1 := aTip + 0.35*(aMid-aTip)
		aQ2 := aMid + 0.65*(aNext-aMid)
		nextTipMult := 1.02 + 0.24*speedlineUnit(seed, (k+1)%spikes, 1)
		sh1Mult := valMult + 0.28*(tipMult-valMult)
		sh2Mult := valMult + 0.28*(nextTipMult-valMult)

		pts = append(pts,
			tip,
			vec2{cx + rx*sh1Mult*math.Cos(aQ1), cy + ry*sh1Mult*math.Sin(aQ1)},
			valley,
			vec2{cx + rx*sh2Mult*math.Cos(aQ2), cy + ry*sh2Mult*math.Sin(aQ2)},
		)
	}
	return pts
}

func buildBubbleFlash(cx, cy, rx, ry float64, spikes int, seed uint32) []vec2 {
	// Dense sharp alternating rays radiating around a tight core.
	pts := make([]vec2, 0, spikes*2)
	for k := range spikes {
		aOut := 2 * math.Pi * float64(k) / float64(spikes)
		aIn := 2 * math.Pi * (float64(k) + 0.5) / float64(spikes)
		outMult := 1.04 + 0.20*speedlineUnit(seed^0x5a5a5a5a, k, 0)
		inMult := 0.80 + 0.08*speedlineUnit(seed^0x5a5a5a5a, k, 1)
		pts = append(pts,
			vec2{cx + rx*outMult*math.Cos(aOut), cy + ry*outMult*math.Sin(aOut)},
			vec2{cx + rx*inMult*math.Cos(aIn), cy + ry*inMult*math.Sin(aIn)},
		)
	}
	return pts
}

func buildSpeechTailPoly(center vec2, rx, ry float64, tip vec2, tailWidth float64) []vec2 {
	d := tip.sub(center)
	dist := math.Hypot(d.x, d.y)
	if dist <= 1e-6 {
		return nil
	}
	dir := d.mul(1.0 / dist)
	perp := vec2{-dir.y, dir.x}

	// Find approximate ellipse boundary distance along dir so base anchors securely inside the bubble.
	denom := math.Hypot(dir.x/max(rx, 1e-6), dir.y/max(ry, 1e-6))
	edgeDist := 1.0 / max(denom, 1e-6)
	anchorDist := edgeDist * 0.62
	baseCenter := center.add(dir.mul(anchorDist))

	halfW := min(0.5*tailWidth, min(rx, ry)*0.65)
	bLeft := baseCenter.add(perp.mul(halfW))
	bRight := baseCenter.sub(perp.mul(halfW))

	// Slight organic comic-tail curve (bows gently perpendicular to tail axis).
	midLeft := bLeft.add(tip).mul(0.5).add(perp.mul(halfW * 0.18))
	midRight := bRight.add(tip).mul(0.5).add(perp.mul(halfW * 0.08))

	return []vec2{bLeft, midLeft, tip, midRight, bRight}
}

func buildThoughtTailDots(center vec2, rx, ry float64, tip vec2, tailWidth float64) [][]vec2 {
	d := tip.sub(center)
	dist := math.Hypot(d.x, d.y)
	if dist <= 1e-6 {
		return nil
	}
	dir := d.mul(1.0 / dist)
	denom := math.Hypot(dir.x/max(rx, 1e-6), dir.y/max(ry, 1e-6))
	edgeDist := 1.0 / max(denom, 1e-6)
	if dist <= edgeDist*1.05 {
		return nil
	}

	startPt := center.add(dir.mul(edgeDist * 1.12))
	fracs := [3]float64{0.18, 0.56, 0.92}
	radii := [3]float64{
		max(3.5, tailWidth*0.36),
		max(2.5, tailWidth*0.24),
		max(1.8, tailWidth*0.14),
	}
	dots := make([][]vec2, 0, 3)
	for i := range 3 {
		pos := vec2{
			x: startPt.x + fracs[i]*(tip.x-startPt.x),
			y: startPt.y + fracs[i]*(tip.y-startPt.y),
		}
		dots = append(dots, makeCircleContour(pos, radii[i], 16))
	}
	return dots
}

func formatBubbleContours(contours [][]vec2) (string, error) {
	var out strings.Builder
	for _, contour := range contours {
		if len(contour) < 3 {
			continue
		}
		for i, p := range contour {
			if !validPathPoint(p.x, p.y) {
				return "", fmt.Errorf("speech bubble coordinates exceed ±%d px", PathCoordinateLimit)
			}
			if i == 0 {
				if out.Len() > 0 {
					out.WriteByte(' ')
				}
				out.WriteString("M ")
			} else {
				out.WriteString(" L ")
			}
			out.WriteString(fmtPathNum(p.x))
			out.WriteByte(' ')
			out.WriteString(fmtPathNum(p.y))
		}
		out.WriteString(" Z")
	}
	if out.Len() == 0 {
		return "", fmt.Errorf("speech bubble produced empty path")
	}
	return out.String(), nil
}
