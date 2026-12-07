package petmotion

import "testing"

func TestCurves(t *testing.T) {
	params := map[string]Range{"stable": {Name: "renamed", Dual: true, Min: [2]float64{-1, -1}, Max: [2]float64{1, 1}}}
	idle := Action{ID: "idle", Trigger: "idle", Duration: 2, Tracks: []Track{{Parameter: "stable", Axis: 1, Mode: "replace", Keys: [][2]float64{{0, 0}, {1, 1}, {2, 0}}}}}
	tap := Action{ID: "tap", Trigger: "tap", Priority: 2, Duration: 1, Fade: .2, Tracks: []Track{{Parameter: "stable", Axis: 1, Mode: "add", Keys: [][2]float64{{0, .6}}}}}
	p, err := New(Program{tap, idle}, params)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ clock, tap, rest, want float64 }{{.5, -1, 0, .5}, {2.5, .1, 0, .8}, {1, .5, 0, 1}, {1, .5, 1, 0}, {1.5, 1, 0, .5}} {
		pose := map[string][2]float32{"renamed": {.25, 0}}
		Apply(p, pose, tt.clock, tt.tap, tt.rest)
		if pose["renamed"] != [2]float32{.25, float32(tt.want)} {
			t.Fatal(tt, pose)
		}
	}
	for _, bad := range []Track{{Parameter: "missing", Mode: "add", Keys: [][2]float64{{0, 0}}}, {Parameter: "stable", Mode: "max", Keys: [][2]float64{{0, 0}, {0, 1}}}, {Parameter: "stable", Mode: "replace", Keys: [][2]float64{{0, 2}}}} {
		tap.Tracks = []Track{bad}
		if _, err := New(Program{tap}, params); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestCoupledCorrective(t *testing.T) {
	p, err := New(nil, map[string]Range{
		"yaw": {Name: "turn", Min: [2]float64{-1}, Max: [2]float64{1}},
		"eye": {Name: "close", Max: [2]float64{1}},
		"fix": {Name: "correction", Dual: true, Min: [2]float64{-1, 0}, Max: [2]float64{1, 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Bind([]Corrective{{"fix", "yaw", "eye"}}); err != nil {
		t.Fatal(err)
	}
	pose := map[string][2]float32{"turn": {-.5, 0}, "close": {.8, 0}}
	Correct(p, pose)
	if pose["correction"] != [2]float32{-.5, .8} {
		t.Fatal(pose)
	}
	for _, bad := range []Corrective{{"fix", "eye", "yaw"}, {"missing", "yaw", "eye"}, {"fix", "fix", "eye"}} {
		if p.Bind([]Corrective{bad}) == nil {
			t.Fatal(bad)
		}
	}
}
