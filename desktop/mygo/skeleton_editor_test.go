package main

import (
	"math"
	"testing"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/skeleton"
	"github.com/egoist/mygo/ui"
)

func TestSkeletonEditorAutoWeightsDragIKAndEditWeight(t *testing.T) {
	node := &inochi.Node{
		ID:   2,
		Name: "arm_part",
		Type: "Part",
		Mesh: inochi.Mesh{
			Verts: []float64{
				0, -10, 50, -10, 100, -10,
				0, 10, 50, 10, 100, 10,
			},
			Triangles: []int{0, 1, 4, 0, 4, 3, 1, 2, 5, 1, 5, 4},
		},
	}
	skel := &skeleton.Skeleton{
		Name: "test_arm",
		Bones: []skeleton.Bone{
			{Name: "upper", X: 0, Y: 0, Length: 50},
			{Name: "lower", Parent: "upper", X: 50, Y: 0, Length: 50},
		},
	}
	ed := &skeletonEditor{
		skel:         skel,
		boneNames:    []string{"upper", "lower"},
		selectedBone: "upper",
		ikTargets:    make(map[string][2]float64),
		viewport:     ui.Rect{W: 240, H: 180},
	}
	ed.resetPose()

	rep, err := ed.runAutoWeights(node.Name, node)
	if err != nil {
		t.Fatalf("runAutoWeights: %v", err)
	}
	if rep.MultiBoneVertices == 0 {
		t.Fatalf("expected multi-bone vertices from auto weights, got %+v", rep)
	}

	// Edit vertex weight and verify normalization.
	ed.setVertexWeight(node.Name, 0, "upper", 0.8)
	if got := ed.vertexWeight(node.Name, 0, "upper"); math.Abs(got-0.8) > 1e-3 {
		t.Fatalf("expected upper weight 0.8, got %g", got)
	}
	var sum float64
	for _, bw := range ed.skel.Skin[node.Name].Vertices[0].Weights {
		sum += bw.Weight
	}
	if math.Abs(sum-1.0) > 1e-3 {
		t.Fatalf("expected normalized weight sum 1.0, got %g", sum)
	}

	// Live IK drag near lower bone tip.
	cx, cy, sc := ed.viewTransform(node)
	tip := ed.pose.Bones["lower"].Tip
	tp := ed.toScreen(tip[0], tip[1], cx, cy, sc)
	if !ed.handlePointer(ui.PointerEvent{Kind: ui.PointerPress, X: tp.X, Y: tp.Y}, node) {
		t.Fatal("expected pointer press to grab lower bone tip")
	}
	ed.handlePointer(ui.PointerEvent{Kind: ui.PointerMove, X: tp.X - 20, Y: tp.Y + 35}, node)
	ed.handlePointer(ui.PointerEvent{Kind: ui.PointerRelease, X: tp.X - 20, Y: tp.Y + 35}, node)

	changes := ed.applyPoseToRigChanges(node, nil)
	if len(changes) == 0 {
		t.Fatal("expected skeletal deformation changes after live IK drag")
	}
}
