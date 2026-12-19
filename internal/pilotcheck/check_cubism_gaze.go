package pilotcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
)

// Standard Cubism Core gaze and blink parameter IDs.
const (
	GazeX     = "ParamEyeBallX"
	GazeY     = "ParamEyeBallY"
	LeftOpen  = "ParamEyeLOpen"
	RightOpen = "ParamEyeROpen"
)

// GazeOptions configures thresholds for CheckGaze.
type GazeOptions struct {
	Tolerance            float64
	MinimumGaze          float64
	RequireClosedOpacity bool
}

// DefaultGazeOptions returns the default tolerances matching pilot/check_cubism_gaze.py.
func DefaultGazeOptions() GazeOptions {
	return GazeOptions{
		Tolerance:            0.25,
		MinimumGaze:          1.0,
		RequireClosedOpacity: false,
	}
}

type gazeAxis struct {
	ID      string
	Minimum float64
	Default float64
	Maximum float64
	Samples []float64
}

type parsedGazeGrid struct {
	IDs   [5]string
	Axes  map[string]gazeAxis
	Poses map[[5]float64]map[string]map[string]any
}

func readGazeGrid(data map[string]any, swayParameter string) (parsedGazeGrid, error) {
	ids := [5]string{GazeX, GazeY, LeftOpen, RightOpen, swayParameter}
	idSet := make(map[string]struct{}, 5)
	for _, id := range ids {
		idSet[id] = struct{}{}
	}
	rawAxes, ok := asSliceOfMaps(data["axes"])
	if !ok {
		return parsedGazeGrid{}, errors.New("pose grid missing axes")
	}
	axes := make(map[string]gazeAxis, len(rawAxes))
	for _, raw := range rawAxes {
		id, ok := asString(raw["id"])
		if !ok {
			return parsedGazeGrid{}, errors.New("axis missing id")
		}
		rawSamples, ok := raw["samples"].([]any)
		if !ok {
			return parsedGazeGrid{}, fmt.Errorf("%s missing samples", id)
		}
		samples := make([]float64, len(rawSamples))
		for i, sv := range rawSamples {
			f, ok := asFloat64(sv)
			if !ok {
				return parsedGazeGrid{}, fmt.Errorf("%s has non-numeric sample", id)
			}
			samples[i] = f
		}
		low, okL := asFloat64(raw["minimum"])
		def, okD := asFloat64(raw["default"])
		high, okH := asFloat64(raw["maximum"])
		if !okL || !okD || !okH {
			return parsedGazeGrid{}, fmt.Errorf("%s missing numeric bounds", id)
		}
		axes[id] = gazeAxis{ID: id, Minimum: low, Default: def, Maximum: high, Samples: samples}
	}
	if len(axes) != len(rawAxes) || len(axes) != len(idSet) {
		return parsedGazeGrid{}, fmt.Errorf("pose grid requires these distinct axes: %s, %s, %s, %s, %s",
			ids[0], ids[1], ids[2], ids[3], ids[4])
	}
	for _, id := range ids {
		if _, ok := axes[id]; !ok {
			return parsedGazeGrid{}, fmt.Errorf("pose grid requires these distinct axes: %s, %s, %s, %s, %s",
				ids[0], ids[1], ids[2], ids[3], ids[4])
		}
	}
	for _, axisID := range ids {
		axis := axes[axisID]
		sorted := make([]float64, len(axis.Samples))
		copy(sorted, axis.Samples)
		sort.Float64s(sorted)
		distinct := len(sorted) > 0
		for i := 1; i < len(sorted); i++ {
			if sorted[i] == sorted[i-1] {
				distinct = false
				break
			}
		}
		allFinite := true
		hasDefault := false
		for _, v := range sorted {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				allFinite = false
			}
			if v == axis.Default {
				hasDefault = true
			}
		}
		if !distinct || len(sorted) < 3 || !allFinite || sorted[0] != axis.Minimum || sorted[len(sorted)-1] != axis.Maximum || !hasDefault {
			return parsedGazeGrid{}, fmt.Errorf("%s requires distinct samples at both ends and the default, including an interior sample", axisID)
		}
		if axisID == LeftOpen || axisID == RightOpen {
			if axis.Minimum != 0 || axis.Default != 1 || axis.Maximum != 1 {
				return parsedGazeGrid{}, fmt.Errorf("%s requires 0 closed and 1 open (default)", axisID)
			}
		} else if !(axis.Minimum < axis.Default && axis.Default < axis.Maximum) {
			return parsedGazeGrid{}, fmt.Errorf("%s requires a neutral default inside its range", axisID)
		}
	}

	expected := make(map[[5]float64]struct{})
	s0 := axes[ids[0]].Samples
	s1 := axes[ids[1]].Samples
	s2 := axes[ids[2]].Samples
	s3 := axes[ids[3]].Samples
	s4 := axes[ids[4]].Samples
	for _, v0 := range s0 {
		for _, v1 := range s1 {
			for _, v2 := range s2 {
				for _, v3 := range s3 {
					for _, v4 := range s4 {
						expected[[5]float64{v0, v1, v2, v3, v4}] = struct{}{}
					}
				}
			}
		}
	}

	rawPoses, ok := asSliceOfMaps(data["poses"])
	if !ok {
		return parsedGazeGrid{}, errors.New("pose grid missing poses")
	}
	poses := make(map[[5]float64]map[string]map[string]any, len(rawPoses))
	for _, pose := range rawPoses {
		params, ok := asMap(pose["parameters"])
		if !ok || len(params) != len(ids) {
			return parsedGazeGrid{}, errors.New("each pose must contain exactly the declared parameters")
		}
		var key [5]float64
		for i, axisID := range ids {
			v, exists := params[axisID]
			if !exists {
				return parsedGazeGrid{}, errors.New("each pose must contain exactly the declared parameters")
			}
			f, ok := asFloat64(v)
			if !ok {
				return parsedGazeGrid{}, errors.New("each pose must contain exactly the declared parameters")
			}
			key[i] = f
		}
		rawMeshes, ok := asSliceOfMaps(pose["meshes"])
		if !ok {
			return parsedGazeGrid{}, errors.New("pose missing meshes")
		}
		meshes := make(map[string]map[string]any, len(rawMeshes))
		for _, mesh := range rawMeshes {
			mid, _ := asString(mesh["id"])
			meshes[mid] = mesh
		}
		if _, isExp := expected[key]; !isExp {
			return parsedGazeGrid{}, errors.New("unknown or duplicate pose, or duplicate ArtMesh ID")
		}
		if _, dup := poses[key]; dup || len(meshes) != len(rawMeshes) {
			return parsedGazeGrid{}, errors.New("unknown or duplicate pose, or duplicate ArtMesh ID")
		}
		poses[key] = meshes
	}
	if len(poses) != len(expected) {
		return parsedGazeGrid{}, fmt.Errorf("pose grid is missing %d combinations", len(expected)-len(poses))
	}
	return parsedGazeGrid{IDs: ids, Axes: axes, Poses: poses}, nil
}

func meshVertices(mesh map[string]any) ([][2]float64, error) {
	mid, _ := asString(mesh["id"])
	raw, ok := mesh["vertices_xy"].([]any)
	if !ok || len(raw) == 0 || len(raw)%2 != 0 {
		return nil, fmt.Errorf("invalid vertices on %s", mid)
	}
	pts := make([][2]float64, len(raw)/2)
	for i := 0; i < len(raw); i += 2 {
		x, okX := asFloat64(raw[i])
		y, okY := asFloat64(raw[i+1])
		if !okX || !okY || math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
			return nil, fmt.Errorf("invalid vertices on %s", mid)
		}
		pts[i/2] = [2]float64{x, y}
	}
	return pts, nil
}

// MeshWinding returns vertex count, triangle indices, and per-triangle winding signs (-1, 0, +1).
func MeshWinding(mesh map[string]any) (int, []int, []int, error) {
	mid, _ := asString(mesh["id"])
	pts, err := meshVertices(mesh)
	if err != nil {
		return 0, nil, nil, err
	}
	rawIdx, ok := mesh["triangle_indices"].([]any)
	if !ok || len(rawIdx)%3 != 0 {
		return 0, nil, nil, fmt.Errorf("invalid triangle indices on %s", mid)
	}
	indices := make([]int, len(rawIdx))
	for i, rv := range rawIdx {
		idx, ok := asStrictInt(rv)
		if !ok || idx < 0 || idx >= len(pts) {
			return 0, nil, nil, fmt.Errorf("invalid triangle indices on %s", mid)
		}
		indices[i] = idx
	}
	winding := make([]int, len(indices)/3)
	for i := 0; i < len(indices); i += 3 {
		a, b, c := pts[indices[i]], pts[indices[i+1]], pts[indices[i+2]]
		cross := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
		switch {
		case math.Abs(cross) <= 1e-8:
			winding[i/3] = 0
		case cross > 0:
			winding[i/3] = 1
		default:
			winding[i/3] = -1
		}
	}
	return len(pts), indices, winding, nil
}

type windingSig struct {
	vertCount int
	indices   []int
	winding   []int
}

func sameWinding(a, b windingSig) bool {
	if a.vertCount != b.vertCount || len(a.indices) != len(b.indices) || len(a.winding) != len(b.winding) {
		return false
	}
	for i := range a.indices {
		if a.indices[i] != b.indices[i] {
			return false
		}
	}
	for i := range a.winding {
		if a.winding[i] != b.winding[i] {
			return false
		}
	}
	return true
}

// MeanShift returns the average (dx, dy) vertex displacement from before to after.
func MeanShift(before, after map[string]any) (float64, float64, error) {
	prior, err := meshVertices(before)
	if err != nil {
		return 0, 0, err
	}
	curr, err := meshVertices(after)
	if err != nil {
		return 0, 0, err
	}
	if len(prior) != len(curr) {
		mid, _ := asString(before["id"])
		return 0, 0, fmt.Errorf("vertex count changes across the pose grid on %s", mid)
	}
	var sx, sy float64
	for i := range prior {
		sx += curr[i][0] - prior[i][0]
		sy += curr[i][1] - prior[i][1]
	}
	n := float64(len(prior))
	return sx / n, sy / n, nil
}

// MaskHeight returns the vertical extent (maxY - minY) of mesh vertices.
func MaskHeight(mesh map[string]any) (float64, error) {
	pts, err := meshVertices(mesh)
	if err != nil {
		return 0, err
	}
	minY, maxY := pts[0][1], pts[0][1]
	for _, p := range pts[1:] {
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
	}
	return maxY - minY, nil
}

// CheckGaze verifies gaze, highlight tracking, mask bindings, and mesh winding across a pose grid.
func CheckGaze(data map[string]any, eyes map[string][3]string, swayParameter, swayMesh string, opts GazeOptions) (map[string]any, error) {
	if opts.Tolerance <= 0 || math.IsNaN(opts.Tolerance) || math.IsInf(opts.Tolerance, 0) ||
		opts.MinimumGaze <= 0 || math.IsNaN(opts.MinimumGaze) || math.IsInf(opts.MinimumGaze, 0) {
		return nil, errors.New("pixel thresholds must be positive and finite")
	}
	grid, err := readGazeGrid(data, swayParameter)
	if err != nil {
		return nil, err
	}
	ids := grid.IDs
	axes := grid.Axes
	poses := grid.Poses

	neutral := [5]float64{
		axes[ids[0]].Default,
		axes[ids[1]].Default,
		axes[ids[2]].Default,
		axes[ids[3]].Default,
		axes[ids[4]].Default,
	}
	baseline := poses[neutral]

	reqSet := make(map[string]struct{})
	reqCount := 1
	reqSet[swayMesh] = struct{}{}
	for _, eye := range eyes {
		for _, m := range eye {
			reqCount++
			reqSet[m] = struct{}{}
		}
	}
	if len(reqSet) != reqCount {
		return nil, errors.New("both eyes and the sway mesh need distinct ArtMesh IDs present in the model")
	}
	for m := range reqSet {
		if _, ok := baseline[m]; !ok {
			return nil, errors.New("both eyes and the sway mesh need distinct ArtMesh IDs present in the model")
		}
	}

	sortedSamples := make(map[string][]float64, 5)
	for _, id := range ids {
		s := make([]float64, len(axes[id].Samples))
		copy(s, axes[id].Samples)
		sort.Float64s(s)
		sortedSamples[id] = s
	}

	sides := make([]string, 0, len(eyes))
	for side := range eyes {
		sides = append(sides, side)
	}
	sort.Strings(sides)

	measurements := make(map[string]map[string]any, len(eyes))
	for _, side := range sides {
		eye := eyes[side]
		openIdx := 3
		if side == "left" {
			openIdx = 2
		}
		openVals := sortedSamples[ids[openIdx]]
		heights := make(map[string]float64, len(openVals))
		for _, v := range openVals {
			k := neutral
			k[openIdx] = v
			h, err := MaskHeight(poses[k][eye[2]])
			if err != nil {
				return nil, err
			}
			heights[formatPyFloat(v)] = h
		}
		measurements[side] = map[string]any{
			"iris":                           eye[0],
			"highlight":                      eye[1],
			"mask":                           eye[2],
			"max_highlight_tracking_error_px": 0.0,
			"max_iris_gaze_displacement_px":   0.0,
			"max_highlight_gaze_displacement_px": 0.0,
			"neutral_mask_height_px":         heights,
		}
	}

	issues := make(map[string]map[string]any)
	record := func(code string, key [5]float64, meshID string) {
		issue, exists := issues[code]
		if !exists {
			issue = map[string]any{"count": 0, "examples": []map[string]any{}}
			issues[code] = issue
		}
		issue["count"] = issue["count"].(int) + 1
		examples := issue["examples"].([]map[string]any)
		if len(examples) < 4 {
			params := make(map[string]float64, 5)
			for i, axisID := range ids {
				params[axisID] = key[i]
			}
			examples = append(examples, map[string]any{
				"artmesh":    meshID,
				"parameters": params,
			})
			issue["examples"] = examples
		}
	}

	topology := make(map[string]windingSig, len(baseline))
	for meshID, mesh := range baseline {
		vc, idx, w, err := MeshWinding(mesh)
		if err != nil {
			return nil, err
		}
		topology[meshID] = windingSig{vertCount: vc, indices: idx, winding: w}
	}

	swayExtents := make([]float64, 0, 2)
	for _, endpoint := range []float64{axes[swayParameter].Minimum, axes[swayParameter].Maximum} {
		k := neutral
		k[4] = endpoint
		baseVerts, err := meshVertices(baseline[swayMesh])
		if err != nil {
			return nil, err
		}
		compVerts, err := meshVertices(poses[k][swayMesh])
		if err != nil {
			return nil, err
		}
		if len(baseVerts) != len(compVerts) {
			return nil, fmt.Errorf("vertex count changes across the pose grid on %s", swayMesh)
		}
		movement := 0.0
		for i := range baseVerts {
			d := math.Hypot(compVerts[i][0]-baseVerts[i][0], compVerts[i][1]-baseVerts[i][1])
			if d > movement {
				movement = d
			}
		}
		swayExtents = append(swayExtents, movement)
		if movement <= opts.Tolerance {
			record("sway_endpoint_unbound", k, swayMesh)
		}
	}

	poseKeys := make([][5]float64, 0, len(poses))
	for k := range poses {
		poseKeys = append(poseKeys, k)
	}
	sort.Slice(poseKeys, func(i, j int) bool {
		for d := 0; d < 5; d++ {
			if poseKeys[i][d] != poseKeys[j][d] {
				return poseKeys[i][d] < poseKeys[j][d]
			}
		}
		return false
	})

	for _, key := range poseKeys {
		meshes := poses[key]
		if len(meshes) != len(baseline) {
			return nil, errors.New("ArtMesh IDs change across the pose grid")
		}
		for meshID := range meshes {
			if _, ok := baseline[meshID]; !ok {
				return nil, errors.New("ArtMesh IDs change across the pose grid")
			}
		}
		centeredKey := [5]float64{neutral[0], neutral[1], key[2], key[3], key[4]}
		centered := poses[centeredKey]
		for meshID, mesh := range meshes {
			vc, idx, w, err := MeshWinding(mesh)
			if err != nil {
				return nil, err
			}
			sig := windingSig{vertCount: vc, indices: idx, winding: w}
			hasZero := false
			for _, sign := range w {
				if sign == 0 {
					hasZero = true
					break
				}
			}
			if !sameWinding(sig, topology[meshID]) || hasZero {
				record("mesh_winding_or_topology", key, meshID)
			}
		}

		for _, side := range sides {
			eye := eyes[side]
			iris, highlight, mask := eye[0], eye[1], eye[2]
			openIdx := 3
			if side == "left" {
				openIdx = 2
			}
			gx, gy, err := MeanShift(centered[iris], meshes[iris])
			if err != nil {
				return nil, err
			}
			hx, hy, err := MeanShift(centered[highlight], meshes[highlight])
			if err != nil {
				return nil, err
			}
			gazeErr := math.Hypot(hx-gx, hy-gy)
			m := measurements[side]
			if d := math.Hypot(gx, gy); d > m["max_iris_gaze_displacement_px"].(float64) {
				m["max_iris_gaze_displacement_px"] = d
			}
			if d := math.Hypot(hx, hy); d > m["max_highlight_gaze_displacement_px"].(float64) {
				m["max_highlight_gaze_displacement_px"] = d
			}
			if gazeErr > m["max_highlight_tracking_error_px"].(float64) {
				m["max_highlight_tracking_error_px"] = gazeErr
				wp := make(map[string]float64, 5)
				for i, axisID := range ids {
					wp[axisID] = key[i]
				}
				m["worst_highlight_pose"] = wp
			}
			if gazeErr > opts.Tolerance {
				record(side+"_highlight_tracking", key, highlight)
			}
			for _, meshID := range []string{iris, highlight} {
				maskIDs, _ := asStringSlice(meshes[meshID]["mask_ids"])
				if len(maskIDs) != 1 || maskIDs[0] != mask {
					record(side+"_wrong_mask", key, meshID)
				}
				if opts.RequireClosedOpacity && key[openIdx] == 0 {
					op, _ := asFloat64(meshes[meshID]["opacity"])
					if op != 0 {
						record(side+"_nonzero_closed_opacity", key, meshID)
					}
				}
			}
			dirs := [2]float64{1, -1}
			for index, direction := range dirs {
				val := key[index]
				axisID := ids[index]
				axis := axes[axisID]
				originKey := key
				originKey[index] = axis.Default
				dx, dy, err := MeanShift(poses[originKey][iris], meshes[iris])
				if err != nil {
					return nil, err
				}
				delta := dx
				if index == 1 {
					delta = dy
				}
				if val == axis.Minimum || val == axis.Maximum {
					sign := 1.0
					if val < axis.Default {
						sign = -1.0
					}
					if delta*direction*sign < opts.MinimumGaze {
						record(side+"_"+axisID+"_endpoint", key, iris)
					}
				} else {
					aSamples := sortedSamples[axisID]
					pos := 0
					for i, sv := range aSamples {
						if sv == val {
							pos = i
							break
						}
					}
					prevKey := key
					prevKey[index] = aSamples[pos-1]
					nextKey := key
					nextKey[index] = aSamples[pos+1]
					bx, by, err := MeanShift(meshes[iris], poses[prevKey][iris])
					if err != nil {
						return nil, err
					}
					ax, ay, err := MeanShift(meshes[iris], poses[nextKey][iris])
					if err != nil {
						return nil, err
					}
					before, after := bx*direction, ax*direction
					if index == 1 {
						before, after = by*direction, ay*direction
					}
					if before > opts.Tolerance || after < -opts.Tolerance {
						record(side+"_"+axisID+"_reversal", key, iris)
					}
				}
			}

			openSamples := sortedSamples[ids[openIdx]]
			if key[openIdx] == openSamples[0] {
				heights := make([]float64, len(openSamples))
				for i, v := range openSamples {
					bk := key
					bk[openIdx] = v
					h, err := MaskHeight(poses[bk][mask])
					if err != nil {
						return nil, err
					}
					heights[i] = h
				}
				for i := 0; i < len(heights)-1; i++ {
					if heights[i] >= heights[i+1] {
						record(side+"_mask_does_not_narrow", key, mask)
						break
					}
				}
			}
		}
	}

	for _, side := range sides {
		m := measurements[side]
		if m["max_iris_gaze_displacement_px"].(float64) < opts.MinimumGaze {
			m["highlight_tracking_status"] = "unverified_iris_stationary"
		} else if _, hasDrift := issues[side+"_highlight_tracking"]; hasDrift {
			m["highlight_tracking_status"] = "drift_detected"
		} else {
			m["highlight_tracking_status"] = "within_tolerance"
		}
	}

	axisSamples := make(map[string][]float64, 5)
	for _, id := range ids {
		axisSamples[id] = axes[id].Samples
	}
	status := "fail"
	if len(issues) == 0 {
		status = "pass"
	}
	return map[string]any{
		"status":                 status,
		"model_sha256":           data["model_sha256"],
		"pose_count":             len(poses),
		"axis_samples":           axisSamples,
		"mesh_count":             len(baseline),
		"tracking_tolerance_px":  opts.Tolerance,
		"minimum_gaze_px":        opts.MinimumGaze,
		"require_closed_opacity": opts.RequireClosedOpacity,
		"eyes":                   measurements,
		"sway": map[string]any{
			"artmesh":                      swayMesh,
			"endpoint_max_displacements_px": swayExtents,
		},
		"issues": issues,
		"scope":  "Cubism Core geometry and mask bindings",
	}, nil
}

// CheckGazeFile reads gridPath, optionally verifies its model_sha256 against modelPath, and runs CheckGaze.
func CheckGazeFile(gridPath, modelPath string, eyes map[string][3]string, swayParameter, swayMesh string, opts GazeOptions) (map[string]any, error) {
	raw, err := os.ReadFile(gridPath)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	if modelPath != "" {
		modelBytes, err := os.ReadFile(modelPath)
		if err != nil {
			return nil, err
		}
		want, _ := asString(data["model_sha256"])
		if sha256Hex(modelBytes) != want {
			return nil, errors.New("pose grid belongs to a different .moc3")
		}
	}
	return CheckGaze(data, eyes, swayParameter, swayMesh, opts)
}
