package pilot

import (
	"fmt"
	"math"
)

// XY and UV are independent flat pairs in the registered crop's unit square.
// Indices follow the same winding as the grid exporter.
type InochiTopology struct {
	XY      []float64 `json:"xy"`
	UV      []float64 `json:"uv"`
	Indices []int     `json:"indices"`
}

func (t *InochiTopology) validate() error {
	n := len(t.XY) / 2
	if n < 3 || n > 4096 || len(t.XY) != 2*n || len(t.UV) != 2*n || len(t.Indices) == 0 || len(t.Indices) > 24576 || len(t.Indices)%3 != 0 {
		return fmt.Errorf("expected 3..4096 XY/UV pairs and 1..8192 triangles")
	}
	for _, coords := range [][]float64{t.XY, t.UV} {
		for _, v := range coords {
			if !(v >= 0 && v <= 1) {
				return fmt.Errorf("expected normalized coordinates")
			}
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
		if area(t.XY) >= -1e-10 || math.Abs(area(t.UV)) < 1e-10 {
			return fmt.Errorf("triangle %d has invalid winding or collapsed XY/UV", i/3)
		}
	}
	for i, v := range used {
		if !v {
			return fmt.Errorf("unused vertex %d", i)
		}
	}
	return nil
}
