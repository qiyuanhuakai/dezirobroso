// Package rigreview inspects local mesh deformation in Inochi2D files.
// It deliberately does not simulate physics or infer artistic approval.
package rigreview

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

type Part struct {
	ID        uint32 `json:"uuid"`
	Name      string
	Type      string
	ZSort     float64  `json:"zsort"`
	Opacity   *float64 `json:"opacity"`
	Transform struct {
		Trans []float64 `json:"trans"`
		Rot   []float64 `json:"rot"`
		Scale []float64 `json:"scale"`
	} `json:"transform"`
	Masks []struct {
		Source uint32 `json:"source"`
		Mode   string `json:"mode"`
	} `json:"masks"`
	Textures []int `json:"textures"`
	Children []*Part
	Mesh     struct {
		Verts   []float64
		UVs     []float64 `json:"uvs"`
		Indices []int
	}
}
type binding struct {
	Node        uint32
	Kind        string `json:"param_name"`
	Interpolate string `json:"interpolate_mode"`
	Values      json.RawMessage
	Set         [][]bool `json:"isSet"`
}
type parameter struct {
	Name      string
	MergeMode string      `json:"merge_mode"`
	Min       []float64   `json:"min"`
	Max       []float64   `json:"max"`
	Axis      [][]float64 `json:"axis_points"`
	Bindings  []binding
}
type model struct {
	Nodes *Part
	Param []parameter
}
type Finding struct {
	Part      string   `json:"part"`
	ID        uint32   `json:"node_id"`
	Parameter string   `json:"parameter"`
	Triangle  int      `json:"triangle"`
	At        float64  `json:"axis_position"`
	Ratio     float64  `json:"signed_area_ratio"`
	AtY       *float64 `json:"axis_position_y,omitempty"`
}
type Motion struct {
	Part      string  `json:"part"`
	ID        uint32  `json:"node_id"`
	Parameter string  `json:"parameter"`
	Travel    float64 `json:"peak_local_displacement"`
	Base      float64 `json:"bottom_row_displacement"`
	Rows      int     `json:"horizontal_rows"`
	RowChange float64 `json:"peak_row_span_change_pct"`
	Width     float64 `json:"peak_width_change_pct"`
}
type Report struct {
	Cells            int               `json:"sampled_2d_cells"`
	Samples          int               `json:"sampled_2d_poses"`
	Hash             string            `json:"model_sha256"`
	Parts            int               `json:"parts"`
	Checked          int               `json:"checked_bindings"`
	Skipped          int               `json:"unsupported_bindings"`
	Risks            int               `json:"at_risk_intervals"`
	Findings         []Finding         `json:"examples"`
	Motion           []Motion          `json:"motion"`
	StructuralIssues []StructuralIssue `json:"structural_issues,omitempty"`
	Scope            string            `json:"scope"`
}

func digest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func Audit(path string) (Report, error) {
	var r Report
	f, e := os.Open(path)
	if e != nil {
		return r, e
	}
	defer f.Close()
	return AuditReader(f)
}

// readModel parses an INP stream's TRNSRTS JSON chunk and computes the full
// stream SHA-256 digest without performing deformation checks.
func readModel(f io.Reader) (model, string, error) {
	var m model
	var head [12]byte
	if _, e := io.ReadFull(f, head[:]); e != nil || string(head[:8]) != "TRNSRTS\x00" {
		return m, "", fmt.Errorf("invalid INP signature")
	}
	n := binary.BigEndian.Uint32(head[8:])
	if n == 0 || n > 64<<20 {
		return m, "", fmt.Errorf("INP model JSON must be nonempty and at most 64 MiB, got %d bytes", n)
	}
	buf := make([]byte, n)
	if _, e := io.ReadFull(f, buf); e != nil {
		return m, "", e
	}
	if e := json.Unmarshal(buf, &m); e != nil {
		return m, "", e
	}
	h := sha256.New()
	h.Write(head[:])
	h.Write(buf)
	if _, e := io.Copy(h, f); e != nil {
		return m, "", e
	}
	return m, fmt.Sprintf("%x", h.Sum(nil)), nil
}

// AuditReader also supports validating in-memory edits before writing them.
func AuditReader(f io.Reader) (Report, error) {
	var r Report
	m, hash, e := readModel(f)
	if e != nil {
		return r, e
	}
	r.Hash = hash
	r.Scope = "Independent local 1D/2D deformation checks (Linear, Cubic, Nearest, Stepped; sparse keys skipped). Check masks, combined poses, physics and appearance in Inochi Session."
	parts := map[uint32]*Part{}
	deformTargets := map[uint32]*Part{}
	validateMesh := func(p *Part) error {
		mesh := p.Mesh
		if len(mesh.Verts) < 6 || len(mesh.Verts)%2 != 0 || len(mesh.Indices) < 3 || len(mesh.Indices)%3 != 0 {
			return fmt.Errorf("%s: invalid mesh", p.Name)
		}
		for _, v := range mesh.Verts {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("%s: invalid mesh", p.Name)
			}
		}
		for _, i := range mesh.Indices {
			if i < 0 || i >= len(mesh.Verts)/2 {
				return fmt.Errorf("%s: invalid triangle index", p.Name)
			}
		}
		return nil
	}
	var visit func(*Part) error
	visit = func(p *Part) error {
		if p == nil {
			return fmt.Errorf("missing INP node")
		}
		switch p.Type {
		case "Part":
			if parts[p.ID] != nil || deformTargets[p.ID] != nil {
				return fmt.Errorf("duplicate part %d", p.ID)
			}
			if err := validateMesh(p); err != nil {
				return err
			}
			parts[p.ID] = p
			deformTargets[p.ID] = p
		case "MeshGroup":
			if deformTargets[p.ID] != nil {
				return fmt.Errorf("duplicate mesh group %d", p.ID)
			}
			// An empty MeshGroup mesh is valid in stock Inochi2D (e.g. after applying to children).
			if len(p.Mesh.Verts) > 0 || len(p.Mesh.Indices) > 0 {
				if err := validateMesh(p); err != nil {
					return err
				}
				deformTargets[p.ID] = p
			}
		}
		for _, c := range p.Children {
			if err := visit(c); err != nil {
				return err
			}
		}
		return nil
	}
	if e = visit(m.Nodes); e != nil {
		return r, e
	}
	r.Parts = len(parts)
	if r.Parts == 0 {
		return r, fmt.Errorf("no drawable parts")
	}
	budget := int64(30000000)
	for _, p := range m.Param {
		for _, b := range p.Bindings {
			if b.Kind != "deform" {
				continue
			}
			part := deformTargets[b.Node]
			if part == nil || len(p.Axis) != 2 || len(p.Axis[0]) < 2 || len(p.Axis[1]) < 1 {
				r.Skipped++
				continue
			}
			mode := b.Interpolate
			if mode == "" {
				mode = "Linear"
			}
			switch mode {
			case "Linear", "Cubic", "Nearest", "Stepped":
			default:
				r.Skipped++
				continue
			}
			nx, ny := len(p.Axis[0]), len(p.Axis[1])
			for _, axis := range p.Axis {
				for i := 1; i < len(axis); i++ {
					if axis[i] <= axis[i-1] {
						return r, fmt.Errorf("%s: non-increasing axis", p.Name)
					}
				}
			}
			if isSparseBinding(b.Set, nx, ny) {
				r.Skipped++
				continue
			}
			if ny >= 2 {
				switch mode {
				case "Linear":
					if err := inspectGrid(&r, part, p, b, &budget); err != nil {
						return r, err
					}
				case "Nearest", "Stepped":
					if err := inspectGridDiscrete(&r, part, p, b, &budget); err != nil {
						return r, err
					}
				case "Cubic":
					if err := inspectGridCubic(&r, part, p, b, &budget); err != nil {
						return r, err
					}
				}
				continue
			}
			var frames [][][][]float64
			if err := json.Unmarshal(b.Values, &frames); err != nil {
				return r, err
			}
			if len(frames) != nx {
				return r, fmt.Errorf("%s: invalid key count", p.Name)
			}
			for _, row := range frames {
				if len(row) != 1 || len(row[0]) != len(part.Mesh.Verts)/2 {
					return r, fmt.Errorf("%s: invalid deform size", part.Name)
				}
				for _, v := range row[0] {
					if len(v) != 2 {
						return r, fmt.Errorf("%s: invalid offset", part.Name)
					}
				}
			}
			switch mode {
			case "Linear":
				budget -= int64(len(part.Mesh.Indices)/3) * int64(len(frames)-1)
				if budget < 0 {
					return r, fmt.Errorf("mesh interval budget exceeded")
				}
				if err := inspect(&r, part, p.Name, p.Axis[0], frames); err != nil {
					return r, err
				}
			case "Nearest", "Stepped":
				budget -= int64(len(part.Mesh.Indices)/3) * int64(len(frames))
				if budget < 0 {
					return r, fmt.Errorf("mesh interval budget exceeded")
				}
				if err := inspectDiscrete(&r, part, p.Name, p.Axis[0], frames); err != nil {
					return r, err
				}
			case "Cubic":
				budget -= int64(len(part.Mesh.Indices)/3) * int64(len(frames)-1) * 9
				if budget < 0 {
					return r, fmt.Errorf("mesh interval budget exceeded")
				}
				if err := inspectCubic(&r, part, p.Name, p.Axis[0], frames); err != nil {
					return r, err
				}
			}
			r.Checked++
		}
	}
	r.StructuralIssues = inspectStructural(&m)
	return r, nil
}

type point [2]float64

func sub(a, b point) point     { return point{a[0] - b[0], a[1] - b[1]} }
func cross(a, b point) float64 { return a[0]*b[1] - a[1]*b[0] }
func inspect(r *Report, p *Part, name string, axis []float64, frames [][][][]float64) error {
	v := p.Mesh.Verts
	rest := make([]point, len(v)/2)
	minX, maxX, bottom := v[0], v[0], v[1]
	for i := range rest {
		x, y := v[2*i], v[2*i+1]
		rest[i] = point{x, y}
		minX = math.Min(minX, x)
		maxX = math.Max(maxX, x)
		bottom = math.Max(bottom, y)
	}
	// Compare endpoints at each original mesh elevation. This separates
	// horizontal shear from a real change of transverse span.
	rows := map[float64][2]int{}
	for i, v := range rest {
		ij, ok := rows[v[1]]
		if !ok {
			ij = [2]int{i, i}
		}
		if rest[ij[0]][0] > v[0] {
			ij[0] = i
		}
		if rest[ij[1]][0] < v[0] {
			ij[1] = i
		}
		rows[v[1]] = ij
	}
	stat := Motion{Part: p.Name, ID: p.ID, Parameter: name}
	prior, next := make([]point, len(rest)), make([]point, len(rest))
	for k, row := range frames {
		lo, hi := math.Inf(1), math.Inf(-1)
		for i, d := range row[0] {
			next[i] = point{rest[i][0] + d[0], rest[i][1] + d[1]}
			travel := math.Hypot(d[0], d[1])
			stat.Travel = math.Max(travel, stat.Travel)
			if rest[i][1] == bottom {
				stat.Base = math.Max(travel, stat.Base)
			}
			lo = math.Min(lo, next[i][0])
			hi = math.Max(hi, next[i][0])
		}
		for _, ij := range rows {
			a, b := ij[0], ij[1]
			if rest[b][0]-rest[a][0] <= 1e-8 {
				continue
			}
			if k == 0 {
				stat.Rows++
			}
			ratio := (next[b][0] - next[a][0]) / (rest[b][0] - rest[a][0])
			stat.RowChange = math.Max(stat.RowChange, 100*math.Abs(ratio-1))
		}
		if maxX > minX {
			stat.Width = math.Max(stat.Width, 100*math.Abs((hi-lo)/(maxX-minX)-1))
		}
		if k > 0 {
			for j := 0; j < len(p.Mesh.Indices); j += 3 {
				tri := p.Mesh.Indices[j : j+3]
				a, b, c := tri[0], tri[1], tri[2]
				area := cross(sub(rest[b], rest[a]), sub(rest[c], rest[a]))
				if area == 0 || math.IsInf(area, 0) || math.IsNaN(area) {
					return fmt.Errorf("%s: degenerate rest triangle %d", p.Name, j/3)
				}
				u, w := sub(prior[b], prior[a]), sub(prior[c], prior[a])
				du, dw := sub(sub(next[b], next[a]), u), sub(sub(next[c], next[a]), w)
				// Signed area is quadratic over a linear interpolation. Test its
				// stationary point as well as both endpoints, even for narrow folds.
				A, B, C := cross(du, dw)/area, (cross(du, w)+cross(u, dw))/area, cross(u, w)/area
				t := 0.0
				if A > 0 {
					t = math.Max(0, math.Min(1, -B/(2*A)))
				} else if A+B < 0 {
					t = 1
				}
				ratio := (A*t+B)*t + C
				if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
					return fmt.Errorf("%s: invalid area", p.Name)
				}
				if ratio <= 1e-6 {
					r.Risks++
					if len(r.Findings) < 32 {
						r.Findings = append(r.Findings, Finding{p.Name, p.ID, name, j / 3, axis[k-1] + t*(axis[k]-axis[k-1]), ratio, nil})
					}
				}
			}
		}
		prior, next = next, prior
	}
	r.Motion = append(r.Motion, stat)
	return nil
}

func isSparseBinding(set [][]bool, nx, ny int) bool {
	if len(set) == 0 {
		return false
	}
	if len(set) != nx {
		return true
	}
	for x := 0; x < nx; x++ {
		if len(set[x]) != ny {
			return true
		}
		for y := 0; y < ny; y++ {
			if !set[x][y] {
				return true
			}
		}
	}
	return false
}

func cubicInterp(p0, p1, p2, p3, t float64) float64 {
	a := -0.5*p0 + 1.5*p1 - 1.5*p2 + 0.5*p3
	b := p0 - 2.5*p1 + 2.0*p2 - 0.5*p3
	c := -0.5*p0 + 0.5*p2
	return ((a*t+b)*t+c)*t + p1
}

func computeRestMotion(p *Part, name string, frames [][][][]float64) ([]point, Motion) {
	v := p.Mesh.Verts
	rest := make([]point, len(v)/2)
	minX, maxX, bottom := v[0], v[0], v[1]
	for i := range rest {
		x, y := v[2*i], v[2*i+1]
		rest[i] = point{x, y}
		minX = math.Min(minX, x)
		maxX = math.Max(maxX, x)
		bottom = math.Max(bottom, y)
	}
	rows := map[float64][2]int{}
	for i, pt := range rest {
		ij, ok := rows[pt[1]]
		if !ok {
			ij = [2]int{i, i}
		}
		if rest[ij[0]][0] > pt[0] {
			ij[0] = i
		}
		if rest[ij[1]][0] < pt[0] {
			ij[1] = i
		}
		rows[pt[1]] = ij
	}
	stat := Motion{Part: p.Name, ID: p.ID, Parameter: name}
	posed := make([]point, len(rest))
	for k, row := range frames {
		lo, hi := math.Inf(1), math.Inf(-1)
		for i, d := range row[0] {
			posed[i] = point{rest[i][0] + d[0], rest[i][1] + d[1]}
			travel := math.Hypot(d[0], d[1])
			stat.Travel = math.Max(travel, stat.Travel)
			if rest[i][1] == bottom {
				stat.Base = math.Max(travel, stat.Base)
			}
			lo = math.Min(lo, posed[i][0])
			hi = math.Max(hi, posed[i][0])
		}
		for _, ij := range rows {
			a, b := ij[0], ij[1]
			if rest[b][0]-rest[a][0] <= 1e-8 {
				continue
			}
			if k == 0 {
				stat.Rows++
			}
			ratio := (posed[b][0] - posed[a][0]) / (rest[b][0] - rest[a][0])
			stat.RowChange = math.Max(stat.RowChange, 100*math.Abs(ratio-1))
		}
		if maxX > minX {
			stat.Width = math.Max(stat.Width, 100*math.Abs((hi-lo)/(maxX-minX)-1))
		}
	}
	return rest, stat
}

func inspectDiscrete(r *Report, p *Part, name string, axis []float64, frames [][][][]float64) error {
	rest, stat := computeRestMotion(p, name, frames)
	posed := make([]point, len(rest))
	for k, row := range frames {
		for i, d := range row[0] {
			posed[i] = point{rest[i][0] + d[0], rest[i][1] + d[1]}
		}
		for j := 0; j < len(p.Mesh.Indices); j += 3 {
			tri := p.Mesh.Indices[j : j+3]
			a, b, c := tri[0], tri[1], tri[2]
			base := cross(sub(rest[b], rest[a]), sub(rest[c], rest[a]))
			if base == 0 || math.IsInf(base, 0) || math.IsNaN(base) {
				return fmt.Errorf("%s: degenerate rest triangle %d", p.Name, j/3)
			}
			ratio := cross(sub(posed[b], posed[a]), sub(posed[c], posed[a])) / base
			if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
				return fmt.Errorf("%s: invalid area", p.Name)
			}
			if ratio <= 1e-6 {
				r.Risks++
				if len(r.Findings) < 32 {
					r.Findings = append(r.Findings, Finding{p.Name, p.ID, name, j / 3, axis[k], ratio, nil})
				}
			}
		}
	}
	r.Motion = append(r.Motion, stat)
	return nil
}

func inspectCubic(r *Report, p *Part, name string, axis []float64, frames [][][][]float64) error {
	rest, stat := computeRestMotion(p, name, frames)
	n := len(frames)
	for j := 0; j < len(p.Mesh.Indices); j += 3 {
		tri := p.Mesh.Indices[j : j+3]
		a, b, c := tri[0], tri[1], tri[2]
		base := cross(sub(rest[b], rest[a]), sub(rest[c], rest[a]))
		if base == 0 || math.IsInf(base, 0) || math.IsNaN(base) {
			return fmt.Errorf("%s: degenerate rest triangle %d", p.Name, j/3)
		}
		for k := 0; k < n-1; k++ {
			i0 := max(k-1, 0)
			i1 := k
			i2 := k + 1
			i3 := min(k+2, n-1)
			worst := math.Inf(1)
			worstT := 0.0
			for s := 0; s <= 8; s++ {
				t := float64(s) / 8.0
				var q [3]point
				for ti, vi := range tri {
					for d := range 2 {
						off := cubicInterp(
							frames[i0][0][vi][d],
							frames[i1][0][vi][d],
							frames[i2][0][vi][d],
							frames[i3][0][vi][d],
							t,
						)
						q[ti][d] = rest[vi][d] + off
					}
				}
				ratio := cross(sub(q[1], q[0]), sub(q[2], q[0])) / base
				if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
					return fmt.Errorf("%s: invalid area", p.Name)
				}
				if ratio < worst {
					worst = ratio
					worstT = t
				}
			}
			if worst <= 1e-6 {
				r.Risks++
				if len(r.Findings) < 32 {
					r.Findings = append(r.Findings, Finding{p.Name, p.ID, name, j / 3, axis[k] + worstT*(axis[k+1]-axis[k]), worst, nil})
				}
			}
		}
	}
	r.Motion = append(r.Motion, stat)
	return nil
}

func decodeGridCells(part *Part, p parameter, b binding) ([][][][]float64, bool, error) {
	var cells [][][][]float64
	if err := json.Unmarshal(b.Values, &cells); err != nil {
		return nil, false, err
	}
	nx, ny := len(p.Axis[0]), len(p.Axis[1])
	if len(cells) != nx {
		return nil, false, fmt.Errorf("%s: invalid grid", p.Name)
	}
	for _, row := range cells {
		if len(row) != ny {
			return nil, true, nil
		}
		for _, key := range row {
			if len(key) != len(part.Mesh.Verts)/2 {
				return nil, false, fmt.Errorf("%s: invalid grid offsets", p.Name)
			}
			for _, v := range key {
				if len(v) != 2 {
					return nil, false, fmt.Errorf("%s: invalid vertex offset", p.Name)
				}
			}
		}
	}
	return cells, false, nil
}

func inspectGridDiscrete(r *Report, part *Part, p parameter, b binding, budget *int64) error {
	cells, skip, err := decodeGridCells(part, p, b)
	if err != nil {
		return err
	}
	if skip {
		r.Skipped++
		return nil
	}
	nx, ny := len(p.Axis[0]), len(p.Axis[1])
	*budget -= int64(nx) * int64(ny) * int64(len(part.Mesh.Indices)/3)
	if *budget < 0 {
		return fmt.Errorf("mesh interval budget exceeded")
	}
	r.Checked++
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
		for x := 0; x < nx; x++ {
			for y := 0; y < ny; y++ {
				q := rest
				for i, vertex := range tri {
					q[i][0] += cells[x][y][vertex][0]
					q[i][1] += cells[x][y][vertex][1]
				}
				ratio := area(q) / base
				if math.IsInf(ratio, 0) || math.IsNaN(ratio) {
					return fmt.Errorf("%s: invalid area", p.Name)
				}
				if ratio <= 1e-6 {
					r.Risks++
					if len(r.Findings) < 32 {
						atY := p.Axis[1][y]
						r.Findings = append(r.Findings, Finding{part.Name, part.ID, p.Name, j / 3, p.Axis[0][x], ratio, &atY})
					}
				}
			}
		}
	}
	return nil
}

func inspectGridCubic(r *Report, part *Part, p parameter, b binding, budget *int64) error {
	cells, skip, err := decodeGridCells(part, p, b)
	if err != nil {
		return err
	}
	if skip {
		r.Skipped++
		return nil
	}
	nx, ny := len(p.Axis[0]), len(p.Axis[1])
	*budget -= int64(nx-1) * int64(ny-1) * 25 * int64(len(part.Mesh.Indices)/3)
	if *budget < 0 {
		return fmt.Errorf("mesh interval budget exceeded")
	}
	r.Checked++
	r.Cells += (nx - 1) * (ny - 1)
	r.Samples += (nx - 1) * (ny - 1) * 25
	clampIdx := func(i, limit int) int {
		if i < 0 {
			return 0
		}
		if i >= limit {
			return limit - 1
		}
		return i
	}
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
								var col [4]float64
								for oy := range 4 {
									yp := clampIdx(y+oy-1, ny)
									p0 := cells[clampIdx(x-1, nx)][yp][vertex][k]
									p1 := cells[x][yp][vertex][k]
									p2 := cells[x+1][yp][vertex][k]
									p3 := cells[clampIdx(x+2, nx)][yp][vertex][k]
									col[oy] = cubicInterp(p0, p1, p2, p3, u)
								}
								q[i][k] += cubicInterp(col[0], col[1], col[2], col[3], v)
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
func (r Report) Summary() string {
	s := fmt.Sprintf("%d 个部件，检查 %d 条形变绑定，跳过 %d 条。翻折或塌缩风险 %d 处。", r.Parts, r.Checked, r.Skipped, r.Risks)
	if len(r.Findings) > 0 {
		f := r.Findings[0]
		s += fmt.Sprintf("先检查 %s · %s · 轴 %.3f · 三角形 %d。", f.Part, f.Parameter, f.At, f.Triangle)
	}
	if r.Cells > 0 {
		s += fmt.Sprintf(" 二维网格采样 %d 个单元，每个单元 25 个位置。", r.Cells)
	}
	if r.Checked == 0 {
		s += "没有可检查的形变。"
	}
	if len(r.StructuralIssues) > 0 {
		s += fmt.Sprintf(" 结构与遮挡缺陷 %d 处。", len(r.StructuralIssues))
	}
	return s + " 组合动作和遮挡请在 Session 回放复核。"
}

type Evidence struct {
	Controls string         `json:"desktop_controls_sha256,omitempty"`
	Model    string         `json:"model_sha256"`
	Timeline string         `json:"timeline_sha256,omitempty"`
	Dropped  map[string]int `json:"dropped"`
	Feed     struct {
		Samples int `json:"samples"`
	} `json:"feed"`
}
type Check struct {
	ControlsChecked bool     `json:"desktop_controls_checked,omitempty"`
	Issues          []string `json:"issues"`
	TimelineChecked bool     `json:"timeline_checked"`
	Consistent      bool     `json:"consistent"`
}

func CheckCapture(modelPath, receipt, timeline string) (Check, error) {
	h, err := digest(modelPath)
	if err != nil {
		return Check{}, err
	}
	return CheckCaptureDigest(h, "", receipt, timeline)
}

func CheckCaptureDigest(h, controls, receipt, timeline string) (Check, error) {
	c := Check{Issues: []string{}}
	f, err := os.Open(receipt)
	if err != nil {
		return c, err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil {
		return c, err
	}
	if len(buf) > 1<<20 {
		return c, fmt.Errorf("receipt exceeds 1 MiB")
	}
	var e Evidence
	if err = json.Unmarshal(buf, &e); err != nil {
		return c, err
	}
	if controls != "" {
		c.ControlsChecked = true
		if !strings.EqualFold(controls, e.Controls) {
			c.Issues = append(c.Issues, "desktop_controls_sha256 missing or mismatched")
		}
	}
	if !strings.EqualFold(h, e.Model) {
		c.Issues = append(c.Issues, "model_sha256 mismatch")
	}
	if e.Feed.Samples <= 0 {
		c.Issues = append(c.Issues, "missing or empty sample feed")
	}
	for _, k := range []string{"renderSkippedFrames", "outputSkippedFrames"} {
		if n, ok := e.Dropped[k]; !ok {
			c.Issues = append(c.Issues, k+" missing")
		} else if n != 0 {
			c.Issues = append(c.Issues, fmt.Sprintf("%s=%d", k, n))
		}
	}
	if timeline != "" {
		h, err = digest(timeline)
		if err != nil {
			return c, err
		}
		c.TimelineChecked = true
		if !strings.EqualFold(h, e.Timeline) {
			c.Issues = append(c.Issues, "timeline_sha256 mismatch")
		}
	}
	c.Consistent = len(c.Issues) == 0
	return c, nil
}
