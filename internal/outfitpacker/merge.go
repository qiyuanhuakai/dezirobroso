package outfitpacker

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	extSection        = "EXT_SECT"
	unusedTextureSlot = uint64(math.MaxUint32)
	maxINPUUID        = uint64(math.MaxUint32 - 1)
)

// NamedINP pairs an outfit name with its raw binary Inochi2D .inp bytes.
type NamedINP struct {
	Name string
	Data []byte
}

type inpTexture struct {
	Encoding byte
	Data     []byte
}

type parsedINP struct {
	Doc      map[string]any
	Textures []inpTexture
	ExtSect  []byte
}

func parseINPBytes(data []byte) (*parsedINP, error) {
	if len(data) < len(inpMagic)+4 {
		return nil, errors.New("outfitpacker: inp data too short")
	}
	if string(data[:len(inpMagic)]) != inpMagic {
		return nil, errors.New("outfitpacker: invalid inp magic header")
	}
	offset := len(inpMagic)
	jsonLen := int(binary.BigEndian.Uint32(data[offset : offset+4]))
	offset += 4
	if jsonLen < 0 || offset+jsonLen > len(data) {
		return nil, errors.New("outfitpacker: invalid inp json length")
	}
	jsonBytes := data[offset : offset+jsonLen]
	offset += jsonLen

	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("outfitpacker: parse inp json: %w", err)
	}
	if doc == nil {
		return nil, errors.New("outfitpacker: inp json root is null")
	}
	if _, ok := doc["nodes"].(map[string]any); !ok {
		return nil, errors.New("outfitpacker: inp json missing nodes root")
	}

	var textures []inpTexture
	if offset+len(texSection)+4 <= len(data) && string(data[offset:offset+len(texSection)]) == texSection {
		offset += len(texSection)
		texCount := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		offset += 4
		if texCount < 0 {
			return nil, errors.New("outfitpacker: negative texture count")
		}
		textures = make([]inpTexture, 0, texCount)
		for i := 0; i < texCount; i++ {
			if offset+5 > len(data) {
				return nil, fmt.Errorf("outfitpacker: truncated texture %d header", i)
			}
			tLen := int(binary.BigEndian.Uint32(data[offset : offset+4]))
			offset += 4
			enc := data[offset]
			offset++
			if tLen < 0 || offset+tLen > len(data) {
				return nil, fmt.Errorf("outfitpacker: truncated texture %d payload", i)
			}
			raw := make([]byte, tLen)
			copy(raw, data[offset:offset+tLen])
			offset += tLen
			textures = append(textures, inpTexture{
				Encoding: enc,
				Data:     raw,
			})
		}
	}

	var extSect []byte
	if offset < len(data) {
		extSect = make([]byte, len(data)-offset)
		copy(extSect, data[offset:])
	}

	return &parsedINP{
		Doc:      doc,
		Textures: textures,
		ExtSect:  extSect,
	}, nil
}

func encodeINPBytes(p *parsedINP) ([]byte, error) {
	if p == nil || p.Doc == nil {
		return nil, errors.New("outfitpacker: nil inp document")
	}
	jsonBytes, err := json.Marshal(p.Doc)
	if err != nil {
		return nil, fmt.Errorf("outfitpacker: marshal inp json: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString(inpMagic)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(jsonBytes)))
	buf.Write(jsonBytes)

	buf.WriteString(texSection)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(p.Textures)))
	for _, tex := range p.Textures {
		_ = binary.Write(&buf, binary.BigEndian, uint32(len(tex.Data)))
		buf.WriteByte(tex.Encoding)
		buf.Write(tex.Data)
	}

	if len(p.ExtSect) > 0 {
		buf.Write(p.ExtSect)
	}
	return buf.Bytes(), nil
}

func jsonUint64(v any) (uint64, bool) {
	switch n := v.(type) {
	case json.Number:
		if u, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
			return u, true
		}
		if f, err := n.Float64(); err == nil && f >= 0 && math.Floor(f) == f {
			return uint64(f), true
		}
	case float64:
		if n >= 0 && math.Floor(n) == n {
			return uint64(n), true
		}
	case uint64:
		return n, true
	case uint32:
		return uint64(n), true
	case int:
		if n >= 0 {
			return uint64(n), true
		}
	case int64:
		if n >= 0 {
			return uint64(n), true
		}
	}
	return 0, false
}

func jsonFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case uint32:
		return float64(n), true
	}
	return 0, false
}

func jsonString(v any) string {
	s, _ := v.(string)
	return s
}

func jsonMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func jsonSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func isPartNode(n map[string]any) bool {
	if n == nil {
		return false
	}
	if strings.EqualFold(jsonString(n["type"]), "Part") {
		return true
	}
	if len(jsonSlice(n["textures"])) > 0 {
		return true
	}
	if mesh := jsonMap(n["mesh"]); mesh != nil && len(jsonSlice(mesh["verts"])) > 0 {
		return true
	}
	return false
}

func nodeMeshCounts(n map[string]any) (verts, tris int) {
	mesh := jsonMap(n["mesh"])
	if mesh == nil {
		return 0, 0
	}
	verts = len(jsonSlice(mesh["verts"])) / 2
	tris = len(jsonSlice(mesh["indices"])) / 3
	return verts, tris
}

func defaultTransform() map[string]any {
	return map[string]any{
		"trans": []float64{0, 0, 0},
		"rot":   []float64{0, 0, 0},
		"scale": []float64{1, 1, 1},
	}
}

func makeCompositeNode(uuid uint64, name string, children []any) map[string]any {
	return map[string]any{
		"uuid":       uuid,
		"name":       name,
		"type":       "Composite",
		"enabled":    true,
		"zsort":      0.0,
		"transform":  defaultTransform(),
		"lockToRoot": false,
		"blend_mode": "Normal",
		"opacity":    1.0,
		"tint":       []float64{1, 1, 1},
		"screenTint": []float64{0, 0, 0},
		"children":   children,
	}
}

// MergeINPBytes merges multiple binary Inochi2D .inp outfits into a single valid
// Inochi2D v0.8.7 .inp byte stream with a deduplicated TEX_SECT pool, collision-free
// remapped UUIDs, per-outfit Composite groups, and a Nearest-mode Outfit::Select switch.
func MergeINPBytes(inputs []NamedINP, opts Options) ([]byte, *PackReport, error) {
	if len(inputs) == 0 {
		return nil, nil, errors.New("outfitpacker: no inp inputs provided")
	}

	switchParam := strings.TrimSpace(opts.SwitchParamName)
	if switchParam == "" {
		switchParam = "Outfit::Select"
	}
	roles := opts.SharedRoles
	if roles == nil {
		roles = defaultSharedRoles
	}
	sharedRoleSet := make(map[string]bool, len(roles))
	for _, r := range roles {
		r = strings.ToLower(strings.TrimSpace(r))
		if r != "" {
			sharedRoleSet[r] = true
		}
	}

	parsed := make([]*parsedINP, len(inputs))
	names := make([]string, len(inputs))
	for i, in := range inputs {
		if len(in.Data) == 0 {
			return nil, nil, fmt.Errorf("outfitpacker: empty inp data for outfit %d (%q)", i, in.Name)
		}
		p, err := parseINPBytes(in.Data)
		if err != nil {
			return nil, nil, fmt.Errorf("outfitpacker: parse outfit %d (%q): %w", i, in.Name, err)
		}
		parsed[i] = p
		oName := strings.TrimSpace(in.Name)
		if oName == "" {
			oName = fmt.Sprintf("Outfit%d", i)
		}
		names[i] = oName
	}

	// Shared texture pool keyed by encoding + SHA-256.
	sharedTextures := make([]inpTexture, 0)
	texPoolIdx := make(map[string]int)
	addTexture := func(tex inpTexture) int {
		key := fmt.Sprintf("%d:%s", tex.Encoding, sha256Hex(tex.Data))
		if idx, ok := texPoolIdx[key]; ok {
			return idx
		}
		idx := len(sharedTextures)
		sharedTextures = append(sharedTextures, tex)
		texPoolIdx[key] = idx
		return idx
	}

	// Collision-free UUID allocator (valid Inochi2D uint32 range 1..MaxUint32-1).
	usedUUIDs := make(map[uint64]bool)
	nextUUID := uint64(1)
	allocUUID := func() uint64 {
		for usedUUIDs[nextUUID] || nextUUID == 0 || nextUUID > maxINPUUID {
			nextUUID++
			if nextUUID > maxINPUUID {
				nextUUID = 1
			}
		}
		u := nextUUID
		usedUUIDs[u] = true
		nextUUID++
		return u
	}
	mapUUID := func(orig uint64, localMap map[uint64]uint64) uint64 {
		if orig == 0 || orig > maxINPUUID {
			return allocUUID()
		}
		if mapped, ok := localMap[orig]; ok {
			return mapped
		}
		if !usedUUIDs[orig] {
			usedUUIDs[orig] = true
			localMap[orig] = orig
			return orig
		}
		mapped := allocUUID()
		localMap[orig] = mapped
		return mapped
	}

	type keptPart struct {
		partID    string
		name      string
		outfit    string
		outfitIdx int
		role      string
		canonical string
		texHash   string
		texBytes  int
		verts     int
		node      map[string]any
		nodeUUID  uint64
		isShared  bool
	}

	report := &PackReport{
		OutfitCount:           len(inputs),
		OutfitExclusiveCounts: make(map[string]int, len(inputs)),
		SwitchParamName:       switchParam,
		SwitchKeys:            make([]float32, len(inputs)),
	}

	keptOrder := make([]*keptPart, 0)
	keptByHash := make(map[string]*keptPart)
	keptByRoleName := make(map[string]*keptPart)

	// Per-outfit processed data.
	outfitRoots := make([]map[string]any, len(inputs))
	outfitParams := make([][]map[string]any, len(inputs))
	outfitRemovedToKept := make([]map[uint64]uint64, len(inputs))
	outfitTexMaps := make([]map[int]int, len(inputs))
	outfitSharedUUIDs := make(map[uint64]bool)

	for i, p := range parsed {
		report.SwitchKeys[i] = float32(i)
		oName := names[i]
		report.OutfitExclusiveCounts[oName] = 0

		// Build texture remap table for this outfit.
		texRemap := make(map[int]int, len(p.Textures))
		for ti, tex := range p.Textures {
			texRemap[ti] = addTexture(tex)
		}
		outfitTexMaps[i] = texRemap

		// Collect and remap all UUIDs in this outfit.
		uuidMap := make(map[uint64]uint64)
		var collectNodeUUIDs func(n map[string]any)
		collectNodeUUIDs = func(n map[string]any) {
			if n == nil {
				return
			}
			if u, ok := jsonUint64(n["uuid"]); ok {
				n["uuid"] = mapUUID(u, uuidMap)
			} else {
				n["uuid"] = allocUUID()
			}
			for _, ch := range jsonSlice(n["children"]) {
				if cm := jsonMap(ch); cm != nil {
					collectNodeUUIDs(cm)
				}
			}
		}
		root := jsonMap(p.Doc["nodes"])
		collectNodeUUIDs(root)
		outfitRoots[i] = root

		params := jsonSlice(p.Doc["param"])
		remappedParams := make([]map[string]any, 0, len(params))
		for _, pv := range params {
			pm := jsonMap(pv)
			if pm == nil {
				continue
			}
			if u, ok := jsonUint64(pm["uuid"]); ok {
				pm["uuid"] = mapUUID(u, uuidMap)
			} else {
				pm["uuid"] = allocUUID()
			}
			remappedParams = append(remappedParams, pm)
		}

		// Remap SimplePhysics.param, node masks, and textures.
		removedToKept := make(map[uint64]uint64)
		outfitRemovedToKept[i] = removedToKept

		var rewriteNodeRefs func(n map[string]any)
		rewriteNodeRefs = func(n map[string]any) {
			if n == nil {
				return
			}
			if strings.EqualFold(jsonString(n["type"]), "SimplePhysics") {
				if pu, ok := jsonUint64(n["param"]); ok && pu != 0 && pu <= maxINPUUID {
					if mapped, exists := uuidMap[pu]; exists {
						n["param"] = mapped
					}
				}
			}
			if masks := jsonSlice(n["masks"]); len(masks) > 0 {
				for _, mv := range masks {
					mm := jsonMap(mv)
					if mm == nil {
						continue
					}
					if su, ok := jsonUint64(mm["source"]); ok {
						if mapped, exists := uuidMap[su]; exists {
							mm["source"] = mapped
						}
					}
				}
			}
			if texSlots := jsonSlice(n["textures"]); len(texSlots) > 0 {
				newSlots := make([]uint64, len(texSlots))
				for si, sv := range texSlots {
					tu, ok := jsonUint64(sv)
					if !ok || tu == unusedTextureSlot {
						newSlots[si] = unusedTextureSlot
						continue
					}
					if int(tu) < len(p.Textures) {
						newSlots[si] = uint64(texRemap[int(tu)])
					} else {
						newSlots[si] = unusedTextureSlot
					}
				}
				n["textures"] = newSlots
			}
			for _, ch := range jsonSlice(n["children"]) {
				if cm := jsonMap(ch); cm != nil {
					rewriteNodeRefs(cm)
				}
			}
		}
		rewriteNodeRefs(root)

		// Remap parameter bindings node UUIDs.
		for _, pm := range remappedParams {
			bindings := jsonSlice(pm["bindings"])
			for _, bv := range bindings {
				bm := jsonMap(bv)
				if bm == nil {
					continue
				}
				if nu, ok := jsonUint64(bm["node"]); ok {
					if mapped, exists := uuidMap[nu]; exists {
						bm["node"] = mapped
					}
				}
			}
		}
		outfitParams[i] = remappedParams

		// Walk part nodes for deduplication.
		var dedupWalk func(n map[string]any) bool // returns true if n itself is a removed duplicate part
		dedupWalk = func(n map[string]any) bool {
			if n == nil {
				return false
			}
			if isPartNode(n) {
				nu, _ := jsonUint64(n["uuid"])
				name := jsonString(n["name"])
				canonical := normalizeBaseName(name, oName)
				role := inferRole(OutfitPart{Name: name}, canonical)
				verts, _ := nodeMeshCounts(n)

				var texHash string
				var texLen int
				if slots, ok := n["textures"].([]uint64); ok && len(slots) > 0 && slots[0] != unusedTextureSlot {
					idx := int(slots[0])
					if idx >= 0 && idx < len(sharedTextures) {
						texHash = sha256Hex(sharedTextures[idx].Data)
						texLen = len(sharedTextures[idx].Data)
					}
				}

				partID := fmt.Sprintf("%d:%s", nu, name)
				report.InputPartCount++
				report.InputVertices += verts
				report.InputTextureBytes += texLen

				var matched *keptPart
				reason := ""
				if opts.DeduplicateByHash && texHash != "" {
					if prev, ok := keptByHash[texHash]; ok && prev.outfitIdx != i {
						matched = prev
						reason = "sha256_match"
					}
				}
				if matched == nil && opts.DeduplicateSharedRoles && canonical != "" && sharedRoleSet[role] {
					key := role + ":" + canonical
					if prev, ok := keptByRoleName[key]; ok && prev.outfitIdx != i {
						matched = prev
						reason = "shared_role_name"
					}
				}

				if matched != nil {
					matched.isShared = true
					outfitSharedUUIDs[matched.nodeUUID] = true
					removedToKept[nu] = matched.nodeUUID
					report.DeduplicatedParts++
					report.DuplicateFindings = append(report.DuplicateFindings, DuplicatePair{
						KeptPartID:        matched.partID,
						RemovedPartID:     partID,
						OutfitName:        oName,
						Reason:            reason,
						TextureBytesSaved: texLen,
						VerticesSaved:     verts,
					})
					return true
				}

				kp := &keptPart{
					partID:    partID,
					name:      name,
					outfit:    oName,
					outfitIdx: i,
					role:      role,
					canonical: canonical,
					texHash:   texHash,
					texBytes:  texLen,
					verts:     verts,
					node:      n,
					nodeUUID:  nu,
				}
				keptOrder = append(keptOrder, kp)
				if texHash != "" {
					if _, exists := keptByHash[texHash]; !exists {
						keptByHash[texHash] = kp
					}
				}
				if canonical != "" && sharedRoleSet[role] {
					key := role + ":" + canonical
					if _, exists := keptByRoleName[key]; !exists {
						keptByRoleName[key] = kp
					}
				}
			}

			children := jsonSlice(n["children"])
			if len(children) > 0 {
				keptChildren := make([]any, 0, len(children))
				for _, ch := range children {
					cm := jsonMap(ch)
					if cm == nil {
						continue
					}
					if !dedupWalk(cm) {
						keptChildren = append(keptChildren, cm)
					}
				}
				n["children"] = keptChildren
			}
			return false
		}
		dedupWalk(root)
	}

	// Update any mask source referencing a removed duplicate node to point to its kept node.
	for i, root := range outfitRoots {
		rtk := outfitRemovedToKept[i]
		if len(rtk) == 0 {
			continue
		}
		var fixMasks func(n map[string]any)
		fixMasks = func(n map[string]any) {
			if n == nil {
				return
			}
			for _, mv := range jsonSlice(n["masks"]) {
				if mm := jsonMap(mv); mm != nil {
					if su, ok := jsonUint64(mm["source"]); ok {
						if kept, exists := rtk[su]; exists {
							mm["source"] = kept
						}
					}
				}
			}
			for _, ch := range jsonSlice(n["children"]) {
				if cm := jsonMap(ch); cm != nil {
					fixMasks(cm)
				}
			}
		}
		fixMasks(root)
	}

	// Build merged root tree:
	// - Keep shared base parts directly under merged root.
	// - Wrap each outfit's exclusive parts under Outfit_<name> Composite node.
	mergedDoc := make(map[string]any, len(parsed[0].Doc))
	for k, v := range parsed[0].Doc {
		mergedDoc[k] = v
	}

	// Remap meta.thumbnailId if present on base outfit.
	if meta := jsonMap(mergedDoc["meta"]); meta != nil {
		if tid, ok := jsonUint64(meta["thumbnailId"]); ok && tid != unusedTextureSlot {
			if mapped, exists := outfitTexMaps[0][int(tid)]; exists {
				meta["thumbnailId"] = uint64(mapped)
			}
		}
	}

	// Partition base outfit root children into shared/structural vs exclusive parts.
	mergedRoot := outfitRoots[0]
	mergedChildren := make([]any, 0)
	baseExclusive := make([]any, 0)
	for _, ch := range jsonSlice(mergedRoot["children"]) {
		cm := jsonMap(ch)
		if cm == nil {
			continue
		}
		nu, _ := jsonUint64(cm["uuid"])
		if isPartNode(cm) && !outfitSharedUUIDs[nu] {
			baseExclusive = append(baseExclusive, cm)
		} else {
			mergedChildren = append(mergedChildren, cm)
		}
	}

	outfitGroupUUIDs := make([]uint64, len(inputs))
	for i := range inputs {
		gid := "Outfit_" + names[i]
		gUUID := allocUUID()
		outfitGroupUUIDs[i] = gUUID

		var groupChildren []any
		if i == 0 {
			groupChildren = baseExclusive
		} else {
			groupChildren = make([]any, 0)
			for _, ch := range jsonSlice(outfitRoots[i]["children"]) {
				if cm := jsonMap(ch); cm != nil {
					groupChildren = append(groupChildren, cm)
				}
			}
		}
		mergedChildren = append(mergedChildren, makeCompositeNode(gUUID, gid, groupChildren))
	}
	mergedRoot["children"] = mergedChildren
	mergedDoc["nodes"] = mergedRoot

	// Merge parameters (dropping bindings targeting removed duplicate nodes or any prior switch param).
	mergedParams := make([]any, 0)
	for i, pList := range outfitParams {
		rtk := outfitRemovedToKept[i]
		for _, pm := range pList {
			if jsonString(pm["name"]) == switchParam {
				continue
			}
			if bindings := jsonSlice(pm["bindings"]); len(bindings) > 0 && len(rtk) > 0 {
				keptBindings := make([]any, 0, len(bindings))
				for _, bv := range bindings {
					bm := jsonMap(bv)
					if bm == nil {
						continue
					}
					if nu, ok := jsonUint64(bm["node"]); ok {
						if _, removed := rtk[nu]; removed {
							continue
						}
					}
					keptBindings = append(keptBindings, bm)
				}
				pm["bindings"] = keptBindings
			}
			mergedParams = append(mergedParams, pm)
		}
	}

	// Build Outfit::Select parameter with Nearest interpolation mode (NEVER Stepped!).
	nOutfits := len(inputs)
	axisX := make([]float64, nOutfits)
	for i := 0; i < nOutfits; i++ {
		if nOutfits == 1 {
			axisX[i] = 0
		} else {
			axisX[i] = float64(i) / float64(nOutfits-1)
		}
	}
	switchBindings := make([]any, 0, nOutfits)
	for i := 0; i < nOutfits; i++ {
		vals := make([][]float64, nOutfits)
		isSet := make([][]bool, nOutfits)
		chVals := make([]float32, nOutfits)
		for j := 0; j < nOutfits; j++ {
			v := 0.0
			if j == i {
				v = 1.0
				chVals[j] = 1.0
			}
			vals[j] = []float64{v}
			isSet[j] = []bool{true}
		}
		switchBindings = append(switchBindings, map[string]any{
			"node":             outfitGroupUUIDs[i],
			"param_name":       "opacity",
			"values":           vals,
			"isSet":            isSet,
			"interpolate_mode": "Nearest",
		})
		report.SwitchChannels = append(report.SwitchChannels, SwitchChannelSpec{
			ParamName:       switchParam,
			TargetID:        "Outfit_" + names[i],
			Values:          chVals,
			InterpolateMode: "Nearest",
		})
	}
	maxKey := 0.0
	if nOutfits > 1 {
		maxKey = float64(nOutfits - 1)
	}
	mergedParams = append(mergedParams, map[string]any{
		"uuid":        allocUUID(),
		"name":        switchParam,
		"is_vec2":     false,
		"min":         []float64{0, 0},
		"max":         []float64{maxKey, 0},
		"defaults":    []float64{0, 0},
		"axis_points": [][]float64{axisX, {0}},
		"bindings":    switchBindings,
	})
	mergedDoc["param"] = mergedParams

	// Finalize report metrics and groups.
	report.OutputPartCount = len(keptOrder)
	for _, kp := range keptOrder {
		report.OutputVertices += kp.verts
		report.OutputTextureBytes += kp.texBytes
		if kp.isShared {
			report.SharedPartIDs = append(report.SharedPartIDs, kp.partID)
		} else {
			report.OutfitExclusiveCounts[kp.outfit]++
		}
	}
	report.VertexSavingsRatio = ratioSaved(report.InputVertices, report.OutputVertices)
	report.TextureSavingsRatio = ratioSaved(report.InputTextureBytes, report.OutputTextureBytes)

	for i := range inputs {
		gid := "Outfit_" + names[i]
		g := GroupSpec{
			ID:         gid,
			Name:       gid,
			Kind:       "Composite",
			OutfitName: names[i],
		}
		for _, kp := range keptOrder {
			if !kp.isShared && kp.outfitIdx == i {
				g.PartIDs = append(g.PartIDs, kp.partID)
			}
		}
		report.Groups = append(report.Groups, g)
	}

	// Preserve EXT_SECT from the first outfit that carries one.
	var extSect []byte
	for _, p := range parsed {
		if len(p.ExtSect) > 0 {
			extSect = p.ExtSect
			break
		}
	}

	outBytes, err := encodeINPBytes(&parsedINP{
		Doc:      mergedDoc,
		Textures: sharedTextures,
		ExtSect:  extSect,
	})
	if err != nil {
		return nil, nil, err
	}
	return outBytes, report, nil
}
