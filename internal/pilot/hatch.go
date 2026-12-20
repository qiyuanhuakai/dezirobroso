package pilot

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	HatchGenerator      = "guide-hatch.v1"
	HatchBandGenerator  = "band-hatch.v1"
	MaxHatchGuidePoints = 128
	MaxHatchLines       = 512
	maxHatchLineLength  = 128
	maxHatchLineWidth   = 12
	hatchLattice        = 8
	crossHatchSlotBase  = MaxHatchLines * hatchLattice
)

type GuidePoint [2]float64

func (p GuidePoint) MarshalJSON() ([]byte, error) {
	for i, v := range p {
		if v == 0 {
			p[i] = 0
		}
	}
	return json.Marshal([2]float64(p))
}

func (p *GuidePoint) UnmarshalJSON(data []byte) error {
	var values []*float64
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	if len(values) != 2 || values[0] == nil || values[1] == nil {
		return errors.New("a guide point needs numeric x and y")
	}
	*p = GuidePoint{*values[0], *values[1]}
	return nil
}

type Hatch struct {
	Generator       string       `json:"generator"`
	CoordinateSpace string       `json:"coordinate_space"`
	Guide           []GuidePoint `json:"guide"`
	BaseSpacing     float64      `json:"base_spacing_px"`
	Subdivisions    int          `json:"subdivisions"`
	Angle           float64      `json:"angle_degrees"`
	LineLength      float64      `json:"line_length_px"`
	LineWidth       float64      `json:"line_width_px"`
	Band            *HatchBand   `json:"band,omitempty"`
	TaperStart      float64      `json:"taper_start,omitempty"`
	TaperEnd        float64      `json:"taper_end,omitempty"`
	CrossAngle      *float64     `json:"cross_angle_degrees,omitempty"`
	CrossSpacing    float64      `json:"cross_spacing_px,omitempty"`
}

func (h Hatch) MarshalJSON() ([]byte, error) {
	type wire Hatch
	if h.Angle == 0 {
		h.Angle = 0
	}
	if h.TaperStart == 0 {
		h.TaperStart = 0
	}
	if h.TaperEnd == 0 {
		h.TaperEnd = 0
	}
	if h.CrossSpacing == 0 {
		h.CrossSpacing = 0
	}
	if h.CrossAngle != nil && *h.CrossAngle == 0 {
		z := 0.0
		h.CrossAngle = &z
	}
	return json.Marshal(wire(h))
}

func (h Hatch) Available() bool {
	return h.Generator == HatchGenerator || h.Generator == HatchBandGenerator
}

func (h Hatch) validate() error {
	if h.Band != nil || h.Generator == HatchBandGenerator {
		if h.TaperStart != 0 || h.TaperEnd != 0 || h.CrossAngle != nil || h.CrossSpacing != 0 {
			return errors.New("taper and cross-hatch options require guide-hatch.v1")
		}
		return h.validateBand()
	}
	if h.Generator == "" || h.CoordinateSpace != "document" ||
		!(h.BaseSpacing >= 2 && h.BaseSpacing <= 128 && h.Angle >= -180 && h.Angle <= 180 &&
			h.LineLength >= 0.25 && h.LineLength <= maxHatchLineLength && h.LineWidth >= 0.125 && h.LineWidth <= maxHatchLineWidth) {
		return errors.New("invalid document hatch recipe")
	}
	if !(h.TaperStart >= 0 && h.TaperStart <= 0.5) {
		return errors.New("hatch taper_start must be in [0, 0.5]")
	}
	if !(h.TaperEnd >= 0 && h.TaperEnd <= 0.5) {
		return errors.New("hatch taper_end must be in [0, 0.5]")
	}
	if h.CrossAngle != nil {
		if !(*h.CrossAngle >= -180 && *h.CrossAngle <= 180) {
			return errors.New("hatch cross_angle_degrees must be in [-180, 180]")
		}
		if h.CrossSpacing != 0 && !(h.CrossSpacing >= 2 && h.CrossSpacing <= 128) {
			return errors.New("hatch cross_spacing_px must be 0 or in [2, 128]")
		}
	} else if h.CrossSpacing != 0 {
		return errors.New("hatch cross_spacing_px requires cross_angle_degrees")
	}
	switch h.Subdivisions {
	case 1, 2, 4, 8:
	default:
		return errors.New("hatch subdivisions must be 1, 2, 4 or 8")
	}
	if len(h.Guide) < 2 || len(h.Guide) > MaxHatchGuidePoints {
		return fmt.Errorf("E_RESOURCE_LIMIT: hatch guide requires 2–%d points", MaxHatchGuidePoints)
	}
	for _, p := range h.Guide {
		if !(math.Abs(p[0]) <= BrushCoordinateLimit && math.Abs(p[1]) <= BrushCoordinateLimit) {
			return errors.New("invalid hatch guide point")
		}
	}
	return nil
}

func (h Hatch) ValidateForEditing() error {
	if h.Generator == HatchBandGenerator {
		return h.validate()
	}
	_, _, _, err := h.editingSegments()
	return err
}

type guideSegment struct {
	x, y, dx, dy float64
	start, end   float64
}

func (h Hatch) effectiveCrossSpacing() float64 {
	if h.CrossSpacing > 0 {
		return h.CrossSpacing
	}
	return h.BaseSpacing
}

func (h Hatch) editingSegments() ([]guideSegment, int, int, error) {
	if err := h.validate(); err != nil {
		return nil, 0, 0, err
	}
	if !h.Available() {
		return nil, 0, 0, fmt.Errorf("E_UNSUPPORTED_GENERATOR: hatch generator %q", h.Generator)
	}
	var segments []guideSegment
	var length float64
	for i := 1; i < len(h.Guide); i++ {
		a, b := h.Guide[i-1], h.Guide[i]
		dx, dy := b[0]-a[0], b[1]-a[1]
		l := math.Hypot(dx, dy)
		if l == 0 {
			continue
		}
		segments = append(segments, guideSegment{a[0], a[1], dx / l, dy / l, length, length + l})
		length += l
	}
	if len(segments) == 0 {
		return nil, 0, 0, errors.New("hatch guide has zero length")
	}
	step := hatchLattice / h.Subdivisions
	pitch := h.BaseSpacing / hatchLattice
	lastSlot := int(math.Floor(length / pitch))
	count1 := lastSlot/step + 1
	count2 := 0
	if h.CrossAngle != nil {
		pitch2 := h.effectiveCrossSpacing() / hatchLattice
		lastSlot2 := int(math.Floor(length / pitch2))
		count2 = lastSlot2/step + 1
	}
	if count1+count2 > MaxHatchLines {
		return nil, 0, 0, fmt.Errorf("E_RESOURCE_LIMIT: hatch would generate %d lines, limit %d", count1+count2, MaxHatchLines)
	}
	return segments, count1, count2, nil
}

func (h Hatch) outline() (string, []int, error) {
	segments, count1, count2, err := h.editingSegments()
	if err != nil {
		return "", nil, err
	}
	step, pitch := hatchLattice/h.Subdivisions, h.BaseSpacing/hatchLattice
	sin, cos := math.Sincos(h.Angle * math.Pi / 180)
	slots := make([]int, 0, count1+count2)
	var path strings.Builder
	at := 0
	for i := range count1 {
		slot := i * step
		distance := float64(slot) * pitch
		for at+1 < len(segments) && distance >= segments[at].end {
			at++
		}
		g := segments[at]
		on := min(distance, g.end) - g.start
		x, y := g.x+on*g.dx, g.y+on*g.dy
		ux, uy := g.dx*cos-g.dy*sin, g.dx*sin+g.dy*cos
		if i != 0 {
			path.WriteByte('\n')
		}
		appendHatchLineStyled(&path, x, y, ux, uy, h.LineLength/2, h.LineWidth/2, h.TaperStart, h.TaperEnd)
		slots = append(slots, slot)
	}
	if h.CrossAngle != nil && count2 > 0 {
		pitch2 := h.effectiveCrossSpacing() / hatchLattice
		sin2, cos2 := math.Sincos(*h.CrossAngle * math.Pi / 180)
		at2 := 0
		for j := range count2 {
			slot := j * step
			distance := float64(slot) * pitch2
			for at2+1 < len(segments) && distance >= segments[at2].end {
				at2++
			}
			g := segments[at2]
			on := min(distance, g.end) - g.start
			x, y := g.x+on*g.dx, g.y+on*g.dy
			ux, uy := g.dx*cos2-g.dy*sin2, g.dx*sin2+g.dy*cos2
			path.WriteByte('\n')
			appendHatchLineStyled(&path, x, y, ux, uy, h.LineLength/2, h.LineWidth/2, h.TaperStart, h.TaperEnd)
			slots = append(slots, crossHatchSlotBase+slot)
		}
	}
	return path.String(), slots, nil
}

func appendHatchLineStyled(path *strings.Builder, x, y, dx, dy, halfLength, halfWidth, taperStart, taperEnd float64) {
	if taperStart == 0 && taperEnd == 0 {
		appendHatchLine(path, x, y, dx, dy, halfLength, halfWidth)
		return
	}
	lx, ly := dx*halfLength, dy*halfLength
	nx, ny := dy*halfWidth, -dx*halfWidth
	// Parameter u in [0, 1] maps along the stroke centerline from (x-lx, y-ly) to (x+lx, y+ly).
	at := func(u float64) (float64, float64) {
		s := 2*u - 1
		return x + s*lx, y + s*ly
	}
	t0 := taperStart
	t1 := 1.0 - taperEnd
	switch {
	case taperStart > 0 && taperEnd > 0:
		sx, sy := at(0)
		ex, ey := at(1)
		appendPressureVertex(path, true, sx, sy)
		if t1 > t0+1e-9 {
			ax, ay := at(t0)
			bx, by := at(t1)
			appendPressureVertex(path, false, ax+nx, ay+ny)
			appendPressureVertex(path, false, bx+nx, by+ny)
			appendPressureVertex(path, false, ex, ey)
			appendPressureVertex(path, false, bx-nx, by-ny)
			appendPressureVertex(path, false, ax-nx, ay-ny)
		} else {
			mx, my := at(0.5)
			appendPressureVertex(path, false, mx+nx, my+ny)
			appendPressureVertex(path, false, ex, ey)
			appendPressureVertex(path, false, mx-nx, my-ny)
		}
	case taperStart > 0:
		sx, sy := at(0)
		ax, ay := at(t0)
		ex, ey := at(1)
		appendPressureVertex(path, true, sx, sy)
		appendPressureVertex(path, false, ax+nx, ay+ny)
		appendPressureVertex(path, false, ex+nx, ey+ny)
		appendPressureVertex(path, false, ex-nx, ey-ny)
		appendPressureVertex(path, false, ax-nx, ay-ny)
	default: // taperEnd > 0
		sx, sy := at(0)
		bx, by := at(t1)
		ex, ey := at(1)
		appendPressureVertex(path, true, sx+nx, sy+ny)
		appendPressureVertex(path, false, bx+nx, by+ny)
		appendPressureVertex(path, false, ex, ey)
		appendPressureVertex(path, false, bx-nx, by-ny)
		appendPressureVertex(path, false, sx-nx, sy-ny)
	}
	path.WriteString(" Z")
}

func appendHatchLine(path *strings.Builder, x, y, dx, dy, halfLength, halfWidth float64) {
	lx, ly := dx*halfLength, dy*halfLength
	nx, ny := dy*halfWidth, -dx*halfWidth
	appendPressureVertex(path, true, x-lx+nx, y-ly+ny)
	appendPressureVertex(path, false, x+lx+nx, y+ly+ny)
	appendPressureVertex(path, false, x+lx-nx, y+ly-ny)
	appendPressureVertex(path, false, x-lx-nx, y-ly-ny)
	path.WriteString(" Z")
}

func (h Hatch) binding(path string, slots []int, clip string) (string, error) {
	bandRegion := ""
	if h.Band != nil && len(slots) != 0 {
		bandRegion = clip
	}
	data, err := json.Marshal(struct {
		Recipe Hatch  `json:"recipe"`
		Path   string `json:"path"`
		Slots  []int  `json:"slots"`
		Region string `json:"band_region,omitempty"`
	}{h, path, slots, bandRegion})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func validateHatchSlots(path string, slots []int) error {
	if len(slots) == 0 || len(slots) > MaxHatchLines || strings.Count(path, "\n")+1 != len(slots) {
		return errors.New("hatch geometry does not match its frozen slots")
	}
	last := -1
	for _, slot := range slots {
		if slot <= last {
			return errors.New("hatch slots must be nonnegative and in ascending order")
		}
		last = slot
	}
	return nil
}

// TransformHatch returns a deep copy of h with its guide points, spacing, line
// dimensions, and relative angles transformed deterministically.
func TransformHatch(h *Hatch, fn func(x, y float64) (float64, float64), scaleFactor float64, rotDeg float64, flipAxis string) (*Hatch, error) {
	if h == nil {
		return nil, nil
	}
	_ = rotDeg // Guide hatch angles are relative to the guide tangent, which rotates with Guide.
	out := *h
	if h.Band != nil {
		b := *h.Band
		if h.Band.Stations != nil {
			b.Stations = slices.Clone(h.Band.Stations)
		}
		if scaleFactor > 0 && scaleFactor != 1 {
			b.Bow = hatchClampFloat(b.Bow*scaleFactor, -maxHatchLineWidth, maxHatchLineWidth)
		}
		if flipAxis != "" && b.Bow != 0 {
			b.Bow = -b.Bow
		}
		out.Band = &b
	}
	if h.Band != nil || h.Generator == HatchBandGenerator {
		if scaleFactor > 0 && scaleFactor != 1 {
			out.LineWidth = hatchClampFloat(out.LineWidth*scaleFactor, 0.125, maxHatchLineWidth)
		}
		return &out, nil
	}
	if h.Guide != nil {
		out.Guide = make([]GuidePoint, len(h.Guide))
		for i, p := range h.Guide {
			nx, ny := fn(p[0], p[1])
			if !(math.Abs(nx) <= BrushCoordinateLimit && math.Abs(ny) <= BrushCoordinateLimit) {
				return nil, fmt.Errorf("transformed hatch guide point %d exceeds ±%d px", i, BrushCoordinateLimit)
			}
			out.Guide[i] = GuidePoint{nx, ny}
		}
	}
	if scaleFactor > 0 && scaleFactor != 1 {
		out.BaseSpacing = hatchClampFloat(out.BaseSpacing*scaleFactor, 2, 128)
		out.LineLength = hatchClampFloat(out.LineLength*scaleFactor, 0.25, maxHatchLineLength)
		out.LineWidth = hatchClampFloat(out.LineWidth*scaleFactor, 0.125, maxHatchLineWidth)
		if out.CrossSpacing > 0 {
			out.CrossSpacing = hatchClampFloat(out.CrossSpacing*scaleFactor, 2, 128)
		}
	}
	// Reflecting either axis reverses handedness relative to the guide tangent,
	// so relative hatch angles negate.
	if flipAxis != "" {
		out.Angle = hatchNormalizeAngleDeg(-out.Angle)
	}
	if h.CrossAngle != nil {
		ca := *h.CrossAngle
		if flipAxis != "" {
			ca = hatchNormalizeAngleDeg(-ca)
		}
		out.CrossAngle = &ca
	}
	return &out, nil
}

func hatchClampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func hatchNormalizeAngleDeg(deg float64) float64 {
	deg = math.Mod(deg, 360)
	if deg > 180 {
		deg -= 360
	} else if deg < -180 {
		deg += 360
	}
	if deg == 0 {
		return 0
	}
	return deg
}
