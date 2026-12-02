package pilot

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
}

func (h Hatch) MarshalJSON() ([]byte, error) {
	type wire Hatch
	if h.Angle == 0 {
		h.Angle = 0
	}
	return json.Marshal(wire(h))
}

func (h Hatch) Available() bool {
	return h.Generator == HatchGenerator || h.Generator == HatchBandGenerator
}

func (h Hatch) validate() error {
	if h.Band != nil || h.Generator == HatchBandGenerator {
		return h.validateBand()
	}
	if h.Generator == "" || h.CoordinateSpace != "document" ||
		!(h.BaseSpacing >= 2 && h.BaseSpacing <= 128 && h.Angle >= -180 && h.Angle <= 180 &&
			h.LineLength >= 0.25 && h.LineLength <= maxHatchLineLength && h.LineWidth >= 0.125 && h.LineWidth <= maxHatchLineWidth) {
		return errors.New("invalid document hatch recipe")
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
		return h.validateBand()
	}
	_, _, err := h.editingSegments()
	return err
}

type guideSegment struct {
	x, y, dx, dy float64
	start, end   float64
}

func (h Hatch) editingSegments() ([]guideSegment, int, error) {
	if err := h.validate(); err != nil {
		return nil, 0, err
	}
	if !h.Available() {
		return nil, 0, fmt.Errorf("E_UNSUPPORTED_GENERATOR: hatch generator %q", h.Generator)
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
		return nil, 0, errors.New("hatch guide has zero length")
	}
	step := hatchLattice / h.Subdivisions
	pitch := h.BaseSpacing / hatchLattice
	lastSlot := int(math.Floor(length / pitch))
	count := lastSlot/step + 1
	if count > MaxHatchLines {
		return nil, 0, fmt.Errorf("E_RESOURCE_LIMIT: hatch would generate %d lines, limit %d", count, MaxHatchLines)
	}
	return segments, count, nil
}

func (h Hatch) outline() (string, []int, error) {
	segments, count, err := h.editingSegments()
	if err != nil {
		return "", nil, err
	}
	step, pitch := hatchLattice/h.Subdivisions, h.BaseSpacing/hatchLattice
	sin, cos := math.Sincos(h.Angle * math.Pi / 180)
	slots := make([]int, 0, count)
	var path strings.Builder
	at := 0
	for i := range count {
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
		appendHatchLine(&path, x, y, ux, uy, h.LineLength/2, h.LineWidth/2)
		slots = append(slots, slot)
	}
	return path.String(), slots, nil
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
