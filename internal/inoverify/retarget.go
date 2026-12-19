package inoverify

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// RetargetRig updates explicit motion-part references in place while preserving
// authored motion curves, matching pilot/inochi_retarget.py:retarget_rig.
func RetargetRig(rig map[string]any, partMap map[string]string) (map[string]any, error) {
	groups, _ := rig["groups"].([]any)
	pivots, _ := rig["pivots_xy_px"].(map[string]any)
	meshes, _ := rig["meshes"].(map[string]any)

	var bindings []map[string]any
	params, ok := rig["parameters"].([]any)
	if !ok {
		return nil, errors.New("rig missing parameters array")
	}
	for _, pRaw := range params {
		param, ok := pRaw.(map[string]any)
		if !ok {
			continue
		}
		for _, key := range []string{"channels", "translations", "deformations"} {
			if list, ok := param[key].([]any); ok {
				for _, bRaw := range list {
					if b, ok := bRaw.(map[string]any); ok {
						bindings = append(bindings, b)
					}
				}
			}
		}
	}

	reserved := map[string]bool{"root": true}
	for _, gRaw := range groups {
		if g, ok := gRaw.(map[string]any); ok {
			if id, ok := g["id"].(string); ok {
				reserved[id] = true
			}
		}
	}

	targets := map[string]bool{}
	for _, b := range bindings {
		if id, ok := b["part_id"].(string); ok {
			targets[id] = true
		}
	}
	for id := range pivots {
		targets[id] = true
	}
	for id := range meshes {
		targets[id] = true
	}
	for _, gRaw := range groups {
		if g, ok := gRaw.(map[string]any); ok {
			if ids, ok := g["part_ids"].([]any); ok {
				for _, idRaw := range ids {
					if id, ok := idRaw.(string); ok {
						targets[id] = true
					}
				}
			}
		}
	}

	parts := map[string]bool{}
	for id := range targets {
		if !reserved[id] {
			parts[id] = true
		}
	}

	if len(partMap) == 0 {
		return nil, errors.New("Specify at least one old motion part and its replacement")
	}
	var unknown []string
	for old := range partMap {
		if !parts[old] {
			unknown = append(unknown, old)
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return nil, fmt.Errorf("Parts are not referenced by this rig: %s", strings.Join(unknown, ", "))
	}
	for _, dest := range partMap {
		if reserved[dest] {
			return nil, errors.New("A motion part cannot be replaced by the root or a rig group")
		}
	}
	remapped := make(map[string]bool, len(parts))
	for part := range parts {
		if next, ok := partMap[part]; ok {
			remapped[next] = true
		} else {
			remapped[part] = true
		}
	}
	if len(remapped) != len(parts) {
		return nil, errors.New("The replacements would merge distinct motion parts")
	}

	remap := func(id string) string {
		if next, ok := partMap[id]; ok {
			return next
		}
		return id
	}

	for _, b := range bindings {
		if id, ok := b["part_id"].(string); ok {
			b["part_id"] = remap(id)
		}
	}
	for _, gRaw := range groups {
		if g, ok := gRaw.(map[string]any); ok {
			if ids, ok := g["part_ids"].([]any); ok {
				next := make([]any, len(ids))
				for i, idRaw := range ids {
					if id, ok := idRaw.(string); ok {
						next[i] = remap(id)
					} else {
						next[i] = idRaw
					}
				}
				g["part_ids"] = next
			}
		}
	}
	if len(pivots) > 0 {
		nextPivots := make(map[string]any, len(pivots))
		for k, v := range pivots {
			nextPivots[remap(k)] = v
		}
		rig["pivots_xy_px"] = nextPivots
	}
	if len(meshes) > 0 {
		nextMeshes := make(map[string]any, len(meshes))
		for k, v := range meshes {
			nextMeshes[remap(k)] = v
		}
		rig["meshes"] = nextMeshes
	}
	return rig, nil
}
