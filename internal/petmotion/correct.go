package petmotion

import "fmt"

// Each destination is a two-dimensional key grid. The source axes are in
// parameter units, preserving nonuniform keys and asymmetric neutral points.
type Corrective struct {
	Target string `json:"target"`
	X      string `json:"x"`
	Y      string `json:"y"`
}

func (p *Player) Bind(rules []Corrective) error {
	targets := map[string]bool{}
	for _, rule := range rules {
		target, ok := p.params[rule.Target]
		if !ok || !target.Dual || targets[rule.Target] || rule.X == rule.Y {
			return fmt.Errorf("invalid corrective %q", rule.Target)
		}
		targets[rule.Target] = true
		for k, id := range []string{rule.X, rule.Y} {
			src, ok := p.params[id]
			if !ok || src.Dual || src.Min[0] != target.Min[k] || src.Max[0] != target.Max[k] || src.Default[0] != target.Default[k] {
				return fmt.Errorf("corrective %q axis %d does not match %q", rule.Target, k, id)
			}
		}
	}
	for _, action := range p.program {
		for _, tr := range action.Tracks {
			if targets[tr.Parameter] {
				return fmt.Errorf("action %q writes corrective %q", action.ID, tr.Parameter)
			}
		}
	}
	p.rules = append([]Corrective(nil), rules...)
	return nil
}

func Correct[V ~[2]float32](p *Player, pose map[string]V) {
	if p == nil {
		return
	}
	for _, rule := range p.rules {
		var v V
		for k, id := range []string{rule.X, rule.Y} {
			src := p.params[id]
			v[k] = float32(src.Default[0])
			if value, ok := pose[src.Name]; ok {
				v[k] = value[0]
			}
		}
		pose[p.params[rule.Target].Name] = v
	}
}
func (p *Player) HasCorrections() bool { return p != nil && len(p.rules) > 0 }
