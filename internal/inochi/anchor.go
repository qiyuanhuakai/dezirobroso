package inochi

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sync"

	"dezirobroso/internal/cloth"
)

// Anchor moves a part's pivot by the displacement of a barycentric sample,
// measured in the destination parent's coordinate system.
type Anchor struct {
	Driver   string    `json:"driver"`
	Source   uint32    `json:"source"`
	Vertices []int     `json:"vertices"`
	Weights  []float64 `json:"weights"`
}
type constraint struct {
	Anchor
	source, origin ClothPlayer
	limit, rest    cloth.Point
}
type Constraints struct {
	mu      sync.Mutex
	ordered []*constraint
}

func (m *Model) BindAnchors(specs []Anchor, roles map[string]string) error {
	if len(specs) == 0 {
		return nil
	}
	if len(specs) > 128 {
		return fmt.Errorf("too many attachments")
	}
	end, e := sections(m.data)
	if e != nil {
		return e
	}
	var doc struct {
		Nodes *Node
		Param []clothParam
	}
	if e = json.Unmarshal(m.data[12:end], &doc); e != nil {
		return e
	}
	nodes := map[uint32]*Node{}
	parents := map[uint32]*Node{}
	byNode := map[uint32][]animatedBinding{}
	for _, n := range doc.Nodes.Flatten() {
		if nodes[n.ID] != nil {
			return fmt.Errorf("duplicate node %d", n.ID)
		}
		nodes[n.ID] = n
		for _, child := range n.Children {
			if child == nil {
				return fmt.Errorf("invalid child")
			}
			parents[child.ID] = n
		}
	}
	drivers := map[string]clothParam{}
	for _, p := range doc.Param {
		drivers[p.Name] = p
		if roles[p.Name] == "ClothVertex" {
			continue
		}
		for _, b := range p.Bindings {
			n := nodes[b.Node]
			if n == nil || b.Kind == "opacity" {
				continue
			}
			a, err := decodeAnimation(p.Parameter, b, len(n.Mesh.Verts)/2)
			if err != nil {
				return err
			}
			byNode[b.Node] = append(byNode[b.Node], a)
		}
	}
	compile := func(n *Node, pivot bool) ClothPlayer {
		var path ClothPlayer
		count := len(n.Mesh.Verts) / 2
		if pivot {
			count = 1
		}
		path.targets = make([]cloth.Point, count)
		for current := n; current != nil; current = parents[current.ID] {
			node := clothNode{node: current}
			if pivot && n == current {
				copy := *current
				copy.Mesh.Verts = []float64{0, 0}
				node.node = &copy
			}
			for _, b := range byNode[current.ID] {
				if pivot && n == current && b.kind != "transform.t.x" && b.kind != "transform.t.y" {
					continue
				}
				node.bindings = append(node.bindings, b)
			}
			path.chain = append(path.chain, node)
		}
		return path
	}
	pending := map[uint32]*constraint{}
	var ids []uint32
	for _, spec := range specs {
		bad := fmt.Errorf("invalid desktop attachment %q", spec.Driver)
		p := drivers[spec.Driver]
		s := nodes[spec.Source]
		if s == nil || s.Type != "Part" || len(s.Mesh.Verts)%2 != 0 || len(s.Mesh.Verts) > 8192 || len(spec.Vertices) < 1 || len(spec.Vertices) > 3 || len(spec.Weights) != len(spec.Vertices) || !p.Dual || len(p.Bindings) != 2 || p.Min != (Pair{-1, -1}) || p.Max != (Pair{1, 1}) || p.Defaults != (Pair{}) || len(p.Axes) != 2 || roles[p.Name] != "" {
			return bad
		}
		sum := 0.
		for i, j := range spec.Vertices {
			if j < 0 || j >= len(s.Mesh.Verts)/2 || slices.Contains(spec.Vertices[:i], j) || !(spec.Weights[i] > 0 && spec.Weights[i] <= 1) {
				return bad
			}
			sum += spec.Weights[i]
		}
		shared := false
		for i := 0; i+2 < len(s.Mesh.Triangles); i += 3 {
			match := true
			for _, v := range spec.Vertices {
				if !slices.Contains(s.Mesh.Triangles[i:i+3], v) {
					match = false
					break
				}
			}
			if match {
				shared = true
				break
			}
		}
		if !shared || math.Abs(sum-1) > 1e-7 {
			return bad
		}
		id := p.Bindings[0].Node
		dst := nodes[id]
		if dst == nil || dst.Type != "Part" || pending[id] != nil {
			return bad
		}
		var travel [2]float64
		for k, b := range p.Bindings {
			if b.Node != id || b.Kind != []string{"transform.t.x", "transform.t.y"}[k] || !slices.Equal(p.Axes[k], []float32{0, .5, 1}) {
				return bad
			}
			a, err := decodeAnimation(p.Parameter, b, 0)
			if err != nil {
				return err
			}
			travel[k] = a.scalar[2][2]
			if travel[k] <= 0 {
				return bad
			}
			for x, row := range a.scalar {
				for y, value := range row {
					if value != float64([]int{x - 1, y - 1}[k])*travel[k] {
						return bad
					}
				}
			}
		}
		c := &constraint{Anchor: spec, source: compile(s, false), origin: compile(dst, true), limit: cloth.Point{X: travel[0], Y: travel[1]}}
		var ok bool
		if c.rest, ok = c.sample(Pose{}); !ok {
			return bad
		}
		pending[id] = c
		ids = append(ids, id)
	}
	result := &Constraints{}
	for len(pending) > 0 {
		before := len(pending)
		for _, id := range ids {
			c := pending[id]
			if c != nil && pending[c.Source] == nil {
				result.ordered = append(result.ordered, c)
				delete(pending, id)
			}
		}
		if len(pending) == before {
			return fmt.Errorf("cyclic desktop attachments")
		}
	}
	m.Anchors = result
	return nil
}
func (c *constraint) sample(pose Pose) (cloth.Point, bool) {
	c.source.animate(pose)
	basis := c.origin.animate(pose)
	var point cloth.Point
	for i, j := range c.Vertices {
		point = point.Add(c.source.targets[j].Mul(c.Weights[i]))
	}
	point = point.Sub(c.origin.targets[0])
	det := basis.a*basis.d - basis.b*basis.c
	if math.Abs(det) < 1e-8 {
		return cloth.Point{}, false
	}
	inv := affine{basis.d / det, -basis.b / det, -basis.c / det, basis.a / det}
	return inv.apply(point), true
}
func (a *Constraints) Apply(pose Pose) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.ordered {
		pose[c.Driver] = Pair{}
		v, ok := c.sample(pose)
		if !ok {
			continue
		}
		d := v.Sub(c.rest)
		pose[c.Driver] = Pair{float32(max(-1, min(1, d.X/c.limit.X))), float32(max(-1, min(1, d.Y/c.limit.Y)))}
	}
}
