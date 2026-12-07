package rigreview

import (
	"encoding/json"
	"fmt"
	"math"
)

// inspectGrid checks a finite lattice including shared edges and each center.
// Sparse keys require the SDK's fill rules and are deliberately not inferred.
func inspectGrid(r *Report, part *Part, p parameter, b binding, budget *int64) error {
	var cells [][][][]float64
	if err := json.Unmarshal(b.Values, &cells); err != nil {
		return err
	}
	nx, ny := len(p.Axis[0]), len(p.Axis[1])
	for _, axis := range p.Axis {
		for i := 1; i < len(axis); i++ {
			if axis[i] <= axis[i-1] {
				return fmt.Errorf("%s: non-increasing axis", p.Name)
			}
		}
	}
	if len(cells) != nx {
		return fmt.Errorf("%s: invalid grid", p.Name)
	}
	for x, row := range cells {
		if len(row) != ny {
			r.Skipped++
			return nil
		}
		for y, key := range row {
			if len(b.Set) > 0 && (x >= len(b.Set) || y >= len(b.Set[x]) || !b.Set[x][y]) {
				r.Skipped++
				return nil
			}
			if len(key) != len(part.Mesh.Verts)/2 {
				return fmt.Errorf("%s: invalid grid offsets", p.Name)
			}
			for _, v := range key {
				if len(v) != 2 {
					return fmt.Errorf("%s: invalid vertex offset", p.Name)
				}
			}
		}
	}
	*budget -= int64(nx-1) * int64(ny-1) * 25 * int64(len(part.Mesh.Indices)/3)
	if *budget < 0 {
		return fmt.Errorf("mesh interval budget exceeded")
	}
	r.Checked++
	r.Cells += (nx - 1) * (ny - 1)
	r.Samples += (nx - 1) * (ny - 1) * 25
	for j := 0; j < len(part.Mesh.Indices); j += 3 {
		tri := part.Mesh.Indices[j : j+3]
		var rest [3]point
		for i, index := range tri {
			rest[i] = point(part.Mesh.Verts[2*index : 2*index+2])
		}
		area := func(q [3]point) float64 { return cross(sub(q[1], q[0]), sub(q[2], q[0])) }
		base := area(rest)
		if base == 0 || math.IsInf(base, 0) || math.IsNaN(base) {
			return fmt.Errorf("%s: degenerate rest triangle %d", part.Name, j/3)
		}
		for x := 0; x < nx-1; x++ {
			for y := 0; y < ny-1; y++ {
				worst := math.Inf(1)
				var atX, atY float64
				for a := range 5 {
					for d := range 5 {
						u, v := float64(a)/4, float64(d)/4
						q := rest
						for i, vertex := range tri {
							for k := range 2 {
								q[i][k] += (1-v)*((1-u)*cells[x][y][vertex][k]+u*cells[x+1][y][vertex][k]) + v*((1-u)*cells[x][y+1][vertex][k]+u*cells[x+1][y+1][vertex][k])
							}
						}
						ratio := area(q) / base
						if math.IsInf(ratio, 0) || math.IsNaN(ratio) {
							return fmt.Errorf("%s: invalid area", p.Name)
						}
						if ratio < worst {
							worst = ratio
							atX = p.Axis[0][x]*(1-u) + p.Axis[0][x+1]*u
							atY = p.Axis[1][y]*(1-v) + p.Axis[1][y+1]*v
						}
					}
				}
				if worst <= 1e-6 {
					r.Risks++
					if len(r.Findings) < 32 {
						r.Findings = append(r.Findings, Finding{part.Name, part.ID, p.Name, j / 3, atX, worst, &atY})
					}
				}
			}
		}
	}
	return nil
}
