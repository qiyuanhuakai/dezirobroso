package pilotcheck

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// Supported ink stroke kinds.
const (
	InkShapeStroke    = "shape_stroke"
	InkPathStroke     = "path_stroke"
	InkPressureStroke = "pressure_stroke"
	InkHatch          = "hatch"
)

var allInkKinds = map[string]struct{}{
	InkShapeStroke:    {},
	InkPathStroke:     {},
	InkPressureStroke: {},
	InkHatch:          {},
}

// InkWeightRule describes a line weight and/or opacity edit targeting layers and stroke kinds.
type InkWeightRule struct {
	Layers       []string `json:"layers"`
	Kinds        []string `json:"kinds,omitempty"`
	WidthScale   *float64 `json:"width_scale,omitempty"`
	OpacityScale *float64 `json:"opacity_scale,omitempty"`
}

// InkKindOf classifies a mark as a lineart stroke kind, or returns "" if it is not one.
func InkKindOf(mark map[string]any) string {
	if stage, _ := asString(mark["stage"]); stage != "lineart" {
		return ""
	}
	if isTruthy(mark["pressure_stroke"]) {
		return InkPressureStroke
	}
	if isTruthy(mark["hatch"]) {
		return InkHatch
	}
	if isTruthy(mark["stroke"]) {
		if isTruthy(mark["source"]) {
			return InkShapeStroke
		}
		return InkPathStroke
	}
	return ""
}

// WidthEdit builds a width-scaling operation for a mark without mutating it.
func WidthEdit(mark map[string]any, kind string, factor float64) (map[string]any, error) {
	partID, _ := asString(mark["id"])
	if kind == InkShapeStroke || kind == InkPathStroke {
		stroke, ok := asFloat64(mark["stroke"])
		if !ok {
			return nil, fmt.Errorf("mark %s missing numeric stroke", partID)
		}
		return map[string]any{
			"op":              "set_stroke_width",
			"part_id":         partID,
			"stroke_width_px": stroke * factor,
		}, nil
	}
	field := "line_width_px"
	if kind == InkPressureStroke {
		field = "max_width_px"
	}
	rawRecipe, ok := asMap(mark[kind])
	if !ok {
		return nil, fmt.Errorf("mark %s missing recipe %s", partID, kind)
	}
	recipe := deepCloneMap(rawRecipe)
	val, ok := asFloat64(recipe[field])
	if !ok {
		return nil, fmt.Errorf("mark %s recipe %s missing numeric %s", partID, kind, field)
	}
	recipe[field] = val * factor
	return map[string]any{
		"op":      "set_" + kind,
		"part_id": partID,
		kind:      recipe,
	}, nil
}

// MakeInkWeightEdit builds a preview request for line weight changes in an existing drawing.
func MakeInkWeightEdit(plan, identity map[string]any, rules []InkWeightRule) (map[string]any, error) {
	rawLayers, ok := asSliceOfMaps(plan["layers"])
	if !ok {
		return nil, errors.New("plan missing layers array")
	}
	layers := make(map[string]map[string]any, len(rawLayers))
	for _, layer := range rawLayers {
		id, _ := asString(layer["id"])
		layers[id] = layer
	}

	selected := make(map[string]struct{})
	operations := make([]map[string]any, 0)
	for _, rule := range rules {
		widthScale := 1.0
		if rule.WidthScale != nil {
			widthScale = *rule.WidthScale
		}
		opacityScale := 1.0
		if rule.OpacityScale != nil {
			opacityScale = *rule.OpacityScale
		}
		if math.IsNaN(widthScale) || math.IsInf(widthScale, 0) || widthScale <= 0 ||
			math.IsNaN(opacityScale) || math.IsInf(opacityScale, 0) || opacityScale < 0 {
			return nil, errors.New("Width scale must be positive and opacity scale nonnegative, both finite")
		}
		allowed := make(map[string]struct{})
		if rule.Kinds == nil {
			for k := range allInkKinds {
				allowed[k] = struct{}{}
			}
		} else {
			for _, k := range rule.Kinds {
				if _, valid := allInkKinds[k]; !valid {
					return nil, errors.New("Choose existing drawing layers and supported stroke kinds")
				}
				allowed[k] = struct{}{}
			}
		}
		if len(allowed) == 0 || len(rule.Layers) == 0 {
			return nil, errors.New("Choose existing drawing layers and supported stroke kinds")
		}
		for _, layerID := range rule.Layers {
			layer, exists := layers[layerID]
			if !exists {
				return nil, fmt.Errorf("Unknown drawing layer: %s", layerID)
			}
			if locked, _ := asBool(layer["locked"]); locked {
				return nil, fmt.Errorf("Drawing layer cannot be edited: %s", layerID)
			}
			if refOnly, _ := asBool(layer["reference_only"]); refOnly {
				return nil, fmt.Errorf("Drawing layer cannot be edited: %s", layerID)
			}
			marks, ok := asSliceOfMaps(layer["marks"])
			if !ok {
				return nil, fmt.Errorf("No matching line strokes in layer: %s", layerID)
			}
			type match struct {
				mark map[string]any
				kind string
			}
			var matches []match
			for _, mark := range marks {
				k := InkKindOf(mark)
				if _, ok := allowed[k]; ok {
					matches = append(matches, match{mark: mark, kind: k})
				}
			}
			if len(matches) == 0 {
				return nil, fmt.Errorf("No matching line strokes in layer: %s", layerID)
			}
			for _, m := range matches {
				partID, _ := asString(m.mark["id"])
				if _, dup := selected[partID]; dup {
					return nil, fmt.Errorf("Line stroke selected by more than one rule: %s", partID)
				}
				selected[partID] = struct{}{}
				if widthScale != 1 {
					op, err := WidthEdit(m.mark, m.kind, widthScale)
					if err != nil {
						return nil, err
					}
					operations = append(operations, op)
				}
				prior := 65535.0
				if p, ok := asFloat64(m.mark["opacity_q16"]); ok {
					prior = p
				}
				opacity := int(math.RoundToEven(math.Min(65535, prior*opacityScale)))
				if opacity != int(prior) {
					operations = append(operations, map[string]any{
						"op":          "set_opacity",
						"part_id":     partID,
						"opacity_q16": opacity,
					})
				}
			}
		}
	}
	if len(operations) == 0 {
		return nil, errors.New("The rules leave all selected strokes unchanged")
	}
	if len(operations) > 256 {
		return nil, errors.New("This edit exceeds 256 operations. Preview fewer layers or stroke kinds at a time")
	}
	idSet := make(map[string]struct{}, len(operations))
	for _, op := range operations {
		if id, ok := asString(op["part_id"]); ok {
			idSet[id] = struct{}{}
		}
	}
	allowedIDs := make([]string, 0, len(idSet))
	for id := range idSet {
		allowedIDs = append(allowedIDs, id)
	}
	sort.Strings(allowedIDs)

	revMap, _ := asMap(identity["revision"])
	return map[string]any{
		"protocol_version":  "0.1",
		"request_id":        "ink-weight-" + uuid4Hex(),
		"project_id":        identity["project_id"],
		"base_revision":     revMap["number"],
		"allowed_write_ids": allowedIDs,
		"ops":               operations,
	}, nil
}
