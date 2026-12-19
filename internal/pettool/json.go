// Package pettool ports the editable desktop-pet rig operations from
// pilot/pet_rig.py and pilot/pet_authoring.py.
//
// Rigs are free-form JSON documents (the "inochi_rig" object of a plan).
// Every operation works on a deep copy and preserves fields it does not
// understand, exactly like the Python implementation built on dict/deepcopy.
package pettool

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
)

// Rig is a decoded rig JSON object. Numbers are float64 as produced by
// encoding/json; nested objects are map[string]any and arrays are []any.
type Rig = map[string]any

// ParseRig decodes a rig JSON object.
func ParseRig(data []byte) (Rig, error) {
	var rig Rig
	if err := json.Unmarshal(data, &rig); err != nil {
		return nil, err
	}
	if rig == nil {
		return nil, fmt.Errorf("pettool: expected a rig object")
	}
	return rig, nil
}

// Clone deep-copies a JSON value. Values that are not plain decoded JSON
// (typed slices, structs) are normalized through a JSON round trip.
func Clone(v any) any {
	switch t := v.(type) {
	case nil, bool, string, float64, json.Number:
		return t
	case int:
		return float64(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = Clone(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = Clone(x)
		}
		return out
	default:
		data, err := json.Marshal(t)
		if err != nil {
			return t
		}
		var out any
		if json.Unmarshal(data, &out) != nil {
			return t
		}
		return out
	}
}

func cloneRig(r Rig) Rig {
	if r == nil {
		return Rig{}
	}
	return Clone(r).(map[string]any)
}

// uuid5 mirrors Python's uuid.uuid5(uuid.NAMESPACE_URL, name).
func uuid5(name string) string {
	ns := [16]byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	h := sha1.New()
	h.Write(ns[:])
	h.Write([]byte(name))
	sum := h.Sum(nil)[:16]
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	s := hex.EncodeToString(sum)
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

func asObj(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func asList(v any) ([]any, bool) {
	l, ok := v.([]any)
	return l, ok
}

func asNum(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	}
	return 0, false
}

func asInt(v any) (int, bool) {
	f, ok := asNum(v)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int(f), true
}

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// parameters returns rig["parameters"] as objects. Python raises KeyError
// when it is missing, so this does as well.
func parameters(rig Rig) ([]map[string]any, error) {
	raw, ok := asList(rig["parameters"])
	if !ok {
		return nil, fmt.Errorf("pettool: rig has no parameters list")
	}
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		p, ok := asObj(v)
		if !ok {
			return nil, fmt.Errorf("pettool: parameter is not an object")
		}
		out = append(out, p)
	}
	return out, nil
}

func deformations(p map[string]any) []map[string]any {
	raw, _ := asList(p["deformations"])
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		if d, ok := asObj(v); ok {
			out = append(out, d)
		}
	}
	return out
}

func objects(v any) []map[string]any {
	raw, _ := asList(v)
	out := make([]map[string]any, 0, len(raw))
	for _, x := range raw {
		if d, ok := asObj(x); ok {
			out = append(out, d)
		}
	}
	return out
}

// setDefault mirrors dict.setdefault(key, {}) / ([]).
func setDefaultObj(m map[string]any, key string) map[string]any {
	if v, ok := asObj(m[key]); ok {
		return v
	}
	v := map[string]any{}
	m[key] = v
	return v
}

// Keys is one deformation field: per key, per vertex, an XY offset in px.
type Keys [][][2]float64

func decodeKeys(v any) (Keys, error) {
	raw, ok := asList(v)
	if !ok {
		return nil, fmt.Errorf("pettool: offsets_xy_px must be a list")
	}
	out := make(Keys, len(raw))
	for i, kv := range raw {
		key, ok := asList(kv)
		if !ok {
			return nil, fmt.Errorf("pettool: offsets key must be a list")
		}
		out[i] = make([][2]float64, len(key))
		for j, dv := range key {
			d, ok := asList(dv)
			if !ok || len(d) != 2 {
				return nil, fmt.Errorf("pettool: offset must be an XY pair")
			}
			x, okx := asNum(d[0])
			y, oky := asNum(d[1])
			if !okx || !oky {
				return nil, fmt.Errorf("pettool: offset must be numeric")
			}
			out[i][j] = [2]float64{x, y}
		}
	}
	return out, nil
}

func (k Keys) generic() []any {
	out := make([]any, len(k))
	for i, key := range k {
		row := make([]any, len(key))
		for j, d := range key {
			row[j] = []any{d[0], d[1]}
		}
		out[i] = row
	}
	return out
}

func (k Keys) clone() Keys {
	out := make(Keys, len(k))
	for i, key := range k {
		out[i] = append([][2]float64(nil), key...)
	}
	return out
}

func floats(v []float64) []any {
	out := make([]any, len(v))
	for i, x := range v {
		out[i] = x
	}
	return out
}

func ints(v []int) []any {
	out := make([]any, len(v))
	for i, x := range v {
		out[i] = float64(x)
	}
	return out
}
