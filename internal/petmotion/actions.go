// Package petmotion evaluates author-defined action curves in parameter units.
// It has no window, wall clock, or file dependencies.
package petmotion

import (
	"fmt"
	"math"
	"slices"
	"sort"
)

type Action struct {
	HitParts []string `json:"hit_parts,omitempty"`
	ID       string   `json:"id"`
	Trigger  string   `json:"trigger"`
	Priority int      `json:"priority"`
	Duration float64  `json:"duration"`
	Fade     float64  `json:"fade,omitempty"`
	Tracks   []Track  `json:"tracks"`
}
type Track struct {
	Parameter string       `json:"parameter"`
	Axis      int          `json:"axis,omitempty"`
	Mode      string       `json:"mode"`
	Keys      [][2]float64 `json:"keys"`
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
			if a.Trigger != "tap" || id == "" || parts[id] {
				return nil, fmt.Errorf("action %s: invalid tap part %q", a.ID, id)
			}
			parts[id] = true
		}
		switch a.Trigger {
		case "idle", "tap", "rest":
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
			if a.Trigger != "tap" && t.Keys[0][1] != t.Keys[len(t.Keys)-1][1] {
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
	return a[1] + (b[1]-a[1])*ease((t-a[0])/(b[0]-a[0]))
}

// Apply writes only authored axes. Equal priorities use document order.
// A single key is a constant expression preset.
func Apply[V ~[2]float32](p *Player, pose map[string]V, clock, tap, rest float64) {
	ApplyHit(p, pose, clock, tap, rest, "")
}

// ApplyHit selects a part-specific response in place of the general tap.
func ApplyHit[V ~[2]float32](p *Player, pose map[string]V, clock, tap, rest float64, hit string) {
	if p == nil {
		return
	}
	for _, a := range p.program {
		t, w := math.Mod(clock, a.Duration), 1-rest
		switch a.Trigger {
		case "rest":
			w = rest
		case "tap":
			if tap < 0 || tap >= a.Duration || (len(a.HitParts) == 0 && hit != "") || (len(a.HitParts) > 0 && !slices.Contains(a.HitParts, hit)) {
				continue
			}
			t = tap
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
