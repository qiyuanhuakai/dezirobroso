package pilot

import (
	"fmt"
	"math"
	"slices"
)

// Attachment samples a single triangle after authored deformation. Its
// dedicated parameter supplies two orthogonal translation channels.
type Attachment struct {
	Parameter string    `json:"parameter_id"`
	Source    string    `json:"source_part"`
	Vertices  []int     `json:"vertices"`
	Weights   []float64 `json:"weights"`
}

func PartNodeID(id string) uint32 { return psdFileID("inochi-node", id) }

func (r InochiRig) checkAttachments(targets map[string]inochiTarget) error {
	used := map[string]bool{}
	parents := map[string]string{}
	for _, a := range r.Attachments {
		bad := fmt.Errorf("E_INOCHI_RIG: invalid attachment %q (source %q target %d verts %d)", a.Parameter, a.Source, targets[a.Source].ID, targets[a.Source].MeshVertices)
		n := targets[a.Source].MeshVertices
		if n == 0 && targets[a.Source].ID != 0 && !targets[a.Source].Group {
			n = 4
		}
		if n == 0 || a.Parameter == "" || used[a.Parameter] || len(a.Vertices) < 1 || len(a.Vertices) > 3 || len(a.Vertices) != len(a.Weights) {
			return fmt.Errorf("%w (n=%d param=%q used=%v verts=%v weights=%d)", bad, n, a.Parameter, used[a.Parameter], a.Vertices, len(a.Weights))
		}
		used[a.Parameter] = true
		total := 0.
		for i, v := range a.Vertices {
			if v < 0 || v >= n || slices.Contains(a.Vertices[:i], v) || !(a.Weights[i] > 0 && a.Weights[i] <= 1) {
				return fmt.Errorf("%w (vertex %d out of range 0..%d or bad weight)", bad, v, n)
			}
			total += a.Weights[i]
		}
		if math.Abs(total-1) > 1e-7 {
			return fmt.Errorf("%w (weights sum to %v)", bad, total)
		}
		g, ok := r.Meshes[a.Source]
		if !ok {
			g = InochiGrid{Columns: 2, Rows: 2}
		}
		if len(a.Vertices) > 1 {
			valid := false
			check := func(tri []int) {
				for _, i := range a.Vertices {
					if !slices.Contains(tri, i) {
						return
					}
				}
				valid = true
			}
			if g.Topology != nil {
				ids := g.Topology.Indices
				for i := 0; i+2 < len(ids); i += 3 {
					check(ids[i : i+3])
				}
			} else {
				for y := 0; y < g.Rows-1; y++ {
					for x := 0; x < g.Columns-1; x++ {
						j := y*g.Columns + x
						check([]int{j, j + g.Columns, j + 1})
						check([]int{j + 1, j + g.Columns, j + g.Columns + 1})
					}
				}
			}
			if !valid {
				return fmt.Errorf("%w (vertices %v are not a triangle of the %dx%d grid)", bad, a.Vertices, g.Columns, g.Rows)
			}
		}
		index := slices.IndexFunc(r.Parameters, func(p InochiParameter) bool { return p.ID == a.Parameter })
		if index < 0 {
			return fmt.Errorf("%w (anchor parameter is missing)", bad)
		}
		p := r.Parameters[index]
		axis := []float32{-1, 0, 1}
		if !slices.Equal(p.Keys, axis) || !slices.Equal(p.KeysY, axis) || len(p.Channels) != 2 || len(p.Deformations) > 0 || p.PetRole != "" || p.Default != nil && *p.Default != 0 || p.DefaultY != nil && *p.DefaultY != 0 {
			return fmt.Errorf("%w (anchor parameter shape: keys %v/%v channels %d deformations %d role %q)", bad, p.Keys, p.KeysY, len(p.Channels), len(p.Deformations), p.PetRole)
		}
		dest := p.Channels[0].PartID
		if targets[dest].ID == 0 || targets[dest].Group || parents[dest] != "" {
			return fmt.Errorf("%w (destination %q target %d group %v parent %q)", bad, dest, targets[dest].ID, targets[dest].Group, parents[dest])
		}
		parents[dest] = a.Source
		for k, ch := range p.Channels {
			if ch.PartID != dest || ch.Property != []string{"translate_x", "translate_y"}[k] || len(ch.Values) != 9 || !(ch.Values[8] > 0) {
				return bad
			}
			for i, v := range ch.Values {
				pos := []int{i / 3, i % 3}[k] - 1
				if v != float32(pos)*ch.Values[8] {
					return bad
				}
			}
		}
		for _, c := range r.Correctives {
			if c.Target == p.ID {
				return bad
			}
		}
		for _, action := range r.Actions {
			for _, tr := range action.Tracks {
				if tr.Parameter == p.ID {
					return bad
				}
			}
		}
	}
	for dest := range parents {
		for i := 0; dest != ""; i++ {
			if i > len(parents) {
				return fmt.Errorf("E_INOCHI_RIG: attachment cycle")
			}
			dest = parents[dest]
		}
	}
	return nil
}
