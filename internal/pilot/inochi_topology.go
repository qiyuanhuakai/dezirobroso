package pilot

import (
	"fmt"
	"math"
)

// XY and UV are independent flat pairs in the registered crop's unit square.
// When VertsPx is set instead of XY, vertices are stored directly in source
// canvas pixels relative to the part pivot and scaled during export.
// Indices follow the same winding as the grid exporter.
type InochiTopology struct {
	XY      []float64 `json:"xy,omitempty"`
	VertsPx []float64 `json:"verts_px,omitempty"`
	UV      []float64 `json:"uv"`
	Indices []int     `json:"indices"`
}

func (t *InochiTopology) vertexCount() int {
	if len(t.VertsPx) > 0 {
		return len(t.VertsPx) / 2
	}
	return len(t.XY) / 2
}

func (t *InochiTopology) validate() error {
	usePx := len(t.VertsPx) > 0
	if usePx && len(t.XY) > 0 {
		return fmt.Errorf("cannot specify both xy and verts_px")
	}
	coords := t.XY
	if usePx {
		coords = t.VertsPx
	}
	n := len(coords) / 2
	if n < 3 || n > 4096 || len(coords) != 2*n || len(t.UV) != 2*n || len(t.Indices) == 0 || len(t.Indices) > 24576 || len(t.Indices)%3 != 0 {
		return fmt.Errorf("expected 3..4096 XY/UV pairs and 1..8192 triangles")
	}
	if usePx {
		for _, v := range coords {
			if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > float64(MaxCanvasDimension)*2 {
				return fmt.Errorf("expected finite verts_px coordinates within canvas range")
			}
		}
	} else {
		for _, v := range coords {
			if !(v >= 0 && v <= 1) {
				return fmt.Errorf("expected normalized coordinates")
			}
		}
	}
	for _, v := range t.UV {
		if !(v >= 0 && v <= 1) {
			return fmt.Errorf("expected normalized coordinates")
		}
	}
	used := make([]bool, n)
	edges := map[[2]int]bool{}
	for i := 0; i < len(t.Indices); i += 3 {
		tri := t.Indices[i : i+3]
		for j, v := range tri {
			if v < 0 || v >= n {
				return fmt.Errorf("triangle %d index outside vertex array", i/3)
			}
			used[v] = true
			edge := [2]int{v, tri[(j+1)%3]}
			if edges[edge] {
				return fmt.Errorf("triangle %d repeats an oriented edge", i/3)
			}
			edges[edge] = true
		}
		a, b, c := 2*tri[0], 2*tri[1], 2*tri[2]
		area := func(p []float64) float64 { return (p[b]-p[a])*(p[c+1]-p[a+1]) - (p[b+1]-p[a+1])*(p[c]-p[a]) }
		if usePx {
			if math.Abs(area(coords)) < 1e-10 || math.Abs(area(t.UV)) < 1e-10 {
				return fmt.Errorf("triangle %d has collapsed verts_px or UV", i/3)
			}
		} else {
			if area(coords) >= -1e-10 || math.Abs(area(t.UV)) < 1e-10 {
				return fmt.Errorf("triangle %d has invalid winding or collapsed XY/UV", i/3)
			}
		}
	}
	for i, v := range used {
		if !v {
			return fmt.Errorf("unused vertex %d", i)
		}
	}
	return nil
}
