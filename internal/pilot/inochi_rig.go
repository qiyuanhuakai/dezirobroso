package pilot

import (
	"bytes"
	"dezirobroso/internal/petmotion"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

// InochiRig describes one- and two-dimensional controls and optional part pivots.
type InochiRig struct {
	Masks       map[string][]InochiMaskSource `json:"masks,omitempty"`
	Attachments []Attachment                  `json:"attachments,omitempty"`
	Correctives []petmotion.Corrective        `json:"correctives,omitempty"`
	Actions     petmotion.Program             `json:"actions,omitempty"`
	Rest        map[string]InochiRest         `json:"rest_v1,omitempty"`
	Pendulums   []InochiPendulum              `json:"pendulums,omitempty"`
	Parameters  []InochiParameter             `json:"parameters"`
	Pivots      map[string][]float32          `json:"pivots_xy_px,omitempty"`
	Groups      []InochiGroup                 `json:"groups,omitempty"`
	Meshes      map[string]InochiGrid         `json:"meshes,omitempty"`
}

// InochiMaskSource addresses the independent alpha of another part.
// Mask entries add coverage, subsequent DodgeMask entries remove coverage.
type InochiMaskSource struct {
	Part string `json:"part_id"`
	Mode string `json:"mode"`
}

func (rig InochiRig) checkMasks(layout motionLayout) error {
	parts := map[string]MotionPart{}
	for _, d := range layout.drawings {
		parts[d.part.ID] = d.part
	}
	for id, part := range parts {
		if part.Clip != nil && len(rig.Masks[part.Clip.TargetPartID]) != 0 {
			return fmt.Errorf("E_INOCHI_RIG: mask source for %s must be independent", id)
		}
	}
	for id, list := range rig.Masks {
		dst, ok := parts[id]
		if !ok || len(list) == 0 || len(list) > 32 {
			return fmt.Errorf("E_INOCHI_RIG: expected enabled mask destination %q and 1-32 sources", id)
		}
		seen := map[string]bool{id: true}
		if dst.Clip != nil {
			seen[dst.Clip.TargetPartID] = true
		}
		dodge := false
		for _, src := range list {
			p, ok := parts[src.Part]
			if !ok || seen[src.Part] || p.Clip != nil || len(rig.Masks[src.Part]) > 0 {
				return fmt.Errorf("E_INOCHI_RIG: mask %s requires unique independent part %q", id, src.Part)
			}
			seen[src.Part] = true
			switch src.Mode {
			case "Mask":
				if dodge {
					return fmt.Errorf("E_INOCHI_RIG: %s Mask must precede DodgeMask", id)
				}
			case "DodgeMask":
				dodge = true
			default:
				return fmt.Errorf("E_INOCHI_RIG: %s unknown mask mode %q", id, src.Mode)
			}
		}
	}
	return nil
}

type InochiGrid struct {
	Topology *InochiTopology `json:"topology,omitempty"`
	Columns  int             `json:"columns"`
	Rows     int             `json:"rows"`
}

type InochiParameter struct {
	// Values and offsets are flattened in X-major order (Y varies fastest).
	KeysY        []float32           `json:"keys_y,omitempty"`
	DefaultY     *float32            `json:"default_y,omitempty"`
	PetRole      string              `json:"pet_role,omitempty"`
	ID           string              `json:"id,omitempty"`
	Name         string              `json:"name"`
	Translations []InochiTranslation `json:"translations,omitempty"`
	Keys         []float32           `json:"keys,omitempty"`
	Default      *float32            `json:"default,omitempty"`
	Channels     []InochiChannel     `json:"channels,omitempty"`
	Deformations []InochiDeformation `json:"deformations,omitempty"`
	Tracking     *InochiTracking     `json:"tracking,omitempty"`
}

// InochiDeformation stores one xy offset per grid vertex, for every parameter key.
type InochiDeformation struct {
	PartID  string        `json:"part_id"`
	Offsets [][][]float32 `json:"offsets_xy_px"`
}

type InochiChannel struct {
	PartID   string    `json:"part_id"`
	Property string    `json:"property"`
	Values   []float32 `json:"values"`
}

type InochiTracking struct {
	Source     string    `json:"source"`
	Kind       string    `json:"kind,omitempty"`
	InputRange []float32 `json:"input_range"`
	Inverse    bool      `json:"inverse,omitempty"`
}

type InochiTranslation struct {
	PartID   string    `json:"part_id"`
	Negative []float32 `json:"at_negative_xy_px"`
	Positive []float32 `json:"at_positive_xy_px"`
}

const MaxInochiRigBytes = 1 << 20

func ReadInochiRig(r io.Reader) (InochiRig, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxInochiRigBytes+1))
	if err != nil {
		return InochiRig{}, err
	}
	if len(data) > MaxInochiRigBytes {
		return InochiRig{}, errors.New("E_RESOURCE_LIMIT: Inochi rig exceeds 1 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var rig InochiRig
	if err := decoder.Decode(&rig); err != nil {
		return InochiRig{}, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return InochiRig{}, errors.New("E_INOCHI_RIG: expected one JSON object")
	}
	if len(rig.Parameters) == 0 {
		return InochiRig{}, errors.New("E_INOCHI_RIG: expected at least one parameter")
	}
	return rig, nil
}

type inochiParameter struct {
	ID       uint32          `json:"uuid"`
	Name     string          `json:"name"`
	Vector   bool            `json:"is_vec2"`
	Min      [2]float32      `json:"min"`
	Max      [2]float32      `json:"max"`
	Defaults [2]float32      `json:"defaults"`
	Axes     [2][]float32    `json:"axis_points"`
	Bindings []inochiBinding `json:"bindings"`
}

type inochiBinding struct {
	NodeID       uint32           `json:"node"`
	Name         string           `json:"param_name"`
	Values       [][]float32      `json:"values"`
	IsSet        [][]bool         `json:"isSet"`
	DeformValues [][][][2]float32 `json:"-"`
}

func (binding inochiBinding) MarshalJSON() ([]byte, error) {
	type wire inochiBinding
	if binding.DeformValues == nil {
		return json.Marshal(wire(binding))
	}
	return json.Marshal(struct {
		wire
		Offsets [][][][2]float32 `json:"values"`
	}{wire(binding), binding.DeformValues})
}

type inochiSessionBinding struct {
	Name        string     `json:"name"`
	Source      string     `json:"sourceName"`
	SourceType  string     `json:"sourceType"`
	Type        string     `json:"bindingType"`
	ParameterID uint32     `json:"param"`
	InputRange  []float32  `json:"inRange"`
	OutputRange [2]float32 `json:"outRange"`
	Inverse     bool       `json:"inverse"`
}

func (rig InochiRig) compile(targets map[string]inochiTarget) ([]inochiParameter, []inochiSessionBinding, error) {
	result := make([]inochiParameter, 0, len(rig.Parameters))
	var tracking []inochiSessionBinding
	names := make(map[string]bool, len(rig.Parameters))
	ids := map[uint32]bool{}
	for index, source := range rig.Parameters {
		name := strings.TrimSpace(source.Name)
		if name == "" || name != source.Name || strings.ContainsRune(name, 0) || names[name] {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: parameter %q needs a unique nonempty name", source.Name)
		}
		names[name] = true
		id := 1<<31 + uint32(index)
		if source.ID != "" {
			if strings.TrimSpace(source.ID) != source.ID || strings.ContainsRune(source.ID, 0) {
				return nil, nil, fmt.Errorf("E_INOCHI_RIG: invalid parameter id %q", source.ID)
			}
			id = 1<<31 | psdFileID("inochi-parameter", source.ID)
		}
		if ids[id] || id >= inochiUnsetID-2 {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: duplicate or reserved parameter ID for %q", name)
		}
		ids[id] = true
		parameter, err := source.compile(id, targets)
		if err != nil {
			return nil, nil, err
		}
		result = append(result, parameter)
		if input := source.Tracking; input != nil {
			kind := inochiSessionSource(input.Kind)
			if strings.TrimSpace(input.Source) != input.Source || input.Source == "" || strings.ContainsRune(input.Source, 0) ||
				len(input.InputRange) != 2 || !finiteInochi(input.InputRange[0]) || !finiteInochi(input.InputRange[1]) ||
				input.InputRange[0] >= input.InputRange[1] || !finiteInochi(input.InputRange[1]-input.InputRange[0]) {
				return nil, nil, fmt.Errorf("E_INOCHI_RIG: %q needs a tracker source and an increasing input range", name)
			}
			if kind == "" {
				return nil, nil, fmt.Errorf("E_INOCHI_RIG: %q has an unknown tracker kind %q", name, input.Kind)
			}
			tracking = append(tracking, inochiSessionBinding{
				Name: name, Source: input.Source, SourceType: kind, Type: "RatioBinding",
				ParameterID: parameter.ID, InputRange: input.InputRange,
				OutputRange: [2]float32{parameter.Min[0], parameter.Max[0]}, Inverse: input.Inverse,
			})
		}
	}
	params := map[string]petmotion.Range{}
	for i, source := range rig.Parameters {
		if source.PetRole == "ClothVertex" || source.ID == "" {
			continue
		}
		p := result[i]
		r := petmotion.Range{Name: source.Name, Dual: len(source.KeysY) > 0}
		for k := range 2 {
			r.Min[k] = float64(p.Min[k])
			r.Max[k] = float64(p.Max[k])
			r.Default[k] = float64(p.Defaults[k])
		}
		params[source.ID] = r
	}
	for _, a := range rig.Actions {
		for _, id := range a.HitParts {
			if t, ok := targets[id]; !ok || t.Group {
				return nil, nil, fmt.Errorf("E_INOCHI_RIG: action %q needs an enabled hit part %q", a.ID, id)
			}
		}
	}
	player, err := petmotion.New(rig.Actions, params)
	if err == nil {
		err = player.Bind(rig.Correctives)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}
	if err := rig.checkAttachments(targets); err != nil {
		return nil, nil, err
	}
	return result, tracking, nil
}

func (source InochiParameter) compile(id uint32, targets map[string]inochiTarget) (inochiParameter, error) {
	keys := source.Keys
	if len(keys) == 0 {
		keys = []float32{-1, 0, 1}
	}
	if len(keys) < 2 {
		return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q needs at least two keys", source.Name)
	}
	parameter := inochiParameter{ID: id, Name: source.Name, Max: [2]float32{1, 1}, Axes: [2][]float32{nil, {0}}}
	if len(source.KeysY) == 0 && source.DefaultY != nil {
		return parameter, fmt.Errorf("E_INOCHI_RIG: %q default_y requires keys_y", source.Name)
	}
	parameter.Vector = len(source.KeysY) > 0
	if parameter.Vector && (len(source.KeysY) < 2 || source.Tracking != nil || len(source.Translations) > 0) {
		return parameter, fmt.Errorf("E_INOCHI_RIG: %q needs at least two Y keys and explicit channels without scalar tracking", source.Name)
	}
	if len(source.Translations) > 0 && (len(source.Keys) > 0 || source.Default != nil && *source.Default != 0) {
		return parameter, fmt.Errorf("E_INOCHI_RIG: %q endpoint translations require default keys and neutral value", source.Name)
	}
	for k, points := range [][]float32{keys, source.KeysY} {
		if len(points) == 0 {
			continue
		}
		lo, hi := points[0], points[len(points)-1]
		neutral := float32(0)
		if value := []*float32{source.Default, source.DefaultY}[k]; value != nil {
			neutral = *value
		}
		if !(lo < hi && neutral >= lo && neutral <= hi && finiteInochi(hi-lo)) {
			return parameter, fmt.Errorf("E_INOCHI_RIG: %q invalid axis %d range/default", source.Name, k)
		}
		axis := make([]float32, len(points))
		for i, key := range points {
			axis[i] = (key - lo) / (hi - lo)
			if !finiteInochi(axis[i]) || i > 0 && axis[i] <= axis[i-1] {
				return parameter, fmt.Errorf("E_INOCHI_RIG: %q axis %d keys must increase after normalization", source.Name, k)
			}
		}
		parameter.Min[k], parameter.Max[k], parameter.Defaults[k], parameter.Axes[k] = lo, hi, neutral, axis
	}
	ny := len(parameter.Axes[1])
	count := len(keys) * ny
	if count > 65536 {
		return parameter, fmt.Errorf("E_RESOURCE_LIMIT: too many keys for %q", source.Name)
	}
	channels := append([]InochiChannel(nil), source.Channels...)
	translations := make(map[string]bool)
	for _, translation := range source.Translations {
		if targets[translation.PartID].ID == 0 || translations[translation.PartID] ||
			len(translation.Negative) != 2 || len(translation.Positive) != 2 {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q needs two endpoint offsets for unique enabled part %q", source.Name, translation.PartID)
		}
		translations[translation.PartID] = true
		for index, property := range []string{"translate_x", "translate_y"} {
			n, p := translation.Negative[index], translation.Positive[index]
			if n != 0 || p != 0 {
				channels = append(channels, InochiChannel{translation.PartID, property, []float32{n, 0, p}})
			}
		}
	}
	seen := make(map[[2]string]bool, len(channels))
	for _, channel := range channels {
		target := targets[channel.PartID]
		key := [2]string{channel.PartID, channel.Property}
		property, low, high := inochiChannelProperty(channel.Property)
		if target.ID == 0 || property == "" || (target.Group && property == "opacity") || seen[key] || len(channel.Values) != count {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q has an invalid or repeated %q channel for %q", source.Name, channel.Property, channel.PartID)
		}
		seen[key] = true
		binding := inochiBinding{NodeID: target.ID, Name: property}
		for i, value := range channel.Values {
			if !(value >= low && value <= high) {
				return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q channel %q value is outside [%g, %g]", source.Name, channel.Property, low, high)
			}
			if i%ny == 0 {
				binding.Values = append(binding.Values, append([]float32(nil), channel.Values[i:i+ny]...))
			}
			if i%ny == 0 {
				binding.IsSet = append(binding.IsSet, make([]bool, ny))
			}
			binding.IsSet[i/ny][i%ny] = true
		}
		parameter.Bindings = append(parameter.Bindings, binding)
	}
	deformed := make(map[string]bool, len(source.Deformations))
	for _, deform := range source.Deformations {
		target := targets[deform.PartID]
		if target.MeshVertices == 0 || deformed[deform.PartID] || len(deform.Offsets) != count {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q needs one deformation per key for a unique gridded part %q", source.Name, deform.PartID)
		}
		deformed[deform.PartID] = true
		binding := inochiBinding{NodeID: target.ID, Name: "deform"}
		for i, frame := range deform.Offsets {
			if len(frame) != target.MeshVertices {
				return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: deformation for %q needs %d vertex offsets per key", deform.PartID, target.MeshVertices)
			}
			offsets := make([][2]float32, 0, len(frame))
			for _, offset := range frame {
				if len(offset) != 2 || !(offset[0] >= -MaxCanvasDimension && offset[0] <= MaxCanvasDimension) ||
					!(offset[1] >= -MaxCanvasDimension && offset[1] <= MaxCanvasDimension) {
					return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: deformation for %q has an invalid vertex offset", deform.PartID)
				}
				offsets = append(offsets, [2]float32{offset[0], offset[1]})
			}
			if i%ny == 0 {
				binding.DeformValues = append(binding.DeformValues, make([][][2]float32, ny))
			}
			binding.DeformValues[i/ny][i%ny] = offsets
			if i%ny == 0 {
				binding.IsSet = append(binding.IsSet, make([]bool, ny))
			}
			binding.IsSet[i/ny][i%ny] = true
		}
		parameter.Bindings = append(parameter.Bindings, binding)
	}
	if len(parameter.Bindings) == 0 {
		return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q has no active channels", source.Name)
	}
	return parameter, nil
}

func inochiSessionSource(kind string) string {
	switch kind {
	case "", "blendshape":
		return "Blendshape"
	case "bone_roll":
		return "BoneRotRoll"
	case "bone_pitch":
		return "BoneRotPitch"
	case "bone_yaw":
		return "BoneRotYaw"
	}
	return ""
}

func inochiChannelProperty(name string) (property string, min, max float32) {
	switch name {
	case "translate_x":
		return "transform.t.x", -MaxCanvasDimension, MaxCanvasDimension
	case "translate_y":
		return "transform.t.y", -MaxCanvasDimension, MaxCanvasDimension
	case "scale_x":
		return "transform.s.x", 0.001, 8
	case "scale_y":
		return "transform.s.y", 0.001, 8
	case "rotate_z":
		return "transform.r.z", -math.Pi, math.Pi
	case "opacity":
		return "opacity", 0, 1
	}
	return "", 0, 0
}

func finiteInochi(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}
