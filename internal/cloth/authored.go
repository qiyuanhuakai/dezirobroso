package cloth

import (
	"fmt"
	"math"
	"slices"
)

// NewAuthored constructs distance constraints once per shared triangle edge.
// targets in Follow are animated world positions, never the last simulation.
func NewAuthored(rest []Point, indices []int, pinned []bool) (*Mesh, error) {
	if len(rest) < 3 || len(rest) > 4096 || len(pinned) != len(rest) || !slices.Contains(pinned, true) || len(indices) == 0 || len(indices)%3 != 0 || len(indices) > 24576 {
		return nil, fmt.Errorf("invalid cloth topology or pins")
	}
	m := &Mesh{rest: slices.Clone(rest), pinned: slices.Clone(pinned), Points: slices.Clone(rest), previous: slices.Clone(rest)}
	edges := map[[2]int]bool{}
	for i := 0; i < len(indices); i += 3 {
		tri := [3]int(indices[i : i+3])
		m.Triangles = append(m.Triangles, tri)
		for j, a := range tri {
			b := tri[(j+1)%3]
			if a > b {
				a, b = b, a
			}
			if a < 0 || b >= len(rest) {
				return nil, fmt.Errorf("invalid cloth index")
			}
			key := [2]int{a, b}
			if edges[key] {
				continue
			}
			edges[key] = true
			length := rest[a].Sub(rest[b]).Length()
			if !(length > 1e-8) || math.IsInf(length, 0) {
				return nil, fmt.Errorf("invalid cloth edge")
			}
			m.links = append(m.links, link{a: a, b: b, rest: length, compliance: DefaultShearCompliance})
		}
	}
	return m, nil
}

// Follow advances a single fixed step. The caller owns the time accumulator.
func (m *Mesh) Follow(targets []Point, reset bool) {
	if reset {
		copy(m.Points, targets)
		copy(m.previous, targets)
		return
	}
	for i, c := range m.links {
		m.links[i].rest = targets[c.a].Sub(targets[c.b]).Length()
	}
	m.step(Controls{DampingPerSecond: 9}, targets)
}
