package pilot

import (
	"crypto/sha1"
	"dezirobroso/internal/skeleton"
	"fmt"
	"image"
	"math"
	"sort"
)

// InochiWriteOptions configures WriteInochiWithOptions.
type InochiWriteOptions struct {
	Scale         int
	StageZoom     int
	Profile       string            // "", ProfileStockInochi08 ("inochi2d-0.8"), "stock-inochi-0.8", or ProfileNijiliveExt ("nijilive-ext")
	AutoNormalMap *InochiAutoNormal // optional default 2.5D normal/bump map generator for parts without explicit BumpPNG
}

type inochiNijilivePathDeformer struct {
	Curve         string       `json:"curve"`
	ControlPoints [][2]float64 `json:"control_points"`
	Closed        bool         `json:"closed,omitempty"`
	TargetPart    uint32       `json:"target_part,omitempty"`
}

type inochiNijiliveGridDeformer struct {
	Columns    int    `json:"columns"`
	Rows       int    `json:"rows"`
	TargetPart uint32 `json:"target_part,omitempty"`
}

type inochiNijiliveWeld struct {
	TargetPart uint32              `json:"target"`
	Stiffness  float64             `json:"stiffness"`
	Dominance  float64             `json:"dominance,omitempty"`
	Pairs      []skeleton.WeldPair `json:"pairs"`
}

type nijiliveSkeletonExtras struct {
	paths     []skeleton.PathDeformerSpec
	grids     []string // part IDs receiving GridDeformer cages
	welds     []skeleton.WeldConstraint
	partByKey map[string]string
}

// CompileSkeletonIntoRig lowers rig.Skeleton into Inochi2D groups, joint-angle
// parameters, DQS-baked 1D/2D deformations, path/weld/RBF bakes, and native
// .inp animations. partNames maps part ID -> display name; partBounds maps
// part ID -> source-canvas pixel bounds (optional; defaults to full canvas).
func CompileSkeletonIntoRig(
	rig InochiRig,
	partNames map[string]string,
	partBounds map[string]image.Rectangle,
	canvas [2]int,
	profile string,
) (InochiRig, error) {
	compiled, _, err := compileSkeletonIntoRig(rig, partNames, partBounds, canvas, profile)
	return compiled, err
}

func compileSkeletonIntoRig(
	rig InochiRig,
	partNames map[string]string,
	partBounds map[string]image.Rectangle,
	canvas [2]int,
	profile string,
) (InochiRig, *nijiliveSkeletonExtras, error) {
	if rig.Skeleton == nil {
		return rig, nil, nil
	}
	s := rig.Skeleton
	if err := s.Validate(); err != nil {
		return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton: %w", err)
	}
	order, err := s.TopologicalOrder()
	if err != nil {
		return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton: %w", err)
	}
	bindPose, err := skeleton.EvalBindPose(s)
	if err != nil {
		return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton bind pose: %w", err)
	}

	out := rig
	out.Groups = append([]InochiGroup(nil), rig.Groups...)
	out.Parameters = append([]InochiParameter(nil), rig.Parameters...)
	out.Animations = append([]InochiAnimation(nil), rig.Animations...)
	out.Meshes = make(map[string]InochiGrid, len(rig.Meshes))
	for k, v := range rig.Meshes {
		out.Meshes[k] = v
	}

	// Build part lookup by ID and unambiguous display name.
	partByKey := make(map[string]string, len(partNames)*2)
	nameCount := make(map[string]int, len(partNames))
	for id, name := range partNames {
		partByKey[id] = id
		if name != "" {
			nameCount[name]++
		}
	}
	for id, name := range partNames {
		if name != "" && nameCount[name] == 1 {
			if _, exists := partByKey[name]; !exists {
				partByKey[name] = id
			}
		}
	}

	assignedParts := make(map[string]bool)
	for _, g := range out.Groups {
		for _, pid := range g.Parts {
			assignedParts[pid] = true
		}
	}
	existingParamNames := make(map[string]bool, len(out.Parameters))
	existingParamIDs := make(map[string]bool, len(out.Parameters))
	for _, p := range out.Parameters {
		existingParamNames[p.Name] = true
		if p.ID != "" {
			existingParamIDs[p.ID] = true
		}
	}
	existingAnims := make(map[string]bool, len(out.Animations))
	for _, a := range out.Animations {
		existingAnims[a.Name] = true
	}

	boundsForPart := func(partID string) image.Rectangle {
		if b, ok := partBounds[partID]; ok && !b.Empty() {
			return b
		}
		w, h := canvas[0], canvas[1]
		if w <= 0 {
			w = 512
		}
		if h <= 0 {
			h = 512
		}
		return image.Rect(0, 0, w, h)
	}

	restVertsForPart := func(partID string) [][2]float64 {
		b := boundsForPart(partID)
		x0, y0, x1, y1 := float64(b.Min.X), float64(b.Min.Y), float64(b.Max.X), float64(b.Max.Y)
		grid, hasGrid := out.Meshes[partID]
		if !hasGrid {
			grid = InochiGrid{Columns: 2, Rows: 2}
		}
		m := grid.mesh(x0, y0, x1, y1)
		verts := make([][2]float64, len(m.Vertices)/2)
		for i := range verts {
			verts[i] = [2]float64{m.Vertices[2*i], m.Vertices[2*i+1]}
		}
		return verts
	}

	ensurePartGrid := func(partID string, expectedVerts int) bool {
		if g, ok := out.Meshes[partID]; ok {
			if g.Topology != nil {
				return len(g.Topology.XY)/2 == expectedVerts
			}
			return g.Columns*g.Rows == expectedVerts
		}
		if expectedVerts == 4 {
			out.Meshes[partID] = InochiGrid{Columns: 2, Rows: 2}
			return true
		}
		return false
	}

	// Deterministic sorted skin keys.
	skinKeys := make([]string, 0, len(s.Skin))
	for k := range s.Skin {
		skinKeys = append(skinKeys, k)
	}
	sort.Strings(skinKeys)

	boneRank := make(map[string]int, len(order))
	for i, bn := range order {
		boneRank[bn] = i
	}

	type softPartEntry struct {
		skinKey string
		partID  string
		skin    skeleton.PartSkin
		bones   []string
	}
	rigidPartsByBone := make(map[string][]string)
	var softParts []softPartEntry
	partSkinByID := make(map[string]skeleton.PartSkin)
	partRestByID := make(map[string][][2]float64)

	for _, skinKey := range skinKeys {
		ps := s.Skin[skinKey]
		partID := partByKey[skinKey]
		if partID == "" {
			continue
		}
		rest := restVertsForPart(partID)
		partSkinByID[partID] = ps
		partRestByID[partID] = rest

		boneSet := make(map[string]bool)
		for _, vi := range ps.Vertices {
			for _, bw := range vi.Weights {
				if bw.Weight > 1e-6 {
					boneSet[bw.Bone] = true
				}
			}
		}
		if len(boneSet) == 0 {
			continue
		}
		bones := make([]string, 0, len(boneSet))
		for bn := range boneSet {
			bones = append(bones, bn)
		}
		sort.Slice(bones, func(i, j int) bool {
			return boneRank[bones[i]] < boneRank[bones[j]]
		})

		if len(bones) == 1 && !assignedParts[partID] {
			rigidPartsByBone[bones[0]] = append(rigidPartsByBone[bones[0]], partID)
			assignedParts[partID] = true
		} else if len(ps.Vertices) == len(rest) && ensurePartGrid(partID, len(rest)) {
			softParts = append(softParts, softPartEntry{
				skinKey: skinKey,
				partID:  partID,
				skin:    ps,
				bones:   bones,
			})
		}
	}

	// 1. Emit rigid FK bone hierarchy groups and joint-angle parameters.
	boneHasContent := make(map[string]bool, len(order))
	boneByName := make(map[string]skeleton.Bone, len(s.Bones))
	for _, b := range s.Bones {
		boneByName[b.Name] = b
		if len(rigidPartsByBone[b.Name]) > 0 {
			boneHasContent[b.Name] = true
		}
	}
	for i := len(order) - 1; i >= 0; i-- {
		bn := order[i]
		if boneHasContent[bn] {
			if p := boneByName[bn].Parent; p != "" {
				boneHasContent[p] = true
			}
		}
	}

	type paramRef struct {
		id   string
		axis int
		lo   float64
		hi   float64
	}
	boneParams := make(map[string]paramRef)
	boneGroupID := make(map[string]string)

	allocParamName := func(base string) string {
		if !existingParamNames[base] {
			existingParamNames[base] = true
			return base
		}
		for n := 2; ; n++ {
			cand := fmt.Sprintf("%s_%d", base, n)
			if !existingParamNames[cand] {
				existingParamNames[cand] = true
				return cand
			}
		}
	}
	allocParamID := func(base string) string {
		if !existingParamIDs[base] {
			existingParamIDs[base] = true
			return base
		}
		for n := 2; ; n++ {
			cand := fmt.Sprintf("%s_%d", base, n)
			if !existingParamIDs[cand] {
				existingParamIDs[cand] = true
				return cand
			}
		}
	}

	canvasW := float64(max(canvas[0], 1))
	canvasH := float64(max(canvas[1], 1))
	for _, bn := range order {
		if !boneHasContent[bn] {
			continue
		}
		gid := skeletonDeterministicUUID("dezirobroso/skeleton/bone-group/" + bn)
		boneGroupID[bn] = gid
		parentGID := "root"
		if p := boneByName[bn].Parent; p != "" && boneGroupID[p] != "" {
			parentGID = boneGroupID[p]
		}
		orig := bindPose.Bones[bn].Origin
		px := float32(clampSkel(orig[0], 0, canvasW))
		py := float32(clampSkel(orig[1], 0, canvasH))
		out.Groups = append(out.Groups, InochiGroup{
			Parent: parentGID,
			ID:     gid,
			Name:   "Bone::" + bn,
			Pivot:  []float32{px, py},
			Parts:  rigidPartsByBone[bn],
		})

		pid := allocParamID("skel:bone:" + bn)
		pname := allocParamName("Bone::" + bn)
		def0 := float32(0)
		out.Parameters = append(out.Parameters, InochiParameter{
			ID:      pid,
			Name:    pname,
			Keys:    []float32{-180, -90, 0, 90, 180},
			Default: &def0,
			Channels: []InochiChannel{{
				PartID:   gid,
				Property: "rotate_z",
				Values:   []float32{-math.Pi, -math.Pi / 2, 0, math.Pi / 2, math.Pi},
			}},
		})
		boneParams[bn] = paramRef{id: pid, axis: 0, lo: -180, hi: 180}
	}

	// Build resolved weld list for stock baking so seam welds stay sealed on baked keys.
	resolvedWelds := make([]skeleton.WeldConstraint, 0, len(s.Welds))
	for _, w := range s.Welds {
		pa := partByKey[w.PartA]
		pb := partByKey[w.PartB]
		if pa == "" || pb == "" {
			continue
		}
		rw := w
		rw.PartA = pa
		rw.PartB = pb
		resolvedWelds = append(resolvedWelds, rw)
	}

	applyBakedWelds := func(partID string, overrides map[string]skeleton.BoneTransform, deltas [][2]float64) [][2]float64 {
		if len(resolvedWelds) == 0 {
			return deltas
		}
		involved := false
		for _, w := range resolvedWelds {
			if w.PartA == partID || w.PartB == partID {
				involved = true
				break
			}
		}
		if !involved {
			return deltas
		}
		curPose, err := skeleton.EvalFK(s, overrides)
		if err != nil {
			return deltas
		}
		posedParts := make(map[string][][2]float64)
		for _, w := range resolvedWelds {
			for _, pid := range []string{w.PartA, w.PartB} {
				if _, ok := posedParts[pid]; ok {
					continue
				}
				rv := restVertsForPart(pid)
				if ps, ok := partSkinByID[pid]; ok && len(ps.Vertices) == len(rv) {
					posedParts[pid] = skeleton.SkinMesh(rv, nil, ps, bindPose, curPose, skeleton.SkinDQS)
				} else {
					posedParts[pid] = append([][2]float64(nil), rv...)
				}
			}
		}
		skeleton.ApplyWelds(posedParts, resolvedWelds)
		rv := restVertsForPart(partID)
		posed := posedParts[partID]
		if len(posed) != len(rv) {
			return deltas
		}
		res := make([][2]float64, len(rv))
		for i := range rv {
			res[i] = [2]float64{posed[i][0] - rv[i][0], posed[i][1] - rv[i][1]}
		}
		return res
	}

	// 2. Bake soft-skinned 2-3 bone joints via BakeJoint1D / BakeJoint2D (SkinDQS).
	// The runtime interpolates linearly between baked keys, so a coarse grid
	// turns a rotation into a chord: on {-60,0,60} a 15 degree pose is dragged a
	// quarter of the way toward the 60 degree pose and lifted well off its arc.
	angles1D, keys1D := jointAngleGrid(s.JointStepDeg)
	for _, sp := range softParts {
		rest := partRestByID[sp.partID]
		label := partNames[sp.partID]
		if label == "" || !asciiLabel(label) {
			// A display name that is not plain ASCII does not survive the
			// parameter name encoding, and actions could never match it.
			label = sp.skinKey
		}

		if len(sp.bones) == 1 {
			bn := sp.bones[0]
			baked, err := skeleton.BakeJoint1D(rest, sp.skin, s, bn, angles1D, skeleton.SkinDQS)
			if err != nil {
				return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton bake 1D %q: %w", label, err)
			}
			offsets := make([][][]float32, len(baked))
			for k, frame := range baked {
				frame = applyBakedWelds(sp.partID, map[string]skeleton.BoneTransform{bn: {RotationDeg: angles1D[k]}}, frame)
				offsets[k] = deltasToFloat32(frame)
			}
			pid := allocParamID("skel:joint1d:" + sp.partID + ":" + bn)
			pname := allocParamName("Skel::Joint::" + label + "::" + bn)
			def0 := float32(0)
			out.Parameters = append(out.Parameters, InochiParameter{
				ID:      pid,
				Name:    pname,
				Keys:    keys1D,
				Default: &def0,
				Deformations: []InochiDeformation{{
					PartID:  sp.partID,
					Offsets: offsets,
				}},
			})
			if _, ok := boneParams[bn]; !ok {
				boneParams[bn] = paramRef{id: pid, axis: 0, lo: -60, hi: 60}
			}
			continue
		}

		// Primary 2-bone joint via BakeJoint2D (SkinDQS).
		b0, b1 := sp.bones[0], sp.bones[1]
		grid2D, err := skeleton.BakeJoint2D(rest, sp.skin, s, b0, angles1D, b1, angles1D, skeleton.SkinDQS)
		if err != nil {
			return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton bake 2D %q: %w", label, err)
		}
		offsets2D := make([][][]float32, 0, len(angles1D)*len(angles1D))
		for ix, ax := range angles1D {
			for iy, ay := range angles1D {
				frame := applyBakedWelds(sp.partID, map[string]skeleton.BoneTransform{
					b0: {RotationDeg: ax},
					b1: {RotationDeg: ay},
				}, grid2D[ix][iy])
				offsets2D = append(offsets2D, deltasToFloat32(frame))
			}
		}
		pid := allocParamID("skel:joint2d:" + sp.partID)
		pname := allocParamName("Skel::Joint2D::" + label)
		def0 := float32(0)
		defY := float32(0)
		out.Parameters = append(out.Parameters, InochiParameter{
			ID:       pid,
			Name:     pname,
			Keys:     keys1D,
			KeysY:    keys1D,
			Default:  &def0,
			DefaultY: &defY,
			Deformations: []InochiDeformation{{
				PartID:  sp.partID,
				Offsets: offsets2D,
			}},
		})
		if _, ok := boneParams[b0]; !ok {
			boneParams[b0] = paramRef{id: pid, axis: 0, lo: -60, hi: 60}
		}
		if _, ok := boneParams[b1]; !ok {
			boneParams[b1] = paramRef{id: pid, axis: 1, lo: -60, hi: 60}
		}

		// Optional 3rd+ influencing bone(s) baked via 1D additive deform.
		for _, extraBone := range sp.bones[2:] {
			baked, err := skeleton.BakeJoint1D(rest, sp.skin, s, extraBone, angles1D, skeleton.SkinDQS)
			if err != nil {
				return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton bake extra joint %q: %w", label, err)
			}
			offsets := make([][][]float32, len(baked))
			for k, frame := range baked {
				frame = applyBakedWelds(sp.partID, map[string]skeleton.BoneTransform{extraBone: {RotationDeg: angles1D[k]}}, frame)
				offsets[k] = deltasToFloat32(frame)
			}
			epID := allocParamID("skel:joint1d:" + sp.partID + ":" + extraBone)
			epName := allocParamName("Skel::Joint::" + label + "::" + extraBone)
			eDef := float32(0)
			out.Parameters = append(out.Parameters, InochiParameter{
				ID:        epID,
				Name:      epName,
				MergeMode: "Additive",
				Keys:      keys1D,
				Default:   &eDef,
				Deformations: []InochiDeformation{{
					PartID:  sp.partID,
					Offsets: offsets,
				}},
			})
			if _, ok := boneParams[extraBone]; !ok {
				boneParams[extraBone] = paramRef{id: epID, axis: 0, lo: -60, hi: 60}
			}
		}
	}

	// 3. Profile-specific lowering for Paths, Welds, GridDeformers, and RBFBridges.
	var extras *nijiliveSkeletonExtras
	if isNijiliveProfile(profile) {
		extras = &nijiliveSkeletonExtras{
			paths:     append([]skeleton.PathDeformerSpec(nil), s.Paths...),
			welds:     append([]skeleton.WeldConstraint(nil), s.Welds...),
			partByKey: partByKey,
		}
		for _, sp := range softParts {
			extras.grids = append(extras.grids, sp.partID)
		}
	} else {
		// Stock Inochi2D v0.8.7: bake PathDeformers into 1D deform parameters.
		for _, pathSpec := range s.Paths {
			partID := partByKey[pathSpec.Part]
			if partID == "" {
				continue
			}
			rest := restVertsForPart(partID)
			if !ensurePartGrid(partID, len(rest)) {
				continue
			}
			offsets, err := bakePathDeformer1D(s, bindPose, pathSpec, rest)
			if err != nil {
				return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton path %q: %w", pathSpec.Name, err)
			}
			pid := allocParamID("skel:path:" + pathSpec.Name)
			pname := allocParamName("Skel::Path::" + pathSpec.Name)
			def0 := float32(0)
			out.Parameters = append(out.Parameters, InochiParameter{
				ID:        pid,
				Name:      pname,
				MergeMode: "Additive",
				Keys:      []float32{-1, 0, 1},
				Default:   &def0,
				Deformations: []InochiDeformation{{
					PartID:  partID,
					Offsets: offsets,
				}},
			})
		}
	}

	// Bake RBF bridges into 1D/2D stock deform parameters.
	for _, rbfSpec := range s.RBFBridges {
		compiled, err := skeleton.CompileRBF(rbfSpec)
		if err != nil {
			return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton rbf %q: %w", rbfSpec.Name, err)
		}
		dim := len(rbfSpec.Poses[0].Coords)
		var queries [][]float64
		var keysX, keysY []float32
		if dim == 1 {
			keysX = []float32{-1, 0, 1}
			queries = [][]float64{{-1}, {0}, {1}}
		} else {
			keysX = []float32{-1, 0, 1}
			keysY = []float32{-1, 0, 1}
			for _, x := range []float64{-1, 0, 1} {
				for _, y := range []float64{-1, 0, 1} {
					q := make([]float64, dim)
					q[0], q[1] = x, y
					queries = append(queries, q)
				}
			}
		}
		perPartFrames := make(map[string][][][]float32)
		partOrder := make([]string, 0)
		for qi, q := range queries {
			res, err := compiled.Eval(q)
			if err != nil {
				return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton rbf %q eval: %w", rbfSpec.Name, err)
			}
			keys := make([]string, 0, len(res))
			for pk := range res {
				keys = append(keys, pk)
			}
			sort.Strings(keys)
			for _, pk := range keys {
				partID := partByKey[pk]
				if partID == "" {
					continue
				}
				deltas := res[pk]
				if !ensurePartGrid(partID, len(deltas)) {
					continue
				}
				if _, exists := perPartFrames[partID]; !exists {
					perPartFrames[partID] = make([][][]float32, len(queries))
					partOrder = append(partOrder, partID)
				}
				perPartFrames[partID][qi] = deltasToFloat32(deltas)
			}
		}
		if len(perPartFrames) == 0 {
			continue
		}
		deforms := make([]InochiDeformation, 0, len(partOrder))
		for _, pid := range partOrder {
			frames := perPartFrames[pid]
			// Fill any missing frame with zeros.
			nv := len(restVertsForPart(pid))
			for i := range frames {
				if frames[i] == nil {
					frames[i] = zeroOffsets(nv)
				}
			}
			deforms = append(deforms, InochiDeformation{PartID: pid, Offsets: frames})
		}
		p := InochiParameter{
			ID:           allocParamID("skel:rbf:" + rbfSpec.Name),
			Name:         allocParamName("Skel::RBF::" + rbfSpec.Name),
			MergeMode:    "Additive",
			Keys:         keysX,
			Default:      float32Ptr(0),
			Deformations: deforms,
		}
		if len(keysY) > 0 {
			p.KeysY = keysY
			p.DefaultY = float32Ptr(0)
		}
		out.Parameters = append(out.Parameters, p)
	}

	// 4. Bake Clips -> native .inp "animations" via BakeClipToFKAngles (full TRS + root motion).
	const clipFPS = 30.0
	ensureBoneChannelParam := func(bn, channel, paramSuffix string, minV, maxV float32) (paramRef, bool) {
		gid := boneGroupID[bn]
		if gid == "" {
			gid = skeletonDeterministicUUID("dezirobroso/skeleton/bone-group/" + bn)
			boneGroupID[bn] = gid
			parentGID := "root"
			if p := boneByName[bn].Parent; p != "" && boneGroupID[p] != "" {
				parentGID = boneGroupID[p]
			}
			orig := bindPose.Bones[bn].Origin
			px := float32(clampSkel(orig[0], 0, canvasW))
			py := float32(clampSkel(orig[1], 0, canvasH))
			out.Groups = append(out.Groups, InochiGroup{
				Parent: parentGID,
				ID:     gid,
				Name:   "Bone::" + bn,
				Pivot:  []float32{px, py},
			})
		}
		pid := allocParamID(fmt.Sprintf("skel:%s:%s", channel, bn))
		pname := allocParamName(fmt.Sprintf("Skel::%s::%s", paramSuffix, bn))
		defV := float32(0)
		if channel == "scale_x" || channel == "scale_y" {
			defV = 1
		}
		out.Parameters = append(out.Parameters, InochiParameter{
			ID:        pid,
			Name:      pname,
			MergeMode: "Additive",
			Keys:      []float32{minV, defV, maxV},
			Default:   &defV,
			Channels: []InochiChannel{{
				PartID:   gid,
				Property: channel,
				Values:   []float32{minV, defV, maxV},
			}},
		})
		return paramRef{id: pid, axis: 0, lo: float64(minV), hi: float64(maxV)}, true
	}

	// 3b. Bake any IKConstraint with BakeParam2D == true into a stock 2D parameter.
	for _, ik := range s.IK {
		if !ik.BakeParam2D {
			continue
		}
		ikBoneSet := make(map[string]bool, len(ik.Bones))
		for _, bn := range ik.Bones {
			ikBoneSet[bn] = true
		}
		cols, rows := ik.BakeGrid[0], ik.BakeGrid[1]
		if cols < 2 {
			cols = 3
		}
		if rows < 2 {
			rows = 3
		}
		var deforms []InochiDeformation
		var keysX, keysY []float32
		for _, sp := range softParts {
			touches := false
			for _, bn := range sp.bones {
				if ikBoneSet[bn] {
					touches = true
					break
				}
			}
			if !touches {
				continue
			}
			rest := restVertsForPart(sp.partID)
			if !ensurePartGrid(sp.partID, len(rest)) {
				continue
			}
			baked2D, err := skeleton.BakeIKParam2D(rest, sp.skin, s, ik.Name, ik.BakeMin, ik.BakeMax, cols, rows, skeleton.SkinDQS, skeleton.BakeAdaptiveOptions{
				MaxErrorPx: ik.BakeMaxErrPx,
			})
			if err != nil {
				return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton ik2d %q: %w", ik.Name, err)
			}
			if len(keysX) == 0 {
				keysX = make([]float32, len(baked2D.KeysX))
				for i, v := range baked2D.KeysX {
					keysX[i] = float32(v)
				}
				keysY = make([]float32, len(baked2D.KeysY))
				for i, v := range baked2D.KeysY {
					keysY[i] = float32(v)
				}
			}
			var frames [][][]float32
			for ix := range baked2D.Grid {
				for iy := range baked2D.Grid[ix] {
					frames = append(frames, deltasToFloat32(baked2D.Grid[ix][iy]))
				}
			}
			deforms = append(deforms, InochiDeformation{
				PartID:  sp.partID,
				Offsets: frames,
			})
		}
		if len(deforms) > 0 && len(keysX) >= 2 && len(keysY) >= 2 {
			out.Parameters = append(out.Parameters, InochiParameter{
				ID:           allocParamID("skel:ik2d:" + ik.Name),
				Name:         allocParamName("Skel::IK2D::" + ik.Name),
				MergeMode:    "Additive",
				Keys:         keysX,
				KeysY:        keysY,
				Default:      float32Ptr(0),
				DefaultY:     float32Ptr(0),
				Deformations: deforms,
			})
		}
	}

	boneTXParams := make(map[string]paramRef)
	boneTYParams := make(map[string]paramRef)
	boneSXParams := make(map[string]paramRef)
	boneSYParams := make(map[string]paramRef)

	for _, clip := range s.Clips {
		if existingAnims[clip.Name] {
			continue
		}
		baked, err := skeleton.BakeClipToFKAngles(s, clip, clipFPS)
		if err != nil {
			return InochiRig{}, nil, fmt.Errorf("E_INOCHI_RIG: skeleton clip %q: %w", clip.Name, err)
		}
		type laneID struct {
			param string
			axis  int
		}
		seenLane := map[laneID]bool{}
		var lanes []InochiAnimationLane
		for _, bn := range order {
			samples := baked.BoneTracks[bn]
			if len(samples) == 0 {
				continue
			}
			if ref, ok := boneParams[bn]; ok {
				lid := laneID{param: ref.id, axis: ref.axis}
				if !seenLane[lid] {
					seenLane[lid] = true
					frames := make([]InochiAnimationFrame, 0, len(samples))
					for _, sm := range samples {
						val := clampSkel(sm.DeltaRotationDeg, ref.lo, ref.hi)
						frames = append(frames, InochiAnimationFrame{
							Frame: sm.Frame,
							Value: float32(val),
						})
					}
					lanes = append(lanes, InochiAnimationLane{
						Param:         ref.id,
						Axis:          ref.axis,
						Interpolation: "Linear",
						MergeMode:     "Forced",
						Frames:        frames,
					})
				}
			}

			// Emit full TRS (translate_x, translate_y, scale_x, scale_y) lanes when animated.
			var maxDX, maxDY, maxDSX, maxDSY float64
			for _, sm := range samples {
				if v := math.Abs(sm.DeltaX); v > maxDX {
					maxDX = v
				}
				if v := math.Abs(sm.DeltaY); v > maxDY {
					maxDY = v
				}
				if v := math.Abs(sm.ScaleX - 1.0); v > maxDSX {
					maxDSX = v
				}
				if v := math.Abs(sm.ScaleY - 1.0); v > maxDSY {
					maxDSY = v
				}
			}
			emitTRSLane := func(channel, suffix string, maxDelta float64, cache map[string]paramRef, isScale bool, getter func(skeleton.BakedBoneSample) float64) {
				if maxDelta <= 1e-4 {
					return
				}
				ref, ok := cache[bn]
				if !ok {
					minV, maxV := float32(-math.Max(1.0, maxDelta*1.25)), float32(math.Max(1.0, maxDelta*1.25))
					if isScale {
						minV, maxV = float32(math.Max(0.1, 1.0-maxDelta*1.25)), float32(1.0+maxDelta*1.25)
					}
					created, ok2 := ensureBoneChannelParam(bn, channel, suffix, minV, maxV)
					if !ok2 {
						return
					}
					ref = created
					cache[bn] = ref
				}
				lid := laneID{param: ref.id, axis: ref.axis}
				if seenLane[lid] {
					return
				}
				seenLane[lid] = true
				frames := make([]InochiAnimationFrame, 0, len(samples))
				for _, sm := range samples {
					frames = append(frames, InochiAnimationFrame{
						Frame: sm.Frame,
						Value: float32(clampSkel(getter(sm), ref.lo, ref.hi)),
					})
				}
				lanes = append(lanes, InochiAnimationLane{
					Param:         ref.id,
					Axis:          ref.axis,
					Interpolation: "Linear",
					MergeMode:     "Forced",
					Frames:        frames,
				})
			}
			emitTRSLane("translate_x", "TX", maxDX, boneTXParams, false, func(sm skeleton.BakedBoneSample) float64 { return sm.DeltaX })
			emitTRSLane("translate_y", "TY", maxDY, boneTYParams, false, func(sm skeleton.BakedBoneSample) float64 { return sm.DeltaY })
			emitTRSLane("scale_x", "SX", maxDSX, boneSXParams, true, func(sm skeleton.BakedBoneSample) float64 { return sm.ScaleX })
			emitTRSLane("scale_y", "SY", maxDSY, boneSYParams, true, func(sm skeleton.BakedBoneSample) float64 { return sm.ScaleY })
		}
		paramTrackNames := make([]string, 0, len(baked.ParamTracks))
		for pn := range baked.ParamTracks {
			paramTrackNames = append(paramTrackNames, pn)
		}
		sort.Strings(paramTrackNames)
		for _, pn := range paramTrackNames {
			if !existingParamIDs[pn] && !existingParamNames[pn] {
				continue
			}
			lid := laneID{param: pn, axis: 0}
			if seenLane[lid] {
				continue
			}
			seenLane[lid] = true
			samples := baked.ParamTracks[pn]
			frames := make([]InochiAnimationFrame, 0, len(samples))
			for fi, kf := range samples {
				frames = append(frames, InochiAnimationFrame{
					Frame: fi,
					Value: float32(kf.Value),
				})
			}
			if len(frames) > 0 {
				lanes = append(lanes, InochiAnimationLane{
					Param:         pn,
					Axis:          0,
					Interpolation: "Linear",
					MergeMode:     "Forced",
					Frames:        frames,
				})
			}
		}
		if len(lanes) > 0 {
			length := baked.FrameCount
			if length < 1 {
				length = 1
			}
			out.Animations = append(out.Animations, InochiAnimation{
				Name:     clip.Name,
				Timestep: float32(1.0 / clipFPS),
				Length:   length,
				Lanes:    lanes,
			})
			existingAnims[clip.Name] = true
		}
	}

	return out, extras, nil
}

func bakePathDeformer1D(s *skeleton.Skeleton, bindPose *skeleton.Pose, spec skeleton.PathDeformerSpec, restVerts [][2]float64) ([][][]float32, error) {
	hasControlBones := false
	for _, bn := range spec.ControlBones {
		if bn != "" {
			hasControlBones = true
			break
		}
	}
	evalAt := func(sign float64) ([][]float32, error) {
		if sign == 0 {
			return zeroOffsets(len(restVerts)), nil
		}
		var posed skeleton.PathDeformerSpec
		if hasControlBones {
			overrides := make(map[string]skeleton.BoneTransform)
			for _, bn := range spec.ControlBones {
				if bn != "" {
					overrides[bn] = skeleton.BoneTransform{RotationDeg: sign * 30.0}
				}
			}
			curPose, err := skeleton.EvalFK(s, overrides)
			if err != nil {
				return nil, err
			}
			posed = skeleton.BuildPosedPath(spec, bindPose, curPose)
		} else {
			posed = spec
			posed.ControlPoints = make([][2]float64, len(spec.ControlPoints))
			copy(posed.ControlPoints, spec.ControlPoints)
			var totalLen float64
			for i := 1; i < len(spec.ControlPoints); i++ {
				dx := spec.ControlPoints[i][0] - spec.ControlPoints[i-1][0]
				dy := spec.ControlPoints[i][1] - spec.ControlPoints[i-1][1]
				totalLen += math.Hypot(dx, dy)
			}
			amp := math.Max(totalLen*0.15, 4.0)
			n := len(posed.ControlPoints)
			for i := 1; i < n; i++ {
				t := float64(i) / float64(max(n-1, 1))
				posed.ControlPoints[i][0] += sign * amp * t * t
			}
		}
		deformed, err := skeleton.EvalPathDeformer(restVerts, spec, posed)
		if err != nil {
			return nil, err
		}
		deltas := make([][2]float64, len(restVerts))
		for i := range restVerts {
			deltas[i] = [2]float64{deformed[i][0] - restVerts[i][0], deformed[i][1] - restVerts[i][1]}
		}
		return deltasToFloat32(deltas), nil
	}
	neg, err := evalAt(-1)
	if err != nil {
		return nil, err
	}
	neu, err := evalAt(0)
	if err != nil {
		return nil, err
	}
	pos, err := evalAt(1)
	if err != nil {
		return nil, err
	}
	return [][][]float32{neg, neu, pos}, nil
}

func attachNijiliveSkeletonExtras(root *inochiNode, extras *nijiliveSkeletonExtras, partNodes map[string]*inochiNode, used map[uint32]string, scale float64) {
	if extras == nil {
		return
	}
	nextID := func(ns, key string) uint32 {
		id := psdFileID(ns, key)
		for used[id] != "" || id == 0 || id >= inochiUnsetID-2 {
			id++
		}
		used[id] = ns + ":" + key
		return id
	}
	for _, path := range extras.paths {
		var targetUUID uint32
		if pid := extras.partByKey[path.Part]; pid != "" {
			if pn := partNodes[pid]; pn != nil {
				targetUUID = pn.ID
			}
		}
		pts := make([][2]float64, len(path.ControlPoints))
		for i, pt := range path.ControlPoints {
			pts[i] = [2]float64{pt[0] * scale, pt[1] * scale}
		}
		curve := string(path.Curve)
		if curve == "" {
			curve = string(skeleton.PathCurveCatmullRom)
		}
		node := newInochiNode(nextID("nijilive-path", path.Name), path.Name, "PathDeformer", [2]float64{})
		node.pathDeformer = &inochiNijilivePathDeformer{
			Curve:         curve,
			ControlPoints: pts,
			Closed:        path.Closed,
			TargetPart:    targetUUID,
		}
		root.Children = append(root.Children, node)
	}
	for _, pid := range extras.grids {
		pn := partNodes[pid]
		if pn == nil {
			continue
		}
		node := newInochiNode(nextID("nijilive-grid", pid), pn.Name+" GridDeformer", "GridDeformer", [2]float64{})
		node.gridDeformer = &inochiNijiliveGridDeformer{
			Columns:    2,
			Rows:       2,
			TargetPart: pn.ID,
		}
		root.Children = append(root.Children, node)
	}
	for _, w := range extras.welds {
		pidA := extras.partByKey[w.PartA]
		pidB := extras.partByKey[w.PartB]
		nodeA, nodeB := partNodes[pidA], partNodes[pidB]
		if nodeA == nil || nodeB == nil || nodeA.inochiDrawable == nil {
			continue
		}
		nodeA.inochiDrawable.Welded = append(nodeA.inochiDrawable.Welded, inochiNijiliveWeld{
			TargetPart: nodeB.ID,
			Stiffness:  w.Stiffness,
			Dominance:  w.Dominance,
			Pairs:      append([]skeleton.WeldPair(nil), w.Pairs...),
		})
	}
}

func deltasToFloat32(deltas [][2]float64) [][]float32 {
	out := make([][]float32, len(deltas))
	for i, d := range deltas {
		dx := clampSkel(d[0], -MaxCanvasDimension, MaxCanvasDimension)
		dy := clampSkel(d[1], -MaxCanvasDimension, MaxCanvasDimension)
		out[i] = []float32{float32(dx), float32(dy)}
	}
	return out
}

func zeroOffsets(n int) [][]float32 {
	out := make([][]float32, n)
	for i := range n {
		out[i] = []float32{0, 0}
	}
	return out
}

// asciiLabel reports whether a parameter label survives the model name
// encoding unchanged.
func asciiLabel(label string) bool {
	for _, r := range label {
		if r > 0x7e || r < 0x20 {
			return false
		}
	}
	return true
}

// jointAngleGrid returns the baked joint-angle keys spanning ±60 degrees.
// Baked joints interpolate linearly between keys, so the spacing decides how
// closely a driven angle follows a true rotation. A 2D joint squares the key
// count, so the grid is capped to keep a fine step from exploding the model.
func jointAngleGrid(stepDeg float64) ([]float64, []float32) {
	const limit = 60.0
	const maxSteps = 12
	if stepDeg <= 0 || stepDeg > limit {
		stepDeg = 15
	}
	n := int(math.Round(limit / stepDeg))
	if n < 1 {
		n = 1
	}
	if n > maxSteps {
		n = maxSteps
	}
	step := limit / float64(n)
	angles := make([]float64, 0, 2*n+1)
	keys := make([]float32, 0, 2*n+1)
	for i := -n; i <= n; i++ {
		a := float64(i) * step
		angles = append(angles, a)
		keys = append(keys, float32(a))
	}
	return angles, keys
}

func clampSkel(v, lo, hi float64) float64 {	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func float32Ptr(v float32) *float32 { return &v }

func skeletonDeterministicUUID(name string) string {
	ns := [16]byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	h := sha1.New()
	_, _ = h.Write(ns[:])
	_, _ = h.Write([]byte(name))
	var sum [20]byte
	h.Sum(sum[:0])
	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}
