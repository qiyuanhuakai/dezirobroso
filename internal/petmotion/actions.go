// Package petmotion evaluates author-defined action curves in parameter units.
// It has no window, wall clock, or file dependencies.
package petmotion

import (
	"fmt"
	"math"
	"slices"
	"sort"
)

// Looping triggers run for as long as their weight is positive and need
// matching endpoints. One-shot triggers run from their own clock and fade at
// both ends. Tap and Stroke select a part-specific response.
const (
	Idle   = "idle"
	Rest   = "rest"
	Hold   = "hold"
	Walk   = "walk"
	Climb  = "climb"
	Tap    = "tap"
	Drop   = "drop"
	Stroke = "stroke"
	Wake   = "wake"
	Blink  = "blink"
)

type Action struct {
	HitParts []string `json:"hit_parts,omitempty"`
	ID       string   `json:"id"`
	Trigger  string   `json:"trigger"`
	Priority int      `json:"priority"`
	Duration float64  `json:"duration"`
	Fade     float64  `json:"fade,omitempty"`
	// Direction limits a walk or climb action to one way of travel: 1 for the
	// right of the screen, -1 for the left, 0 for both.
	Direction int `json:"direction,omitempty"`
	// Float marks a walk action for a pet that hovers instead of standing
	// on the floor.
	Float bool `json:"float,omitempty"`
	// Stride is the distance a walk covers per cycle, as a fraction of the
	// pet's height, and Travel the share of it covered by each phase, from
	// [0,0] to [1,1]. Without Travel the pet moves at a constant speed.
	Stride float64      `json:"stride,omitempty"`
	Travel [][2]float64 `json:"travel,omitempty"`
	Tracks []Track      `json:"tracks"`
}
type Track struct {
	Parameter string `json:"parameter"`
	Axis      int    `json:"axis,omitempty"`
	Mode      string `json:"mode"`
	// Linear interpolates between keys without easing, for a planted foot
	// that has to move at the same rate as the body carrying it.
	Linear bool         `json:"linear,omitempty"`
	Keys   [][2]float64 `json:"keys"`
}
type Program []Action
type Range struct {
	Name              string
	Min, Max, Default [2]float64
	Dual              bool
}
type Player struct {
	rules   []Corrective
	program Program
	params  map[string]Range
}

func New(actions Program, params map[string]Range) (*Player, error) {
	p := &Player{program: append(Program(nil), actions...), params: params}
	ids := map[string]bool{}
	for _, a := range actions {
		if a.ID == "" || ids[a.ID] || !(a.Duration > 0 && a.Duration <= 3600) || !(a.Fade >= 0 && 2*a.Fade <= a.Duration) || len(a.Tracks) == 0 {
			return nil, fmt.Errorf("invalid or duplicate action %q", a.ID)
		}
		ids[a.ID] = true
		parts := map[string]bool{}
		for _, id := range a.HitParts {
			if a.Trigger != Tap && a.Trigger != Stroke || id == "" || parts[id] {
				return nil, fmt.Errorf("action %s: invalid hit part %q", a.ID, id)
			}
			parts[id] = true
		}
		if a.Direction != 0 && (a.Trigger != Walk && a.Trigger != Climb || a.Direction != 1 && a.Direction != -1) {
			return nil, fmt.Errorf("action %s: direction %d only applies to walk and climb as 1 or -1", a.ID, a.Direction)
		}
		if a.Float && a.Trigger != Walk {
			return nil, fmt.Errorf("action %s: float only applies to walk", a.ID)
		}
		if (len(a.Travel) > 0 || a.Stride != 0) && a.Trigger != Walk {
			return nil, fmt.Errorf("action %s: stride and travel only apply to walk", a.ID)
		}
		if !(a.Stride >= 0 && a.Stride <= 4) {
			return nil, fmt.Errorf("action %s: stride %g is outside 0..4", a.ID, a.Stride)
		}
		if len(a.Travel) > 0 {
			if a.Travel[0] != [2]float64{0, 0} || a.Travel[len(a.Travel)-1] != [2]float64{1, 1} {
				return nil, fmt.Errorf("action %s: travel must run from [0,0] to [1,1]", a.ID)
			}
			prev := -1.
			for _, k := range a.Travel {
				if !(k[0] > prev && k[0] <= 1 && k[1] >= 0 && k[1] <= 1) {
					return nil, fmt.Errorf("action %s: travel key %v is out of order", a.ID, k)
				}
				prev = k[0]
			}
		}
		loop := false
		switch a.Trigger {
		case Idle, Rest, Hold, Walk, Climb:
			loop = true
		case Tap, Drop, Stroke, Wake, Blink:
		default:
			return nil, fmt.Errorf("action %s: unknown trigger %q", a.ID, a.Trigger)
		}
		seen := map[string]bool{}
		for _, t := range a.Tracks {
			r, ok := params[t.Parameter]
			key := fmt.Sprintf("%s/%d", t.Parameter, t.Axis)
			if !ok || seen[key] || t.Axis < 0 || t.Axis > 1 || t.Axis == 1 && !r.Dual || len(t.Keys) == 0 {
				return nil, fmt.Errorf("action %s: invalid or duplicate target %s", a.ID, key)
			}
			seen[key] = true
			if t.Mode != "replace" && t.Mode != "add" && t.Mode != "max" {
				return nil, fmt.Errorf("action %s: unknown mode %q", a.ID, t.Mode)
			}
			prev := -1.
			for _, k := range t.Keys {
				lo, hi := r.Min[t.Axis], r.Max[t.Axis]
				if t.Mode == "add" {
					lo, hi = lo-hi, hi-lo
				}
				if !(k[0] >= 0 && k[0] <= a.Duration && k[0] > prev && k[1] >= lo && k[1] <= hi) {
					return nil, fmt.Errorf("action %s: invalid key %v for %s", a.ID, k, key)
				}
				prev = k[0]
			}
			if loop && t.Keys[0][1] != t.Keys[len(t.Keys)-1][1] {
				return nil, fmt.Errorf("action %s: loop endpoints differ for %s", a.ID, key)
			}
		}
	}
	sort.SliceStable(p.program, func(i, j int) bool { return p.program[i].Priority < p.program[j].Priority })
	return p, nil
}
func ease(x float64) float64 { x = max(0, min(1, x)); return x * x * (3 - 2*x) }
func (tr Track) at(t float64) float64 {
	i := sort.Search(len(tr.Keys), func(i int) bool { return tr.Keys[i][0] >= t })
	if i == 0 {
		return tr.Keys[0][1]
	}
	a := tr.Keys[i-1]
	if i == len(tr.Keys) {
		return a[1]
	}
	b := tr.Keys[i]
	span := (t - a[0]) / (b[0] - a[0])
	if tr.Linear {
		return a[1] + (b[1]-a[1])*span
	}
	return a[1] + (b[1]-a[1])*ease(span)
}

// State carries every clock the player reads. One-shot clocks are seconds
// since their trigger and stay negative while inactive. Hold is the weight
// of the carried pose and Held the loop clock since the pointer took the pet.
type State struct {
	Clock, Rest, Hold, Held        float64
	Walk, Walking                  float64
	WalkDirection                  int
	WalkFloat                      bool
	Climb, Climbing                float64
	ClimbDirection                 int
	Tap, Drop, Stroke, Wake, Blink float64
	Hit, StrokeHit                 string
}

// Apply writes only authored axes. Equal priorities use document order.
// A single key is a constant expression preset.
func Apply[V ~[2]float32](p *Player, pose map[string]V, clock, tap, rest float64) {
	ApplyState(p, pose, State{Clock: clock, Tap: tap, Rest: rest, Drop: -1, Stroke: -1, Wake: -1, Blink: -1})
}

// WalkDuration returns the length of the walking loop for one direction in
// seconds, so hosts can lock the steps to the distance they cover.
func (p *Player) WalkDuration(direction int, floating bool) float64 {
	longest := 0.
	if p != nil {
		for _, a := range p.program {
			if a.Trigger == Walk && a.Float == floating && (a.Direction == 0 || a.Direction == direction) && a.Duration > longest {
				longest = a.Duration
			}
		}
	}
	return longest
}

// WalkMotion returns how far a walk travels per cycle, as a fraction of the
// pet's height, and the share of that distance covered by each phase. A walk
// without a travel curve moves at a constant speed.
func (p *Player) WalkMotion(direction int, floating bool) (float64, [][2]float64) {
	if p == nil {
		return 0, nil
	}
	for _, a := range p.program {
		if a.Trigger == Walk && a.Float == floating && (a.Direction == 0 || a.Direction == direction) {
			return a.Stride, a.Travel
		}
	}
	return 0, nil
}

// HasWalk reports whether the model authors a walking loop.
func (p *Player) HasWalk() bool {
	if p == nil {
		return false
	}
	for _, a := range p.program {
		if a.Trigger == Walk {
			return true
		}
	}
	return false
}

// HasClimb reports whether the model authors a climbing loop.
func (p *Player) HasClimb() bool {
	if p == nil {
		return false
	}
	for _, a := range p.program {
		if a.Trigger == Climb {
			return true
		}
	}
	return false
}

// ClimbDuration returns the length of the climbing loop for one direction in
// seconds, so hosts can lock the reaches to the distance they cover.
func (p *Player) ClimbDuration(direction int) float64 {
	longest := 0.
	if p != nil {
		for _, a := range p.program {
			if a.Trigger == Climb && (a.Direction == 0 || a.Direction == direction) && a.Duration > longest {
				longest = a.Duration
			}
		}
	}
	return longest
}

// ApplyHit selects a part-specific response in place of the general tap.
func ApplyHit[V ~[2]float32](p *Player, pose map[string]V, clock, tap, rest float64, hit string) {
	ApplyState(p, pose, State{Clock: clock, Tap: tap, Rest: rest, Hit: hit, Drop: -1, Stroke: -1, Wake: -1, Blink: -1})
}

// Strokes reports whether a part answers to being rubbed without a button.
func (p *Player) Strokes(part string) bool {
	if p == nil || part == "" {
		return false
	}
	for _, a := range p.program {
		if a.Trigger == Stroke && slices.Contains(a.HitParts, part) {
			return true
		}
	}
	return false
}

// StrokeActive reports whether the stroke response of a part is still
// playing at the given clock, so hosts do not restart a running reaction.
func (p *Player) StrokeActive(part string, clock float64) bool {
	if p == nil || clock < 0 {
		return false
	}
	for _, a := range p.program {
		if a.Trigger == Stroke && clock < a.Duration && (len(a.HitParts) == 0 || slices.Contains(a.HitParts, part)) {
			return true
		}
	}
	return false
}

func ApplyState[V ~[2]float32](p *Player, pose map[string]V, s State) {
	if p == nil {
		return
	}
	for _, a := range p.program {
		t, w := math.Mod(s.Clock, a.Duration), 1-s.Rest
		switch a.Trigger {
		case Rest:
			w = s.Rest
		case Hold:
			t, w = math.Mod(s.Held, a.Duration), s.Hold
		case Walk:
			if a.Direction != 0 && a.Direction != s.WalkDirection || a.Float != s.WalkFloat {
				continue
			}
			t, w = math.Mod(s.Walking, a.Duration), s.Walk
		case Climb:
			if a.Direction != 0 && a.Direction != s.ClimbDirection {
				continue
			}
			t, w = math.Mod(s.Climbing, a.Duration), s.Climb
		case Tap, Drop, Stroke, Wake, Blink:
			clock, hit := s.Tap, s.Hit
			switch a.Trigger {
			case Drop:
				clock = s.Drop
			case Stroke:
				clock, hit = s.Stroke, s.StrokeHit
			case Wake:
				clock = s.Wake
			case Blink:
				clock = s.Blink
			}
			if clock < 0 || clock >= a.Duration || (len(a.HitParts) == 0 && hit != "") || (len(a.HitParts) > 0 && !slices.Contains(a.HitParts, hit)) {
				continue
			}
			t = clock
			if a.Fade > 0 {
				w *= ease(min(t, a.Duration-t) / a.Fade)
			}
		}
		if w <= 0 {
			continue
		}
		for _, tr := range a.Tracks {
			r := p.params[tr.Parameter]
			k := tr.Axis
			v, ok := pose[r.Name]
			if !ok {
				v = V{float32(r.Default[0]), float32(r.Default[1])}
			}
			prev := float64(v[k])
			next := tr.at(t)
			switch tr.Mode {
			case "add":
				next += prev
			case "max":
				next = max(prev, next)
			}
			v[k] = float32(max(r.Min[k], min(r.Max[k], prev+w*(next-prev))))
			pose[r.Name] = v
		}
	}
}
