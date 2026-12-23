package rigreview

import (
	"encoding/json"
	"testing"
)

func mustRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fptr(v float64) *float64 { return &v }

func hasRule(issues []StructuralIssue, rule string) bool {
	for _, it := range issues {
		if it.Rule == rule {
			return true
		}
	}
	return false
}

func TestInspectStructuralRules(t *testing.T) {
	// Build a synthetic puppet triggering all defect classes at once.
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "lip_upper_line", Type: "Part", Opacity: fptr(1.0)},
				{ID: 11, Name: "lip_upper_color", Type: "Part", Opacity: fptr(1.0)},
				{ID: 12, Name: "spring-right-forearm-default", Type: "Part", Opacity: fptr(1.0)},
				{ID: 13, Name: "common_R_hand_palm_back", Type: "Part", Opacity: fptr(1.0)},
				{ID: 14, Name: "Elbow_R", Type: "Node"},
				{
					ID: 20, Name: "Hip_L", Type: "Node",
					Children: []*Part{
						{
							ID: 21, Name: "Knee_L", Type: "Node",
							Children: []*Part{
								{ID: 22, Name: "Ankle_L", Type: "Node"},
							},
						},
					},
				},
				{ID: 30, Name: "summer_thigh_L", Type: "Part", Mesh: struct {
					Verts   []float64
					UVs     []float64 `json:"uvs"`
					Indices []int
				}{Verts: []float64{-120, 200, -40, 200, -80, 600}, Indices: []int{0, 1, 2}}},
				{ID: 31, Name: "summer-skirt-undershadow", Type: "Part", Mesh: struct {
					Verts   []float64
					UVs     []float64 `json:"uvs"`
					Indices []int
				}{Verts: []float64{-200, 200, 100, 200, 0, 350}, Indices: []int{0, 1, 2}}},
				{ID: 32, Name: "summer_skirt_pleat_CL", Type: "Part", Mesh: struct {
					Verts   []float64
					UVs     []float64 `json:"uvs"`
					Indices []int
				}{Verts: []float64{-100, 0, 0, 0, -50, 280}, Indices: []int{0, 1, 2}}},
				{ID: 33, Name: "summer-shoulder-frill-left", Type: "Part", Mesh: struct {
					Verts   []float64
					UVs     []float64 `json:"uvs"`
					Indices []int
				}{Verts: []float64{-200, -800, -100, -800, -150, -500}, Indices: []int{0, 1, 2}}},
				{ID: 34, Name: "hair_sidelock_left_1", Type: "Part", Mesh: struct {
					Verts   []float64
					UVs     []float64 `json:"uvs"`
					Indices []int
				}{Verts: []float64{-200, -1100, -120, -1100, -160, -900}, Indices: []int{0, 1, 2}}},
				{ID: 35, Name: "zero_op_part", Type: "Part", Opacity: fptr(0.0)},
			},
		},
		Param: []parameter{
			{
				Name: "张口", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0.2}})},
					{Node: 11, Kind: "opacity", Values: mustRaw(t, [][]float64{{0}, {0.9}})},
				},
			},
			{
				Name: "Prop::Sword", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 13, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
					{Node: 14, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {-0.8}})},
				},
			},
			{
				Name: "身体起伏与屈膝", Axis: [][]float64{{0, 0.5, 1}, {0}},
				Bindings: []binding{
					{Node: 20, Kind: "transform.t.y", Values: mustRaw(t, [][]float64{{48}, {0}, {-28}})},
					{Node: 20, Kind: "transform.s.y", Values: mustRaw(t, [][]float64{{0.85}, {1}, {1}})},
					{Node: 22, Kind: "transform.s.y", Values: mustRaw(t, [][]float64{{1.0}, {1}, {1}})},
				},
			},
			{
				Name: "左膝弯曲", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 21, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {-0.20}})},
				},
			},
			{
				Name: "ClothWindY", Axis: [][]float64{{-1, 0, 1}, {0}},
				Bindings: []binding{
					{Node: 32, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{0, 0}, {0, 0}, {0, -90}}},
					})},
					{Node: 33, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{0, 0}, {0, 0}, {0, -50}}},
					})},
				},
			},
			{
				Name: "HairWindX", Axis: [][]float64{{-1, 0, 1}, {0}},
				Bindings: []binding{
					{Node: 34, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{12, 0}, {12, 0}, {20, 0}}},
					})},
				},
			},
			{
				Name: "CompatTest", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 35, Kind: "opacity", Interpolate: "Stepped", Values: mustRaw(t, [][]float64{{0}, {1}})},
					{Node: 14, Kind: "transform.rot.z", Values: mustRaw(t, [][]float64{{0}, {0.1}})},
				},
			},
		},
	}
	m.Nodes.Children[5].Children[0].Transform.Trans = []float64{0, 200, 0}
	m.Nodes.Children[5].Children[0].Children[0].Transform.Trans = []float64{0, 200, 0}

	got := inspectStructural(m)
	for _, rule := range []string{
		"mouth_double_layer",
		"prop_swap_incomplete",
		"crouch_foot_lift",
		"crouch_shoe_squash",
		"leg_bow_rotation",
		"skirt_updraft_thigh_exposure",
		"unmasked_undershadow",
		"sleeve_wind_clip",
		"hair_root_detachment",
		"runtime_compat_stepped",
		"runtime_compat_transform_name",
		"runtime_compat_zero_opacity",
	} {
		if !hasRule(got, rule) {
			t.Errorf("expected rule %q to trigger, got %+v", rule, got)
		}
	}
}

func TestInspectStructuralClean(t *testing.T) {
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "lip_upper_line", Type: "Part", Opacity: fptr(1.0)},
				{ID: 11, Name: "lip_upper_color", Type: "Part", Opacity: fptr(1.0)},
				{ID: 12, Name: "spring-right-forearm-default", Type: "Part", Opacity: fptr(1.0)},
				{ID: 13, Name: "common_R_hand_palm_back", Type: "Part", Opacity: fptr(1.0)},
				{ID: 14, Name: "Elbow_R", Type: "Node"},
				{
					ID: 20, Name: "Hip_L", Type: "Node",
					Children: []*Part{
						{
							ID: 21, Name: "Knee_L", Type: "Node",
							Transform: struct {
								Trans []float64 `json:"trans"`
								Rot   []float64 `json:"rot"`
								Scale []float64 `json:"scale"`
							}{Trans: []float64{0, 300, 0}},
							Children: []*Part{
								{
									ID: 22, Name: "Ankle_L", Type: "Node",
									Transform: struct {
										Trans []float64 `json:"trans"`
										Rot   []float64 `json:"rot"`
										Scale []float64 `json:"scale"`
									}{Trans: []float64{0, 300, 0}},
								},
							},
						},
					},
				},
			},
		},
		Param: []parameter{
			{
				Name: "张口", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
					{Node: 11, Kind: "opacity", Values: mustRaw(t, [][]float64{{0}, {0.88}})},
				},
			},
			{
				Name: "Prop::Sword", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 12, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
					{Node: 13, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
					{Node: 14, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {-0.55}})},
				},
			},
			{
				Name: "身体起伏与屈膝", Axis: [][]float64{{0, 0.5, 1}, {0}},
				Bindings: []binding{
					{Node: 20, Kind: "transform.t.y", Values: mustRaw(t, [][]float64{{68}, {0}, {-28}})},
					{Node: 20, Kind: "transform.s.y", Values: mustRaw(t, [][]float64{{0.92}, {1}, {1}})},
					{Node: 21, Kind: "transform.s.y", Values: mustRaw(t, [][]float64{{0.92}, {1}, {1}})},
					{Node: 22, Kind: "transform.s.y", Values: mustRaw(t, [][]float64{{1.1815}, {1}, {1}})},
				},
			},
			{
				Name: "左膝弯曲", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 21, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {-0.055}})},
				},
			},
		},
	}
	if got := inspectStructural(m); len(got) != 0 {
		t.Fatalf("expected 0 issues for clean rig, got %+v", got)
	}
}

func TestInspectEyeFXAndBraceletRules(t *testing.T) {
	bad := &model{
		Nodes: &Part{
			ID: 1, Name: "Elbow_R", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "eye_fx_heart_L", Type: "Part", Opacity: fptr(1.0)},
				{ID: 11, Name: "summer-right-bracelet", Type: "Part", ZSort: -18.75},
				{ID: 12, Name: "spring-right-forearm-default", Type: "Part", ZSort: -18.70},
				{ID: 13, Name: "common_R_hand_palm_back", Type: "Part", ZSort: -71.00},
			},
		},
		Param: []parameter{
			{Name: "画面左眼眨眼", Axis: [][]float64{{0, 1}, {0}}},
			{Name: "笑眼", Axis: [][]float64{{0, 1}, {0}}, Bindings: []binding{
				{Node: 10, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0.5}})},
			}},
		},
	}
	issues := inspectStructural(bad)
	if !hasRule(issues, "eyefx_visible_when_closed") {
		t.Errorf("expected eyefx_visible_when_closed, got %+v", issues)
	}
	if !hasRule(issues, "accessory_behind_limb") {
		t.Errorf("expected accessory_behind_limb, got %+v", issues)
	}

	good := &model{
		Nodes: &Part{
			ID: 1, Name: "Elbow_R", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "eye_fx_heart_L", Type: "Part", Opacity: fptr(1.0)},
				{ID: 11, Name: "summer-right-bracelet", Type: "Part", ZSort: -71.25},
				{ID: 12, Name: "spring-right-forearm-default", Type: "Part", ZSort: -18.70},
				{ID: 13, Name: "common_R_hand_palm_back", Type: "Part", ZSort: -71.00},
			},
		},
		Param: []parameter{
			{Name: "画面左眼眨眼", Axis: [][]float64{{0, 1}, {0}}, Bindings: []binding{
				{Node: 10, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
			}},
			{Name: "笑眼", Axis: [][]float64{{0, 1}, {0}}, Bindings: []binding{
				{Node: 10, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
			}},
		},
	}
	if got := inspectStructural(good); len(got) != 0 {
		t.Fatalf("expected 0 issues for clean eye_fx + bracelet rig, got %+v", got)
	}
}

func TestInspectStructuralEnglishAliasesAndHairBand(t *testing.T) {
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "lip_upper_line", Type: "Part", Opacity: fptr(1.0)},
				{ID: 11, Name: "lip_upper_color", Type: "Part", Opacity: fptr(1.0)},
				{
					ID: 20, Name: "Hip_L", Type: "Node",
					Children: []*Part{
						{
							ID: 21, Name: "Knee_L", Type: "Node",
							Transform: struct {
								Trans []float64 `json:"trans"`
								Rot   []float64 `json:"rot"`
								Scale []float64 `json:"scale"`
							}{Trans: []float64{0, 200, 0}},
							Children: []*Part{
								{
									ID: 22, Name: "Ankle_L", Type: "Node",
									Transform: struct {
										Trans []float64 `json:"trans"`
										Rot   []float64 `json:"rot"`
										Scale []float64 `json:"scale"`
									}{Trans: []float64{0, 200, 0}},
								},
							},
						},
					},
				},
				// Hair mesh centered near y=0..200 (not below -1020) tests dynamic top 25% root band.
				{ID: 34, Name: "hair_bang_center", Type: "Part", Mesh: struct {
					Verts   []float64
					UVs     []float64 `json:"uvs"`
					Indices []int
				}{Verts: []float64{0, 0, 50, 0, 25, 200}, Indices: []int{0, 1, 2}}},
			},
		},
		Param: []parameter{
			{
				Name: "MouthOpen", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0.3}})},
					{Node: 11, Kind: "opacity", Values: mustRaw(t, [][]float64{{0}, {0.8}})},
				},
			},
			{
				Name: "BodySquat", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 20, Kind: "transform.t.y", Values: mustRaw(t, [][]float64{{40}, {0}})},
				},
			},
			{
				Name: "KneeBend_L", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 21, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {0.25}})},
				},
			},
			{
				Name: "HairWindX", Axis: [][]float64{{-1, 1}, {0}},
				Bindings: []binding{
					{Node: 34, Kind: "deform", Values: mustRaw(t, [][][][]float64{
						{{{0, 0}, {0, 0}, {0, 0}}},
						{{{12, 0}, {12, 0}, {20, 0}}},
					})},
				},
			},
		},
	}

	got := inspectStructural(m)
	for _, rule := range []string{
		"mouth_double_layer",
		"crouch_foot_lift",
		"leg_bow_rotation",
		"hair_root_detachment",
	} {
		if !hasRule(got, rule) {
			t.Errorf("expected rule %q via EN alias / dynamic band, got %+v", rule, got)
		}
	}
}

func TestInspectShoesAndBaseHandSwapRules(t *testing.T) {
	bad := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "spring-shoe-left", Type: "Part", Opacity: fptr(1.0)},
				{ID: 11, Name: "spring-shoe-right", Type: "Part", Opacity: fptr(1.0)},
				{ID: 20, Name: "common_R_hand_palm_back", Type: "Part", Opacity: fptr(1.0)},
				{ID: 21, Name: "petal_common_R_hand_palm_back", Type: "Part", Opacity: fptr(1.0)},
			},
		},
		Param: []parameter{
			{
				Name: "衣装切换", Axis: [][]float64{{0, 0.5, 1.0}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}, {0}})},
					{Node: 11, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}, {0}})},
				},
			},
			{
				Name: "右手持麦演唱", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 20, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
				},
			},
		},
	}
	gotBad := inspectStructural(bad)
	if !hasRule(gotBad, "outfit_missing_shoes") {
		t.Errorf("expected outfit_missing_shoes, got %+v", gotBad)
	}
	if !hasRule(gotBad, "prop_swap_base_hand_visible") {
		t.Errorf("expected prop_swap_base_hand_visible, got %+v", gotBad)
	}

	good := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{
				{ID: 10, Name: "spring-shoe-left", Type: "Part", Opacity: fptr(1.0)},
				{ID: 11, Name: "spring-shoe-right", Type: "Part", Opacity: fptr(1.0)},
				{ID: 12, Name: "petal-shoe-left", Type: "Part", Opacity: fptr(1.0)},
				{ID: 13, Name: "petal-shoe-right", Type: "Part", Opacity: fptr(1.0)},
				{ID: 14, Name: "summer-shoe-left", Type: "Part", Opacity: fptr(1.0)},
				{ID: 15, Name: "summer-shoe-right", Type: "Part", Opacity: fptr(1.0)},
				{ID: 20, Name: "common_R_hand_palm_back", Type: "Part", Opacity: fptr(1.0)},
				{ID: 21, Name: "petal_common_R_hand_palm_back", Type: "Part", Opacity: fptr(1.0)},
			},
		},
		Param: []parameter{
			{
				Name: "衣装切换", Axis: [][]float64{{0, 0.5, 1.0}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}, {0}})},
					{Node: 11, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}, {0}})},
					{Node: 12, Kind: "opacity", Values: mustRaw(t, [][]float64{{0}, {1}, {0}})},
					{Node: 13, Kind: "opacity", Values: mustRaw(t, [][]float64{{0}, {1}, {0}})},
					{Node: 14, Kind: "opacity", Values: mustRaw(t, [][]float64{{0}, {0}, {1}})},
					{Node: 15, Kind: "opacity", Values: mustRaw(t, [][]float64{{0}, {0}, {1}})},
				},
			},
			{
				Name: "右手持麦演唱", Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 20, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
					{Node: 21, Kind: "opacity", Values: mustRaw(t, [][]float64{{1}, {0}})},
				},
			},
		},
	}
	gotGood := inspectStructural(good)
	if hasRule(gotGood, "outfit_missing_shoes") || hasRule(gotGood, "prop_swap_base_hand_visible") {
		t.Errorf("expected clean shoe & base hand checks, got %+v", gotGood)
	}
}
