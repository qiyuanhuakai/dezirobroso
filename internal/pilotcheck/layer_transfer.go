package pilotcheck

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// LayerTransferInfo summarizes the layers and shapes affected by a layer transfer request.
type LayerTransferInfo struct {
	CopiedLayers  []string          `json:"copied_layers"`
	RemovedLayers []string          `json:"removed_layers"`
	ShapeAliases  map[string]string `json:"shape_aliases"`
	AddedShapes   []string          `json:"added_shapes"`
}

// ReadPlanSnapshot reads a drawing plan pinned to a verified workflow snapshot identity.
func ReadPlanSnapshot(run EngineJSONFunc, project, revision string) (map[string]any, map[string]any, error) {
	args := []string{"inspect", "-scope", "workflow"}
	if revision != "" {
		args = append(args, "-rev", revision)
	}
	args = append(args, project)
	rawBefore, err := run(args...)
	if err != nil {
		return nil, nil, err
	}
	before, err := snapshotIdentity(rawBefore)
	if err != nil {
		return nil, nil, err
	}
	revID, _ := asString(before["revision_id"])
	plan, err := run("plan", "-rev", revID, project)
	if err != nil {
		return nil, nil, err
	}
	rawAfter, err := run("inspect", "-scope", "workflow", "-rev", revID, project)
	if err != nil {
		return nil, nil, err
	}
	after, err := snapshotIdentity(rawAfter)
	if err != nil {
		return nil, nil, err
	}
	if !jsonEqual(before, after) {
		return nil, nil, errors.New("The drawing snapshot changed while reading its plan")
	}
	return plan, before, nil
}

func collectLayerIDs(items []map[string]any) map[string]struct{} {
	out := make(map[string]struct{})
	for _, layer := range items {
		if id, ok := asString(layer["id"]); ok {
			out[id] = struct{}{}
		}
		if marks, ok := asSliceOfMaps(layer["marks"]); ok {
			for _, m := range marks {
				if id, ok := asString(m["id"]); ok {
					out[id] = struct{}{}
				}
			}
		}
	}
	return out
}

// BuildLayerTransfer prepares a scoped layer import request from two saved drawing plans.
// Pass motionParts == nil to preserve target motion mapping; pass a non-nil slice to replace it.
func BuildLayerTransfer(
	target, donor, base map[string]any,
	layers, remove []string,
	afterLayer string,
	motionParts []map[string]any,
) (map[string]any, LayerTransferInfo, error) {
	if !jsonEqual(target["canvas"], donor["canvas"]) {
		return nil, LayerTransferInfo{}, errors.New("Layer transfer requires drawings on the same aligned canvas")
	}
	targetLayersList, ok := asSliceOfMaps(target["layers"])
	if !ok {
		return nil, LayerTransferInfo{}, errors.New("target missing layers")
	}
	donorLayersList, ok := asSliceOfMaps(donor["layers"])
	if !ok {
		return nil, LayerTransferInfo{}, errors.New("donor missing layers")
	}
	targetShapes, ok := asMap(target["shapes"])
	if !ok {
		return nil, LayerTransferInfo{}, errors.New("target missing shapes")
	}
	donorShapes, ok := asMap(donor["shapes"])
	if !ok {
		return nil, LayerTransferInfo{}, errors.New("donor missing shapes")
	}

	picked := make(map[string]struct{}, len(layers))
	for _, id := range layers {
		picked[id] = struct{}{}
	}
	removed := make(map[string]struct{}, len(remove))
	for _, id := range remove {
		removed[id] = struct{}{}
	}
	targetLayers := make(map[string]map[string]any, len(targetLayersList))
	for _, layer := range targetLayersList {
		id, _ := asString(layer["id"])
		targetLayers[id] = layer
	}
	selected := make([]map[string]any, 0, len(picked))
	for _, layer := range donorLayersList {
		id, _ := asString(layer["id"])
		if _, ok := picked[id]; ok {
			selected = append(selected, layer)
		}
	}
	if len(picked) == 0 || len(picked) != len(layers) || len(picked) != len(selected) {
		return nil, LayerTransferInfo{}, errors.New("Select existing and distinct donor layer IDs")
	}
	if len(removed) != len(remove) {
		return nil, LayerTransferInfo{}, errors.New("Layers selected for removal must exist and be distinct")
	}
	for id := range removed {
		if _, exists := targetLayers[id]; !exists {
			return nil, LayerTransferInfo{}, errors.New("Layers selected for removal must exist and be distinct")
		}
	}
	if afterLayer != "" {
		if _, exists := targetLayers[afterLayer]; !exists {
			return nil, LayerTransferInfo{}, errors.New("Choose an insertion layer that stays in the target")
		}
		if _, isRemoved := removed[afterLayer]; isRemoved {
			return nil, LayerTransferInfo{}, errors.New("Choose an insertion layer that stays in the target")
		}
	}
	for _, layer := range selected {
		if refOnly, _ := asBool(layer["reference_only"]); refOnly {
			return nil, LayerTransferInfo{}, errors.New("A donor reference layer cannot be imported as drawing paint")
		}
	}
	for _, key := range remove {
		tl := targetLayers[key]
		locked, _ := asBool(tl["locked"])
		refOnly, _ := asBool(tl["reference_only"])
		if locked || refOnly {
			return nil, LayerTransferInfo{}, fmt.Errorf("Target layer %s is locked or reference-only", key)
		}
	}

	remainingTarget := make([]map[string]any, 0, len(targetLayersList))
	for _, layer := range targetLayersList {
		id, _ := asString(layer["id"])
		if _, isRemoved := removed[id]; !isRemoved {
			remainingTarget = append(remainingTarget, layer)
		}
	}
	occupied := collectLayerIDs(remainingTarget)
	for k := range targetShapes {
		occupied[k] = struct{}{}
	}
	incoming := collectLayerIDs(selected)
	var clashes []string
	for id := range incoming {
		if _, dup := occupied[id]; dup {
			clashes = append(clashes, id)
		}
	}
	if len(clashes) > 0 {
		sort.Strings(clashes)
		return nil, LayerTransferInfo{}, fmt.Errorf("Layer or paint IDs already in the target: %s", strings.Join(clashes, ", "))
	}

	operations := make([]map[string]any, 0, len(remove)+len(selected)+1)
	for _, key := range remove {
		operations = append(operations, map[string]any{"op": "remove_layer", "part_id": key})
	}
	removedLayers := make([]map[string]any, 0, len(remove))
	for _, key := range remove {
		removedLayers = append(removedLayers, targetLayers[key])
	}
	scope := make(map[string]struct{}, len(incoming))
	for id := range incoming {
		scope[id] = struct{}{}
	}
	for id := range collectLayerIDs(removedLayers) {
		scope[id] = struct{}{}
	}

	refs := make(map[string]struct{})
	for _, layer := range selected {
		marks, _ := asSliceOfMaps(layer["marks"])
		for _, mark := range marks {
			for _, field := range []string{"source", "clip"} {
				if v, ok := asString(mark[field]); ok && v != "" {
					refs[v] = struct{}{}
				}
			}
			if occ, ok := asStringSlice(mark["occluded_by"]); ok {
				for _, s := range occ {
					refs[s] = struct{}{}
				}
			}
		}
	}
	sortedRefs := make([]string, 0, len(refs))
	for k := range refs {
		sortedRefs = append(sortedRefs, k)
	}
	sort.Strings(sortedRefs)

	aliases := make(map[string]string)
	newShapes := make([]string, 0)
	for _, key := range sortedRefs {
		shape, exists := donorShapes[key]
		if !exists {
			return nil, LayerTransferInfo{}, fmt.Errorf("Donor shape %s not found", key)
		}
		if tShape, ok := targetShapes[key]; ok && jsonEqual(tShape, shape) {
			continue
		}
		name := key
		_, inOccupied := occupied[key]
		_, inIncoming := incoming[key]
		if inOccupied || inIncoming {
			encoded, err := pyJSONDumps([]any{key, shape}, false)
			if err != nil {
				return nil, LayerTransferInfo{}, err
			}
			name = "transfer-shape-" + sha256Hex(encoded)[:24]
			aliases[key] = name
			if tShape, ok := targetShapes[name]; ok && jsonEqual(tShape, shape) {
				continue
			}
			_, nameOcc := occupied[name]
			_, nameInc := incoming[name]
			if nameOcc || nameInc {
				return nil, LayerTransferInfo{}, fmt.Errorf("Shape %s conflicts with its transfer alias", key)
			}
		}
		shapeMap, ok := asMap(shape)
		if !ok || len(shapeMap) != 1 {
			return nil, LayerTransferInfo{}, fmt.Errorf("Shape %s needs its generator available as a matching shape in the target", key)
		}
		pathVal, hasPath := shapeMap["path"]
		if !hasPath {
			return nil, LayerTransferInfo{}, fmt.Errorf("Shape %s needs its generator available as a matching shape in the target", key)
		}
		operations = append(operations, map[string]any{
			"op":      "add_shape",
			"part_id": name,
			"path":    map[string]any{"target": "shape", "value": pathVal},
		})
		newShapes = append(newShapes, name)
		occupied[name] = struct{}{}
		scope[name] = struct{}{}
	}

	copied := make([]string, 0, len(selected))
	for _, layer := range selected {
		rawMarks, _ := asSliceOfMaps(layer["marks"])
		marks := make([]map[string]any, 0, len(rawMarks))
		for _, source := range rawMarks {
			mark := deepCloneMap(source)
			for _, field := range []string{"source", "clip"} {
				if v, ok := asString(mark[field]); ok {
					if alias, aliased := aliases[v]; aliased {
						mark[field] = alias
					}
				}
			}
			if occ, ok := asStringSlice(mark["occluded_by"]); ok {
				nextOcc := make([]string, len(occ))
				for i, s := range occ {
					if alias, aliased := aliases[s]; aliased {
						nextOcc[i] = alias
					} else {
						nextOcc[i] = s
					}
				}
				mark["occluded_by"] = nextOcc
			}
			marks = append(marks, mark)
		}
		layerID, _ := asString(layer["id"])
		copied = append(copied, layerID)
		operations = append(operations, map[string]any{
			"op":      "add_layer",
			"part_id": layerID,
			"layer": map[string]any{
				"name":           layer["name"],
				"after_layer_id": afterLayer,
				"marks":          marks,
			},
		})
		afterLayer = layerID
	}

	oldMapping, _ := asSliceOfMaps(target["motion_parts"])
	if oldMapping == nil {
		oldMapping = []map[string]any{}
	}
	if motionParts == nil {
		remainingMarks := make(map[string]struct{})
		for _, layer := range append(remainingTarget, selected...) {
			marks, _ := asSliceOfMaps(layer["marks"])
			for _, m := range marks {
				if id, ok := asString(m["id"]); ok {
					remainingMarks[id] = struct{}{}
				}
			}
		}
		var dangling []string
		for _, part := range oldMapping {
			markIDs, _ := asStringSlice(part["mark_ids"])
			for _, mid := range markIDs {
				if _, ok := remainingMarks[mid]; !ok {
					name, _ := asString(part["name"])
					dangling = append(dangling, name)
					break
				}
			}
		}
		if len(dangling) > 0 {
			return nil, LayerTransferInfo{}, fmt.Errorf("Supply an updated motion mapping for: %s", strings.Join(dangling, ", "))
		}
	} else if !jsonEqual(motionParts, oldMapping) {
		first := make(map[string]map[string]any, len(oldMapping))
		for _, p := range oldMapping {
			id, _ := asString(p["id"])
			first[id] = p
		}
		last := make(map[string]map[string]any, len(motionParts))
		for _, p := range motionParts {
			id, _ := asString(p["id"])
			last[id] = p
		}
		allIDs := make(map[string]struct{}, len(first)+len(last))
		for id := range first {
			allIDs[id] = struct{}{}
		}
		for id := range last {
			allIDs[id] = struct{}{}
		}
		for id := range allIDs {
			f, hasF := first[id]
			l, hasL := last[id]
			if !hasF || !hasL || !jsonEqual(f, l) {
				scope["motion-part:"+id] = struct{}{}
			}
		}
		scope["motion-parts"] = struct{}{}
		operations = append(operations, map[string]any{
			"op":           "set_motion_parts",
			"part_id":      "motion-parts",
			"motion_parts": deepCloneValue(motionParts),
		})
	}

	allowedWriteIDs := make([]string, 0, len(scope))
	for id := range scope {
		allowedWriteIDs = append(allowedWriteIDs, id)
	}
	sort.Strings(allowedWriteIDs)

	removedCopy := make([]string, len(remove))
	copy(removedCopy, remove)
	revMap, _ := asMap(base["revision"])
	request := map[string]any{
		"protocol_version":  "0.1",
		"request_id":        "layer-transfer-" + uuid4Hex(),
		"project_id":        base["project_id"],
		"base_revision":     revMap["number"],
		"allowed_write_ids": allowedWriteIDs,
		"ops":               operations,
	}
	info := LayerTransferInfo{
		CopiedLayers:  copied,
		RemovedLayers: removedCopy,
		ShapeAliases:  aliases,
		AddedShapes:   newShapes,
	}
	return request, info, nil
}
