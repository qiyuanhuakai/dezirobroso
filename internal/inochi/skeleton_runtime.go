package inochi

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"dezirobroso/internal/cloth"
	"dezirobroso/internal/skeleton"
)

type boundSkeletonPart struct {
	key         string
	nodeName    string
	uuid        uint32
	worldOffset [2]float64
	restLocal   [][2]float64
	restWorld   [][2]float64
}

// SkeletonPlayer evaluates a declarative skeleton.Skeleton in real time against
// a decoded Inochi2D Model, producing DZI5 live VertexOverride payloads for
// Renderer.RenderWithDeforms and post-skinned world-space vertex arrays for
// downstream XPBD cloth/secondary physics.
type SkeletonPlayer struct {
	model         *Model
	skel          *skeleton.Skeleton
	mode          skeleton.SkinMode
	bindPose      *skeleton.Pose
	lastPose      *skeleton.Pose
	lastClip      skeleton.ClipEvalResult
	parts         []boundSkeletonPart
	partIndex     map[string]int
	compiledRBFs  []*skeleton.CompiledRBF
	rbfDrivers    map[string]float64
	pathOverrides map[string][][2]float64
	elapsed       float64
}

// NewSkeletonPlayer binds skel to the Part meshes in m and precomputes the
// rest bind pose and compiled RBF bridge operators. If mode is empty,
// skeleton.SkinDQS (volume-preserving 2D dual-quaternion skinning) is used.
func NewSkeletonPlayer(m *Model, skel *skeleton.Skeleton, mode skeleton.SkinMode) (*SkeletonPlayer, error) {
	if m == nil {
		return nil, errors.New("skeleton player: nil model")
	}
	if skel == nil {
		return nil, errors.New("skeleton player: nil skeleton")
	}
	if err := skel.Validate(); err != nil {
		return nil, fmt.Errorf("skeleton player: invalid skeleton: %w", err)
	}
	if mode == "" {
		mode = skeleton.SkinDQS
	}
	if mode != skeleton.SkinDQS && mode != skeleton.SkinLBS {
		return nil, fmt.Errorf("skeleton player: unsupported skin mode %q", mode)
	}

	root, err := m.Tree()
	if err != nil {
		return nil, fmt.Errorf("skeleton player: read model tree: %w", err)
	}

	// Collect all Part nodes with their accumulated rest-pose world translation.
	type partInfo struct {
		node        *Node
		worldOffset [2]float64
		restLocal   [][2]float64
		restWorld   [][2]float64
	}
	byID := map[uint32]partInfo{}
	byName := map[string][]uint32{}
	var walk func(n *Node, ox, oy float64) error
	walk = func(n *Node, ox, oy float64) error {
		if n == nil {
			return nil
		}
		wx := ox + n.Transform.Trans[0]
		wy := oy + n.Transform.Trans[1]
		if n.Type == "Part" {
			if len(n.Mesh.Verts)%2 != 0 {
				return fmt.Errorf("part #%d (%s) has odd vertex coordinate length", n.ID, n.Name)
			}
			vCount := len(n.Mesh.Verts) / 2
			restLocal := make([][2]float64, vCount)
			restWorld := make([][2]float64, vCount)
			for i := 0; i < vCount; i++ {
				lx, ly := n.Mesh.Verts[2*i], n.Mesh.Verts[2*i+1]
				restLocal[i] = [2]float64{lx, ly}
				restWorld[i] = [2]float64{lx + wx, ly + wy}
			}
			byID[n.ID] = partInfo{
				node:        n,
				worldOffset: [2]float64{wx, wy},
				restLocal:   restLocal,
				restWorld:   restWorld,
			}
			byName[n.Name] = append(byName[n.Name], n.ID)
		}
		for _, ch := range n.Children {
			if err := walk(ch, wx, wy); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, 0, 0); err != nil {
		return nil, fmt.Errorf("skeleton player: %w", err)
	}

	resolvePart := func(key string) (partInfo, error) {
		if ids := byName[key]; len(ids) == 1 {
			return byID[ids[0]], nil
		} else if len(ids) > 1 {
			return partInfo{}, fmt.Errorf("ambiguous part name %q (%d matching parts; use #UUID)", key, len(ids))
		}
		rawID := strings.TrimPrefix(strings.TrimSpace(key), "#")
		if rawID != "" {
			if parsed, perr := strconv.ParseUint(rawID, 10, 32); perr == nil {
				if info, ok := byID[uint32(parsed)]; ok {
					return info, nil
				}
			}
		}
		return partInfo{}, fmt.Errorf("skeleton references unknown model part %q", key)
	}

	// Gather all unique part keys referenced anywhere in the skeleton.
	keySet := map[string]bool{}
	for k := range skel.Skin {
		keySet[k] = true
	}
	for _, pathSpec := range skel.Paths {
		if pathSpec.Part != "" {
			keySet[pathSpec.Part] = true
		}
	}
	for _, w := range skel.Welds {
		if w.PartA != "" {
			keySet[w.PartA] = true
		}
		if w.PartB != "" {
			keySet[w.PartB] = true
		}
	}
	for _, rbf := range skel.RBFBridges {
		for _, pose := range rbf.Poses {
			for k := range pose.Deltas {
				keySet[k] = true
			}
		}
	}

	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]boundSkeletonPart, 0, len(keys))
	partIndex := make(map[string]int, len(keys))
	seenUUID := map[uint32]string{}
	for _, k := range keys {
		info, rerr := resolvePart(k)
		if rerr != nil {
			return nil, fmt.Errorf("skeleton player: %w", rerr)
		}
		if prevKey, dup := seenUUID[info.node.ID]; dup {
			return nil, fmt.Errorf("skeleton player: part keys %q and %q both resolve to part #%d", prevKey, k, info.node.ID)
		}
		seenUUID[info.node.ID] = k
		if skin, hasSkin := skel.Skin[k]; hasSkin && len(skin.Vertices) > len(info.restWorld) {
			return nil, fmt.Errorf("skeleton player: skin for part %q has %d vertices, model part #%d only has %d", k, len(skin.Vertices), info.node.ID, len(info.restWorld))
		}
		partIndex[k] = len(parts)
		parts = append(parts, boundSkeletonPart{
			key:         k,
			nodeName:    info.node.Name,
			uuid:        info.node.ID,
			worldOffset: info.worldOffset,
			restLocal:   info.restLocal,
			restWorld:   info.restWorld,
		})
	}

	bindPose, err := skeleton.EvalBindPose(skel)
	if err != nil {
		return nil, fmt.Errorf("skeleton player: bind pose: %w", err)
	}

	compiledRBFs := make([]*skeleton.CompiledRBF, len(skel.RBFBridges))
	for i, spec := range skel.RBFBridges {
		c, cerr := skeleton.CompileRBF(spec)
		if cerr != nil {
			return nil, fmt.Errorf("skeleton player: compile rbf %q: %w", spec.Name, cerr)
		}
		compiledRBFs[i] = c
	}

	return &SkeletonPlayer{
		model:        m,
		skel:         skel,
		mode:         mode,
		bindPose:     bindPose,
		lastPose:     bindPose,
		parts:        parts,
		partIndex:    partIndex,
		compiledRBFs: compiledRBFs,
	}, nil
}

// SkinMode returns the active skinning algorithm (SkinDQS or SkinLBS).
func (p *SkeletonPlayer) SkinMode() skeleton.SkinMode {
	if p == nil {
		return skeleton.SkinDQS
	}
	return p.mode
}

// SetSkinMode switches between SkinDQS and SkinLBS at runtime.
func (p *SkeletonPlayer) SetSkinMode(mode skeleton.SkinMode) error {
	if p == nil {
		return errors.New("skeleton player is nil")
	}
	if mode != skeleton.SkinDQS && mode != skeleton.SkinLBS {
		return fmt.Errorf("unsupported skin mode %q", mode)
	}
	p.mode = mode
	return nil
}

// BindPose returns the precomputed rest-pose skeleton evaluation.
func (p *SkeletonPlayer) BindPose() *skeleton.Pose {
	if p == nil {
		return nil
	}
	return p.bindPose
}

// Pose returns the most recently evaluated skeletal Pose.
func (p *SkeletonPlayer) Pose() *skeleton.Pose {
	if p == nil {
		return nil
	}
	return p.lastPose
}

// LastClipResult returns the clip evaluation result from the last Step call.
func (p *SkeletonPlayer) LastClipResult() skeleton.ClipEvalResult {
	if p == nil {
		return skeleton.ClipEvalResult{}
	}
	return p.lastClip
}

// Elapsed returns cumulative stepped time in seconds.
func (p *SkeletonPlayer) Elapsed() float64 {
	if p == nil {
		return 0
	}
	return p.elapsed
}

// Reset clears elapsed time, runtime overrides, and resets Pose to bind pose.
func (p *SkeletonPlayer) Reset() {
	if p == nil {
		return
	}
	p.elapsed = 0
	p.lastPose = p.bindPose
	p.lastClip = skeleton.ClipEvalResult{}
	p.rbfDrivers = nil
	p.pathOverrides = nil
}

// PartUUID returns the Model Part UUID mapped to the given skeleton part key.
func (p *SkeletonPlayer) PartUUID(partKey string) (uint32, bool) {
	if p == nil {
		return 0, false
	}
	idx, ok := p.partIndex[partKey]
	if !ok {
		return 0, false
	}
	return p.parts[idx].uuid, true
}

// RestVertices returns a copy of the rest-pose world-space vertices for partKey.
func (p *SkeletonPlayer) RestVertices(partKey string) [][2]float64 {
	if p == nil {
		return nil
	}
	idx, ok := p.partIndex[partKey]
	if !ok {
		return nil
	}
	out := make([][2]float64, len(p.parts[idx].restWorld))
	copy(out, p.parts[idx].restWorld)
	return out
}

// SetRBFDriver sets an explicit scalar driver value used by RBF bridges on
// subsequent Step calls.
func (p *SkeletonPlayer) SetRBFDriver(name string, value float64) {
	if p == nil || name == "" {
		return
	}
	if p.rbfDrivers == nil {
		p.rbfDrivers = map[string]float64{}
	}
	p.rbfDrivers[name] = value
}

// ClearRBFDrivers clears all explicit RBF driver overrides.
func (p *SkeletonPlayer) ClearRBFDrivers() {
	if p != nil {
		p.rbfDrivers = nil
	}
}

// SetPathControlPoints sets explicit world-space control points for a named
// PathDeformer on subsequent Step calls (overriding bone-driven control points).
func (p *SkeletonPlayer) SetPathControlPoints(pathName string, pts [][2]float64) {
	if p == nil || pathName == "" {
		return
	}
	if p.pathOverrides == nil {
		p.pathOverrides = map[string][][2]float64{}
	}
	cp := make([][2]float64, len(pts))
	copy(cp, pts)
	p.pathOverrides[pathName] = cp
}

// ClearPathControlPoints clears all explicit path deformer control-point overrides.
func (p *SkeletonPlayer) ClearPathControlPoints() {
	if p != nil {
		p.pathOverrides = nil
	}
}

// Step evaluates one real-time skeletal frame:
//  1. Evaluates multi-clip tracks via skeleton.EvaluateClipsFull.
//  2. Solves forward kinematics via skeleton.EvalFK.
//  3. Solves inverse kinematics via skeleton.SolveIK (merging runtime ikTargets
//     on top of clip IK tracks and applying animated IK mix/bend overrides).
//  4. Applies rest-space localParamDeltas strictly BEFORE skinning via
//     skeleton.SkinMesh (DQS or LBS).
//  5. Applies PathDeformers via skeleton.BuildPosedPath + EvalPathDeformer.
//  6. Evaluates compiled RBF pose-space corrective bridges via CompiledRBF.Eval.
//  7. Applies cross-part seam welding via skeleton.ApplyWelds.
//
// Returns:
//   - []VertexOverride ready for Renderer.RenderWithDeforms (DZI5), containing
//     part-local rest-relative displacements for each bound part.
//   - map[string][][2]float64 containing the final posed world-space vertices
//     per bound part, ready for XPBD ClothPlayers anchor targets.
func (p *SkeletonPlayer) Step(
	dt float64,
	tracks []skeleton.TrackState,
	ikTargets map[string][2]float64,
	localParamDeltas map[string][][2]float64,
) ([]VertexOverride, map[string][][2]float64, error) {
	if p == nil {
		return nil, nil, errors.New("skeleton player is nil")
	}
	if math.IsNaN(dt) || math.IsInf(dt, 0) || dt < 0 {
		return nil, nil, fmt.Errorf("skeleton player: invalid dt %g", dt)
	}
	p.elapsed += dt

	// 1. Multi-clip evaluation.
	clipRes := skeleton.EvaluateClipsFull(p.skel, tracks)

	// 2. Forward kinematics.
	curPose, err := skeleton.EvalFK(p.skel, clipRes.BoneOverrides)
	if err != nil {
		return nil, nil, fmt.Errorf("skeleton player: FK: %w", err)
	}

	// 3. Inverse kinematics (runtime ikTargets override clip IK targets).
	if len(p.skel.IK) > 0 {
		var mergedTargets map[string][2]float64
		if len(clipRes.IKTargets) > 0 || len(ikTargets) > 0 {
			mergedTargets = make(map[string][2]float64, len(clipRes.IKTargets)+len(ikTargets))
			for k, v := range clipRes.IKTargets {
				mergedTargets[k] = v
			}
			for k, v := range ikTargets {
				if math.IsNaN(v[0]) || math.IsInf(v[0], 0) || math.IsNaN(v[1]) || math.IsInf(v[1], 0) {
					return nil, nil, fmt.Errorf("skeleton player: non-finite IK target for %q", k)
				}
				mergedTargets[k] = v
			}
		}
		ikSkel := p.skel
		if len(clipRes.IKMix) > 0 || len(clipRes.IKBend) > 0 {
			shallow := *p.skel
			ikCopy := make([]skeleton.IKConstraint, len(p.skel.IK))
			copy(ikCopy, p.skel.IK)
			for i := range ikCopy {
				if m, ok := clipRes.IKMix[ikCopy[i].Name]; ok {
					ikCopy[i].Mix = m
				}
				if b, ok := clipRes.IKBend[ikCopy[i].Name]; ok {
					ikCopy[i].BendPositive = b
				}
			}
			shallow.IK = ikCopy
			ikSkel = &shallow
		}
		if err := skeleton.SolveIK(ikSkel, curPose, mergedTargets); err != nil {
			return nil, nil, fmt.Errorf("skeleton player: IK: %w", err)
		}
	}

	// 4. Rest-space localParamDeltas -> DQS/LBS skeletal skinning.
	posed := make(map[string][][2]float64, len(p.parts))
	for _, bp := range p.parts {
		var deltas [][2]float64
		if localParamDeltas != nil {
			if d, ok := localParamDeltas[bp.key]; ok {
				deltas = d
			} else if d, ok := localParamDeltas[bp.nodeName]; ok {
				deltas = d
			}
		}
		if skin, hasSkin := p.skel.Skin[bp.key]; hasSkin {
			posed[bp.key] = skeleton.SkinMesh(bp.restWorld, deltas, skin, p.bindPose, curPose, p.mode)
		} else {
			verts := make([][2]float64, len(bp.restWorld))
			for i, v := range bp.restWorld {
				if i < len(deltas) {
					v[0] += deltas[i][0]
					v[1] += deltas[i][1]
				}
				verts[i] = v
			}
			posed[bp.key] = verts
		}
	}

	// 5. Path deformers.
	for _, pathSpec := range p.skel.Paths {
		verts, ok := posed[pathSpec.Part]
		if !ok {
			continue
		}
		posedPath := skeleton.BuildPosedPath(pathSpec, p.bindPose, curPose)
		if p.pathOverrides != nil {
			if ovPts, hasOv := p.pathOverrides[pathSpec.Name]; hasOv && len(ovPts) == len(posedPath.ControlPoints) {
				posedPath.ControlPoints = ovPts
			}
		}
		if controlPointsEqual(pathSpec.ControlPoints, posedPath.ControlPoints) {
			continue
		}
		deformed, perr := skeleton.EvalPathDeformer(verts, pathSpec, posedPath)
		if perr != nil {
			return nil, nil, fmt.Errorf("skeleton player: path deformer %q: %w", pathSpec.Name, perr)
		}
		posed[pathSpec.Part] = deformed
	}

	// 6. RBF pose-space corrective bridges.
	for i, bridge := range p.skel.RBFBridges {
		compiled := p.compiledRBFs[i]
		if compiled == nil {
			continue
		}
		query := p.buildRBFQuery(bridge, curPose, clipRes)
		rbfDeltas, rerr := compiled.Eval(query)
		if rerr != nil {
			return nil, nil, fmt.Errorf("skeleton player: rbf bridge %q: %w", bridge.Name, rerr)
		}
		for partKey, deltas := range rbfDeltas {
			verts, ok := posed[partKey]
			if !ok {
				continue
			}
			n := min(len(verts), len(deltas))
			for vi := 0; vi < n; vi++ {
				verts[vi][0] += deltas[vi][0]
				verts[vi][1] += deltas[vi][1]
			}
		}
	}

	// 7. Seam welding (runs last so cross-part seams remain sealed).
	if len(p.skel.Welds) > 0 {
		skeleton.ApplyWelds(posed, p.skel.Welds)
	}

	p.lastPose = curPose
	p.lastClip = clipRes

	// Convert world-space posed vertices into DZI5 part-local additive deltas.
	overrides := make([]VertexOverride, 0, len(p.parts))
	for _, bp := range p.parts {
		pv := posed[bp.key]
		deltas := make([][2]float32, len(bp.restWorld))
		for i, rest := range bp.restWorld {
			deltas[i] = [2]float32{
				float32(pv[i][0] - rest[0]),
				float32(pv[i][1] - rest[1]),
			}
		}
		overrides = append(overrides, VertexOverride{
			PartUUID: bp.uuid,
			Deltas:   deltas,
		})
	}
	return overrides, posed, nil
}

// ClothAnchorTargets converts a part's post-skinned world-space vertices from
// Step into cloth.Point targets consumable by XPBD cloth solvers.
func ClothAnchorTargets(posed map[string][][2]float64, partKey string) []cloth.Point {
	verts, ok := posed[partKey]
	if !ok || len(verts) == 0 {
		return nil
	}
	pts := make([]cloth.Point, len(verts))
	for i, v := range verts {
		pts[i] = cloth.Point{X: v[0], Y: v[1]}
	}
	return pts
}

func (p *SkeletonPlayer) buildRBFQuery(bridge skeleton.RBFBridgeSpec, curPose *skeleton.Pose, clipRes skeleton.ClipEvalResult) []float64 {
	dim := len(bridge.Poses[0].Coords)
	query := make([]float64, dim)
	if len(bridge.Drivers) == 0 {
		// Fallback: use delta local rotations of the first dim bones in topological order.
		for i := 0; i < dim && i < len(curPose.Order); i++ {
			bn := curPose.Order[i]
			query[i] = boneDeltaRotDeg(p.bindPose, curPose, bn)
		}
		return query
	}
	for i := 0; i < dim && i < len(bridge.Drivers); i++ {
		query[i] = p.resolveDriverValue(bridge.Drivers[i], curPose, clipRes)
	}
	return query
}

func (p *SkeletonPlayer) resolveDriverValue(driver string, curPose *skeleton.Pose, clipRes skeleton.ClipEvalResult) float64 {
	if p.rbfDrivers != nil {
		if v, ok := p.rbfDrivers[driver]; ok {
			return v
		}
	}
	if v, ok := clipRes.Params[driver]; ok {
		return v
	}
	boneName := driver
	attr := "rot"
	if dot := strings.LastIndexByte(driver, '.'); dot > 0 {
		boneName = driver[:dot]
		attr = strings.ToLower(strings.TrimSpace(driver[dot+1:]))
	}
	curBW, ok := curPose.Bones[boneName]
	if !ok {
		return 0
	}
	bindBW := p.bindPose.Bones[boneName]
	switch attr {
	case "rot", "rotation", "rotation_deg", "delta_rot":
		return boneDeltaRotDeg(p.bindPose, curPose, boneName)
	case "abs_rot", "local_rot":
		return curBW.Local.RotationDeg
	case "world_rot":
		return curBW.WorldRot * (180.0 / math.Pi)
	case "x", "tx":
		return curBW.Local.X - bindBW.Local.X
	case "y", "ty":
		return curBW.Local.Y - bindBW.Local.Y
	case "sx", "scale_x":
		return curBW.Local.EffectiveScaleX()
	case "sy", "scale_y":
		return curBW.Local.EffectiveScaleY()
	default:
		return boneDeltaRotDeg(p.bindPose, curPose, boneName)
	}
}

func boneDeltaRotDeg(bindPose, curPose *skeleton.Pose, boneName string) float64 {
	curBW, ok1 := curPose.Bones[boneName]
	bindBW, ok2 := bindPose.Bones[boneName]
	if !ok1 || !ok2 {
		return 0
	}
	diff := curBW.Local.RotationDeg - bindBW.Local.RotationDeg
	for diff > 180 {
		diff -= 360
	}
	for diff < -180 {
		diff += 360
	}
	return diff
}

func controlPointsEqual(a, b [][2]float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i][0]-b[i][0]) > 1e-9 || math.Abs(a[i][1]-b[i][1]) > 1e-9 {
			return false
		}
	}
	return true
}
