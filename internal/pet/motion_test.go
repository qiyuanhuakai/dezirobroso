package pet

import (
	"math"
	"testing"

	"dezirobroso/internal/inochi"
)

func TestMotion(t *testing.T) {
	m := &inochi.Model{Parameters: []inochi.Parameter{
		{Name: "HeadYaw", Min: inochi.Pair{-30, 0}, Max: inochi.Pair{20, 1}, Defaults: inochi.Pair{2, .5}},
		{Name: "ParamEyeLOpen", Max: inochi.Pair{1, 0}, Defaults: inochi.Pair{1, 0}},
		{Name: "休息", Max: inochi.Pair{1, 0}},
		{Name: "Wave", Max: inochi.Pair{1, 0}},
		{Name: "custom"},
	}}
	for i := -100; i < 1500; i++ {
		s := float64(i) / 60
		v := sample(s, s, 3, -4, false)
		p := v.pose(m)
		if len(p) != 4 || p["HeadYaw"][1] != .5 || math.Abs(float64(p["HeadYaw"][0])-13.52) > .001 {
			t.Fatal(p)
		}
		for _, a := range m.Parameters {
			if val, ok := p[a.Name]; ok && (val[0] < a.Min[0] || val[0] > a.Max[0] || math.IsNaN(float64(val[0]))) {
				t.Fatal(a.Name, val)
			}
		}
		if (s < 0 || s >= 1.2) && v.wave != 0 {
			t.Fatal("wave outside greeting")
		}
	}
	rest := sample(1, .5, 1, -1, true).pose(m)
	if rest["ParamEyeLOpen"][0] != 0 || rest["Wave"][0] != 0 || rest["休息"][0] != 1 || rest["HeadYaw"][0] != 2 {
		t.Fatal(rest)
	}
	if sample(1, .5, -1, 0, false).pose(m)["HeadYaw"][0] >= 0 {
		t.Fatal("look left")
	}
	if sample(2.695, 5, 0, 0, false).blink < .99 {
		t.Fatal("blink missed")
	}
}
