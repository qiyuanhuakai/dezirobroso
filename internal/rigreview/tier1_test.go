package rigreview

import (
	"strings"
	"testing"
)

func TestTier1DiscreteInterpolationNoFalsePositives(t *testing.T) {
	// Same endpoints as TestInteriorFold (both endpoints valid, linear midpoint folds).
	// Under Nearest or Stepped, intermediate linear states are never reached so Risks must be 0.
	for _, mode := range []string{"Nearest", "Stepped"} {
		body := strings.Replace(rig, `"param_name":"deform"`, `"param_name":"deform","interpolate_mode":"`+mode+`"`, 1)
		r, err := Audit(fixture(t, body))
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", mode, err)
		}
		if r.Checked != 1 || r.Skipped != 0 || r.Risks != 0 {
			t.Fatalf("%s: expected Checked=1 Skipped=0 Risks=0, got %+v", mode, r)
		}
	}

	// If an endpoint itself is folded, Nearest/Stepped must still flag it.
	foldedEnd := strings.Replace(rig, `[-4,0],[0,-2]`, `[-2,0],[0,0]`, 1)
	foldedEnd = strings.Replace(foldedEnd, `"param_name":"deform"`, `"param_name":"deform","interpolate_mode":"Stepped"`, 1)
	r, err := Audit(fixture(t, foldedEnd))
	if err != nil || r.Checked != 1 || r.Risks != 1 {
		t.Fatalf("expected Stepped folded endpoint risk, got %+v err=%v", r, err)
	}
}

func TestTier1Cubic1DAnd2D(t *testing.T) {
	// 1D Cubic with 3 keyframes and smooth shear (no fold).
	smooth1D := `{"nodes":{"type":"Part","name":"neck","uuid":17,"mesh":{"verts":[0,0,1,0,0,1],"indices":[0,1,2]}},"param":[{"name":"yaw","axis_points":[[0,0.5,1],[0]],"bindings":[{"node":17,"param_name":"deform","interpolate_mode":"Cubic","values":[[[[0,0],[0,0],[0,0]]],[[[1,0],[1,0],[0,0]]],[[[2,0],[2,0],[0,0]]]]}]}]}`
	r, err := Audit(fixture(t, smooth1D))
	if err != nil || r.Checked != 1 || r.Skipped != 0 || r.Risks != 0 {
		t.Fatalf("1D cubic smooth failed: %+v err=%v", r, err)
	}

	// 1D Cubic folding across interval.
	fold1D := strings.Replace(rig, `"param_name":"deform"`, `"param_name":"deform","interpolate_mode":"Cubic"`, 1)
	r, err = Audit(fixture(t, fold1D))
	if err != nil || r.Checked != 1 || r.Risks == 0 {
		t.Fatalf("1D cubic fold expected risk, got %+v err=%v", r, err)
	}

	// 2D Cubic with collapsing center.
	body2D := strings.Replace(rig, "[0,1],[0]", "[0,1],[0,1]", 1)
	body2D = strings.Replace(body2D, `"param_name":"deform"`, `"param_name":"deform","interpolate_mode":"Cubic"`, 1)
	body2D = strings.Replace(body2D, "[[[[0,0],[0,0],[0,0]]],[[[0,0],[-4,0],[0,-2]]]]",
		"[[[[0,0],[0,0],[0,0]],[[0,0],[-2,0],[0,-2]]],[[[0,0],[-2,0],[0,-2]],[[0,0],[0,0],[0,0]]]]", 1)
	r, err = Audit(fixture(t, body2D))
	if err != nil || r.Checked != 1 || r.Risks != 1 || r.Cells != 1 || r.Samples != 25 {
		t.Fatalf("2D cubic fold failed: %+v err=%v", r, err)
	}

	// Same 2D grid under Nearest must NOT report interior collapse (corners are all valid).
	body2DNearest := strings.Replace(body2D, `"Cubic"`, `"Nearest"`, 1)
	r, err = Audit(fixture(t, body2DNearest))
	if err != nil || r.Checked != 1 || r.Risks != 0 {
		t.Fatalf("2D nearest should not report interior collapse: %+v err=%v", r, err)
	}
}

func TestTier1SparseCompositeAndMeshGroup(t *testing.T) {
	// Composite containing a Part, plus a MeshGroup (with deform) and an empty MeshGroup (no crash),
	// plus a sparse 2D binding with empty unset frames.
	scene := `{
		"nodes": {
			"type": "Node", "name": "Root", "uuid": 1,
			"children": [
				{
					"type": "Composite", "name": "Comp", "uuid": 2,
					"blend_mode": "Multiply", "opacity": 0.9,
					"children": [
						{"type": "Part", "name": "Face", "uuid": 10, "mesh": {"verts": [0,0,2,0,0,2], "indices": [0,1,2]}}
					]
				},
				{
					"type": "MeshGroup", "name": "Cage", "uuid": 20,
					"dynamic_deformation": true,
					"mesh": {"verts": [0,0,4,0,0,4], "indices": [0,1,2]},
					"children": [
						{"type": "Part", "name": "Hair", "uuid": 11, "mesh": {"verts": [0,0,2,0,0,2], "indices": [0,1,2]}}
					]
				},
				{
					"type": "MeshGroup", "name": "EmptyCage", "uuid": 21,
					"mesh": {"verts": [], "indices": []}
				}
			]
		},
		"param": [
			{
				"name": "CageDeform",
				"axis_points": [[0, 1], [0]],
				"bindings": [
					{"node": 20, "param_name": "deform", "interpolate_mode": "Cubic", "values": [[[[0,0],[0,0],[0,0]]],[[[0.5,0],[0.5,0],[0,0]]]]},
					{"node": 21, "param_name": "deform", "values": [[[]],[[]]]},
					{"node": 2, "param_name": "opacity", "values": [[1],[0.5]]}
				]
			},
			{
				"name": "Sparse2D",
				"axis_points": [[0, 1], [0, 1]],
				"bindings": [
					{
						"node": 10,
						"param_name": "deform",
						"interpolate_mode": "Cubic",
						"isSet": [[true, false], [false, true]],
						"values": [[[[0,0],[0,0],[0,0]], []], [[], [[1,0],[1,0],[0,0]]]]
					}
				]
			}
		]
	}`
	r, err := Audit(fixture(t, scene))
	if err != nil {
		t.Fatalf("Audit failed on Composite + MeshGroup + Sparse2D: %v", err)
	}
	if r.Parts != 2 {
		t.Fatalf("expected Parts=2, got %d", r.Parts)
	}
	if r.Checked != 1 || r.Skipped != 2 || r.Risks != 0 {
		t.Fatalf("expected Checked=1 (Cage), Skipped=2 (EmptyCage + Sparse2D), Risks=0; got %+v", r)
	}
}
