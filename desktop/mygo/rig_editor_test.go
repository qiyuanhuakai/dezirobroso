package main

import (
	"context"
	"dezirobroso/internal/inochi"
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"testing"
)

func TestStageEditorRealINP(t *testing.T) {
	root := os.Getenv("INP_TEST_ROOT")
	if root == "" {
		t.Skip("native INP integration")
	}
	m, err := inochi.Open(filepath.Join(root, "spring", "model.inp"))
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v := &stageView{ctx: ctx, cancel: cancel, actors: []*stageModel{{model: m}}, physics: true, half: true, zoom: 1}
	s.stage = v
	v.resetValues()
	tester := ui.NewTester(s.view, 960, 620)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("绑定编辑")
	if !tester.HasText("加入修改") || v.editor == nil {
		t.Fatal("no editor")
	}
	e := v.editor
	// A model can start with a static background or a physics node.
	if len(e.keys) == 0 {
		for i, n := range e.nodes {
			if n.Type != "Part" {
				continue
			}
			keys, err := m.Keys(n.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(keys) > 0 {
				e.selected = e.labels[i]
				s.refresh()
				tester.Frame()
				break
			}
		}
	}
	if e.active < 0 || len(e.keys) < 1 {
		t.Fatal("no keys")
	}
	e.viewport = ui.Rect{W: 248, H: 178}
	pts, _ := e.meshPoints()
	if len(pts) < 2 {
		t.Fatal("no mesh")
	}
	p := pts[0]
	if !e.input(ui.PointerEvent{Kind: ui.PointerPress, X: p.X, Y: p.Y}) {
		t.Fatal("no pick")
	}
	e.input(ui.PointerEvent{Kind: ui.PointerRelease, X: p.X + .1, Y: p.Y})
	if e.point == e.original {
		t.Fatal("vertex did not move")
	}
	click("加入修改")
	if len(e.changes) != 1 {
		t.Fatal("missing queued edit")
	}
	click("撤销上项")
	if len(e.changes) != 0 {
		t.Fatal("undo failed")
	}
	e.keyLabel = e.keyLabels[1]
	e.selectVertex(0)
	e.point[0] += .1
	change, err := e.change()
	if err != nil || change.Field != "deform" {
		t.Fatal(change, err)
	}
	cand, err := m.CheckedApply(inochi.Recipe{Base: m.Hash, Changes: []inochi.Change{change}})
	if err != nil || cand.Hash == m.Hash {
		t.Fatal("key edit failed", err)
	}
	key, err := cand.Keys(change.Node)
	if err != nil || key[0].Offsets[0][0] != float32(e.point[0]) {
		t.Fatal("key not persisted", err)
	}
	// Reflect one vertex through the midpoint of the opposite edge.
	// A zero offset is a valid pose for many models, including shell-notes.
	mesh := e.nodes[e.active].Mesh
	a, b, c := mesh.Triangles[0], mesh.Triangles[1], mesh.Triangles[2]
	change.Vertex = a
	for axis := range change.Point {
		posed := func(i int) float64 {
			return mesh.Verts[2*i+axis] + float64(e.keys[0].Offsets[i][axis])
		}
		change.Point[axis] = posed(b) + posed(c) - posed(a) - mesh.Verts[2*a+axis]
	}
	if _, err = m.CheckedApply(inochi.Recipe{Base: m.Hash, Changes: []inochi.Change{change}}); err == nil {
		t.Fatal("fold was not rejected")
	}
}
