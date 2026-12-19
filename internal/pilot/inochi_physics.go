package pilot

import (
	"fmt"
	"strings"
)

// Pendulum anchors, like group pivots, are absolute source canvas positions.
type InochiPendulum struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Parent        string      `json:"parent_id"`
	Parameter     string      `json:"parameter_id"`
	Anchor        []float32   `json:"anchor_xy_px"`
	Length        float32     `json:"length_px"`
	Damping       float32     `json:"damping"`
	Gain          float32     `json:"gain"`
	Model         string      `json:"model_type,omitempty"`
	MapMode       string      `json:"map_mode,omitempty"`
	Gravity       float64     `json:"gravity,omitempty"`
	Frequency     float64     `json:"frequency,omitempty"`
	LengthDamping float64     `json:"length_damping,omitempty"`
	OutputScale   *[2]float64 `json:"output_scale,omitempty"`
	LocalOnly     bool        `json:"local_only,omitempty"`
}

type inochiPhysics struct {
	Param         uint32     `json:"param"`
	Model         string     `json:"model_type"`
	Mode          string     `json:"map_mode"`
	Gravity       float64    `json:"gravity"`
	Length        float64    `json:"length"`
	Frequency     float64    `json:"frequency"`
	Damping       float32    `json:"angle_damping"`
	LengthDamping float32    `json:"length_damping"`
	Output        [2]float32 `json:"output_scale"`
	LocalOnly     bool       `json:"local_only"`
}

func (s *inochiScene) addPendulums(rig InochiRig, used map[uint32]string, scale float64) error {
	if len(rig.Pendulums) == 0 {
		return nil
	}
	params := map[string]uint32{}
	for i, p := range rig.Parameters {
		key := p.ID
		if key == "" {
			key = p.Name
		}
		params[key] = s.parameters[i].ID
	}

	for _, p := range rig.Pendulums {
		id := psdFileID("inochi-physics", p.ID)
		target := s.resolveTarget(p.Parent)
		parent := target.node
		param := params[p.Parameter]
		if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Name) == "" || used[id] != "" || parent == nil || param == 0 ||
			!inochiPivotInCanvas(p.Anchor, [2]float64{s.center[0] / scale, s.center[1] / scale}) ||
			!(p.Length > 0 && p.Length <= MaxCanvasDimension && p.Damping >= 0 && p.Damping <= 1 && finiteInochi(p.Gain)) {
			return fmt.Errorf("E_INOCHI_RIG: invalid pendulum %q, expected unique ID, group/root, unused parameter, anchor, length and damping", p.ID)
		}
		model := p.Model
		if model == "" {
			model = "Pendulum"
		}
		switch model {
		case "Pendulum", "SpringPendulum":
		default:
			return fmt.Errorf("E_INOCHI_RIG: pendulum %q has unknown model_type %q", p.ID, p.Model)
		}
		mapMode := p.MapMode
		if mapMode == "" {
			mapMode = "AngleLength"
		}
		switch mapMode {
		case "AngleLength", "LengthAngle", "XY", "YX":
		default:
			return fmt.Errorf("E_INOCHI_RIG: pendulum %q has unknown map_mode %q", p.ID, p.MapMode)
		}
		gravity := p.Gravity
		if gravity == 0 {
			gravity = 1
		}
		if !finiteInochi64(gravity) || gravity < -100 || gravity > 100 {
			return fmt.Errorf("E_INOCHI_RIG: pendulum %q invalid gravity %g", p.ID, p.Gravity)
		}
		frequency := p.Frequency
		if frequency == 0 {
			frequency = 1
		}
		if !finiteInochi64(frequency) || frequency <= 0 || frequency > 100 {
			return fmt.Errorf("E_INOCHI_RIG: pendulum %q invalid frequency %g", p.ID, p.Frequency)
		}
		lengthDamping := p.LengthDamping
		if lengthDamping == 0 {
			lengthDamping = 0.7
		}
		if !finiteInochi64(lengthDamping) || lengthDamping < 0 || lengthDamping > 1 {
			return fmt.Errorf("E_INOCHI_RIG: pendulum %q invalid length_damping %g", p.ID, p.LengthDamping)
		}
		output := [2]float32{p.Gain, 0}
		if p.OutputScale != nil {
			if !finiteInochi64(p.OutputScale[0]) || !finiteInochi64(p.OutputScale[1]) {
				return fmt.Errorf("E_INOCHI_RIG: pendulum %q invalid output_scale", p.ID)
			}
			output = [2]float32{float32(p.OutputScale[0]), float32(p.OutputScale[1])}
		}

		used[id] = p.ID
		delete(params, p.Parameter)
		offset := [2]float64{}
		for i := range offset {
			offset[i] = float64(p.Anchor[i])*scale - target.pivot[i]
		}
		node := newInochiNode(id, p.Name, "SimplePhysics", offset)
		node.inochiPhysics = &inochiPhysics{
			Param:         param,
			Model:         model,
			Mode:          mapMode,
			Gravity:       gravity,
			Length:        float64(p.Length) * scale,
			Frequency:     frequency,
			Damping:       p.Damping,
			LengthDamping: float32(lengthDamping),
			Output:        output,
			LocalOnly:     p.LocalOnly,
		}
		parent.Children = append(parent.Children, node)
	}
	return nil
}
