package pilotcheck

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"sort"
)

// VerifyCleanRepair checks that a clean rig produces no repair candidate and zero risks.
func VerifyCleanRepair(clean map[string]any) error {
	status, _ := asString(clean["status"])
	risks, ok := asStrictInt(clean["risks_before"])
	if status != "no_candidate" || !ok || risks != 0 {
		return fmt.Errorf("expected no_candidate with 0 risks_before, got status=%q risks_before=%v", status, clean["risks_before"])
	}
	return nil
}

// VerifyRestore checks that restoring source onto base incremented revision by 1 and reproduced inochi_rig exactly.
func VerifyRestore(base, source, now map[string]any) error {
	baseRev, _ := asMap(base["revision"])
	nowRev, _ := asMap(now["revision"])
	bn, okB := asStrictInt(baseRev["number"])
	nn, okN := asStrictInt(nowRev["number"])
	if !okB || !okN || nn != bn+1 {
		return fmt.Errorf("expected revision %d after restore, got %v", bn+1, nowRev["number"])
	}
	if !jsonEqual(now["inochi_rig"], source["inochi_rig"]) {
		return errors.New("restored inochi_rig does not match source revision")
	}
	return nil
}

// VerifyAccessoryPreview verifies an accessory template commit, exported bytes, and motion range.
func VerifyAccessoryPreview(before, revised, template map[string]any, exportedBytes, previewBytes []byte, timeline map[string]any) error {
	assignment, _ := asMap(template["assignment"])
	paramID, _ := asString(assignment["parameter_id"])
	rig, _ := asMap(revised["inochi_rig"])
	params, _ := asSliceOfMaps(rig["parameters"])
	found := false
	for _, p := range params {
		if id, _ := asString(p["id"]); id == paramID {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("committed rig missing parameter_id %q", paramID)
	}
	if !bytes.Equal(exportedBytes, previewBytes) {
		return errors.New("exported pet bytes do not match preview pet bytes")
	}
	swing, _ := asString(assignment["parameter"])
	frames, ok := asSliceOfMaps(timeline["frames"])
	if !ok || len(frames) == 0 {
		return errors.New("motion timeline missing frames")
	}
	minV, maxV := 0.0, 0.0
	for i, frame := range frames {
		val := 0.0
		if pose, ok := asMap(frame["pose"]); ok {
			if pair, ok := pose[swing].([]any); ok && len(pair) >= 1 {
				if f, ok := asFloat64(pair[0]); ok {
					val = f
				}
			}
		}
		if i == 0 || val < minV {
			minV = val
		}
		if i == 0 || val > maxV {
			maxV = val
		}
	}
	if !(minV < -0.2 && maxV > 0.9) {
		return fmt.Errorf("expected accessory swing range spanning <-0.2 and >0.9, got [%v, %v]", minV, maxV)
	}
	return nil
}

// InjectFoldFault returns a cloned plan with the last deformation offset of each named parameter replaced.
func InjectFoldFault(plan map[string]any, paramNames []string, offset [2]float64) (map[string]any, error) {
	damaged := deepCloneMap(plan)
	rig, ok := asMap(damaged["inochi_rig"])
	if !ok {
		return nil, errors.New("plan missing inochi_rig")
	}
	params, ok := asSliceOfMaps(rig["parameters"])
	if !ok {
		return nil, errors.New("inochi_rig missing parameters")
	}
	for _, target := range paramNames {
		var matched map[string]any
		for _, p := range params {
			if name, _ := asString(p["name"]); name == target {
				matched = p
				break
			}
		}
		if matched == nil {
			return nil, fmt.Errorf("parameter %q not found", target)
		}
		defs, ok := asSliceOfMaps(matched["deformations"])
		if !ok || len(defs) == 0 {
			return nil, fmt.Errorf("parameter %q missing deformations", target)
		}
		keys, ok := defs[0]["offsets_xy_px"].([]any)
		if !ok || len(keys) == 0 {
			return nil, fmt.Errorf("parameter %q missing offsets_xy_px", target)
		}
		last, ok := keys[len(keys)-1].([]any)
		if !ok || len(last) == 0 {
			return nil, fmt.Errorf("parameter %q invalid last keyframe offsets", target)
		}
		last[0] = []float64{offset[0], offset[1]}
	}
	return damaged, nil
}

// VerifyRepairCandidate verifies repair audit counts, targeted parameters, local_median method, and rig isolation.
func VerifyRepairCandidate(before, fixed, candidate, again map[string]any, expectedParams []string) error {
	beforeRisks, _ := asStrictInt(candidate["risks_before"])
	afterRisks, _ := asStrictInt(candidate["risks_after"])
	if beforeRisks < len(expectedParams) || afterRisks != 0 {
		return fmt.Errorf("unexpected repair risks: before=%d after=%d", beforeRisks, afterRisks)
	}
	changes, ok := asSliceOfMaps(candidate["changes"])
	if !ok {
		return errors.New("candidate missing changes")
	}
	gotParams := make([]string, 0, len(changes))
	seen := make(map[string]struct{}, len(changes))
	for _, ch := range changes {
		pid, _ := asString(ch["parameter_id"])
		if _, dup := seen[pid]; !dup {
			seen[pid] = struct{}{}
			gotParams = append(gotParams, pid)
		}
		method, _ := asString(ch["method"])
		verts, _ := ch["vertices"].([]any)
		if method != "local_median" || len(verts) != 1 {
			return fmt.Errorf("unexpected repair change for %s: method=%q vertices=%d", pid, method, len(verts))
		}
	}
	wantParams := append([]string(nil), expectedParams...)
	sort.Strings(gotParams)
	sort.Strings(wantParams)
	if !jsonEqual(gotParams, wantParams) {
		return fmt.Errorf("expected repaired params %v, got %v", wantParams, gotParams)
	}
	if err := VerifyCleanRepair(again); err != nil {
		return fmt.Errorf("re-audit failed: %w", err)
	}

	expectedRig := deepCloneMap(before["inochi_rig"].(map[string]any))
	oldParams, _ := asSliceOfMaps(expectedRig["parameters"])
	newRig, _ := asMap(fixed["inochi_rig"])
	newParams, _ := asSliceOfMaps(newRig["parameters"])
	if len(oldParams) != len(newParams) {
		return errors.New("parameter count changed after repair")
	}
	wantSet := make(map[string]struct{}, len(expectedParams))
	for _, p := range expectedParams {
		wantSet[p] = struct{}{}
	}
	for i := range oldParams {
		id, _ := asString(oldParams[i]["id"])
		if _, ok := wantSet[id]; ok {
			oldParams[i]["deformations"] = newParams[i]["deformations"]
		}
	}
	expectedRig["parameters"] = oldParams
	if !jsonEqual(expectedRig, newRig) {
		return errors.New("repair modified fields outside target parameter deformations")
	}
	return nil
}

// VerifyExportedPetHash opens a pet zip package and checks that model.inp matches expectedModelSHA256.
func VerifyExportedPetHash(zipPath, expectedModelSHA256 string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == "model.inp" {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			data, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				return err
			}
			got := sha256Hex(data)
			if got != expectedModelSHA256 {
				return fmt.Errorf("model.inp sha256 mismatch: got %s want %s", got, expectedModelSHA256)
			}
			return nil
		}
	}
	return errors.New("pet archive missing model.inp")
}
