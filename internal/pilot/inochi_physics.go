package pilot

import (
	"fmt"
	"strings"
)

// Pendulum anchors, like group pivots, are absolute source canvas positions.
type InochiPendulum struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Parent    string    `json:"parent_id"`
	Parameter string    `json:"parameter_id"`
	Anchor    []float32 `json:"anchor_xy_px"`
	Length    float32   `json:"length_px"`
	Damping   float32   `json:"damping"`
	Gain      float32   `json:"gain"`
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
		target := s.targets[p.Parent]
		parent := target.node
		param := params[p.Parameter]
		if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Name) == "" || used[id] != "" || parent == nil || param == 0 ||
			!inochiPivotInCanvas(p.Anchor, [2]float64{s.center[0] / scale, s.center[1] / scale}) ||
			!(p.Length > 0 && p.Length <= MaxCanvasDimension && p.Damping >= 0 && p.Damping <= 1 && finiteInochi(p.Gain)) {
			return fmt.Errorf("E_INOCHI_RIG: invalid pendulum %q, expected unique ID, group/root, unused parameter, anchor, length and damping", p.ID)
		}
		used[id] = p.ID
		delete(params, p.Parameter)
		offset := [2]float64{}
		for i := range offset {
			offset[i] = float64(p.Anchor[i])*scale - target.pivot[i]
		}
		node := newInochiNode(id, p.Name, "SimplePhysics", offset)
		node.inochiPhysics = &inochiPhysics{Param: param, Model: "Pendulum", Mode: "AngleLength", Gravity: 1, Length: float64(p.Length) * scale, Frequency: 1, Damping: p.Damping, LengthDamping: .7, Output: [2]float32{p.Gain, 0}}
		parent.Children = append(parent.Children, node)
	}
	return nil
}
