package inochi

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"dezirobroso/internal/cloth"
)

// A ClothVertex is a pair of linear, independent offsets on one vertex.
// All other vertices follow animation exactly. Only the residual is sent to
// the SDK, allowing it to retain the original morphs and parent transforms.
type clothDriver struct {
	name   string
	vertex int
	limit  float64
}
type animatedBinding struct {
	p      Parameter
	kind   string
	scalar [][]float64
	morph  [][][]cloth.Point
}
type clothNode struct {
	node     *Node
	bindings []animatedBinding
}
type ClothPlayer struct {
	chain                      []clothNode
	drivers                    []clothDriver
	mesh                       *cloth.Mesh
	previous, targets, scratch []cloth.Point
	elapsed                    float64
	ready                      bool
}
type clothBinding struct {
	Set           [][]bool `json:"isSet"`
	Interpolation string   `json:"interpolate_mode"`
	Node          uint32
	Kind          string `json:"param_name"`
	Values        json.RawMessage
}
type clothParam struct {
	Parameter
	Bindings []clothBinding
}

func (m *Model) ClothPlayers(roles map[string]string) ([]*ClothPlayer, error) {
	active := false
	for _, role := range roles {
		if role == "ClothVertex" {
			active = true
		}
	}
	if !active {
		return nil, nil
	}
	end, err := sections(m.data)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Nodes *Node
		Param []clothParam
	}
	if err = json.Unmarshal(m.data[12:end], &doc); err != nil {
		return nil, err
	}
	if doc.Nodes == nil {
		return nil, fmt.Errorf("missing cloth tree")
	}
	parents := map[uint32]*Node{}
	nodes := map[uint32]*Node{}
	for _, n := range doc.Nodes.Flatten() {
		if nodes[n.ID] != nil {
			return nil, fmt.Errorf("duplicate cloth node %d", n.ID)
		}
		nodes[n.ID] = n
		for _, child := range n.Children {
			if child == nil {
				return nil, fmt.Errorf("empty child")
			}
			parents[child.ID] = n
		}
	}
	groups := map[uint32][]clothDriver{}
	var order []uint32
	for _, p := range doc.Param {
		if roles[p.Name] != "ClothVertex" {
			continue
		}
		if !p.Dual || p.Min != (Pair{-1, -1}) || p.Max != (Pair{1, 1}) || p.Defaults != (Pair{}) || len(p.Bindings) != 1 || p.Bindings[0].Kind != "deform" || len(p.Axes) != 2 || !slices.Equal(p.Axes[0], []float32{0, .5, 1}) || !slices.Equal(p.Axes[1], []float32{0, .5, 1}) {
			return nil, fmt.Errorf("invalid cloth parameter %s", p.Name)
		}
		b := p.Bindings[0]
		n := nodes[b.Node]
		if n == nil || n.Type != "Part" || len(n.Mesh.Verts) > 8192 {
			return nil, fmt.Errorf("missing cloth part")
		}
		binding, err := decodeAnimation(p.Parameter, b, len(n.Mesh.Verts)/2)
		if err != nil {
			return nil, err
		}
		driver := clothDriver{name: p.Name, vertex: -1}
		for i, v := range binding.morph[2][1] {
			if v.X > 0 {
				driver.vertex = i
				driver.limit = v.X
				break
			}
		}
		if driver.vertex < 0 {
			return nil, fmt.Errorf("no positive X offset for %s", p.Name)
		}
		for x, row := range binding.morph {
			for y, key := range row {
				for i, v := range key {
					want := cloth.Point{}
					if i == driver.vertex {
						want = cloth.Point{X: float64(x-1) * driver.limit, Y: float64(y-1) * driver.limit}
					}
					if v != want {
						return nil, fmt.Errorf("invalid cloth basis for %s", p.Name)
					}
				}
			}
		}
		if groups[n.ID] == nil {
			order = append(order, n.ID)
		}
		groups[n.ID] = append(groups[n.ID], driver)
	}
	var players []*ClothPlayer
	for _, id := range order {
		n := nodes[id]
		count := len(n.Mesh.Verts) / 2
		if len(n.Mesh.Verts) != 2*count {
			return nil, fmt.Errorf("invalid cloth coordinates")
		}
		c := &ClothPlayer{drivers: groups[id], targets: make([]cloth.Point, count), scratch: make([]cloth.Point, count), previous: make([]cloth.Point, count)}
		pins := make([]bool, count)
		for i := range pins {
			pins[i] = true
			c.targets[i] = cloth.Point{X: n.Mesh.Verts[2*i], Y: n.Mesh.Verts[2*i+1]}
		}
		for _, d := range c.drivers {
			if !pins[d.vertex] {
				return nil, fmt.Errorf("duplicate cloth vertex")
			}
			pins[d.vertex] = false
		}
		c.mesh, err = cloth.NewAuthored(c.targets, n.Mesh.Triangles, pins)
		if err != nil {
			return nil, err
		}
		for parent := n; parent != nil; parent = parents[parent.ID] {
			node := clothNode{node: parent}
			for _, p := range doc.Param {
				if roles[p.Name] == "ClothVertex" {
					continue
				}
				for _, b := range p.Bindings {
					if b.Node != parent.ID || b.Kind == "opacity" {
						continue
					}
					binding, err := decodeAnimation(p.Parameter, b, count)
					if err != nil {
						return nil, err
					}
					node.bindings = append(node.bindings, binding)
				}
			}
			c.chain = append(c.chain, node)
		}
		players = append(players, c)
	}
	return players, nil
}

func decodeAnimation(p Parameter, b clothBinding, count int) (animatedBinding, error) {
	a := animatedBinding{p: p, kind: b.Kind}
	bad := fmt.Errorf("invalid cloth animation grid for %s", p.Name)
	if len(p.Axes) != 2 || len(p.Axes[0]) < 2 || len(p.Axes[1]) == 0 {
		return a, bad
	}
	for k, axis := range p.Axes {
		if len(axis) > 1 && p.Max[k] <= p.Min[k] {
			return a, bad
		}
		for i, v := range axis {
			if i > 0 && v <= axis[i-1] {
				return a, bad
			}
		}
	}
	if b.Kind == "deform" {
		var keys [][][][]float64
		if json.Unmarshal(b.Values, &keys) != nil || len(keys) != len(p.Axes[0]) {
			return a, bad
		}
		for _, row := range keys {
			if len(row) != len(p.Axes[1]) {
				return a, bad
			}
			cells := make([][]cloth.Point, len(row))
			for j, offsets := range row {
				if len(offsets) != count {
					return a, bad
				}
				for _, v := range offsets {
					if len(v) != 2 {
						return a, bad
					}
					cells[j] = append(cells[j], cloth.Point{X: v[0], Y: v[1]})
				}
			}
			a.morph = append(a.morph, cells)
		}
	} else {
		if json.Unmarshal(b.Values, &a.scalar) != nil || len(a.scalar) != len(p.Axes[0]) {
			return a, bad
		}
		for _, row := range a.scalar {
			if len(row) != len(p.Axes[1]) {
				return a, bad
			}
		}
	}
	return a, nil
}

func span(axis []float32, v, lo, hi float32) (int, int, float64) {
	if len(axis) == 1 {
		return 0, 0, 0
	}
	t := (v - lo) / (hi - lo)
	i := 1
	for i+1 < len(axis) && axis[i] < t {
		i++
	}
	return i - 1, i, float64(max(0, min(1, (t-axis[i-1])/(axis[i]-axis[i-1]))))
}

type affine struct{ a, b, c, d float64 }

func (m affine) apply(v cloth.Point) cloth.Point {
	return cloth.Point{X: m.a*v.X + m.b*v.Y, Y: m.c*v.X + m.d*v.Y}
}

func (c *ClothPlayer) animate(pose Pose) affine {
	for i := range c.targets {
		v := c.chain[0].node.Mesh.Verts
		c.targets[i] = cloth.Point{X: v[2*i], Y: v[2*i+1]}
	}
	basis := affine{1, 0, 0, 1}
	for _, layer := range c.chain {
		tx, ty := layer.node.Transform.Trans[0], layer.node.Transform.Trans[1]
		sx, sy, angle := 1., 1., 0.
		for _, b := range layer.bindings {
			v, ok := pose[b.p.Name]
			if !ok {
				v = b.p.Defaults
			}
			x, X, u := span(b.p.Axes[0], v[0], b.p.Min[0], b.p.Max[0])
			y, Y, w := span(b.p.Axes[1], v[1], b.p.Min[1], b.p.Max[1])
			if b.kind == "deform" {
				for i := range c.targets {
					top := b.morph[x][y][i].Mul(1 - u).Add(b.morph[X][y][i].Mul(u))
					bottom := b.morph[x][Y][i].Mul(1 - u).Add(b.morph[X][Y][i].Mul(u))
					c.targets[i] = c.targets[i].Add(top.Mul(1 - w)).Add(bottom.Mul(w))
				}
				continue
			}
			g := b.scalar
			value := (g[x][y]*(1-u)+g[X][y]*u)*(1-w) + (g[x][Y]*(1-u)+g[X][Y]*u)*w
			switch b.kind {
			case "transform.t.x":
				tx += value
			case "transform.t.y":
				ty += value
			case "transform.s.x":
				sx *= value
			case "transform.s.y":
				sy *= value
			case "transform.r.z":
				angle += value
			}
		}
		sin, cos := math.Sincos(angle)
		m := affine{cos * sx, -sin * sy, sin * sx, cos * sy}
		basis = affine{m.a*basis.a + m.b*basis.c, m.a*basis.b + m.b*basis.d, m.c*basis.a + m.d*basis.c, m.c*basis.b + m.d*basis.d}
		for i, t := range c.targets {
			c.targets[i] = m.apply(t).Add(cloth.Point{X: tx, Y: ty})
		}
	}
	return basis
}
func (c *ClothPlayer) Apply(pose Pose, dt float64) {
	basis := c.animate(pose)
	if !c.ready || dt > .12 || dt <= 0 {
		c.mesh.Follow(c.targets, true)
		c.ready = true
		c.elapsed = 0
	} else {
		c.elapsed += dt
		for c.elapsed >= cloth.TimeStep {
			c.elapsed -= cloth.TimeStep
			alpha := max(0, 1-c.elapsed/dt)
			for i, t := range c.targets {
				c.scratch[i] = c.previous[i].Mul(1 - alpha).Add(t.Mul(alpha))
			}
			c.mesh.Follow(c.scratch, false)
		}
	}
	copy(c.previous, c.targets)
	det := basis.a*basis.d - basis.b*basis.c
	if math.Abs(det) < 1e-8 {
		c.ready = false
		return
	}
	inverse := affine{basis.d / det, -basis.b / det, -basis.c / det, basis.a / det}
	copy(c.scratch, c.targets)
	for _, d := range c.drivers {
		delta := inverse.apply(c.mesh.Points[d.vertex].Sub(c.targets[d.vertex])).Mul(1 / d.limit)
		residual := cloth.Point{X: math.Tanh(delta.X), Y: math.Tanh(delta.Y)}
		pose[d.name] = Pair{float32(residual.X), float32(residual.Y)}
		c.scratch[d.vertex] = c.targets[d.vertex].Add(basis.apply(residual.Mul(d.limit)))
	}
	// A valid shape can still fold when several physical outputs saturate.
	// Drop the residual on this piece and rebase before the next step.
	for _, tri := range c.mesh.Triangles {
		area := func(v []cloth.Point) float64 {
			ab := v[tri[1]].Sub(v[tri[0]])
			ac := v[tri[2]].Sub(v[tri[0]])
			return ab.X*ac.Y - ab.Y*ac.X
		}
		if !(area(c.scratch)/area(c.targets) > .08) {
			for _, d := range c.drivers {
				pose[d.name] = Pair{}
			}
			c.ready = false
			break
		}
	}
}
