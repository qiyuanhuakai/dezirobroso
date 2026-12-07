package inochi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"

	"dezirobroso/internal/cloth"
	"dezirobroso/internal/petmotion"
	"dezirobroso/internal/rigreview"
)

// Audit runs the independent key audit on the same binary used for rendering.
func (m *Model) Audit() (rigreview.Report, error) {
	return rigreview.AuditReader(bytes.NewReader(m.data))
}

// resolvedPose normalizes UUID aliases and derives native controllers without
// writing back into the replay log or the caller's parameter controls.
func (m *Model) resolvedPose(input Pose) Pose {
	pose := make(Pose, len(input))
	for key, v := range input {
		p, _ := m.Lookup(key)
		pose[m.Key(p)] = v
	}
	petmotion.Correct(m.Actions, pose)
	m.Anchors.Apply(pose)
	return pose
}

type PoseFinding struct {
	Frame    int     `json:"frame"`
	Node     uint32  `json:"node_id"`
	Part     string  `json:"part"`
	Triangle int     `json:"triangle"`
	Ratio    float64 `json:"signed_area_ratio"`
}
type PoseAudit struct {
	Model     string        `json:"model_sha256"`
	Controls  string        `json:"desktop_controls_sha256,omitempty"`
	Timeline  string        `json:"timeline_sha256"`
	Frames    int           `json:"frames"`
	Parts     int           `json:"deformed_parts"`
	Triangles int64         `json:"triangle_samples"`
	Risks     int           `json:"at_risk_samples"`
	Worst     *PoseFinding  `json:"minimum,omitempty"`
	Examples  []PoseFinding `json:"examples,omitempty"`
	Scope     string        `json:"scope"`
}

// AuditPoses checks simultaneous offsets, including recorded cloth residuals.
// Node transforms are deliberately excluded: this measures mesh-local folds.
func (m *Model) AuditPoses(t Timeline) (PoseAudit, error) {
	result := PoseAudit{Model: m.Hash, Controls: m.ControlsHash, Timeline: t.Hash, Frames: len(t.Frames),
		Scope: "Discrete timeline frames, additive linear mesh keys including recorded cloth and desktop corrective inputs. No intervals between frames, parent transforms, SDK physics, masking or appearance."}
	end, err := sections(m.data)
	if err != nil {
		return result, err
	}
	var doc struct {
		Nodes *Node
		Param []clothParam
	}
	if err = json.Unmarshal(m.data[12:end], &doc); err != nil {
		return result, err
	}
	if doc.Nodes == nil || len(t.Frames) == 0 {
		return result, fmt.Errorf("missing nodes or timeline")
	}
	nodes := map[uint32]*Node{}
	for _, n := range doc.Nodes.Flatten() {
		if nodes[n.ID] != nil {
			return result, fmt.Errorf("duplicate node %d", n.ID)
		}
		nodes[n.ID] = n
	}
	bindings := map[uint32][]animatedBinding{}
	for _, p := range doc.Param {
		if q, ok := m.Lookup(p.Name); !ok || q.ID != p.ID {
			return result, fmt.Errorf("ambiguous parameter %q", p.Name)
		}
		for _, b := range p.Bindings {
			if b.Kind != "deform" {
				continue
			}
			n := nodes[b.Node]
			if n == nil || n.Type != "Part" || len(n.Mesh.Verts) < 6 || len(n.Mesh.Verts)%2 != 0 || len(n.Mesh.Triangles) == 0 || len(n.Mesh.Triangles)%3 != 0 {
				return result, fmt.Errorf("invalid or unsupported deform node %d", b.Node)
			}
			if b.Interpolation != "" && b.Interpolation != "Linear" {
				return result, fmt.Errorf("unsupported interpolation %q", b.Interpolation)
			}
			if len(b.Set) > 0 {
				if len(p.Axes) != 2 || len(b.Set) != len(p.Axes[0]) {
					return result, fmt.Errorf("invalid key flags for %s", p.Name)
				}
				for _, row := range b.Set {
					if len(row) != len(p.Axes[1]) {
						return result, fmt.Errorf("invalid key flags for %s", p.Name)
					}
					for _, set := range row {
						if !set {
							return result, fmt.Errorf("sparse keys on %s", p.Name)
						}
					}
				}
			}
			a, e := decodeAnimation(p.Parameter, b, len(n.Mesh.Verts)/2)
			if e != nil {
				return result, e
			}
			bindings[b.Node] = append(bindings[b.Node], a)
		}
	}
	type piece struct {
		c    ClothPlayer
		base []float64
	}
	var pieces []piece
	budget := int64(60000000)
	for _, n := range doc.Nodes.Flatten() {
		if len(bindings[n.ID]) == 0 {
			continue
		}
		mesh := n.Mesh
		count := len(mesh.Verts) / 2
		budget -= int64(len(t.Frames)) * (int64(len(mesh.Triangles)/3) + int64(count)*int64(len(bindings[n.ID])))
		if budget < 0 {
			return result, fmt.Errorf("combined pose budget exceeded, split the timeline")
		}
		local := *n
		local.Transform.Trans = [3]float64{}
		item := piece{c: ClothPlayer{chain: []clothNode{{node: &local, bindings: bindings[n.ID]}}, targets: make([]cloth.Point, count)}}
		for j := 0; j < len(mesh.Triangles); j += 3 {
			var q [3]point2
			for k, i := range mesh.Triangles[j : j+3] {
				if i < 0 || i >= count {
					return result, fmt.Errorf("invalid triangle on %s", n.Name)
				}
				q[k] = point2{mesh.Verts[2*i], mesh.Verts[2*i+1]}
			}
			area := (q[1][0]-q[0][0])*(q[2][1]-q[0][1]) - (q[1][1]-q[0][1])*(q[2][0]-q[0][0])
			if area == 0 || math.IsNaN(area) || math.IsInf(area, 0) {
				return result, fmt.Errorf("invalid rest triangle on %s", n.Name)
			}
			item.base = append(item.base, area)
		}
		pieces = append(pieces, item)
	}
	result.Parts = len(pieces)
	poses, err := m.Poses(t)
	if err != nil {
		return result, err
	}
	for i, raw := range poses {
		pose := m.resolvedPose(raw)
		for _, piece := range pieces {
			piece.c.animate(pose)
			n := piece.c.chain[0].node
			for j, base := range piece.base {
				ids := n.Mesh.Triangles[3*j : 3*j+3]
				a, b, c := piece.c.targets[ids[0]], piece.c.targets[ids[1]], piece.c.targets[ids[2]]
				u, v := b.Sub(a), c.Sub(a)
				ratio := (u.X*v.Y - u.Y*v.X) / base
				if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
					return result, fmt.Errorf("invalid area on %s", n.Name)
				}
				result.Triangles++
				if result.Worst == nil || ratio < result.Worst.Ratio {
					result.Worst = &PoseFinding{i + 1, n.ID, n.Name, j, ratio}
				}
				if ratio <= 1e-6 {
					result.Risks++
					if len(result.Examples) < 32 {
						result.Examples = append(result.Examples, PoseFinding{i + 1, n.ID, n.Name, j, ratio})
					}
				}
			}
		}
	}
	return result, nil
}

type point2 [2]float64
