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

func TestCarriedTriggers(t *testing.T) {
	params := map[string]Range{"lift": {Name: "lift", Max: [2]float64{1}}, "arm": {Name: "arm", Min: [2]float64{-1}, Max: [2]float64{1}}}
	program := Program{
		{ID: "held", Trigger: Hold, Priority: 5, Duration: 2, Tracks: []Track{{Parameter: "lift", Mode: "replace", Keys: [][2]float64{{0, .2}, {1, .8}, {2, .2}}}}},
		{ID: "landing", Trigger: Drop, Priority: 6, Duration: 1, Fade: .1, Tracks: []Track{{Parameter: "arm", Mode: "replace", Keys: [][2]float64{{0, 0}, {.2, -.5}, {1, 0}}}}},
		{ID: "rub", Trigger: Stroke, Priority: 7, Duration: 1, HitParts: []string{"hat"}, Tracks: []Track{{Parameter: "arm", Mode: "max", Keys: [][2]float64{{0, .9}}}}},
		{ID: "stretch", Trigger: Wake, Priority: 8, Duration: 1, Tracks: []Track{{Parameter: "arm", Mode: "add", Keys: [][2]float64{{0, .4}}}}},
	}
	p, err := New(program, params)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Strokes("hat") || p.Strokes("shoe") || p.Strokes("") {
		t.Fatal("stroke part selection")
	}
	idle := State{Clock: 9, Tap: -1, Drop: -1, Stroke: -1, Wake: -1}
	pose := map[string][2]float32{"lift": {0}, "arm": {0}}
	ApplyState(p, pose, idle)
	if pose["lift"] != [2]float32{0} || pose["arm"] != [2]float32{0} {
		t.Fatal("nothing should play", pose)
	}
	ApplyState(p, pose, State{Clock: 9, Hold: 1, Held: 1, Tap: -1, Drop: -1, Stroke: -1, Wake: -1})
	if pose["lift"] != [2]float32{.8} {
		t.Fatal("carried pose", pose)
	}
	pose["lift"] = [2]float32{0}
	ApplyState(p, pose, State{Clock: 9, Hold: .5, Held: 1, Tap: -1, Drop: -1, Stroke: -1, Wake: -1})
	if pose["lift"] != [2]float32{.4} {
		t.Fatal("carried blend", pose)
	}
	pose["lift"] = [2]float32{0}
	ApplyState(p, pose, State{Clock: 9, Tap: -1, Drop: .2, Stroke: -1, Wake: -1})
	if pose["arm"] != [2]float32{-.5} {
		t.Fatal("landing", pose)
	}
	pose["arm"] = [2]float32{0}
	ApplyState(p, pose, State{Clock: 9, Tap: -1, Drop: -1, Stroke: .3, StrokeHit: "shoe", Wake: -1})
	if pose["arm"] != [2]float32{0} {
		t.Fatal("stroke on an unbound part", pose)
	}
	ApplyState(p, pose, State{Clock: 9, Tap: -1, Drop: -1, Stroke: .3, StrokeHit: "hat", Wake: -1})
	if pose["arm"] != [2]float32{.9} {
		t.Fatal("stroke", pose)
	}
	pose["arm"] = [2]float32{.2}
	ApplyState(p, pose, State{Clock: 9, Tap: -1, Drop: -1, Stroke: -1, Wake: .5})
	if pose["arm"] != [2]float32{.6} {
		t.Fatal("wake", pose)
	}
	for _, bad := range []Action{
		{ID: "x", Trigger: "shake", Duration: 1, Tracks: program[0].Tracks},
		{ID: "x", Trigger: Hold, Duration: 1, Tracks: []Track{{Parameter: "lift", Mode: "replace", Keys: [][2]float64{{0, .2}, {1, .8}}}}},
		{ID: "x", Trigger: Drop, Duration: 1, HitParts: []string{"hat"}, Tracks: program[0].Tracks},
		{ID: "x", Trigger: Wake, Duration: 1, Tracks: []Track{{Parameter: "missing", Mode: "replace", Keys: [][2]float64{{0, 0}}}}},
	} {
		if _, err := New(Program{bad}, params); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestWalkMotion(t *testing.T) {
	params := map[string]Range{"sway": {Name: "sway", Min: [2]float64{-1}, Max: [2]float64{1}}}
	program := Program{
		{ID: "stroll", Trigger: Walk, Duration: .6, Stride: .08, Travel: [][2]float64{{0, 0}, {.5, .3}, {1, 1}}, Tracks: []Track{
			{Parameter: "sway", Mode: "replace", Keys: [][2]float64{{0, 0}, {.3, 1}, {.6, 0}}},
		}},
		{ID: "float-along", Trigger: Walk, Float: true, Duration: 1.6, Tracks: []Track{
			{Parameter: "sway", Mode: "replace", Keys: [][2]float64{{0, 0}, {.8, 1}, {1.6, 0}}},
		}},
		{ID: "blink-in", Trigger: Blink, Duration: .7, Fade: .1, Tracks: []Track{
			{Parameter: "sway", Mode: "max", Keys: [][2]float64{{0, .9}}},
		}},
	}
	p, err := New(program, params)
	if err != nil {
		t.Fatal(err)
	}
	if stride, travel := p.WalkMotion(1, false); stride != .08 || len(travel) != 3 {
		t.Fatal("declared motion", stride, travel)
	}
	if stride, travel := p.WalkMotion(1, true); stride != 0 || travel != nil {
		t.Fatal("a loop without a curve moves at a constant speed", stride, travel)
	}
	pose := map[string][2]float32{"sway": {0}}
	ApplyState(p, pose, State{Clock: 9, Tap: -1, Drop: -1, Stroke: -1, Wake: -1, Blink: -1})
	if pose["sway"] != [2]float32{0} {
		t.Fatal("nothing should play", pose)
	}
	ApplyState(p, pose, State{Clock: 9, Tap: -1, Drop: -1, Stroke: -1, Wake: -1, Blink: .35})
	if pose["sway"] != [2]float32{.9} {
		t.Fatal("blink", pose)
	}
	for _, bad := range []Action{
		{ID: "x", Trigger: Walk, Duration: 1, Stride: 9, Tracks: program[0].Tracks},
		{ID: "x", Trigger: Walk, Duration: 1, Travel: [][2]float64{{0, .5}, {1, 1}}, Tracks: program[0].Tracks},
		{ID: "x", Trigger: Walk, Duration: 1, Travel: [][2]float64{{0, 0}, {.5, .3}}, Tracks: program[0].Tracks},
		{ID: "x", Trigger: Tap, Duration: 1, Stride: .1, Tracks: program[0].Tracks},
	} {
		if _, err := New(Program{bad}, params); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestClimbLoop(t *testing.T) {
	params := map[string]Range{"reach": {Name: "reach", Min: [2]float64{-1}, Max: [2]float64{1}}}
	program := Program{
		{ID: "climb-right", Trigger: Climb, Direction: 1, Duration: 2, Tracks: []Track{{Parameter: "reach", Mode: "replace", Keys: [][2]float64{{0, 1}, {1, -1}, {2, 1}}}}},
		{ID: "climb-left", Trigger: Climb, Direction: -1, Duration: 2, Tracks: []Track{{Parameter: "reach", Mode: "replace", Keys: [][2]float64{{0, -1}, {1, 1}, {2, -1}}}}},
	}
	p, err := New(program, params)
	if err != nil {
		t.Fatal(err)
	}
	if !p.HasClimb() || p.ClimbDuration(1) != 2 {
		t.Fatal("climb loop not reported")
	}
	for _, tt := range []struct {
		side int
		want float32
	}{{1, -1}, {-1, 1}} {
		pose := map[string][2]float32{}
		ApplyState(p, pose, State{Climb: 1, Climbing: 1, ClimbDirection: tt.side, Tap: -1, Drop: -1, Stroke: -1, Wake: -1, Blink: -1})
		if pose["reach"][0] != tt.want {
			t.Fatal("climb", tt.side, pose)
		}
	}
	open := Action{ID: "open", Trigger: Climb, Duration: 1, Tracks: []Track{{Parameter: "reach", Mode: "replace", Keys: [][2]float64{{0, 0}, {1, 1}}}}}
	if _, err := New(Program{open}, params); err == nil {
		t.Fatal("accepted a climb loop that does not close")
	}
	if _, err := New(Program{{ID: "x", Trigger: Climb, Direction: 2, Duration: 1, Tracks: program[0].Tracks}}, params); err == nil {
		t.Fatal("accepted a climb direction other than 1 or -1")
	}
}
