package pettool

import (
	"errors"
	"fmt"
	"math"
)

// Topology is an explicit triangle mesh in normalized crop coordinates.
type Topology struct {
	XY      []float64 `json:"xy"`
	UV      []float64 `json:"uv"`
	Indices []int     `json:"indices"`
}

func (t Topology) vertexCount() int { return len(t.XY) / 2 }

func (t Topology) points() [][2]float64 {
	out := make([][2]float64, len(t.XY)/2)
	for i := range out {
		out[i] = [2]float64{t.XY[2*i], t.XY[2*i+1]}
	}
	return out
}

func (t Topology) generic() map[string]any {
	return map[string]any{"xy": floats(t.XY), "uv": floats(t.UV), "indices": ints(t.Indices)}
}

// GridTopology builds the regular grid mesh used when a part has no explicit
// topology: columns x rows vertices, two triangles per cell.
func GridTopology(columns, rows int) (Topology, error) {
	if columns < 2 || rows < 2 {
		return Topology{}, fmt.Errorf("pettool: mesh grid needs at least 2x2 vertices, got %dx%d", columns, rows)
	}
	if columns*rows > 1<<20 {
		return Topology{}, errors.New("pettool: mesh grid is too large")
	}
	w, h := columns, rows
	xy := make([]float64, 0, 2*w*h)
	tris := make([]int, 0, 6*(w-1)*(h-1))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			xy = append(xy, float64(x)/float64(w-1), float64(y)/float64(h-1))
			if x+1 < w && y+1 < h {
				i := y*w + x
				tris = append(tris, i, i+w, i+1, i+1, i+w, i+w+1)
			}
		}
	}
	return Topology{XY: xy, UV: append([]float64(nil), xy...), Indices: tris}, nil
}

// MeshTopology mirrors pet_rig.mesh_topology for a generic mesh object:
// either {"topology": {...}} or {"columns": w, "rows": h}.
func MeshTopology(mesh map[string]any) (Topology, error) {
	if raw, ok := mesh["topology"]; ok {
		top, ok := asObj(raw)
		if !ok {
			return Topology{}, errors.New("pettool: topology must be an object")
		}
		var t Topology
		var err error
		if t.XY, err = numList(top["xy"], "xy"); err != nil {
			return Topology{}, err
		}
		if t.UV, err = numList(top["uv"], "uv"); err != nil {
			return Topology{}, err
		}
		raw, ok := asList(top["indices"])
		if !ok {
			return Topology{}, errors.New("pettool: topology indices must be a list")
		}
		n := len(t.XY) / 2
		t.Indices = make([]int, len(raw))
		for i, v := range raw {
			j, ok := asInt(v)
			if !ok || j < 0 || j >= n {
				return Topology{}, errors.New("pettool: invalid topology index")
			}
			t.Indices[i] = j
		}
		if len(t.Indices)%3 != 0 || len(t.XY)%2 != 0 || len(t.UV) != len(t.XY) {
			return Topology{}, errors.New("pettool: malformed topology")
		}
		return t, nil
	}
	w, okw := asInt(mesh["columns"])
	h, okh := asInt(mesh["rows"])
	if !okw || !okh {
		return Topology{}, errors.New("pettool: mesh needs columns and rows or a topology")
	}
	return GridTopology(w, h)
}

func numList(v any, name string) ([]float64, error) {
	raw, ok := asList(v)
	if !ok {
		return nil, fmt.Errorf("pettool: topology %s must be a list", name)
	}
	out := make([]float64, len(raw))
	for i, x := range raw {
		f, ok := asNum(x)
		if !ok {
			return nil, fmt.Errorf("pettool: topology %s must be numeric", name)
		}
		out[i] = f
	}
	return out, nil
}

var defaultGrid = map[string]any{"columns": 2.0, "rows": 2.0}

func partMesh(rig Rig, part string) (Topology, error) {
	meshes, _ := asObj(rig["meshes"])
	m, ok := asObj(meshes[part])
	if !ok {
		m = defaultGrid
	}
	return MeshTopology(m)
}

func cross(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

func weights(points [][2]float64, tri [3]int, p [2]float64) ([3]float64, error) {
	a, b, c := points[tri[0]], points[tri[1]], points[tri[2]]
	area := cross(a, b, c)
	if math.Abs(area) < 1e-12 {
		return [3]float64{}, errors.New("Degenerate triangle")
	}
	return [3]float64{cross(b, c, p) / area, cross(c, a, p) / area, cross(a, b, p) / area}, nil
}

// Sample is one barycentric vertex weight.
type Sample struct {
	Vertex int
	Weight float64
}

func locate(mesh Topology, p [2]float64) ([]Sample, error) {
	points := mesh.points()
	ids := mesh.Indices
	for i := 0; i+2 < len(ids); i += 3 {
		tri := [3]int{ids[i], ids[i+1], ids[i+2]}
		w, err := weights(points, tri, p)
		if err != nil {
			return nil, err
		}
		if min(w[0], w[1], w[2]) >= -1e-8 {
			return []Sample{{tri[0], w[0]}, {tri[1], w[1]}, {tri[2], w[2]}}, nil
		}
	}
	return nil, fmt.Errorf("Point %v falls outside the source mesh", p)
}

func attachments(rig Rig) []map[string]any { return objects(rig["attachments"]) }

func hasSourceAnchor(rig Rig, part string) bool {
	for _, a := range attachments(rig) {
		if str(a, "source_part") == part {
			return true
		}
	}
	return false
}

func unique(v []int) bool {
	seen := make(map[int]struct{}, len(v))
	for _, x := range v {
		if _, ok := seen[x]; ok {
			return false
		}
		seen[x] = struct{}{}
	}
	return true
}

type field struct {
	d    map[string]any
	keys Keys
}

// EditMesh mirrors pet_rig.edit_mesh: split the given triangles at their
// centroids (carrying every authored offset by barycentric interpolation),
// optionally mirror the mesh horizontally, then add one ClothVertex
// parameter per free vertex with a 3x3 key grid of +-travel px.
func EditMesh(source Rig, partID string, triangles []int, mirror bool, freeVertices []int, travel float64) (Rig, error) {
	rig := cloneRig(source)
	if (len(triangles) > 0 || mirror) && hasSourceAnchor(rig, partID) {
		return nil, errors.New("Rebind source anchors before refining or mirroring the mesh")
	}
	meshes := setDefaultObj(rig, "meshes")
	m, ok := asObj(meshes[partID])
	if !ok {
		m = defaultGrid
	}
	mesh, err := MeshTopology(m)
	if err != nil {
		return nil, err
	}
	params, err := parameters(rig)
	if err != nil {
		return nil, err
	}
	reshape := len(triangles) > 0 || mirror
	var fields []field
	existing := false
	for _, p := range params {
		for _, d := range deformations(p) {
			if str(d, "part_id") != partID {
				continue
			}
			raw, ok := d["offsets_xy_px"]
			if !ok {
				return nil, errors.New("pettool: deformation has no offsets_xy_px")
			}
			if reshape {
				keys, err := decodeKeys(raw)
				if err != nil {
					return nil, err
				}
				fields = append(fields, field{d, keys})
			}
		}
		if str(p, "pet_role") == "ClothVertex" {
			ds := deformations(p)
			if len(ds) == 0 {
				return nil, errors.New("pettool: cloth parameter has no deformation")
			}
			if str(ds[0], "part_id") == partID {
				existing = true
			}
		}
	}
	if existing && (len(triangles) > 0 || mirror || len(freeVertices) > 0) {
		return nil, errors.New("Remove the existing cloth controls before rebuilding their basis")
	}
	if !unique(triangles) {
		return nil, errors.New("Choose unique source triangle indices")
	}
	for _, i := range triangles {
		if i < 0 || i >= len(mesh.Indices)/3 {
			return nil, errors.New("Choose unique source triangle indices")
		}
	}
	ids := mesh.Indices
	for _, t := range triangles {
		a, b, c := ids[t*3], ids[t*3+1], ids[t*3+2]
		n := len(mesh.XY) / 2
		mesh.XY = append(mesh.XY, centroid(mesh.XY, a, b, c, 0), centroid(mesh.XY, a, b, c, 1))
		mesh.UV = append(mesh.UV, centroid(mesh.UV, a, b, c, 0), centroid(mesh.UV, a, b, c, 1))
		for fi := range fields {
			for ki, key := range fields[fi].keys {
				if a >= len(key) || b >= len(key) || c >= len(key) {
					return nil, errors.New("pettool: offsets do not cover the mesh vertices")
				}
				var d [2]float64
				for k := 0; k < 2; k++ {
					d[k] = (0 + key[a][k] + key[b][k] + key[c][k]) / 3
				}
				fields[fi].keys[ki] = append(key, d)
			}
		}
		ids[t*3+2] = n
		ids = append(ids, b, c, n, c, a, n)
	}
	mesh.Indices = ids
	if mirror {
		for i := 0; i < len(mesh.XY); i += 2 {
			mesh.XY[i] = 1 - mesh.XY[i]
		}
		for i := 0; i < len(mesh.UV); i += 2 {
			mesh.UV[i] = 1 - mesh.UV[i]
		}
		for i := 0; i+1 < len(ids); i += 3 {
			ids[i], ids[i+1] = ids[i+1], ids[i]
		}
		for _, f := range fields {
			for _, key := range f.keys {
				for j := range key {
					key[j][0] = -key[j][0]
				}
			}
		}
	}
	for _, f := range fields {
		f.d["offsets_xy_px"] = f.keys.generic()
	}
	n := mesh.vertexCount()
	if n > 4096 || len(freeVertices) >= n || !unique(freeVertices) {
		return nil, errors.New("Use unique moving vertices and keep at least one pinned vertex")
	}
	if !(0 < travel && travel <= 100) || n*len(freeVertices) > 10000 {
		return nil, errors.New("Cloth basis exceeds travel or size budget")
	}
	meshes[partID] = map[string]any{"topology": mesh.generic()}
	list, _ := asList(rig["parameters"])
	for _, i := range freeVertices {
		if i < 0 || i >= n {
			return nil, errors.New("Invalid moving vertex")
		}
		uid := uuid5(fmt.Sprintf("dezirobroso/cloth/%s/%d", partID, i))
		offsets := make([]any, 0, 9)
		for _, x := range [3]float64{-1, 0, 1} {
			for _, y := range [3]float64{-1, 0, 1} {
				key := make([]any, n)
				for j := range key {
					if j == i {
						key[j] = []any{travel * x, travel * y}
					} else {
						key[j] = []any{0.0, 0.0}
					}
				}
				offsets = append(offsets, key)
			}
		}
		list = append(list, map[string]any{
			"id": uid, "name": "Cloth-" + uid[:12], "pet_role": "ClothVertex",
			"keys": []any{-1.0, 0.0, 1.0}, "keys_y": []any{-1.0, 0.0, 1.0},
			"deformations": []any{map[string]any{"part_id": partID, "offsets_xy_px": offsets}},
		})
	}
	rig["parameters"] = list
	delete(rig, "rest_v1")
	return rig, nil
}

func centroid(v []float64, a, b, c, k int) float64 {
	return (0 + v[2*a+k] + v[2*b+k] + v[2*c+k]) / 3
}

func normalized(v float64) bool { return v >= 0 && v <= 1 }

// ContourMesh mirrors pet_rig.contour_mesh: ear-clip a simple normalized
// outline and resample UVs and authored offsets at its vertices.
func ContourMesh(source Rig, partID string, contour [][2]float64) (Rig, error) {
	n := len(contour)
	if n < 3 || n > 256 {
		return nil, errors.New("Expected 3 to 256 distinct normalized outline points")
	}
	seen := make(map[[2]float64]struct{}, n)
	for _, p := range contour {
		if !normalized(p[0]) || !normalized(p[1]) {
			return nil, errors.New("Expected 3 to 256 distinct normalized outline points")
		}
		seen[p] = struct{}{}
	}
	if len(seen) != n {
		return nil, errors.New("Duplicate outline point")
	}
	if hasSourceAnchor(source, partID) {
		return nil, errors.New("Rebind source anchors before replacing the outline")
	}
	at := func(i int) [2]float64 { return contour[(i%n+n)%n] }
	for i := 0; i < n; i++ {
		a, b := at(i-1), contour[i]
		if math.Abs(cross(a, b, at(i+1))) < 1e-10 {
			return nil, errors.New("Remove collinear outline points")
		}
		for j := i + 1; j < n; j++ {
			if j == i+1 || (i == 0 && j == n-1) {
				continue
			}
			c, d := contour[j-1], contour[j]
			if cross(a, b, c)*cross(a, b, d) <= 0 && cross(c, d, a)*cross(c, d, b) <= 0 &&
				overlaps(a, b, c, d, 0) && overlaps(a, b, c, d, 1) {
				return nil, errors.New("Outline intersects itself")
			}
		}
	}
	ring := make([]int, n)
	for i := range ring {
		ring[i] = i
	}
	area := 0.0
	for i := 0; i < n; i++ {
		area += cross([2]float64{}, at(i-1), contour[i])
	}
	if area > 0 {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			ring[i], ring[j] = ring[j], ring[i]
		}
	}
	indices := make([]int, 0, 3*(n-2))
	for len(ring) >= 3 {
		clipped := false
		for k, vertex := range ring {
			tri := [3]int{ring[(k-1+len(ring))%len(ring)], vertex, ring[(k+1)%len(ring)]}
			if cross(contour[tri[0]], contour[tri[1]], contour[tri[2]]) >= -1e-10 {
				continue
			}
			blocked := false
			for _, j := range ring {
				if j == tri[0] || j == tri[1] || j == tri[2] {
					continue
				}
				w, err := weights(contour, tri, contour[j])
				if err != nil {
					return nil, err
				}
				if min(w[0], w[1], w[2]) >= -1e-9 {
					blocked = true
					break
				}
			}
			if blocked {
				continue
			}
			indices = append(indices, tri[0], tri[1], tri[2])
			ring = append(ring[:k], ring[k+1:]...)
			clipped = true
			break
		}
		if !clipped {
			return nil, errors.New("Outline cannot be triangulated")
		}
	}
	rig := cloneRig(source)
	meshes := setDefaultObj(rig, "meshes")
	m, ok := asObj(meshes[partID])
	if !ok {
		m = defaultGrid
	}
	old, err := MeshTopology(m)
	if err != nil {
		return nil, err
	}
	samples := make([][]Sample, n)
	for i, p := range contour {
		if samples[i], err = locate(old, p); err != nil {
			return nil, err
		}
	}
	resample := func(key [][2]float64) ([][2]float64, error) {
		out := make([][2]float64, len(samples))
		for i, sample := range samples {
			for k := 0; k < 2; k++ {
				sum := 0.0
				for _, s := range sample {
					if s.Vertex >= len(key) {
						return nil, errors.New("pettool: offsets do not cover the mesh vertices")
					}
					sum += key[s.Vertex][k] * s.Weight
				}
				out[i][k] = sum
			}
		}
		return out, nil
	}
	params, err := parameters(rig)
	if err != nil {
		return nil, err
	}
	for _, p := range params {
		for _, d := range deformations(p) {
			if str(d, "part_id") != partID {
				continue
			}
			if str(p, "pet_role") == "ClothVertex" {
				return nil, errors.New("Remove cloth drivers before replacing the outline")
			}
			keys, err := decodeKeys(d["offsets_xy_px"])
			if err != nil {
				return nil, err
			}
			for i := range keys {
				if keys[i], err = resample(keys[i]); err != nil {
					return nil, err
				}
			}
			d["offsets_xy_px"] = keys.generic()
		}
	}
	uvPairs := make([][2]float64, len(old.UV)/2)
	for i := range uvPairs {
		uvPairs[i] = [2]float64{old.UV[2*i], old.UV[2*i+1]}
	}
	uv, err := resample(uvPairs)
	if err != nil {
		return nil, err
	}
	top := Topology{XY: make([]float64, 0, 2*n), UV: make([]float64, 0, 2*n), Indices: indices}
	for i := range contour {
		top.XY = append(top.XY, contour[i][0], contour[i][1])
		top.UV = append(top.UV, uv[i][0], uv[i][1])
	}
	meshes[partID] = map[string]any{"topology": top.generic()}
	delete(rig, "rest_v1")
	return rig, nil
}

func overlaps(a, b, c, d [2]float64, k int) bool {
	return max(min(a[k], b[k]), min(c[k], d[k])) <= min(max(a[k], b[k]), max(c[k], d[k]))
}

// TransferOptions are the keyword arguments of pet_rig.transfer_shape.
// Zero Radius and Strength default to 1. A nil Vertices means every target
// vertex. Anchor, when non-empty, bakes one weighted source point (in the
// given order) instead of locating each mirrored target vertex.
type TransferOptions struct {
	Mirror   bool
	Anchor   []Sample
	Vertices []int
	Center   *[2]float64
	Radius   float64
	Strength float64
}

// TransferShape mirrors pet_rig.transfer_shape: copy a parameter's
// displacement field from one part to another, optionally mirrored,
// falloff-weighted around Center, or baked from a single anchor point.
func TransferShape(source Rig, parameter, sourcePart, targetPart string, opt TransferOptions) (Rig, error) {
	if opt.Radius == 0 {
		opt.Radius = 1
	}
	if opt.Strength == 0 {
		opt.Strength = 1
	}
	rig := cloneRig(source)
	params, err := parameters(rig)
	if err != nil {
		return nil, err
	}
	var param map[string]any
	for _, p := range params {
		if id, ok := p["id"].(string); ok && id == parameter {
			param = p
			break
		}
	}
	if param == nil || str(param, "pet_role") == "ClothVertex" {
		return nil, errors.New("Choose a non-physical source parameter ID")
	}
	fields := deformations(param)
	var origin, target map[string]any
	for _, d := range fields {
		if origin == nil && str(d, "part_id") == sourcePart {
			origin = d
		}
		if target == nil && str(d, "part_id") == targetPart {
			target = d
		}
	}
	if origin == nil || !(0 < opt.Strength && opt.Strength <= 1) || math.IsInf(opt.Radius, 0) || math.IsNaN(opt.Radius) || opt.Radius <= 0 {
		return nil, errors.New("Expected source shapes, positive radius and strength in (0,1]")
	}
	src, err := partMesh(rig, sourcePart)
	if err != nil {
		return nil, err
	}
	dst, err := partMesh(rig, targetPart)
	if err != nil {
		return nil, err
	}
	count := dst.vertexCount()
	vertices := opt.Vertices
	if vertices == nil {
		vertices = make([]int, count)
		for i := range vertices {
			vertices[i] = i
		}
	}
	if len(vertices) == 0 || !unique(vertices) {
		return nil, errors.New("Invalid target vertices")
	}
	for _, i := range vertices {
		if i < 0 || i >= count {
			return nil, errors.New("Invalid target vertices")
		}
	}
	if c := opt.Center; c != nil && (!normalized(c[0]) || !normalized(c[1])) {
		return nil, errors.New("Expected normalized center")
	}
	if opt.Anchor != nil {
		if err := checkAnchor(opt.Anchor, src.Indices); err != nil {
			return nil, err
		}
	}
	keys, err := decodeKeys(origin["offsets_xy_px"])
	if err != nil {
		return nil, err
	}
	var out Keys
	if target == nil {
		out = make(Keys, len(keys))
		for i := range out {
			out[i] = make([][2]float64, count)
		}
		target = map[string]any{"part_id": targetPart}
		list, _ := asList(param["deformations"])
		param["deformations"] = append(list, target)
	} else if out, err = decodeKeys(target["offsets_xy_px"]); err != nil {
		return nil, err
	}
	if len(out) != len(keys) {
		return nil, errors.New("pettool: source and target fields have different key counts")
	}
	for _, i := range vertices {
		x, y := dst.XY[2*i], dst.XY[2*i+1]
		w := opt.Strength
		if c := opt.Center; c != nil {
			t := max(0, 1-math.Hypot(x-c[0], y-c[1])/opt.Radius)
			w *= t * t * (3 - 2*t)
		}
		if w == 0 {
			continue
		}
		sample := opt.Anchor
		if sample == nil {
			px := x
			if opt.Mirror {
				px = 1 - x
			}
			if sample, err = locate(src, [2]float64{px, y}); err != nil {
				return nil, err
			}
		}
		for ki, key := range keys {
			if i >= len(out[ki]) {
				return nil, errors.New("pettool: target offsets do not cover the mesh vertices")
			}
			for k := 0; k < 2; k++ {
				value := 0.0
				for _, s := range sample {
					if s.Vertex >= len(key) {
						return nil, errors.New("pettool: source offsets do not cover the mesh vertices")
					}
					value += key[s.Vertex][k] * s.Weight
				}
				if opt.Mirror && k == 0 {
					value = -value
				}
				out[ki][i][k] += w * (value - out[ki][i][k])
			}
		}
	}
	target["offsets_xy_px"] = out.generic()
	return rig, nil
}

func checkAnchor(anchor []Sample, indices []int) error {
	bad := errors.New("Anchor must use one triangle and weights summing to one")
	ids := make([]int, 0, len(anchor))
	sum := 0.0
	for _, s := range anchor {
		ids = append(ids, s.Vertex)
		if !normalized(s.Weight) {
			return bad
		}
		sum += s.Weight
	}
	if len(ids) < 1 || len(ids) > 3 || !unique(ids) || math.Abs(sum-1) > 1e-7 {
		return bad
	}
	for i := 0; i+2 < len(indices); i += 3 {
		tri := indices[i : i+3]
		inside := true
		for _, id := range ids {
			if id != tri[0] && id != tri[1] && id != tri[2] {
				inside = false
				break
			}
		}
		if inside {
			return nil
		}
	}
	return bad
}

// AttachPart mirrors pet_rig.attach_part: bind the target part's pivot to a
// normalized point on the animated source mesh via an Anchor parameter.
func AttachPart(source Rig, sourcePart, targetPart string, point [2]float64, travel float64) (Rig, error) {
	if sourcePart == targetPart || !(0 < travel && travel <= 1000) {
		return nil, errors.New("Choose different parts and a positive travel limit up to 1000 px")
	}
	if !normalized(point[0]) || !normalized(point[1]) {
		return nil, errors.New("Use normalized XY in the source crop")
	}
	rig := cloneRig(source)
	mesh, err := partMesh(rig, sourcePart)
	if err != nil {
		return nil, err
	}
	located, err := locate(mesh, point)
	if err != nil {
		return nil, err
	}
	total := 0.0
	var vertices, ws []any
	var kept []Sample
	for _, s := range located {
		if s.Weight > 1e-8 {
			kept = append(kept, s)
			total += s.Weight
		}
	}
	for _, s := range kept {
		vertices = append(vertices, float64(s.Vertex))
		ws = append(ws, s.Weight/total)
	}
	uid := uuid5("dezirobroso/anchor/" + targetPart)
	channels := make([]any, 2)
	for k, prop := range [2]string{"translate_x", "translate_y"} {
		values := make([]any, 0, 9)
		for _, x := range [3]float64{-1, 0, 1} {
			for _, y := range [3]float64{-1, 0, 1} {
				values = append(values, travel*[2]float64{x, y}[k])
			}
		}
		channels[k] = map[string]any{"part_id": targetPart, "property": prop, "values": values}
	}
	params, err := parameters(rig)
	if err != nil {
		return nil, err
	}
	pins, _ := asList(rig["attachments"])
	pin := map[string]any{"parameter_id": uid, "source_part": sourcePart, "vertices": vertices, "weights": ws}
	var old, param map[string]any
	for _, p := range objects(pins) {
		if id, _ := p["parameter_id"].(string); id == uid {
			old = p
			break
		}
	}
	for _, p := range params {
		if id, _ := p["id"].(string); id == uid {
			param = p
			break
		}
	}
	if old == nil {
		if param != nil {
			return nil, errors.New("Attachment ID already in use")
		}
		list, _ := asList(rig["parameters"])
		rig["parameters"] = append(list, map[string]any{
			"id": uid, "name": "Anchor-" + uid[:12], "keys": []any{-1.0, 0.0, 1.0},
			"keys_y": []any{-1.0, 0.0, 1.0}, "channels": channels,
		})
		rig["attachments"] = append(pins, pin)
	} else {
		if param == nil {
			return nil, errors.New("pettool: attachment has no anchor parameter")
		}
		for k, v := range pin {
			old[k] = v
		}
		param["channels"] = channels
		rig["attachments"] = pins
	}
	return rig, nil
}
