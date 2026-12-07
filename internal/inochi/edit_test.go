package inochi

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) *Model {
	t.Helper()
	doc := []byte(`{"meta":{"version":"v0.8.7"},"nodes":{"uuid":1,"type":"Node","children":[{"uuid":2,"type":"Part","name":"cape","mesh":{"verts":[0,0,4,0,4,4,0,4],"uvs":[0,0,1,0,1,1,0,1],"indices":[0,1,2,2,3,0]},"transform":{"trans":[0,0,0]}}]},"param":[{"uuid":4,"name":"x","min":[-1,0],"max":[1,1],"defaults":[0,0]}]}`)
	data := binary.BigEndian.AppendUint32([]byte("TRNSRTS\x00"), uint32(len(doc)))
	data = append(data, doc...)
	data = append(data, []byte("TEX_SECT\x00\x00\x00\x01\x00\x00\x00\x02\x00ab")...)
	m, e := Decode(data)
	if e != nil {
		t.Fatal(e)
	}
	return m
}
func TestEdit(t *testing.T) {
	m := fixture(t)
	n, e := m.Apply(Recipe{m.Hash, []Change{{Node: 2, Field: "grid", Grid: [2]int{2, 3}}, {Node: 2, Field: "vertex", Vertex: 0, Point: [2]float64{.4, .5}}}})
	if e != nil {
		t.Fatal(e)
	}
	tree, e := n.Tree()
	if e != nil {
		t.Fatal(e)
	}
	mesh := tree.Children[0].Mesh
	if len(mesh.Verts) != 24 || len(mesh.Triangles) != 36 || mesh.Verts[0] != .4 || mesh.UV[2] != .5 {
		t.Fatal(mesh)
	}
	a, _ := sections(m.data)
	b, _ := sections(n.data)
	if !bytes.Equal(m.data[a:], n.data[b:]) || m.Hash == n.Hash {
		t.Fatal("changed textures or failed to update digest")
	}
	for _, bad := range []Recipe{{"stale", []Change{{Node: 2, Field: "zsort"}}}, {m.Hash, []Change{{Node: 2, Field: "masks", Masks: []Mask{{2, "mask"}}}}}, {m.Hash, []Change{{Node: 2, Field: "vertex", Vertex: -1}}}} {
		if _, err := m.Apply(bad); err == nil {
			t.Fatal("accepted invalid changes")
		}
	}
	path := filepath.Join(t.TempDir(), "new.inp")
	if err := n.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := m.Save(path); err == nil {
		t.Fatal("overwrote file")
	}
}
func TestReplay(t *testing.T) {
	m := fixture(t)
	m.Bindings = []Binding{{ID: 4, Type: "RatioBinding", Kind: "BoneRotYaw", Source: "Head", In: Pair{-30, 30}, Out: Pair{-1, 1}}}
	poses, e := m.Poses(Timeline{FPS: 30, Frames: []Sample{{Angles: []float32{1, 2, 15}}, {Angles: []float32{0, 0, -60}}}})
	if e != nil || poses[0]["x"][0] != .5 || poses[1]["x"][0] != -1 {
		t.Fatal(poses, e)
	}
	if e = m.Validate(Pose{"x": {2, 0}}); e == nil {
		t.Fatal("out of range")
	}
	if _, e = Decode(m.data[:len(m.data)-1]); e == nil {
		t.Fatal("short texture")
	}
}
func TestNativeEdit(t *testing.T) {
	root := os.Getenv("INP_TEST_ROOT")
	if root == "" {
		t.Skip("native")
	}
	m, e := Open(filepath.Join(root, "spring", "model.inp"))
	if e != nil {
		t.Fatal(e)
	}
	tree, e := m.Tree()
	if e != nil {
		t.Fatal(e)
	}
	var changes []Change
	for _, n := range tree.Flatten() {
		if n.Type == "SimplePhysics" {
			changes = append(changes, Change{Node: n.ID, Field: "angle_damping", Value: .45})
		}
		if n.Type == "Part" && n.Name == "rear-left" {
			changes = append(changes, Change{Node: n.ID, Field: "opacity", Value: .3})
		}
	}
	if len(changes) < 5 {
		t.Fatal(changes)
	}
	next, e := m.Apply(Recipe{m.Hash, changes})
	if e != nil {
		t.Fatal(e)
	}
	var previous []byte
	for _, model := range []*Model{m, next} {
		r, e := Start(context.Background(), model)
		if e != nil {
			t.Fatal(e)
		}
		img, e := r.Render(Frame{Width: 500, Height: 600, Delta: 1.0 / 30})
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Equal(previous, img.Pix) {
			t.Fatal("opacity edit had no visible effect")
		}
		previous = img.Pix
	}
}
