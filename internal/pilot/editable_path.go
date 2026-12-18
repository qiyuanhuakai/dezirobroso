package pilot

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const MinPathScale = .01
const MaxPathScale = 4.0

// TranslatePath applies a document-pixel offset to anchors and Bézier controls.
func TranslatePath(value string, dx, dy float32) (string, error) {
	return mapPathPoints(value, "translated", func(p PathPoint) (float64, float64) {
		return float64(p.X) + float64(dx), float64(p.Y) + float64(dy)
	})
}

// ScalePath scales anchors and controls around an origin in document pixels.
// It leaves paint style, including the stroke width, to the caller.
func ScalePath(value string, origin PathPoint, sx, sy float32) (string, error) {
	if !(sx >= MinPathScale && sx <= MaxPathScale && sy >= MinPathScale && sy <= MaxPathScale) {
		return "", fmt.Errorf("path scale factors must be in [%g, %g]", MinPathScale, MaxPathScale)
	}
	ox, oy := float64(origin.X), float64(origin.Y)
	if !validPathPoint(ox, oy) {
		return "", fmt.Errorf("path scale origin exceeds ±%d px", PathCoordinateLimit)
	}
	return mapPathPoints(value, "scaled", func(p PathPoint) (float64, float64) {
		return ox + (float64(p.X)-ox)*float64(sx), oy + (float64(p.Y)-oy)*float64(sy)
	})
}

// RotatePath rotates anchors and Bézier controls around an origin by angleDeg degrees clockwise in document pixels.
func RotatePath(value string, origin PathPoint, angleDeg float64) (string, error) {
	if math.IsNaN(angleDeg) || math.IsInf(angleDeg, 0) {
		return "", fmt.Errorf("path rotation angle must be finite")
	}
	ox, oy := float64(origin.X), float64(origin.Y)
	if !validPathPoint(ox, oy) {
		return "", fmt.Errorf("path rotation origin exceeds ±%d px", PathCoordinateLimit)
	}
	sin, cos := math.Sincos(angleDeg * math.Pi / 180)
	return mapPathPoints(value, "rotated", func(p PathPoint) (float64, float64) {
		dx, dy := float64(p.X)-ox, float64(p.Y)-oy
		return ox + dx*cos - dy*sin, oy + dx*sin + dy*cos
	})
}

func mapPathPoints(value, operation string, transform func(PathPoint) (float64, float64)) (string, error) {
	path, err := ParseEditablePath(value)
	if err != nil {
		return "", err
	}
	changed := false
	for i := range path {
		for j, p := range path[i].Points {
			x, y := transform(p)
			if !validPathPoint(x, y) {
				return "", fmt.Errorf("%s path coordinates exceed ±%d px", operation, PathCoordinateLimit)
			}
			moved := PathPoint{X: float32(x), Y: float32(y)}
			changed = changed || moved != p
			path[i].Points[j] = moved
		}
	}
	if !changed {
		return value, nil
	}
	return path.String(), nil
}

func validPathPoint(x, y float64) bool {
	return x >= -PathCoordinateLimit && x <= PathCoordinateLimit && y >= -PathCoordinateLimit && y <= PathCoordinateLimit
}

// PathPoint is a point in document pixels. The final point of an M, L, Q or C
// command is its anchor. Earlier points are Bézier controls.
type PathPoint struct {
	X, Y float32
}

type PathCommand struct {
	Kind   string
	Points []PathPoint
}

// EditablePath describes the renderer's path geometry. Paint style determines whether it must close.
type EditablePath []PathCommand

func ParseEditablePath(value string) (EditablePath, error) {
	segments, err := parseContours(value, true)
	if err != nil {
		return nil, err
	}
	path := make(EditablePath, len(segments))
	for i, segment := range segments {
		points := make([]PathPoint, pathPointCount(segment.kind))
		for j, point := range segment.points[:len(points)] {
			points[j] = PathPoint{point.x, point.y}
		}
		path[i] = PathCommand{segment.kind, points}
	}
	return path, nil
}

func (path EditablePath) String() string {
	var out strings.Builder
	for i, command := range path {
		if i != 0 {
			out.WriteByte(' ')
		}
		out.WriteString(command.Kind)
		for _, point := range command.Points {
			out.WriteByte(' ')
			out.WriteString(strconv.FormatFloat(float64(point.X), 'f', -1, 32))
			out.WriteByte(' ')
			out.WriteString(strconv.FormatFloat(float64(point.Y), 'f', -1, 32))
		}
	}
	return out.String()
}
