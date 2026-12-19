package pettool

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mustJSON(t *testing.T, s string) Rig {
	t.Helper()
	r, err := ParseRig([]byte(s))
	if err != nil {
		t.Fatalf("ParseRig: %v", err)
	}
	return r
}

func offsetAt(t *testing.T, rig Rig, paramIdx, defIdx, keyIdx, vertIdx int) [2]float64 {
	t.Helper()
	p := rig["parameters"].([]any)[paramIdx].(map[string]any)
	d := p["deformations"].([]any)[defIdx].(map[string]any)
	keys, err := decodeKeys(d["offsets_xy_px"])
	if err != nil {
		t.Fatalf("decodeKeys: %v", err)
	}
	return keys[keyIdx][vertIdx]
}

func keysAt(t *testing.T, rig Rig, paramIdx, defIdx int) Keys {
	t.Helper()
	p := rig["parameters"].([]any)[paramIdx].(map[string]any)
	d := p["deformations"].([]any)[defIdx].(map[string]any)
	keys, err := decodeKeys(d["offsets_xy_px"])
	if err != nil {
		t.Fatalf("decodeKeys: %v", err)
	}
	return keys
}

func TestSplitMirrorAndPin(t *testing.T) {
	source := mustJSON(t, `{"parameters":[{"deformations":[{"part_id":"p","offsets_xy_px":[[[0,0],[3,3],[6,0],[9,0]]]}]}]}`)
	before, _ := json.Marshal(source)

	rig, err := EditMesh(source, "p", []int{0}, true, []int{4}, 3)
	if err != nil {
		t.Fatalf("EditMesh: %v", err)
	}
	after, _ := json.Marshal(source)
	if string(before) != string(after) {
		t.Fatalf("source rig was mutated")
	}
	if got := offsetAt(t, rig, 0, 0, 0, 4); got != [2]float64{-3, 1} {
		t.Fatalf("centroid offset = %v, want [-3 1]", got)
	}
	top, err := partMesh(rig, "p")
	if err != nil {
		t.Fatalf("partMesh: %v", err)
	}
	if len(top.Indices) != 12 {
		t.Fatalf("len(indices) = %d, want 12", len(top.Indices))
	}
	if got := offsetAt(t, rig, 1, 0, 8, 4); got != [2]float64{3, 3} {
		t.Fatalf("cloth offset = %v, want [3 3]", got)
	}
	if _, err := EditMesh(rig, "p", []int{0}, false, nil, 5); err == nil {
		t.Fatalf("expected error rebuilding mesh with existing cloth controls")
	}
}

func shapeSource(t *testing.T) Rig {
	t.Helper()
	return mustJSON(t, `{"parameters":[{"id":"m","deformations":[{"part_id":"a","offsets_xy_px":[[[0,0],[2,0],[0,4],[2,4]],[[0,0],[0,0],[0,0],[0,0]]]}]}]}`)
}

func TestContourConcave(t *testing.T) {
	src := shapeSource(t)
	outline := [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0.5, 0.5}, {0, 1}}
	rig, err := ContourMesh(src, "a", outline)
	if err != nil {
		t.Fatalf("ContourMesh: %v", err)
	}
	top, err := partMesh(rig, "a")
	if err != nil {
		t.Fatalf("partMesh: %v", err)
	}
	if len(top.Indices) != 9 {
		t.Fatalf("len(indices) = %d, want 9", len(top.Indices))
	}
	if got := offsetAt(t, rig, 0, 0, 0, 3); got != [2]float64{1, 2} {
		t.Fatalf("resampled vertex 3 = %v, want [1 2]", got)
	}
	if _, err := ContourMesh(src, "a", [][2]float64{{0, 0}, {1, 1}, {0, 1}, {1, 0}}); err == nil {
		t.Fatalf("expected self-intersection error")
	}
}

func TestTransferShapeSeam(t *testing.T) {
	src := shapeSource(t)
	cases := []struct {
		anchor   []Sample
		expected [2]float64
	}{
		{[]Sample{{1, 1}}, [2]float64{2, 0}},
		{[]Sample{{0, 0.5}, {2, 0.5}}, [2]float64{0, 2}},
		{[]Sample{{0, 0.25}, {1, 0.25}, {2, 0.5}}, [2]float64{0.5, 2}},
	}
	for _, tc := range cases {
		rig, err := TransferShape(src, "m", "a", "b", TransferOptions{
			Anchor:   tc.anchor,
			Vertices: []int{1, 3},
		})
		if err != nil {
			t.Fatalf("TransferShape(%v): %v", tc.anchor, err)
		}
		got := keysAt(t, rig, 0, 1)[0]
		want := [][2]float64{{0, 0}, tc.expected, {0, 0}, tc.expected}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("anchor %v: got %v, want %v", tc.anchor, got, want)
		}
	}
	center := [2]float64{0, 0}
	rig, err := TransferShape(src, "m", "a", "b", TransferOptions{
		Mirror: true,
		Center: &center,
		Radius: 0.5,
	})
	if err != nil {
		t.Fatalf("TransferShape mirror: %v", err)
	}
	want := [][2]float64{{-2, 0}, {0, 0}, {0, 0}, {0, 0}}
	if got := keysAt(t, rig, 0, 1)[0]; !reflect.DeepEqual(got, want) {
		t.Fatalf("mirror transfer = %v, want %v", got, want)
	}
	if n := len(src["parameters"].([]any)[0].(map[string]any)["deformations"].([]any)); n != 1 {
		t.Fatalf("source deformations mutated: %d", n)
	}
	if _, err := TransferShape(src, "m", "a", "b", TransferOptions{
		Anchor: []Sample{{0, 0.5}, {3, 0.5}},
	}); err == nil {
		t.Fatalf("expected error for anchor spanning two triangles")
	}
}

func TestAttachment(t *testing.T) {
	src := shapeSource(t)
	cases := []struct {
		xy    [2]float64
		count int
	}{
		{[2]float64{0, 0}, 1},
		{[2]float64{0.5, 0}, 2},
		{[2]float64{0.4, 0.2}, 3},
	}
	for _, tc := range cases {
		rig, err := AttachPart(src, "a", "b", tc.xy, 32)
		if err != nil {
			t.Fatalf("AttachPart(%v): %v", tc.xy, err)
		}
		pin := rig["attachments"].([]any)[0].(map[string]any)
		verts := pin["vertices"].([]any)
		if len(verts) != tc.count {
			t.Fatalf("xy=%v: len(vertices)=%d, want %d", tc.xy, len(verts), tc.count)
		}
		ws := pin["weights"].([]any)
		sum := 0.0
		for _, w := range ws {
			sum += w.(float64)
		}
		if math.Abs(sum-1) > 1e-9 {
			t.Fatalf("xy=%v: sum(weights)=%v, want 1", tc.xy, sum)
		}
		revised, err := AttachPart(rig, "a", "b", [2]float64{0.8, 0.8}, 32)
		if err != nil {
			t.Fatalf("rebind AttachPart: %v", err)
		}
		if len(revised["attachments"].([]any)) != 1 || len(revised["parameters"].([]any)) != 2 {
			t.Fatalf("rebind duplicated attachment or parameter")
		}
		if _, err := EditMesh(rig, "a", []int{0}, false, nil, 5); err == nil {
			t.Fatalf("expected error editing anchored source mesh")
		}
	}
}

var (
	testTri  = Topology{XY: []float64{0, 0, 0, 1, 1, 0}, UV: []float64{0, 0, 0, 1, 1, 0}, Indices: []int{0, 1, 2}}
	testZero = [][2]float64{{0, 0}, {0, 0}, {0, 0}}
	testFold = [][2]float64{{0, 0}, {0, -2}, {-4, 0}}
)

func TestInteriorFold(t *testing.T) {
	cases := []struct {
		ny   int
		keys Keys
	}{
		{1, Keys{testZero, testFold}},
		{2, Keys{testZero, testZero, testFold, testFold}},
	}
	for _, tc := range cases {
		limit, err := SafeFactor(testTri, [2]float64{1, 1}, tc.keys, tc.ny, 0.08)
		if err != nil {
			t.Fatalf("SafeFactor(ny=%d): %v", tc.ny, err)
		}
		if !(0.20 < limit && limit < 0.25) {
			t.Fatalf("ny=%d: limit=%v, want in (0.20, 0.25)", tc.ny, limit)
		}
		area := (1 - 4*limit) * (1 - 2*limit)
		if math.Abs(area-0.08) > 1e-7 {
			t.Fatalf("ny=%d: (1-4*limit)(1-2*limit)=%v, want 0.08", tc.ny, area)
		}
	}
	rigid, err := SafeFactor(testTri, [2]float64{1, 1}, Keys{testZero, {{5, 3}, {5, 3}, {5, 3}}}, 1, 0.08)
	if err != nil || rigid != 1 {
		t.Fatalf("rigid shift SafeFactor = %v, %v; want 1, nil", rigid, err)
	}
}

func TestRepairScopeAndPose(t *testing.T) {
	source := mustJSON(t, `{
		"parameters": [
			{"name":"Swing","id":"a","keys":[-2,4],"keys_y":[-3,1],
			 "deformations":[{"part_id":"p","offsets_xy_px":[
				[[0,0],[0,0],[0,0]],
				[[0,0],[0,0],[0,0]],
				[[0,0],[0,-2],[-4,0]],
				[[0,0],[0,-2],[-4,0]]
			 ]}]},
			{"id":"b","name":"cloth","pet_role":"ClothVertex"}
		],
		"meshes": {"p":{"topology":{"xy":[0,0,0,1,1,0],"uv":[0,0,0,1,1,0],"indices":[0,1,2]}}},
		"rest_v1": {"p":{"crop_xyxy_px":[8,16,9,17]}}
	}`)
	before, _ := json.Marshal(source)
	finding := AuditFinding{
		Parameter:       "Swing",
		NodeID:          4,
		Triangle:        0,
		AxisPosition:    0.375,
		AxisPositionY:   0.75,
		SignedAreaRatio: -0.125,
	}
	clothFinding := finding
	clothFinding.Parameter = "cloth"
	report := AuditReport{Examples: []AuditFinding{finding, finding, clothFinding}}

	rig, changes, skipped, poses, err := RepairFolds(source, report, map[int]string{4: "p"}, DefaultRepairFloor)
	if err != nil {
		t.Fatalf("RepairFolds: %v", err)
	}
	after, _ := json.Marshal(source)
	if string(before) != string(after) {
		t.Fatalf("source rig mutated")
	}
	if len(changes) != 1 {
		t.Fatalf("len(changes) = %d, want 1", len(changes))
	}
	wantPoses := []RepairPose{{Pose: map[string][2]float64{"Swing": {0.25, 0}}}}
	if !reflect.DeepEqual(poses, wantPoses) {
		t.Fatalf("poses = %#v, want %#v", poses, wantPoses)
	}
	if len(skipped) != 1 || skipped[0].ParameterID != "b" {
		t.Fatalf("skipped = %#v, want cloth skipped", skipped)
	}
	if !reflect.DeepEqual(rig["rest_v1"], source["rest_v1"]) {
		t.Fatalf("rest_v1 changed")
	}
	if !reflect.DeepEqual(rig["parameters"].([]any)[1], source["parameters"].([]any)[1]) {
		t.Fatalf("cloth parameter changed")
	}
	if _, _, _, _, err := RepairFolds(source, report, map[int]string{4: "p"}, math.NaN()); err == nil {
		t.Fatalf("expected error for NaN floor")
	}
}

func TestRepairFoldsLocalMedianAndCorrective(t *testing.T) {
	// 2x2 grid: vertex 0 has an isolated spike in key 1 that folds triangle 0;
	// its one-ring median is [0,0] which fixes the fold completely.
	source := mustJSON(t, `{
		"parameters": [
			{"id":"x","name":"HeadX"},
			{"id":"y","name":"HeadY"},
			{"id":"c","name":"Combo","keys":[-1,1],"keys_y":[-1,1],
			 "deformations":[{"part_id":"p","offsets_xy_px":[
				[[0,0],[0,0],[0,0],[0,0]],
				[[0,0],[0,0],[0,0],[0,0]],
				[[5,5],[0,0],[0,0],[0,0]],
				[[0,0],[0,0],[0,0],[0,0]]
			 ]}]}
		],
		"correctives": [{"target":"c","x":"x","y":"y"}],
		"rest_v1": {"p":{"crop_xyxy_px":[0,0,2,2]}}
	}`)
	report := AuditReport{Examples: []AuditFinding{{
		Parameter: "Combo", NodeID: 1, Triangle: 0, AxisPosition: 1.0, AxisPositionY: 0.0, SignedAreaRatio: -1.0,
	}}}
	rig, changes, _, poses, err := RepairFolds(source, report, map[int]string{1: "p"}, DefaultRepairFloor)
	if err != nil {
		t.Fatalf("RepairFolds: %v", err)
	}
	if len(changes) != 1 || changes[0].Method != "local_median" || changes[0].Factor != 1 {
		t.Fatalf("unexpected repair change: %#v", changes)
	}
	if got := offsetAt(t, rig, 2, 0, 2, 0); got != [2]float64{0, 0} {
		t.Fatalf("outlier vertex not replaced: %v", got)
	}
	wantPose := map[string][2]float64{"HeadX": {1, 0}, "HeadY": {-1, 0}}
	if !reflect.DeepEqual(poses[0].Pose, wantPose) {
		t.Fatalf("corrective pose = %#v, want %#v", poses[0].Pose, wantPose)
	}
}

func TestAccessoryDoesNotMoveRoot(t *testing.T) {
	root := filepath.Join("..", "..", "examples")
	cases := []struct {
		name, support, ornament string
	}{
		{"shell-notes", "a7b430", "cc8567"},
		{"tide-light", "d326da", "1f9669"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(root, tc.name, "plan.json"))
			if err != nil {
				t.Fatalf("read plan.json: %v", err)
			}
			var plan map[string]any
			if err := json.Unmarshal(data, &plan); err != nil {
				t.Fatalf("unmarshal plan.json: %v", err)
			}
			source := plan["inochi_rig"].(map[string]any)
			rest := source["rest_v1"].(map[string]any)
			find := func(prefix string) string {
				for k := range rest {
					if strings.HasPrefix(k, prefix) {
						return k
					}
				}
				t.Fatalf("prefix %s not found in rest_v1", prefix)
				return ""
			}
			parts := map[string]string{"support": find(tc.support), "ornament": find(tc.ornament)}
			before, _ := json.Marshal(source)

			rig, info, err := AccessoryTemplate(source, parts, [2]float64{0.2, 0.4}, AccessoryOptions{})
			if err != nil {
				t.Fatalf("AccessoryTemplate: %v", err)
			}
			mirror, other, err := AccessoryTemplate(source, parts, [2]float64{0.2, 0.4}, AccessoryOptions{Mirror: true})
			if err != nil {
				t.Fatalf("AccessoryTemplate(mirror): %v", err)
			}
			if info.ParameterID != other.ParameterID {
				t.Fatalf("parameter_id mismatch: %s vs %s", info.ParameterID, other.ParameterID)
			}
			if other.Anchor != [2]float64{0.8, 0.4} {
				t.Fatalf("mirror anchor = %v, want [0.8 0.4]", other.Anchor)
			}
			after, _ := json.Marshal(source)
			if string(before) != string(after) {
				t.Fatalf("source rig mutated")
			}
			params := rig["parameters"].([]any)
			mparams := mirror["parameters"].([]any)
			left := keysAt(t, rig, len(params)-1, 0)
			right := keysAt(t, mirror, len(mparams)-1, 0)
			top, err := partMesh(rig, parts["ornament"])
			if err != nil {
				t.Fatalf("partMesh: %v", err)
			}
			hasPositive := false
			for i := 0; i < top.vertexCount(); i++ {
				y := top.XY[2*i+1]
				if left[2][i][0] != -right[2][i][0] {
					t.Fatalf("vertex %d mirror x mismatch: %v vs %v", i, left[2][i][0], right[2][i][0])
				}
				if left[1][i] != [2]float64{0, 0} {
					t.Fatalf("vertex %d rest key non-zero: %v", i, left[1][i])
				}
				if y == 0 && left[2][i] != [2]float64{0, 0} {
					t.Fatalf("root vertex %d moved: %v", i, left[2][i])
				}
				if left[2][i][0] > 0 {
					hasPositive = true
				}
			}
			if !hasPositive {
				t.Fatalf("expected positive swing displacement")
			}
		})
	}
}

func BenchmarkSafeFactor(b *testing.B) {
	top, err := GridTopology(8, 8)
	if err != nil {
		b.Fatal(err)
	}
	n := top.vertexCount()
	keys := make(Keys, 9)
	for k := range keys {
		keys[k] = make([][2]float64, n)
		for i := 0; i < n; i++ {
			keys[k][i] = [2]float64{float64(k-4) * 0.5, float64(i%8) * 0.1}
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := SafeFactor(top, [2]float64{256, 256}, keys, 3, DefaultRepairFloor); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEditMesh(b *testing.B) {
	src := Rig{
		"parameters": []any{
			map[string]any{
				"id": "p0",
				"deformations": []any{
					map[string]any{
						"part_id":       "skirt",
						"offsets_xy_px": []any{[]any{[]any{0.0, 0.0}, []any{2.0, 1.0}, []any{0.0, 3.0}, []any{2.0, 4.0}}},
					},
				},
			},
		},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := EditMesh(src, "skirt", []int{0, 1}, true, []int{4, 5}, 5.0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkContourMesh(b *testing.B) {
	src := Rig{
		"parameters": []any{
			map[string]any{
				"id": "m",
				"deformations": []any{
					map[string]any{
						"part_id":       "a",
						"offsets_xy_px": []any{[]any{[]any{0.0, 0.0}, []any{2.0, 0.0}, []any{0.0, 4.0}, []any{2.0, 4.0}}},
					},
				},
			},
		},
	}
	outline := [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0.5, 0.5}, {0, 1}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ContourMesh(src, "a", outline); err != nil {
			b.Fatal(err)
		}
	}
}
