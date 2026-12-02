package pilot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

// InochiRig describes one-dimensional controls and optional part pivots.
type InochiRig struct {
	Parameters []InochiParameter     `json:"parameters"`
	Pivots     map[string][]float32  `json:"pivots_xy_px,omitempty"`
	Groups     []InochiGroup         `json:"groups,omitempty"`
	Meshes     map[string]InochiGrid `json:"meshes,omitempty"`
}

type InochiGrid struct {
	Columns int `json:"columns"`
	Rows    int `json:"rows"`
}

type InochiParameter struct {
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
	NodeID       uint32            `json:"node"`
	Name         string            `json:"param_name"`
	Values       [][1]float32      `json:"values"`
	IsSet        [][1]bool         `json:"isSet"`
	DeformValues [][1][][2]float32 `json:"-"`
}

func (binding inochiBinding) MarshalJSON() ([]byte, error) {
	type wire inochiBinding
	if binding.DeformValues == nil {
		return json.Marshal(wire(binding))
	}
	return json.Marshal(struct {
		wire
		Offsets [][1][][2]float32 `json:"values"`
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
	for index, source := range rig.Parameters {
		name := strings.TrimSpace(source.Name)
		if name == "" || name != source.Name || strings.ContainsRune(name, 0) || names[name] {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: parameter %q needs a unique nonempty name", source.Name)
		}
		names[name] = true
		parameter, err := source.compile(1<<31+uint32(index), targets)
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
	for i, value := range keys {
		if !finiteInochi(value) || (i > 0 && keys[i-1] >= value) {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q keys must be finite and strictly increasing", source.Name)
		}
	}
	minimum, maximum := keys[0], keys[len(keys)-1]
	neutral := float32(0)
	if source.Default != nil {
		neutral = *source.Default
	}
	if !(neutral >= minimum && neutral <= maximum) || !finiteInochi(maximum-minimum) {
		return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q has invalid default or key range", source.Name)
	}
	if len(source.Translations) > 0 && (len(source.Keys) > 0 || neutral != 0) {
		return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q endpoint translations require the default keys and neutral value", source.Name)
	}
	axis := make([]float32, len(keys))
	for i, key := range keys {
		axis[i] = (key - minimum) / (maximum - minimum)
		if i > 0 && axis[i-1] >= axis[i] {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q keys lose precision when normalized", source.Name)
		}
	}
	parameter := inochiParameter{ID: id, Name: source.Name, Min: [2]float32{minimum, 0},
		Max: [2]float32{maximum, 1}, Defaults: [2]float32{neutral, 0}, Axes: [2][]float32{axis, {0}}}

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
		if target.ID == 0 || property == "" || (target.Group && property == "opacity") || seen[key] || len(channel.Values) != len(keys) {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q has an invalid or repeated %q channel for %q", source.Name, channel.Property, channel.PartID)
		}
		seen[key] = true
		binding := inochiBinding{NodeID: target.ID, Name: property}
		for _, value := range channel.Values {
			if !(value >= low && value <= high) {
				return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q channel %q value is outside [%g, %g]", source.Name, channel.Property, low, high)
			}
			binding.Values = append(binding.Values, [1]float32{value})
			binding.IsSet = append(binding.IsSet, [1]bool{true})
		}
		parameter.Bindings = append(parameter.Bindings, binding)
	}
	deformed := make(map[string]bool, len(source.Deformations))
	for _, deform := range source.Deformations {
		target := targets[deform.PartID]
		if target.MeshVertices == 0 || deformed[deform.PartID] || len(deform.Offsets) != len(keys) {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q needs one deformation per key for a unique gridded part %q", source.Name, deform.PartID)
		}
		deformed[deform.PartID] = true
		binding := inochiBinding{NodeID: target.ID, Name: "deform"}
		for _, frame := range deform.Offsets {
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
			binding.DeformValues = append(binding.DeformValues, [1][][2]float32{offsets})
			binding.IsSet = append(binding.IsSet, [1]bool{true})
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
