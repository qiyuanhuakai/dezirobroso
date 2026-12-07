package inochi

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
)

type Node struct {
	Textures  []uint32 `json:"textures,omitempty"`
	Transform struct {
		Trans [3]float64 `json:"trans"`
	} `json:"transform"`
	ID        uint32  `json:"uuid"`
	Type      string  `json:"type"`
	Name      string  `json:"name"`
	Z         float64 `json:"zsort"`
	Opacity   float64 `json:"opacity,omitempty"`
	Frequency float64 `json:"frequency,omitempty"`
	Damping   float64 `json:"angle_damping,omitempty"`
	Gravity   float64 `json:"gravity,omitempty"`
	Length    float64 `json:"length,omitempty"`
	Masks     []Mask  `json:"masks,omitempty"`
	Mesh      Mesh    `json:"mesh,omitzero"`
	Children  []*Node `json:"children,omitempty"`
}
type Mask struct {
	Source uint32 `json:"source"`
	Mode   string `json:"mode"`
}
type Mesh struct {
	Verts     []float64  `json:"verts,omitempty"`
	UV        []float64  `json:"uvs,omitempty"`
	Triangles []int      `json:"indices,omitempty"`
	Origin    [2]float64 `json:"origin"`
}

func (m *Model) Tree() (*Node, error) {
	end, e := sections(m.data)
	if e != nil {
		return nil, e
	}
	var doc struct{ Nodes *Node }
	if e = json.Unmarshal(m.data[12:end], &doc); e != nil {
		return nil, e
	}
	if doc.Nodes == nil {
		return nil, errors.New("missing root")
	}
	return doc.Nodes, nil
}
func (n *Node) Flatten() []*Node {
	if n == nil {
		return nil
	}
	list := []*Node{n}
	for _, c := range n.Children {
		list = append(list, c.Flatten()...)
	}
	return list
}

type Recipe struct {
	Base    string   `json:"model_sha256"`
	Changes []Change `json:"changes"`
}
type Change struct {
	Node      uint32     `json:"node"`
	Field     string     `json:"field"`
	Value     float64    `json:"value,omitempty"`
	Point     [2]float64 `json:"point,omitempty"`
	Vertex    int        `json:"vertex,omitempty"`
	Parameter uint32     `json:"parameter,omitempty"`
	Key       [2]int     `json:"key,omitempty"`
	Masks     []Mask     `json:"masks,omitempty"`
	Grid      [2]int     `json:"grid,omitempty"`
}
type object = map[string]any

func obj(v any) object  { m, _ := v.(object); return m }
func array(v any) []any { a, _ := v.([]any); return a }
func at(v any, i int) any {
	a := array(v)
	if i < 0 || i >= len(a) {
		return nil
	}
	return a[i]
}
func id(v any) uint32 {
	n, e := strconv.ParseUint(fmt.Sprint(v), 10, 32)
	if e != nil {
		return ^uint32(0)
	}
	return uint32(n)
}
func number(v any) float64 { x, _ := strconv.ParseFloat(fmt.Sprint(v), 64); return x }

func (m *Model) Apply(r Recipe) (*Model, error) {
	if r.Base != m.Hash {
		return nil, errors.New("model changed: check model_sha256")
	}
	if len(r.Changes) == 0 || len(r.Changes) > 10000 {
		return nil, errors.New("expected 1..10000 edits")
	}
	end, err := sections(m.data)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(m.data[12:end]))
	d.UseNumber()
	var doc object
	if err = d.Decode(&doc); err != nil {
		return nil, err
	}
	nodes := map[uint32]object{}
	var walk func(object) error
	walk = func(n object) error {
		if n == nil || n["uuid"] == nil {
			return errors.New("invalid node")
		}
		k := id(n["uuid"])
		if nodes[k] != nil {
			return errors.New("duplicate node")
		}
		nodes[k] = n
		for _, v := range array(n["children"]) {
			if e := walk(obj(v)); e != nil {
				return e
			}
		}
		return nil
	}
	if err = walk(obj(doc["nodes"])); err != nil {
		return nil, err
	}
	for i, c := range r.Changes {
		if err = c.apply(nodes, array(doc["param"])); err != nil {
			return nil, fmt.Errorf("change %d (%s): %w", i+1, c.Field, err)
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(m.data)+len(raw)-end+12)
	out = append(out, m.data[:8]...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(raw)))
	out = append(out, raw...)
	out = append(out, m.data[end:]...)
	return Decode(out)
}

func (m *Model) Save(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, err = f.Write(m.data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}
func (c Change) apply(nodes map[uint32]object, params []any) error {
	n := nodes[c.Node]
	if n == nil {
		return errors.New("unknown node")
	}
	part := n["type"] == "Part"
	mesh := obj(n["mesh"])
	verts := array(mesh["verts"])
	if math.Abs(c.Value) > 1e6 || math.Abs(c.Point[0]) > 1e6 || math.Abs(c.Point[1]) > 1e6 {
		return errors.New("value outside editing range")
	}
	switch c.Field {
	case "zsort":
		n[c.Field] = c.Value
	case "opacity":
		if !part || c.Value < 0 || c.Value > 1 {
			return errors.New("expected Part opacity 0..1")
		}
		n[c.Field] = c.Value
	case "frequency", "length", "angle_damping", "length_damping", "gravity":
		if n["type"] != "SimplePhysics" || c.Value < 0 || c.Value > 10000 {
			return errors.New("invalid physics parameter")
		}
		if (c.Field == "frequency" || c.Field == "length") && c.Value <= 0 {
			return errors.New("expected positive value")
		}
		if (c.Field == "angle_damping" || c.Field == "length_damping") && c.Value > 1 {
			return errors.New("invalid damping")
		}
		n[c.Field] = c.Value
	case "masks":
		if !part || c.Masks == nil {
			return errors.New("expected masks array on Part")
		}
		a := []any{}
		for _, v := range c.Masks {
			if v.Source == c.Node || nodes[v.Source]["type"] != "Part" || (v.Mode != "Mask" && v.Mode != "DodgeMask") {
				return errors.New("invalid mask source or mode")
			}
			a = append(a, object{"source": v.Source, "mode": v.Mode})
		}
		delete(n, "masked_by")
		delete(n, "mask_mode")
		n["masks"] = a
	case "anchor":
		trans := array(obj(n["transform"])["trans"])
		if len(trans) < 2 {
			return errors.New("missing translation")
		}
		trans[0], trans[1] = c.Point[0], c.Point[1]
	case "vertex", "deform":
		if !part || c.Vertex < 0 || c.Vertex >= len(verts)/2 {
			return errors.New("invalid mesh vertex")
		}
		if c.Field == "vertex" {
			before := append([]any(nil), verts...)
			verts[c.Vertex*2], verts[c.Vertex*2+1] = c.Point[0], c.Point[1]
			return checkTopology(mesh, before)
		}
		for _, p := range params {
			if id(obj(p)["uuid"]) != c.Parameter {
				continue
			}
			for _, v := range array(obj(p)["bindings"]) {
				b := obj(v)
				if id(b["node"]) != c.Node || b["param_name"] != "deform" {
					continue
				}
				x, y := c.Key[0], c.Key[1]
				row := array(at(at(b["values"], x), y))
				if len(row) != len(verts)/2 {
					return errors.New("invalid key or topology")
				}
				if b["isSet"] != nil && at(at(b["isSet"], x), y) != true {
					return errors.New("missing sparse key")
				}
				row[c.Vertex] = []any{c.Point[0], c.Point[1]}
				return nil
			}
		}
		return errors.New("missing deform binding")
	case "grid":
		if !part || len(verts) != 8 || len(array(mesh["uvs"])) != 8 {
			return errors.New("grid generation requires an unrigged rectangular part")
		}
		for _, p := range params {
			for _, v := range array(obj(p)["bindings"]) {
				b := obj(v)
				if id(b["node"]) == c.Node && b["param_name"] == "deform" {
					return errors.New("preserve existing morph topology")
				}
			}
		}
		return generateGrid(mesh, c.Grid)
	default:
		return fmt.Errorf("unsupported field %q", c.Field)
	}
	return nil
}

func generateGrid(mesh object, grid [2]int) error {
	nx, ny := grid[0], grid[1]
	if nx < 1 || ny < 1 || nx > 128 || ny > 128 {
		return errors.New("expected 1..128 cells per side")
	}
	uvs, verts := array(mesh["uvs"]), array(mesh["verts"])
	var corners [4][2]float64
	seen := map[int]bool{}
	for i := 0; i < 8; i += 2 {
		u, v := number(uvs[i]), number(uvs[i+1])
		if (u != 0 && u != 1) || (v != 0 && v != 1) {
			return errors.New("expected full UV rectangle")
		}
		key := int(u + v*2)
		if seen[key] {
			return errors.New("duplicate UV corner")
		}
		seen[key] = true
		corners[key] = [2]float64{number(verts[i]), number(verts[i+1])}
	}
	var vs, tex, indices []any
	for j := 0; j <= ny; j++ {
		for i := 0; i <= nx; i++ {
			u, v := float64(i)/float64(nx), float64(j)/float64(ny)
			for k := 0; k < 2; k++ {
				vs = append(vs, (1-v)*((1-u)*corners[0][k]+u*corners[1][k])+v*((1-u)*corners[2][k]+u*corners[3][k]))
			}
			tex = append(tex, u, v)
			if j < ny && i < nx {
				a := j*(nx+1) + i
				b := a + nx + 1
				indices = append(indices, a, a+1, b, b, a+1, b+1)
			}
		}
	}
	mesh["verts"], mesh["uvs"], mesh["indices"] = vs, tex, indices
	return nil
}
