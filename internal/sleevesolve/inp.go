package sleevesolve

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// INPRequest configures solving a sleeve deform binding directly inside an Inochi2D .inp file.
type INPRequest struct {
	ParamName       string      `json:"param_name"`
	SleeveNode      string      `json:"sleeve_node"`
	CuffReverseNode string      `json:"cuff_reverse_node,omitempty"`
	FoldNode        string      `json:"fold_node,omitempty"`
	HideFold        bool        `json:"hide_fold,omitempty"`
	ArmRootNode     string      `json:"arm_root_node"`
	ElbowNode       string      `json:"elbow_node"`
	WristNode       string      `json:"wrist_node"`
	CuffRestCenter  *[2]float64 `json:"cuff_rest_center,omitempty"`
	Config          Config      `json:"config,omitempty"`
}

// INPReport summarizes the .inp MAP sleeve solve results.
type INPReport struct {
	ParamName             string           `json:"param_name"`
	SleeveNode            string           `json:"sleeve_node"`
	CuffReverseNode       string           `json:"cuff_reverse_node,omitempty"`
	FoldNodeHidden        string           `json:"fold_node_hidden,omitempty"`
	KeyframeCount         int              `json:"keyframe_count"`
	VertexCount           int              `json:"vertex_count"`
	MinAreaRatio          float64          `json:"min_area_ratio"`
	MinSubstepAreaRatio   float64          `json:"min_substep_area_ratio"`
	ZeroInversionVerified bool             `json:"zero_inversion_verified"`
	FinalBendAngleDeg     float64          `json:"final_bend_angle_deg"`
	FinalCurvature        CurvatureMetrics `json:"final_curvature"`
	FinalEnergy           EnergyBreakdown  `json:"final_energy"`
}

type nodeRef struct {
	uuid uint32
	obj  map[string]any
}

// SolveINP parses a stock Inochi2D .inp file, solves the sleeve (and optional cuff-reverse)
// deform bindings along req.ParamName using the unified MAP curvature law, and returns the
// updated .inp bytes with textures and extension tail preserved byte-for-byte.
func SolveINP(inpBytes []byte, req INPRequest) ([]byte, *INPReport, error) {
	if req.ParamName == "" || req.SleeveNode == "" || req.ArmRootNode == "" || req.ElbowNode == "" || req.WristNode == "" {
		return nil, nil, errors.New("sleevesolve: param_name, sleeve_node, arm_root_node, elbow_node, and wrist_node are required")
	}
	if len(inpBytes) < 20 || string(inpBytes[:8]) != "TRNSRTS\x00" {
		return nil, nil, errors.New("sleevesolve: invalid INP signature (expected TRNSRTS\\0)")
	}
	jLen := int(binary.BigEndian.Uint32(inpBytes[8:12]))
	jEnd := 12 + jLen
	if jEnd > len(inpBytes)-8 || string(inpBytes[jEnd:jEnd+8]) != "TEX_SECT" {
		return nil, nil, errors.New("sleevesolve: invalid INP JSON or missing TEX_SECT")
	}
	tail := inpBytes[jEnd:]

	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(inpBytes[12:jEnd]))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("sleevesolve: parse puppet JSON: %w", err)
	}

	rootNode, ok := doc["nodes"].(map[string]any)
	if !ok {
		return nil, nil, errors.New("sleevesolve: missing root nodes object in INP")
	}
	byName := make(map[string]nodeRef)
	indexNodes(rootNode, byName)

	sleeveRef, ok := byName[req.SleeveNode]
	if !ok {
		return nil, nil, fmt.Errorf("sleevesolve: sleeve node %q not found", req.SleeveNode)
	}
	armRef, ok := byName[req.ArmRootNode]
	if !ok {
		return nil, nil, fmt.Errorf("sleevesolve: arm_root node %q not found", req.ArmRootNode)
	}
	elbowRef, ok := byName[req.ElbowNode]
	if !ok {
		return nil, nil, fmt.Errorf("sleevesolve: elbow node %q not found", req.ElbowNode)
	}
	wristRef, ok := byName[req.WristNode]
	if !ok {
		return nil, nil, fmt.Errorf("sleevesolve: wrist node %q not found", req.WristNode)
	}

	sleeveMesh, err := extractMesh(sleeveRef.obj)
	if err != nil {
		return nil, nil, fmt.Errorf("sleevesolve: sleeve node %q: %w", req.SleeveNode, err)
	}

	elRest, err := nodeTransXY(elbowRef.obj)
	if err != nil {
		return nil, nil, fmt.Errorf("sleevesolve: elbow %q: %w", req.ElbowNode, err)
	}
	wrRest, err := nodeTransXY(wristRef.obj)
	if err != nil {
		return nil, nil, fmt.Errorf("sleevesolve: wrist %q: %w", req.WristNode, err)
	}
	armRotRest := nodeRotZ(armRef.obj)
	elRotRest := nodeRotZ(elbowRef.obj)
	armSXRest, armSYRest := nodeScaleXY(armRef.obj)

	params, _ := doc["param"].([]any)
	var targetParam map[string]any
	for _, rp := range params {
		pm, ok := rp.(map[string]any)
		if !ok {
			continue
		}
		if name, _ := pm["name"].(string); name == req.ParamName {
			targetParam = pm
			break
		}
	}
	if targetParam == nil {
		return nil, nil, fmt.Errorf("sleevesolve: parameter %q not found", req.ParamName)
	}
	axes := extractAxesX(targetParam)
	if len(axes) < 2 {
		return nil, nil, fmt.Errorf("sleevesolve: parameter %q has fewer than 2 axis points", req.ParamName)
	}
	nKF := len(axes)

	// Extract ArmRoot/Elbow/Wrist keyframe transforms along targetParam.
	arRZ := evalBinding1D(targetParam, armRef.uuid, "transform.r.z", nKF, 0.0)
	arSX := evalBinding1D(targetParam, armRef.uuid, "transform.s.x", nKF, 1.0)
	arSY := evalBinding1D(targetParam, armRef.uuid, "transform.s.y", nKF, 1.0)
	elTX := evalBinding1D(targetParam, elbowRef.uuid, "transform.t.x", nKF, 0.0)
	elTY := evalBinding1D(targetParam, elbowRef.uuid, "transform.t.y", nKF, 0.0)
	elRZ := evalBinding1D(targetParam, elbowRef.uuid, "transform.r.z", nKF, 0.0)
	elSX := evalBinding1D(targetParam, elbowRef.uuid, "transform.s.x", nKF, 1.0)
	elSY := evalBinding1D(targetParam, elbowRef.uuid, "transform.s.y", nKF, 1.0)
	wrTX := evalBinding1D(targetParam, wristRef.uuid, "transform.t.x", nKF, 0.0)
	wrTY := evalBinding1D(targetParam, wristRef.uuid, "transform.t.y", nKF, 0.0)
	_ = armSYRest

	poses := make([]ArmPose, nKF)
	for k := 0; k < nKF; k++ {
		elPos := [2]float64{elRest[0] + elTX[k], elRest[1] + elTY[k]}
		erz := elRotRest + elRZ[k]
		ce, se := math.Cos(erz), math.Sin(erz)
		wx := (wrRest[0] + wrTX[k]) * elSX[k]
		wy := (wrRest[1] + wrTY[k]) * elSY[k]
		wrPos := [2]float64{
			elPos[0] + ce*wx - se*wy,
			elPos[1] + se*wx + ce*wy,
		}
		prog := axes[k]
		if axes[nKF-1] > axes[0] {
			prog = (axes[k] - axes[0]) / (axes[nKF-1] - axes[0])
		}
		armSc := armSXRest * 0.5 * (arSX[k] + arSY[k])
		poses[k] = ArmPose{
			ElbowPos:      elPos,
			WristPos:      wrPos,
			Progress:      prog,
			ArmRootRotRad: armRotRest + arRZ[k],
			ArmRootScale:  armSc,
		}
	}

	cfg := req.Config.withDefaults()
	solver, err := NewSolver(sleeveMesh, elRest, req.CuffRestCenter, cfg)
	if err != nil {
		return nil, nil, err
	}
	seqRes, err := solver.SolveSequence(poses)
	if err != nil {
		return nil, nil, err
	}

	sleeveDeformVals := make([]any, nKF)
	for k := 0; k < nKF; k++ {
		row := make([]any, solver.nV)
		for vi := 0; vi < solver.nV; vi++ {
			d := seqRes.Frames[k].Deltas[vi]
			row[vi] = []float64{d[0], d[1]}
		}
		sleeveDeformVals[k] = []any{row}
	}
	setBinding1D(targetParam, sleeveRef.uuid, "deform", sleeveDeformVals, "Linear", nKF)

	appliedCuff := ""
	if req.CuffReverseNode != "" {
		cuffRef, ok := byName[req.CuffReverseNode]
		if !ok {
			return nil, nil, fmt.Errorf("sleevesolve: cuff_reverse node %q not found", req.CuffReverseNode)
		}
		cuffMesh, err := extractMesh(cuffRef.obj)
		if err != nil {
			return nil, nil, fmt.Errorf("sleevesolve: cuff_reverse node %q: %w", req.CuffReverseNode, err)
		}
		cuffDeformVals := make([]any, nKF)
		for k := 0; k < nKF; k++ {
			var ds [][2]float64
			if k == 0 {
				ds = make([][2]float64, len(cuffMesh.Verts)/2)
			} else {
				ds = ComputeRigidCuffDeltas(cuffMesh.Verts, elRest, solver.cuffRestCenter, poses[k], cfg)
			}
			row := make([]any, len(ds))
			for vi, d := range ds {
				row[vi] = []float64{d[0], d[1]}
			}
			cuffDeformVals[k] = []any{row}
		}
		setBinding1D(targetParam, cuffRef.uuid, "deform", cuffDeformVals, "Linear", nKF)
		appliedCuff = req.CuffReverseNode
	}

	hiddenFold := ""
	if req.FoldNode != "" && req.HideFold {
		if foldRef, ok := byName[req.FoldNode]; ok {
			opVals := make([]any, nKF)
			for k := 0; k < nKF; k++ {
				opVals[k] = []float64{0.0}
			}
			setBinding1D(targetParam, foldRef.uuid, "opacity", opVals, "Nearest", nKF)
			hiddenFold = req.FoldNode
		}
	}

	newJSON, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("sleevesolve: marshal puppet JSON: %w", err)
	}
	out := make([]byte, 12+len(newJSON)+len(tail))
	copy(out[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(out[8:12], uint32(len(newJSON)))
	copy(out[12:12+len(newJSON)], newJSON)
	copy(out[12+len(newJSON):], tail)

	last := seqRes.Frames[nKF-1]
	return out, &INPReport{
		ParamName:             req.ParamName,
		SleeveNode:            req.SleeveNode,
		CuffReverseNode:       appliedCuff,
		FoldNodeHidden:        hiddenFold,
		KeyframeCount:         nKF,
		VertexCount:           solver.nV,
		MinAreaRatio:          round3(seqRes.MinAreaRatio),
		MinSubstepAreaRatio:   round3(seqRes.MinSubstepAreaRatio),
		ZeroInversionVerified: seqRes.ZeroInversionVerified,
		FinalBendAngleDeg:     round3(last.Curvature.BendAngleDeg),
		FinalCurvature:        last.Curvature,
		FinalEnergy:           last.Energy,
	}, nil
}

func indexNodes(node map[string]any, out map[string]nodeRef) {
	name, _ := node["name"].(string)
	if uid, ok := toUint32(node["uuid"]); ok && name != "" {
		out[name] = nodeRef{uuid: uid, obj: node}
	}
	children, _ := node["children"].([]any)
	for _, ch := range children {
		if cm, ok := ch.(map[string]any); ok {
			indexNodes(cm, out)
		}
	}
}

func extractMesh(node map[string]any) (Mesh, error) {
	m, ok := node["mesh"].(map[string]any)
	if !ok {
		return Mesh{}, errors.New("missing mesh object")
	}
	rv, _ := m["verts"].([]any)
	ri, _ := m["indices"].([]any)
	verts := make([]float64, len(rv))
	for i, x := range rv {
		v, ok := toFloat(x)
		if !ok {
			return Mesh{}, fmt.Errorf("invalid vertex float at %d", i)
		}
		verts[i] = v
	}
	indices := make([]int, len(ri))
	for i, x := range ri {
		v, ok := toFloat(x)
		if !ok {
			return Mesh{}, fmt.Errorf("invalid index at %d", i)
		}
		indices[i] = int(math.Round(v))
	}
	return Mesh{Verts: verts, Indices: indices}, nil
}

func nodeTransXY(node map[string]any) ([2]float64, error) {
	tr, ok := node["transform"].(map[string]any)
	if !ok {
		return [2]float64{}, errors.New("missing transform")
	}
	arr, _ := tr["trans"].([]any)
	if len(arr) < 2 {
		return [2]float64{}, errors.New("transform.trans must have >=2 values")
	}
	x, _ := toFloat(arr[0])
	y, _ := toFloat(arr[1])
	return [2]float64{x, y}, nil
}

func nodeRotZ(node map[string]any) float64 {
	tr, ok := node["transform"].(map[string]any)
	if !ok {
		return 0
	}
	arr, _ := tr["rot"].([]any)
	if len(arr) < 3 {
		return 0
	}
	z, _ := toFloat(arr[2])
	return z
}

func nodeScaleXY(node map[string]any) (float64, float64) {
	tr, ok := node["transform"].(map[string]any)
	if !ok {
		return 1, 1
	}
	arr, _ := tr["scale"].([]any)
	if len(arr) < 2 {
		return 1, 1
	}
	sx, ok1 := toFloat(arr[0])
	sy, ok2 := toFloat(arr[1])
	if !ok1 || sx == 0 {
		sx = 1
	}
	if !ok2 || sy == 0 {
		sy = 1
	}
	return sx, sy
}

func extractAxesX(param map[string]any) []float64 {
	axes, _ := param["axis_points"].([]any)
	if len(axes) == 0 {
		return nil
	}
	row, _ := axes[0].([]any)
	out := make([]float64, len(row))
	for i, rv := range row {
		out[i], _ = toFloat(rv)
	}
	return out
}

func evalBinding1D(param map[string]any, nodeUUID uint32, propName string, nKF int, defVal float64) []float64 {
	out := make([]float64, nKF)
	for i := range out {
		out[i] = defVal
	}
	bindings, _ := param["bindings"].([]any)
	for _, rb := range bindings {
		bm, ok := rb.(map[string]any)
		if !ok {
			continue
		}
		uid, ok := toUint32(bm["node"])
		pn, _ := bm["param_name"].(string)
		if !ok || uid != nodeUUID || pn != propName {
			continue
		}
		vals, _ := bm["values"].([]any)
		for k := 0; k < nKF && k < len(vals); k++ {
			row, _ := vals[k].([]any)
			if len(row) > 0 {
				if v, ok := toFloat(row[0]); ok {
					out[k] = v
				}
			}
		}
		return out
	}
	return out
}

func setBinding1D(param map[string]any, nodeUUID uint32, propName string, values []any, interp string, nKF int) {
	isSet := make([]any, nKF)
	for k := 0; k < nKF; k++ {
		isSet[k] = []bool{true}
	}
	bindings, _ := param["bindings"].([]any)
	for _, rb := range bindings {
		bm, ok := rb.(map[string]any)
		if !ok {
			continue
		}
		uid, ok := toUint32(bm["node"])
		pn, _ := bm["param_name"].(string)
		if ok && uid == nodeUUID && pn == propName {
			bm["values"] = values
			bm["isSet"] = isSet
			bm["interpolate_mode"] = interp
			return
		}
	}
	bindings = append(bindings, map[string]any{
		"node":             nodeUUID,
		"param_name":       propName,
		"values":           values,
		"isSet":            isSet,
		"interpolate_mode": interp,
	})
	param["bindings"] = bindings
}

func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case uint32:
		return float64(t), true
	default:
		return 0, false
	}
}

func toUint32(v any) (uint32, bool) {
	switch t := v.(type) {
	case json.Number:
		i, err := t.Int64()
		if err != nil || i < 0 || i > math.MaxUint32 {
			return 0, false
		}
		return uint32(i), true
	case float64:
		if t < 0 || t > math.MaxUint32 {
			return 0, false
		}
		return uint32(math.Round(t)), true
	case uint32:
		return t, true
	case int:
		if t < 0 {
			return 0, false
		}
		return uint32(t), true
	default:
		return 0, false
	}
}
