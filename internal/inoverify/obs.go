package inoverify

import (
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
)

// OBS33_0_1 matches OBS Studio 33.0.1 prev_ver encoding.
const OBS33_0_1 = (33 << 24) | 1

// namespaceURL is the standard RFC 4122 UUID v5 URL namespace.
var namespaceURL = [16]byte{
	0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1,
	0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8,
}

func uuid5URL(name string) string {
	h := sha1.New()
	h.Write(namespaceURL[:])
	h.Write([]byte(name))
	var sum [20]byte
	h.Sum(sum[:0])
	var u [16]byte
	copy(u[:], sum[:16])
	u[6] = (u[6] & 0x0f) | 0x50 // version 5
	u[8] = (u[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// StageSampling validates and returns (raster_scale, stage_zoom) from model_details.
func StageSampling(details map[string]any) (int, int, error) {
	scale := 1
	if v, ok := details["raster_scale"]; ok {
		n, valid := strictInt(v)
		if !valid {
			return 0, 0, errors.New("The model has invalid raster scale or stage zoom")
		}
		scale = n
	}
	zoom := 1
	if v, ok := details["stage_zoom"]; ok {
		n, valid := strictInt(v)
		if !valid {
			return 0, 0, errors.New("The model has invalid raster scale or stage zoom")
		}
		zoom = n
	}
	if scale < 1 || scale > 4 || (zoom != 1 && zoom != 2) {
		return 0, 0, errors.New("The model has invalid raster scale or stage zoom")
	}
	return scale, zoom, nil
}

// strictInt rejects booleans and non-integer floats, mirroring Python `type(x) is int`.
func strictInt(v any) (int, bool) {
	switch x := v.(type) {
	case bool:
		return 0, false
	case int:
		return x, true
	case int64:
		return int(x), true
	case int32:
		return int(x), true
	case json.Number:
		s := x.String()
		if strings.ContainsAny(s, ".eE") {
			return 0, false
		}
		i, err := x.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

// CaptureSizes resolves explicit, saved, or export-derived (session_size, obs_size).
func CaptureSizes(manifest map[string]any, sessionSize, obsSize *[2]int) ([2]int, [2]int, error) {
	details, ok := manifest["model_details"].(map[string]any)
	if !ok {
		return [2]int{}, [2]int{}, errors.New("manifest missing model_details")
	}
	scale, zoom, err := StageSampling(details)
	if err != nil {
		return [2]int{}, [2]int{}, err
	}
	highRes := scale > 1 || zoom > 1
	defaults, _ := manifest["obs_scene"].(map[string]any)

	var ss [2]int
	if sessionSize != nil {
		ss = *sessionSize
	} else if saved, ok := asIntPair(defaults["session_size"]); ok {
		ss = saved
	} else {
		ss = [2]int{1000, 940}
		if highRes {
			canvas, ok := asIntPair(details["canvas_px"])
			if !ok {
				return [2]int{}, [2]int{}, errors.New("model_details missing valid canvas_px")
			}
			for i := range 2 {
				needed := int(math.Ceil(float64(canvas[i]*zoom)/2)) + 128
				if needed > ss[i] {
					ss[i] = needed
				}
			}
		}
	}

	var osz [2]int
	if obsSize != nil {
		osz = *obsSize
	} else if saved, ok := asIntPair(defaults["obs_size"]); ok {
		osz = saved
	} else if highRes {
		osz = [2]int{2560, 1440}
	} else {
		osz = [2]int{1280, 720}
	}
	return ss, osz, nil
}

// ModelBounds checks the exported part rectangles against the meshes in doc
// and returns (left, top, right, bottom).
func ModelBounds(doc *Document, details map[string]any) ([4]float64, error) {
	canvas, ok := asFloatPair(details["canvas_px"])
	if !ok || canvas[0] <= 0 || canvas[1] <= 0 {
		return [4]float64{}, errors.New("The model has no framing bounds")
	}
	partsRaw, ok := details["parts"].([]any)
	if !ok {
		return [4]float64{}, errors.New("The model has no framing bounds")
	}
	parts := make(map[uint32][4]float64, len(partsRaw))
	for _, item := range partsRaw {
		p, ok := item.(map[string]any)
		if !ok {
			return [4]float64{}, errors.New("The model has no framing bounds")
		}
		nid, ok1 := asUint32(p["node_id"])
		rect, ok2 := asFloatQuad(p["texture_bounds_xywh"])
		if !ok1 || !ok2 {
			return [4]float64{}, errors.New("The model has no framing bounds")
		}
		parts[nid] = rect
	}
	if len(parts) == 0 {
		return [4]float64{}, errors.New("The model has no framing bounds")
	}
	_, zoom, err := StageSampling(details)
	if err != nil {
		return [4]float64{}, err
	}
	root := doc.Root()
	if root == nil {
		return [4]float64{}, errors.New("The model has no root node")
	}
	if zoom != 1 {
		children, _ := root["children"].([]any)
		enabled, _ := root["enabled"].(bool)
		t, _ := root["transform"].(map[string]any)
		expectedT := transformMap([3]float64{0, 0, 0}, [3]float64{0, 0, 0}, [2]float64{float64(zoom), float64(zoom)})
		if root["type"] != "Node" || !enabled || len(children) != 1 || !transformEqual(t, expectedT) {
			return [4]float64{}, errors.New("The embedded model does not match the stage zoom in the manifest")
		}
		child, ok := children[0].(map[string]any)
		if !ok {
			return [4]float64{}, errors.New("The embedded model does not match the stage zoom in the manifest")
		}
		root = child
	}

	type frame struct {
		node map[string]any
		x, y float64
	}
	pending := []frame{{node: root, x: canvas[0] / 2, y: canvas[1] / 2}}
	var bounds [][4]float64
	for len(pending) > 0 {
		cur := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		t, ok := cur.node["transform"].(map[string]any)
		if !ok {
			return [4]float64{}, errors.New("OBS framing expects the workbench's neutral mesh layout")
		}
		rot, okR := asFloatTriple(t["rot"])
		scl, okS := asFloatPair(t["scale"])
		trans, okT := asFloatTriple(t["trans"])
		if !okR || !okS || !okT || rot != [3]float64{0, 0, 0} || scl != [2]float64{1, 1} {
			return [4]float64{}, errors.New("OBS framing expects the workbench's neutral mesh layout")
		}
		x, y := cur.x+trans[0], cur.y+trans[1]
		if children, ok := cur.node["children"].([]any); ok {
			for _, ch := range children {
				if cm, ok := ch.(map[string]any); ok {
					pending = append(pending, frame{node: cm, x: x, y: y})
				}
			}
		}
		if cur.node["type"] != "Part" {
			continue
		}
		mesh, ok := cur.node["mesh"].(map[string]any)
		if !ok {
			return [4]float64{}, errors.New("The manifest part bounds do not match the embedded model")
		}
		verts, ok := asFloat64Slice(mesh["verts"])
		if !ok || len(verts) < 2 || len(verts)%2 != 0 {
			return [4]float64{}, errors.New("The manifest part bounds do not match the embedded model")
		}
		minX, maxX := verts[0], verts[0]
		minY, maxY := verts[1], verts[1]
		for i := 2; i < len(verts); i += 2 {
			minX = min(minX, verts[i])
			maxX = max(maxX, verts[i])
			minY = min(minY, verts[i+1])
			maxY = max(maxY, verts[i+1])
		}
		rect := [4]float64{x + minX, y + minY, maxX - minX, maxY - minY}
		nid, ok := asUint32(cur.node["uuid"])
		if !ok {
			return [4]float64{}, errors.New("The manifest part bounds do not match the embedded model")
		}
		expected, found := parts[nid]
		if !found {
			return [4]float64{}, errors.New("The manifest part bounds do not match the embedded model")
		}
		delete(parts, nid)
		for i := range 4 {
			if !isClose(rect[i], expected[i], 0, 1e-5) {
				return [4]float64{}, errors.New("The manifest part bounds do not match the embedded model")
			}
		}
		bounds = append(bounds, rect)
	}
	if len(parts) > 0 || len(bounds) == 0 {
		return [4]float64{}, errors.New("The manifest and model contain different parts")
	}
	left := bounds[0][0]
	top := bounds[0][1]
	right := bounds[0][0] + bounds[0][2]
	bottom := bounds[0][1] + bounds[0][3]
	for _, b := range bounds[1:] {
		left = min(left, b[0])
		top = min(top, b[1])
		right = max(right, b[0]+b[2])
		bottom = max(bottom, b[1]+b[3])
	}
	return [4]float64{left, top, right, bottom}, nil
}

// RestoreCreatorStage restores the neutralized workbench stage on a Creator
// export with the same framing. Returns true if the transform was updated.
func RestoreCreatorStage(original, edited *Document, details map[string]any) (bool, error) {
	if _, err := ModelBounds(original, details); err != nil {
		return false, err
	}
	_, zoom, err := StageSampling(details)
	if err != nil {
		return false, err
	}
	if zoom == 1 {
		if _, err := ModelBounds(edited, details); err != nil {
			return false, err
		}
		return false, nil
	}

	root := edited.Root()
	origRoot := original.Root()
	if root == nil || origRoot == nil {
		return false, errors.New("The Creator export does not have the source bundle's stage")
	}
	rID, ok1 := asUint32(root["uuid"])
	oID, ok2 := asUint32(origRoot["uuid"])
	if !ok1 || !ok2 || rID != oID || !reflect.DeepEqual(childUUIDs(root), childUUIDs(origRoot)) {
		return false, errors.New("The Creator export does not have the source bundle's stage")
	}

	srcT, _ := origRoot["transform"].(map[string]any)
	curT, _ := root["transform"].(map[string]any)
	resetT := transformMap([3]float64{0, 0, 0}, [3]float64{0, 0, 0}, [2]float64{1, 1})
	if !transformEqual(curT, srcT) && !transformEqual(curT, resetT) {
		return false, errors.New("The Creator stage has a different transform")
	}
	root["transform"] = cloneAny(srcT)
	if _, err := ModelBounds(edited, details); err != nil {
		root["transform"] = curT
		return false, err
	}
	return !transformEqual(curT, srcT), nil
}

func childUUIDs(node map[string]any) []uint32 {
	raw, _ := node["children"].([]any)
	out := make([]uint32, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil
		}
		id, ok := asUint32(m["uuid"])
		if !ok {
			return nil
		}
		out = append(out, id)
	}
	return out
}

func transformMap(trans, rot [3]float64, scale [2]float64) map[string]any {
	return map[string]any{
		"trans": []any{trans[0], trans[1], trans[2]},
		"rot":   []any{rot[0], rot[1], rot[2]},
		"scale": []any{scale[0], scale[1]},
	}
}

func transformEqual(a, b map[string]any) bool {
	if a == nil || b == nil {
		return false
	}
	at, ok1 := asFloatTriple(a["trans"])
	ar, ok2 := asFloatTriple(a["rot"])
	as, ok3 := asFloatPair(a["scale"])
	bt, ok4 := asFloatTriple(b["trans"])
	br, ok5 := asFloatTriple(b["rot"])
	bs, ok6 := asFloatPair(b["scale"])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		return false
	}
	return at == bt && ar == br && as == bs
}

func asFloatPair(v any) ([2]float64, bool) {
	s, ok := asFloat64Slice(v)
	if !ok || len(s) != 2 {
		return [2]float64{}, false
	}
	return [2]float64{s[0], s[1]}, true
}

func asFloatTriple(v any) ([3]float64, bool) {
	s, ok := asFloat64Slice(v)
	if !ok || len(s) != 3 {
		return [3]float64{}, false
	}
	return [3]float64{s[0], s[1], s[2]}, true
}

// FramePlacement computes OBS source x, y, scale for either waist-up or full-body framing.
func FramePlacement(bounds [4]float64, crop float64, output [2]int, fullBody bool) map[string]float64 {
	left, top, right, bottom := bounds[0], bounds[1], bounds[2], bounds[3]
	width, height := float64(output[0]), float64(output[1])
	margin := min(width, height) * (32.0 / 720.0)
	var headroom, scale float64
	if fullBody {
		scale = min((width-2*margin)/(right-left), (height-2*margin)/(bottom-top))
		headroom = (height - (bottom-top)*scale) / 2
	} else {
		headroom = height * (29.0 / 720.0)
		scale = (height - headroom) / (crop - top)
	}
	return map[string]float64{
		"x":     width/2 - (left+right)*scale/2,
		"y":     headroom - top*scale,
		"scale": scale,
	}
}

// BuildOBSCollection creates an OBS Studio scene collection JSON map and placements
// for an Inochi2D stream bundle, matching pilot/inochi_obs.py:build_collection.
func BuildOBSCollection(manifest map[string]any, bounds [4]float64, waistY int, sessionSize, output [2]int, name, sender string) (map[string]any, map[string]map[string]float64, error) {
	if sender == "" {
		sender = "Inochi Session"
	}
	for _, v := range []int{sessionSize[0], sessionSize[1], output[0], output[1]} {
		if v < 240 || v > 8192 {
			return nil, nil, errors.New("Session and OBS dimensions must be between 240 and 8192 pixels")
		}
	}
	if strings.TrimSpace(sender) == "" {
		return nil, nil, errors.New("A Spout sender name is required")
	}
	if name != "" && strings.TrimSpace(name) == "" {
		return nil, nil, errors.New("The OBS scene collection name cannot be blank")
	}
	details, ok := manifest["model_details"].(map[string]any)
	if !ok {
		return nil, nil, errors.New("manifest missing model_details")
	}
	canvas, ok := asFloatPair(details["canvas_px"])
	if !ok {
		return nil, nil, errors.New("model_details missing valid canvas_px")
	}
	scale, zoom, err := StageSampling(details)
	if err != nil {
		return nil, nil, err
	}
	sw, sh := float64(sessionSize[0]), float64(sessionSize[1])
	ow, oh := float64(output[0]), float64(output[1])
	left, top, right, bottom := bounds[0], bounds[1], bounds[2], bounds[3]
	if !(top+float64(scale) < float64(waistY*scale) && float64(waistY*scale) < bottom-float64(scale)) {
		return nil, nil, errors.New("The waist cut must be inside the artwork's visible bounds")
	}
	sampling := 0.5 * float64(zoom)
	sourceX := (sw - canvas[0]*sampling) / 2
	sourceY := (sh - canvas[1]*sampling) / 2
	projected := [4]float64{
		sourceX + left*sampling,
		sourceY + top*sampling,
		sourceX + right*sampling,
		sourceY + bottom*sampling,
	}
	if projected[0] < 0 || projected[1] < 0 || projected[2] > sw || projected[3] > sh {
		return nil, nil, errors.New("The full model would be clipped in the configured Session viewport")
	}
	crop := sourceY + float64(waistY*scale)*sampling
	halfPlacement := FramePlacement(projected, crop, output, false)
	fullPlacement := FramePlacement(projected, crop, output, true)
	placements := map[string]map[string]float64{
		"半身聊天": halfPlacement,
		"全身展示": fullPlacement,
	}
	if name == "" {
		title, _ := manifest["title"].(string)
		name = title + " · 直播"
	}
	modelSHA, _ := manifest["model_sha256"].(string)
	sourceName := "Inochi Session · Spout2"

	makeSource := func(label, kind string, settings map[string]any) map[string]any {
		identity := uuid5URL(fmt.Sprintf("dezirobroso/obs/%s/%s/%s", modelSHA, name, label))
		return map[string]any{
			"name":         label,
			"id":           kind,
			"versioned_id": kind,
			"uuid":         identity,
			"prev_ver":     OBS33_0_1,
			"enabled":      true,
			"settings":     settings,
		}
	}

	avatar := makeSource(sourceName, "spout_capture", map[string]any{
		"spoutsenders":  sender,
		"compositemode": 4,
	})
	sceneOrder := []string{"半身聊天", "全身展示"}
	scenes := make([]any, 0, len(sceneOrder))
	sources := make([]any, 0, 1+len(sceneOrder))
	sources = append(sources, avatar)
	orderList := make([]any, 0, len(sceneOrder))
	for _, label := range sceneOrder {
		pl := placements[label]
		x, y, s := pl["x"], pl["y"], pl["scale"]
		item := map[string]any{
			"id":           1,
			"name":         sourceName,
			"source_uuid":  avatar["uuid"],
			"visible":      true,
			"align":        5,
			"pos":          map[string]any{"x": x, "y": y},
			"pos_rel":      map[string]any{"x": (2*x - ow) / oh, "y": (2*y - oh) / oh},
			"scale":        map[string]any{"x": s, "y": s},
			"scale_rel":    map[string]any{"x": s, "y": s},
			"scale_ref":    map[string]any{"x": output[0], "y": output[1]},
			"bounds_align": 0,
			"bounds_type":  0,
			"bounds":       map[string]any{"x": 0, "y": 0},
			"bounds_rel":   map[string]any{"x": 0, "y": 0},
		}
		if scale > 1 || zoom > 1 {
			item["scale_filter"] = "bicubic"
		}
		scene := makeSource(label, "scene", map[string]any{
			"id_counter":  1,
			"custom_size": false,
			"items":       []any{item},
		})
		scenes = append(scenes, scene)
		sources = append(sources, scene)
		orderList = append(orderList, map[string]any{"name": label})
	}

	firstName := scenes[0].(map[string]any)["name"]
	collection := map[string]any{
		"name":                  name,
		"version":               2,
		"sources":               sources,
		"groups":                []any{},
		"canvases":              []any{},
		"current_scene":         firstName,
		"current_program_scene": firstName,
		"scene_order":           orderList,
		"transition_duration":   300,
	}
	return collection, placements, nil
}
