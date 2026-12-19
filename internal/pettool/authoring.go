package pettool

import (
	"errors"
	"math"
	"slices"
	"sort"
)

// AccessoryInfo summarizes the accessory swing parameter and tap action
// created by AccessoryTemplate.
type AccessoryInfo struct {
	ParameterID string     `json:"parameter_id"`
	Parameter   string     `json:"parameter"`
	Action      string     `json:"action"`
	Support     string     `json:"support"`
	Ornament    string     `json:"ornament"`
	Anchor      [2]float64 `json:"anchor"`
	AmplitudePx float64    `json:"amplitude_px"`
}

// AccessoryOptions configures AccessoryTemplate. Zero Strength defaults to 0.08.
type AccessoryOptions struct {
	Strength float64
	Mirror   bool
}

func crop(rig Rig, part string) ([2]float64, error) {
	rest, ok := asObj(rig["rest_v1"])
	if !ok {
		return [2]float64{}, errors.New("pettool: rig has no rest_v1")
	}
	entry, ok := asObj(rest[part])
	if !ok {
		return [2]float64{}, errors.New("pettool: part missing from rest_v1")
	}
	box, ok := asList(entry["crop_xyxy_px"])
	if !ok || len(box) != 4 {
		return [2]float64{}, errors.New("Invalid registered crop")
	}
	var c [4]float64
	for i := range c {
		v, ok := asNum(box[i])
		if !ok {
			return [2]float64{}, errors.New("Invalid registered crop")
		}
		c[i] = v
	}
	if c[2] <= c[0] || c[3] <= c[1] {
		return [2]float64{}, errors.New("Invalid registered crop")
	}
	return [2]float64{c[2] - c[0], c[3] - c[1]}, nil
}

// AccessoryTemplate mirrors pet_authoring.accessory_template: attach a hanging
// ornament to a support part and add a quadratic swing deformation parameter
// plus a damped-return tap action.
func AccessoryTemplate(source Rig, parts map[string]string, anchor [2]float64, opt AccessoryOptions) (Rig, AccessoryInfo, error) {
	strength := opt.Strength
	if strength == 0 {
		strength = 0.08
	}
	base, okBase := parts["support"]
	tip, okTip := parts["ornament"]
	if len(parts) != 2 || !okBase || !okTip || !(0 < strength && strength <= 0.35) {
		return nil, AccessoryInfo{}, errors.New("Map support and ornament, with strength in (0, 0.35]")
	}
	tipSize, err := crop(source, tip)
	if err != nil {
		return nil, AccessoryInfo{}, err
	}
	baseSize, err := crop(source, base)
	if err != nil {
		return nil, AccessoryInfo{}, err
	}
	point := anchor
	if opt.Mirror {
		point[0] = 1 - anchor[0]
	}
	travel := min(1000.0, max(12.0, max(baseSize[0], baseSize[1])*0.2))
	rig, err := AttachPart(source, base, tip, point, travel)
	if err != nil {
		return nil, AccessoryInfo{}, err
	}
	mesh, err := partMesh(rig, tip)
	if err != nil {
		return nil, AccessoryInfo{}, err
	}
	xy := mesh.points()
	if len(xy) == 0 {
		return nil, AccessoryInfo{}, errors.New("Ornament needs vertical extent")
	}
	low, high := xy[0][1], xy[0][1]
	for _, p := range xy[1:] {
		if p[1] < low {
			low = p[1]
		}
		if p[1] > high {
			high = p[1]
		}
	}
	if high <= low {
		return nil, AccessoryInfo{}, errors.New("Ornament needs vertical extent")
	}
	uid := uuid5("dezirobroso/hanging-ornament/" + tip)
	actionID := "swing-" + uid
	params, err := parameters(rig)
	if err != nil {
		return nil, AccessoryInfo{}, err
	}
	for _, p := range params {
		if str(p, "id") == uid {
			return nil, AccessoryInfo{}, errors.New("This accessory already has a swing. Edit its existing keys.")
		}
	}
	for _, a := range objects(rig["actions"]) {
		if str(a, "id") == actionID {
			return nil, AccessoryInfo{}, errors.New("This accessory already has a swing. Edit its existing keys.")
		}
	}
	meshes := setDefaultObj(rig, "meshes")
	if _, exists := meshes[tip]; !exists {
		meshes[tip] = map[string]any{"columns": 2.0, "rows": 2.0}
		delete(rig, "rest_v1")
	}
	sign := 1.0
	if opt.Mirror {
		sign = -1.0
	}
	amplitude := min(tipSize[0], tipSize[1]) * strength * sign
	offsets := make([]any, 0, 3)
	for _, side := range [3]float64{-1, 0, 1} {
		row := make([]any, len(xy))
		for i, p := range xy {
			r := (p[1] - low) / (high - low)
			row[i] = []any{side * amplitude * r * r, 0.0}
		}
		offsets = append(offsets, row)
	}
	name := "Swing-" + uid[:12]
	paramList, _ := asList(rig["parameters"])
	rig["parameters"] = append(paramList, map[string]any{
		"id":           uid,
		"name":         name,
		"keys":         []any{-1.0, 0.0, 1.0},
		"deformations": []any{map[string]any{"part_id": tip, "offsets_xy_px": offsets}},
	})
	actionKeys := []any{
		[]any{0.0, 0.0},
		[]any{0.18, -0.32},
		[]any{0.42, 1.0},
		[]any{0.72, -0.6},
		[]any{0.99, 0.32},
		[]any{1.23, -0.12},
		[]any{1.5, 0.0},
	}
	actions, _ := asList(rig["actions"])
	rig["actions"] = append(actions, map[string]any{
		"id":       actionID,
		"trigger":  "tap",
		"duration": 1.5,
		"priority": 15.0,
		"fade":     0.08,
		"tracks": []any{
			map[string]any{"parameter": uid, "mode": "replace", "keys": actionKeys},
		},
	})
	info := AccessoryInfo{
		ParameterID: uid,
		Parameter:   name,
		Action:      actionID,
		Support:     base,
		Ornament:    tip,
		Anchor:      point,
		AmplitudePx: amplitude,
	}
	return rig, info, nil
}

func sub2(a, b [2]float64) [2]float64 { return [2]float64{a[0] - b[0], a[1] - b[1]} }
func cross2(a, b [2]float64) float64  { return a[0]*b[1] - a[1]*b[0] }

// SafeFactor mirrors pet_authoring._safe_factor: return the largest scale
// factor in [0, 1] keeping every pairwise interpolated triangle signed-area
// coefficient at or above floor across all key intervals / bilinear cells.
func SafeFactor(mesh Topology, size [2]float64, keys Keys, ny int, floor float64) (float64, error) {
	if ny <= 0 {
		return 0, errors.New("Invalid or oversized repair grid")
	}
	n := mesh.vertexCount()
	vertices := make([][2]float64, n)
	for i := 0; i < n; i++ {
		vertices[i] = [2]float64{mesh.XY[2*i] * size[0], mesh.XY[2*i+1] * size[1]}
	}
	ids := mesh.Indices
	nx := len(keys) / ny
	if nx < 2 || len(keys) != nx*ny || (len(ids)/3)*len(keys) > 500_000 {
		return 0, errors.New("Invalid or oversized repair grid")
	}
	limit := 1.0
	type edgePair struct {
		e, f [2]float64
	}
	edges := make([]edgePair, len(keys))
	var cellBuf [4]int
	for pos := 0; pos+2 < len(ids); pos += 3 {
		a, b, c := ids[pos], ids[pos+1], ids[pos+2]
		u := sub2(vertices[b], vertices[a])
		v := sub2(vertices[c], vertices[a])
		area := cross2(u, v)
		if area == 0 {
			return 0, errors.New("Degenerate rest triangle cannot be repaired with offsets")
		}
		for ki, row := range keys {
			if a >= len(row) || b >= len(row) || c >= len(row) {
				return 0, errors.New("pettool: offsets do not cover the mesh vertices")
			}
			edges[ki] = edgePair{sub2(row[b], row[a]), sub2(row[c], row[a])}
		}
		ySteps := max(1, ny-1)
		for x := 0; x < nx-1; x++ {
			for y := 0; y < ySteps; y++ {
				start := x*ny + y
				cell := cellBuf[:2]
				cell[0], cell[1] = start, start+ny
				if ny > 1 {
					cell = cellBuf[:4]
					cell[2], cell[3] = start+1, start+ny+1
				}
				for ci := 0; ci < len(cell); ci++ {
					i := cell[ci]
					e, f := edges[i].e, edges[i].f
					for cj := ci; cj < len(cell); cj++ {
						j := cell[cj]
						g, h := edges[j].e, edges[j].f
						linear := (cross2(e, v) + cross2(u, f) + cross2(g, v) + cross2(u, h)) / (2 * area)
						quad := (cross2(e, h) + cross2(g, f)) / (2 * area)
						if math.IsNaN(linear) || math.IsInf(linear, 0) || math.IsNaN(quad) || math.IsInf(quad, 0) {
							return 0, errors.New("Non-finite mesh coefficients")
						}
						end := limit
						if quad > 0 && linear < 0 {
							if vertex := -linear / (2 * quad); vertex < end {
								end = vertex
							}
						}
						if 1+end*(linear+end*quad) >= floor {
							continue
						}
						lo, hi := 0.0, end
						for iter := 0; iter < 30; iter++ {
							mid := (lo + hi) / 2
							if 1+mid*(linear+mid*quad) >= floor {
								lo = mid
							} else {
								hi = mid
							}
						}
						limit = lo
					}
				}
			}
		}
	}
	return limit, nil
}

// AuditFinding mirrors one entry in a rig-audit report's "examples" array.
type AuditFinding struct {
	Parameter       string  `json:"parameter"`
	NodeID          int     `json:"node_id"`
	Triangle        int     `json:"triangle"`
	AxisPosition    float64 `json:"axis_position"`
	AxisPositionY   float64 `json:"axis_position_y"`
	SignedAreaRatio float64 `json:"signed_area_ratio"`
}

// AuditReport is the subset of a rig-audit JSON report consumed by RepairFolds.
type AuditReport struct {
	Examples []AuditFinding `json:"examples"`
}

// VertexFix records one outlier vertex replaced by its one-ring median.
type VertexFix struct {
	Key        int        `json:"key"`
	Vertex     int        `json:"vertex"`
	OffsetXYPx [2]float64 `json:"offset_xy_px"`
}

// RepairChange describes one parameter/part pair repaired by RepairFolds.
type RepairChange struct {
	PartID            string      `json:"part_id"`
	ParameterID       string      `json:"parameter_id"`
	Factor            float64     `json:"factor"`
	Method            string      `json:"method"`
	Vertices          []VertexFix `json:"vertices"`
	Triangle          int         `json:"triangle"`
	OriginalRatio     float64     `json:"original_ratio"`
	MinimumLocalRatio float64     `json:"minimum_local_ratio"`
	Sample            int         `json:"sample"`
}

// RepairSkip describes a finding skipped by RepairFolds.
type RepairSkip struct {
	ParameterID string `json:"parameter_id"`
	Reason      string `json:"reason"`
}

// RepairPose is one verification pose produced by RepairFolds.
type RepairPose struct {
	Pose map[string][2]float64 `json:"pose"`
}

func medianFloat(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	slices.Sort(cp)
	m := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[m]
	}
	return (cp[m-1] + cp[m]) / 2
}

func localCandidate(mesh Topology, size [2]float64, keys Keys, ny int, floor float64, findings []AuditFinding) (Keys, []VertexFix, error) {
	if len(keys) == 0 {
		return nil, nil, nil
	}
	ids := mesh.Indices
	nVerts := len(keys[0])
	adj := make([][]int, nVerts)
	seen := make([]map[int]struct{}, nVerts)
	for i := 0; i+2 < len(ids); i += 3 {
		tri := [3]int{ids[i], ids[i+1], ids[i+2]}
		for _, j := range tri {
			if seen[j] == nil {
				seen[j] = make(map[int]struct{})
			}
			for _, k := range tri {
				if k != j {
					if _, ok := seen[j][k]; !ok {
						seen[j][k] = struct{}{}
						adj[j] = append(adj[j], k)
					}
				}
			}
		}
	}
	type fixKey struct {
		key, vertex int
	}
	fixes := make(map[fixKey][2]float64)
	var xs, ys []float64
	for _, f := range findings {
		start := f.Triangle * 3
		if start < 0 || start+2 >= len(ids) {
			continue
		}
		corners := [3]int{ids[start], ids[start+1], ids[start+2]}
		hasBest := false
		bestErr := 0.0
		var bestKey, bestVert int
		var bestRef [2]float64
		for keyNo, key := range keys {
			for _, j := range corners {
				xs = xs[:0]
				ys = ys[:0]
				for _, k := range adj[j] {
					xs = append(xs, key[k][0])
					ys = append(ys, key[k][1])
				}
				ref := [2]float64{medianFloat(xs), medianFloat(ys)}
				d := sub2(key[j], ref)
				errDist := math.Hypot(d[0], d[1])
				if !hasBest || errDist > bestErr {
					hasBest = true
					bestErr = errDist
					bestKey = keyNo
					bestVert = j
					bestRef = ref
				}
			}
		}
		if hasBest && bestErr > 0 {
			fixes[fixKey{bestKey, bestVert}] = bestRef
		}
	}
	if len(fixes) == 0 {
		return nil, nil, nil
	}
	candidate := keys.clone()
	for fk, ref := range fixes {
		candidate[fk.key][fk.vertex] = ref
	}
	factor, err := SafeFactor(mesh, size, candidate, ny, floor)
	if err != nil {
		return nil, nil, err
	}
	if factor == 1 {
		out := make([]VertexFix, 0, len(fixes))
		for fk, ref := range fixes {
			out = append(out, VertexFix{Key: fk.key, Vertex: fk.vertex, OffsetXYPx: ref})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Key != out[j].Key {
				return out[i].Key < out[j].Key
			}
			return out[i].Vertex < out[j].Vertex
		})
		return candidate, out, nil
	}
	return nil, nil, nil
}

func axisList(v any, fallback []float64) []float64 {
	raw, ok := asList(v)
	if !ok || len(raw) == 0 {
		return fallback
	}
	out := make([]float64, 0, len(raw))
	for _, x := range raw {
		if f, ok := asNum(x); ok {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

// RepairFolds mirrors pet_authoring.repair_folds: conservatively repair
// confirmed fold findings without touching cloth bases, UVs, or the source rig.
// Pass floor <= 0 only when wanting the default 0.08? No — to preserve exact
// NaN/range validation parity with Python, RepairFolds validates floor in
// [0.01, 0.5] directly; use DefaultRepairFloor (0.08) for the default.
const DefaultRepairFloor = 0.08

func RepairFolds(source Rig, audit AuditReport, partIDs map[int]string, floor float64) (Rig, []RepairChange, []RepairSkip, []RepairPose, error) {
	if !(0.01 <= floor && floor <= 0.5) {
		return nil, nil, nil, nil, errors.New("Use a minimum signed area ratio from 0.01 to 0.5")
	}
	rig := cloneRig(source)
	paramsList, err := parameters(rig)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	paramsByName := make(map[string]map[string]any, len(paramsList))
	namesByID := make(map[string]string, len(paramsList))
	for _, p := range paramsList {
		name := str(p, "name")
		paramsByName[name] = p
		if id := str(p, "id"); id != "" {
			namesByID[id] = name
		}
	}
	changed := []RepairChange{}
	skipped := []RepairSkip{}
	poses := []RepairPose{}
	type pair struct{ part, paramID string }
	seen := make(map[pair]struct{})

	for _, finding := range audit.Examples {
		part, ok := partIDs[finding.NodeID]
		if !ok {
			return nil, nil, nil, nil, errors.New("pettool: unknown node_id in audit finding")
		}
		p, ok := paramsByName[finding.Parameter]
		if !ok {
			return nil, nil, nil, nil, errors.New("pettool: unknown parameter in audit finding")
		}
		pid := str(p, "id")
		id := pair{part, pid}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if str(p, "pet_role") == "ClothVertex" {
			skipped = append(skipped, RepairSkip{ParameterID: pid, Reason: "physics basis"})
			continue
		}
		var field map[string]any
		for _, d := range deformations(p) {
			if str(d, "part_id") == part {
				field = d
				break
			}
		}
		if field == nil {
			return nil, nil, nil, nil, errors.New("pettool: parameter has no deformation for part")
		}
		keys, err := decodeKeys(field["offsets_xy_px"])
		if err != nil {
			return nil, nil, nil, nil, err
		}
		ys := axisList(p["keys_y"], []float64{0})
		xs := axisList(p["keys"], []float64{-1, 0, 1})
		mesh, err := partMesh(rig, part)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		size, err := crop(rig, part)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		factor, err := SafeFactor(mesh, size, keys, len(ys), floor)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if !(0 < factor && factor < 1) {
			skipped = append(skipped, RepairSkip{ParameterID: pid, Reason: "unresolved rest or key mismatch"})
			continue
		}
		var matching []AuditFinding
		for _, item := range audit.Examples {
			if item.NodeID == finding.NodeID && item.Parameter == str(p, "name") {
				matching = append(matching, item)
			}
		}
		candidate, vertices, err := localCandidate(mesh, size, keys, len(ys), floor, matching)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		method := "reduce_field"
		if candidate != nil {
			field["offsets_xy_px"] = candidate.generic()
			factor = 1.0
			method = "local_median"
		} else {
			scaled := keys.clone()
			for ki := range scaled {
				for vi := range scaled[ki] {
					scaled[ki][vi][0] *= factor
					scaled[ki][vi][1] *= factor
				}
			}
			field["offsets_xy_px"] = scaled.generic()
			vertices = []VertexFix{}
		}
		x := xs[0] + finding.AxisPosition*(xs[len(xs)-1]-xs[0])
		y := ys[0] + finding.AxisPositionY*(ys[len(ys)-1]-ys[0])
		var rule map[string]any
		for _, c := range objects(rig["correctives"]) {
			if str(c, "target") == pid {
				rule = c
				break
			}
		}
		var pose map[string][2]float64
		if rule != nil {
			pose = map[string][2]float64{
				namesByID[str(rule, "x")]: {x, 0},
				namesByID[str(rule, "y")]: {y, 0},
			}
		} else {
			pose = map[string][2]float64{str(p, "name"): {x, y}}
		}
		poses = append(poses, RepairPose{Pose: pose})
		changed = append(changed, RepairChange{
			PartID:            part,
			ParameterID:       pid,
			Factor:            factor,
			Method:            method,
			Vertices:          vertices,
			Triangle:          finding.Triangle,
			OriginalRatio:     finding.SignedAreaRatio,
			MinimumLocalRatio: floor,
			Sample:            len(poses),
		})
	}
	return rig, changed, skipped, poses, nil
}
