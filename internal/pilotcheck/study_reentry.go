package pilotcheck

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// PaintShapeInputs returns the sorted distinct shape IDs referenced by a mark.
func PaintShapeInputs(mark map[string]any) []string {
	set := make(map[string]struct{})
	for _, field := range []string{"source", "clip"} {
		if v, ok := asString(mark[field]); ok && v != "" {
			set[v] = struct{}{}
		}
	}
	if occ, ok := asStringSlice(mark["occluded_by"]); ok {
		for _, s := range occ {
			if s != "" {
				set[s] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// ShapeFingerprint computes the SHA-256 hex digest of compact sorted-key UTF-8 JSON for shape.
func ShapeFingerprint(shape any) (string, error) {
	encoded, err := pyJSONDumps(shape, true)
	if err != nil {
		return "", err
	}
	return sha256Hex(encoded), nil
}

// SplitStudyPlan separates a staged painting study into its lineart plan, saved base/shade passes,
// and any deferred motion_parts mapping referencing postponed paint marks.
func SplitStudyPlan(plan map[string]any) (map[string]any, map[string]map[string]map[string]any, []map[string]any, error) {
	brief, ok := asMap(plan["brief"])
	if !ok {
		return nil, nil, nil, errors.New("Select a staged painting study")
	}
	study, ok := asMap(brief["paint_study"])
	if !ok || study == nil {
		return nil, nil, nil, errors.New("Select a staged painting study")
	}
	objects, ok := asSliceOfMaps(study["objects"])
	if !ok {
		return nil, nil, nil, errors.New("Invalid paint_study objects")
	}
	type targetInfo struct {
		stage string
		objID string
	}
	painted := make(map[string]targetInfo)
	for _, obj := range objects {
		if !isTruthy(obj["region"]) {
			continue
		}
		objID, _ := asString(obj["id"])
		for _, stage := range []string{"base", "shade"} {
			painted[objID+"-"+stage] = targetInfo{stage: stage, objID: objID}
		}
	}
	layers, ok := asSliceOfMaps(plan["layers"])
	if !ok {
		return nil, nil, nil, errors.New("Plan missing layers")
	}
	shapes, _ := asMap(plan["shapes"])
	passes := map[string]map[string]map[string]any{
		"base":  {},
		"shade": {},
	}
	lineLayers := make([]map[string]any, 0, len(layers))
	for _, layer := range layers {
		layerID, _ := asString(layer["id"])
		target, isPainted := painted[layerID]
		refOnly, _ := asBool(layer["reference_only"])
		if !isPainted || refOnly {
			lineLayers = append(lineLayers, layer)
			continue
		}
		marks, _ := asSliceOfMaps(layer["marks"])
		inputSet := make(map[string]struct{})
		for _, mark := range marks {
			for _, shapeID := range PaintShapeInputs(mark) {
				inputSet[shapeID] = struct{}{}
			}
		}
		fingerprints := make(map[string]string, len(inputSet))
		for shapeID := range inputSet {
			shape, exists := shapes[shapeID]
			if !exists {
				return nil, nil, nil, fmt.Errorf("Missing shape %s in plan", shapeID)
			}
			fp, err := ShapeFingerprint(shape)
			if err != nil {
				return nil, nil, nil, err
			}
			fingerprints[shapeID] = fp
		}
		saved := deepCloneMap(layer)
		saved["shape_fingerprints"] = fingerprints
		passes[target.stage][target.objID] = saved
	}

	lineart := deepCloneMap(plan)
	lineart["layers"] = lineLayers
	lineMarks := make(map[string]struct{})
	for _, layer := range lineLayers {
		marks, _ := asSliceOfMaps(layer["marks"])
		for _, m := range marks {
			if id, ok := asString(m["id"]); ok {
				lineMarks[id] = struct{}{}
			}
		}
	}
	mapping, _ := asSliceOfMaps(plan["motion_parts"])
	deferred := []map[string]any{}
	deferAll := false
	for _, part := range mapping {
		markIDs, _ := asStringSlice(part["mark_ids"])
		for _, mid := range markIDs {
			if _, ok := lineMarks[mid]; !ok {
				deferAll = true
				break
			}
		}
		if deferAll {
			break
		}
	}
	if deferAll {
		deferred = mapping
		delete(lineart, "motion_parts")
	}
	return lineart, passes, deferred, nil
}

// SavedPaintLayer validates a saved base or shade paint layer and returns its name, marks, and lock flag.
func SavedPaintLayer(layer map[string]any, objectID, region, stage string) (string, []map[string]any, bool, error) {
	expectedID := objectID + "-" + stage
	allowedKeys := map[string]struct{}{
		"id": {}, "name": {}, "marks": {}, "locked": {}, "shape_fingerprints": {},
	}
	for k := range layer {
		if _, ok := allowedKeys[k]; !ok {
			return "", nil, false, fmt.Errorf("Invalid saved paint layer for %s", objectID)
		}
	}
	layerID, _ := asString(layer["id"])
	name, nameOK := asString(layer["name"])
	locked := false
	if rawLocked, exists := layer["locked"]; exists {
		b, ok := asBool(rawLocked)
		if !ok {
			return "", nil, false, fmt.Errorf("Invalid saved paint layer for %s", objectID)
		}
		locked = b
	}
	if layerID != expectedID || !nameOK || strings.TrimSpace(name) == "" {
		return "", nil, false, fmt.Errorf("Invalid saved paint layer for %s", objectID)
	}
	marks, ok := asSliceOfMaps(layer["marks"])
	if !ok || len(marks) == 0 {
		return "", nil, false, fmt.Errorf("Saved %s for %s needs valid paint marks", stage, objectID)
	}
	for _, mark := range marks {
		id, idOK := asString(mark["id"])
		st, _ := asString(mark["stage"])
		if !idOK || id == "" && mark["id"] == nil || st != stage {
			return "", nil, false, fmt.Errorf("Saved %s for %s needs valid paint marks", stage, objectID)
		}
	}
	var matches bool
	if stage == "base" {
		src, _ := asString(marks[0]["source"])
		matches = len(marks) == 1 && src == region
	} else {
		matches = true
		for _, mark := range marks {
			clip, _ := asString(mark["clip"])
			if clip != region {
				matches = false
				break
			}
		}
	}
	if !matches {
		return "", nil, false, fmt.Errorf("Saved %s for %s no longer uses region %s", stage, objectID, region)
	}
	return name, marks, locked, nil
}

// ReviewPaintReplay checks whether saved paint layer shape fingerprints match the current shapes.
func ReviewPaintReplay(layer map[string]any, shapes map[string]any) (map[string]any, error) {
	layerID, _ := asString(layer["id"])
	marks, ok := asSliceOfMaps(layer["marks"])
	if !ok {
		return nil, fmt.Errorf("Saved layer %s missing marks", layerID)
	}
	inputs := make(map[string]map[string]struct{}, len(marks))
	required := make(map[string]struct{})
	for _, mark := range marks {
		mid, _ := asString(mark["id"])
		mInputs := make(map[string]struct{})
		for _, s := range PaintShapeInputs(mark) {
			mInputs[s] = struct{}{}
			required[s] = struct{}{}
		}
		inputs[mid] = mInputs
	}
	var missing []string
	for s := range required {
		if _, exists := shapes[s]; !exists {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("Saved layer %s refers to missing shapes: %s", layerID, strings.Join(missing, ", "))
	}
	rawSaved, hasSaved := layer["shape_fingerprints"]
	if !hasSaved {
		return map[string]any{"status": "unrecorded"}, nil
	}
	saved := make(map[string]string)
	switch m := rawSaved.(type) {
	case map[string]string:
		for k, v := range m {
			saved[k] = v
		}
	case map[string]any:
		for k, v := range m {
			sv, ok := asString(v)
			if !ok {
				return nil, fmt.Errorf("Saved layer %s has inconsistent shape dependencies", layerID)
			}
			saved[k] = sv
		}
	default:
		return nil, fmt.Errorf("Saved layer %s has inconsistent shape dependencies", layerID)
	}
	if len(saved) != len(required) {
		return nil, fmt.Errorf("Saved layer %s has inconsistent shape dependencies", layerID)
	}
	for s := range required {
		if _, ok := saved[s]; !ok {
			return nil, fmt.Errorf("Saved layer %s has inconsistent shape dependencies", layerID)
		}
	}
	changed := make(map[string]struct{})
	for s := range required {
		fp, err := ShapeFingerprint(shapes[s])
		if err != nil {
			return nil, err
		}
		if saved[s] != fp {
			changed[s] = struct{}{}
		}
	}
	if len(changed) == 0 {
		return map[string]any{"status": "matched"}, nil
	}
	changedSorted := make([]string, 0, len(changed))
	for s := range changed {
		changedSorted = append(changedSorted, s)
	}
	sort.Strings(changedSorted)

	affected := make([]map[string]any, 0)
	affectedIDs := make([]string, 0)
	for _, mark := range marks {
		mid, _ := asString(mark["id"])
		hit := false
		for s := range inputs[mid] {
			if _, isChg := changed[s]; isChg {
				hit = true
				break
			}
		}
		if hit {
			affected = append(affected, mark)
			affectedIDs = append(affectedIDs, mid)
		}
	}
	if locked, _ := asBool(layer["locked"]); locked {
		return nil, fmt.Errorf("Saved layer %s is locked and protects paint on changed shapes: %s",
			layerID, strings.Join(changedSorted, ", "))
	}
	var overrides []string
	for _, mark := range affected {
		if isTruthy(mark["override_path"]) {
			mid, _ := asString(mark["id"])
			overrides = append(overrides, mid)
		}
	}
	if len(overrides) > 0 {
		return nil, fmt.Errorf("Saved layer %s has manual paths on changed shapes: %s",
			layerID, strings.Join(overrides, ", "))
	}
	docGeom := make([]string, 0)
	for _, mark := range affected {
		hatch, _ := asMap(mark["hatch"])
		if isTruthy(mark["path"]) || isTruthy(mark["pressure_stroke"]) || isTruthy(mark["dry_brush"]) ||
			(hatch != nil && isTruthy(hatch["guide"])) {
			mid, _ := asString(mark["id"])
			docGeom = append(docGeom, mid)
		}
	}
	return map[string]any{
		"status":                     "rebound",
		"changed_shape_ids":          changedSorted,
		"affected_mark_ids":          affectedIDs,
		"document_geometry_mark_ids": docGeom,
	}, nil
}
