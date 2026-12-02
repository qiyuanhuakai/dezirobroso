package pilot

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// HatchBand lays strokes between the paired cubic edges of its clip shape.
type HatchBand struct {
	Count    int          `json:"count"`
	Bow      float64      `json:"bow_px,omitempty"`
	Stations []GuidePoint `json:"stations,omitempty"`
}

func (b HatchBand) count() int {
	if len(b.Stations) == 0 {
		return b.Count
	}
	return len(b.Stations)
}

func (b HatchBand) station(index int) GuidePoint {
	switch index {
	case 0:
		return GuidePoint{0, 0}
	case len(b.Stations) + 1:
		return GuidePoint{1, 1}
	default:
		return b.Stations[index-1]
	}
}

func (h Hatch) validateBand() error {
	if h.Band == nil || h.Generator == "" || h.Generator == HatchGenerator ||
		h.CoordinateSpace != "document" || len(h.Guide) != 0 || h.BaseSpacing != 0 ||
		h.Angle != 0 || h.LineLength != 0 ||
		!(h.LineWidth >= .125 && h.LineWidth <= maxHatchLineWidth) ||
		!(math.Abs(h.Band.Bow) <= maxHatchLineWidth) {
		return errors.New("invalid document band hatch recipe")
	}
	switch h.Subdivisions {
	case 1, 2, 4, 8:
	default:
		return errors.New("hatch subdivisions must be 1, 2, 4 or 8")
	}
	count := h.Band.count()
	if count < 1 || count > (MaxHatchLines+1)/h.Subdivisions-1 {
		return fmt.Errorf("E_RESOURCE_LIMIT: band hatch requires 1–%d generated lines", MaxHatchLines)
	}
	if len(h.Band.Stations) != 0 && h.Band.Count != 0 && h.Band.Count != count {
		return errors.New("band hatch count must match the number of stations when both are set")
	}
	previous := GuidePoint{0, 0}
	for _, station := range h.Band.Stations {
		if !(station[0] > previous[0] && station[0] < 1 &&
			station[1] > previous[1] && station[1] < 1) {
			return errors.New("band hatch stations must advance along both edges between 0 and 1")
		}
		previous = station
	}
	return nil
}

func (h Hatch) outlineForClip(clip string) (string, []int, error) {
	if h.Band == nil && h.Generator != HatchBandGenerator {
		return h.outline()
	}
	if err := h.validateBand(); err != nil {
		return "", nil, err
	}
	if h.Generator != HatchBandGenerator {
		return "", nil, fmt.Errorf("E_UNSUPPORTED_GENERATOR: hatch generator %q", h.Generator)
	}
	path, err := ParseEditablePath(clip)
	if err != nil {
		return "", nil, fmt.Errorf("E_GEOMETRY: invalid band hatch clip: %w", err)
	}
	if len(path) != 5 || path[0].Kind != "M" || path[1].Kind != "C" ||
		path[2].Kind != "L" || path[3].Kind != "C" || path[4].Kind != "Z" {
		return "", nil, errors.New("E_GEOMETRY: band hatch clip needs one M C L C Z contour")
	}
	top := [4]PathPoint{path[0].Points[0], path[1].Points[0], path[1].Points[1], path[1].Points[2]}
	foot := [4]PathPoint{path[3].Points[2], path[3].Points[1], path[3].Points[0], path[2].Points[0]}
	count := (h.Band.count()+1)*h.Subdivisions - 1
	step := hatchLattice / h.Subdivisions
	slots := make([]int, 0, count)
	var out strings.Builder
	for i := 1; i <= count; i++ {
		t := float64(i) / float64(count+1)
		upper, lower := t, t
		if len(h.Band.Stations) != 0 {
			index := i / h.Subdivisions
			fraction := float64(i%h.Subdivisions) / float64(h.Subdivisions)
			start, end := h.Band.station(index), h.Band.station(index+1)
			upper = start[0] + (end[0]-start[0])*fraction
			lower = start[1] + (end[1]-start[1])*fraction
		}
		ax, ay := cubicRailPoint(top, upper)
		bx, by := cubicRailPoint(foot, lower)
		dx, dy := bx-ax, by-ay
		length := math.Hypot(dx, dy)
		if length < 1.0/256 {
			return "", nil, fmt.Errorf("E_GEOMETRY: band hatch edges meet at slot %d", i*step)
		}
		if i > 1 {
			out.WriteByte('\n')
		}
		appendBandLine(&out, ax, ay, dx, dy, dy/length, -dx/length, h.LineWidth/2, h.Band.Bow)
		slots = append(slots, i*step)
	}
	return out.String(), slots, nil
}

func cubicRailPoint(rail [4]PathPoint, t float64) (float64, float64) {
	w := 1 - t
	weights := [4]float64{w * w * w, 3 * w * w * t, 3 * w * t * t, t * t * t}
	var x, y float64
	for i, point := range rail {
		x += float64(point.X) * weights[i]
		y += float64(point.Y) * weights[i]
	}
	return x, y
}

func appendBandLine(out *strings.Builder, ax, ay, dx, dy, nx, ny, halfWidth, bow float64) {
	bx, by := ax+dx, ay+dy
	fmt.Fprintf(out, "M %s %s", pressureCoordinate(ax+nx*halfWidth), pressureCoordinate(ay+ny*halfWidth))
	if bow == 0 {
		appendPressureVertex(out, false, bx+nx*halfWidth, by+ny*halfWidth)
		appendPressureVertex(out, false, bx-nx*halfWidth, by-ny*halfWidth)
		appendPressureVertex(out, false, ax-nx*halfWidth, ay-ny*halfWidth)
	} else {
		// Raising both cubic controls by 4/3 of the bow gives the requested
		// offset at the midpoint while leaving both rail anchors untouched.
		lift := 4 * bow / 3
		upper, lower := lift+halfWidth, lift-halfWidth
		fmt.Fprintf(out, " C %s %s %s %s %s %s",
			pressureCoordinate(ax+dx/3+nx*upper), pressureCoordinate(ay+dy/3+ny*upper),
			pressureCoordinate(bx-dx/3+nx*upper), pressureCoordinate(by-dy/3+ny*upper),
			pressureCoordinate(bx+nx*halfWidth), pressureCoordinate(by+ny*halfWidth))
		appendPressureVertex(out, false, bx-nx*halfWidth, by-ny*halfWidth)
		fmt.Fprintf(out, " C %s %s %s %s %s %s",
			pressureCoordinate(bx-dx/3+nx*lower), pressureCoordinate(by-dy/3+ny*lower),
			pressureCoordinate(ax+dx/3+nx*lower), pressureCoordinate(ay+dy/3+ny*lower),
			pressureCoordinate(ax-nx*halfWidth), pressureCoordinate(ay-ny*halfWidth))
	}
	out.WriteString(" Z")
}
