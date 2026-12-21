package inochi

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"dezirobroso/internal/collision2d"
	"dezirobroso/internal/motionfx"
	"dezirobroso/internal/prosody"
	"dezirobroso/internal/skeleton"
)

// MotionFXRuntime provides composable live parameter filtering (second-order spring
// dynamics with anticipation/overshoot), streaming acoustic prosody choreography, and
// velocity-driven 2D smear override generation for live .dzpet / DZI5 runtimes.
type MotionFXRuntime struct {
	hasDefault    bool
	defaultParams motionfx.DynamicsParams
	paramDynamics map[string]motionfx.DynamicsParams
	springs       map[string]*motionfx.Spring1D

	prosodyEnabled bool
	prosodyOpts    prosody.ChoreographOptions
	prosody        *prosody.StreamChoreographer
	prosodyParams  map[string]float64
	prosodyBlend   float64
}

// NewMotionFXRuntime creates a ready-to-use MotionFXRuntime with pass-through defaults.
func NewMotionFXRuntime() *MotionFXRuntime {
	return &MotionFXRuntime{
		paramDynamics: map[string]motionfx.DynamicsParams{},
		springs:       map[string]*motionfx.Spring1D{},
		prosodyBlend:  1.0,
	}
}

// SetDynamics configures second-order spring dynamics for a single named parameter.
func (r *MotionFXRuntime) SetDynamics(param string, params motionfx.DynamicsParams) error {
	if r == nil {
		return errors.New("motionfx runtime is nil")
	}
	if strings.TrimSpace(param) == "" {
		return errors.New("motionfx runtime: empty parameter name")
	}
	if err := params.Validate(); err != nil {
		return err
	}
	if r.paramDynamics == nil {
		r.paramDynamics = map[string]motionfx.DynamicsParams{}
	}
	r.paramDynamics[param] = params
	if sp, ok := r.springs[param]; ok {
		sp.SetParams(params)
	}
	return nil
}

// SetDefaultDynamics configures fallback second-order spring dynamics applied to any
// parameter that does not have an explicit per-parameter override from SetDynamics.
func (r *MotionFXRuntime) SetDefaultDynamics(params motionfx.DynamicsParams) error {
	if r == nil {
		return errors.New("motionfx runtime is nil")
	}
	if err := params.Validate(); err != nil {
		return err
	}
	r.hasDefault = true
	r.defaultParams = params
	for name, sp := range r.springs {
		if _, hasOverride := r.paramDynamics[name]; !hasOverride {
			sp.SetParams(params)
		}
	}
	return nil
}

// EnableProsody activates live acoustic prosody choreography driven by IngestAudio.
func (r *MotionFXRuntime) EnableProsody(opts prosody.ChoreographOptions) {
	if r == nil {
		return
	}
	r.prosodyEnabled = true
	r.prosodyOpts = opts
	r.prosody = prosody.NewStreamChoreographer(opts)
	r.prosodyParams = nil
	if r.prosodyBlend <= 0 {
		r.prosodyBlend = 1.0
	}
}

// DisableProsody turns off live prosody parameter blending without clearing springs.
func (r *MotionFXRuntime) DisableProsody() {
	if r == nil {
		return
	}
	r.prosodyEnabled = false
	r.prosodyParams = nil
}

// SetProsodyBlend sets the additive blend weight [0..1] for live prosody parameters
// when merged with explicit target maps in StepParams (default 1.0).
func (r *MotionFXRuntime) SetProsodyBlend(weight float64) {
	if r == nil {
		return
	}
	if math.IsNaN(weight) || math.IsInf(weight, 0) {
		return
	}
	if weight < 0 {
		weight = 0
	} else if weight > 1 {
		weight = 1
	}
	r.prosodyBlend = weight
}

// IngestAudio feeds the next mono float32 PCM chunk into the streaming prosody
// choreographer, caches the resulting channel map for subsequent StepParams calls,
// and returns a copy of the instantaneous prosody parameters.
func (r *MotionFXRuntime) IngestAudio(samples []float32, sampleRate int) map[string]float64 {
	if r == nil {
		return nil
	}
	if !r.prosodyEnabled || r.prosody == nil {
		r.EnableProsody(r.prosodyOpts)
	}
	raw := r.prosody.Step(samples, sampleRate)
	r.prosodyParams = make(map[string]float64, len(raw))
	out := make(map[string]float64, len(raw))
	for k, v := range raw {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		r.prosodyParams[k] = v
		out[k] = v
	}
	return out
}

// StepParams blends optional live audio prosody parameters with targets, advances
// configured second-order motionfx.Spring1D filters by dt seconds, and returns the
// filtered parameter map ready for Frame.Pose.Params / live playback.
func (r *MotionFXRuntime) StepParams(dt float64, targets map[string]float64) map[string]float64 {
	if r == nil {
		return nil
	}
	if math.IsNaN(dt) || math.IsInf(dt, 0) || dt < 0 {
		dt = 0
	}

	merged := make(map[string]float64, len(targets)+len(r.prosodyParams))
	for k, v := range targets {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		merged[k] = v
	}
	if r.prosodyEnabled && len(r.prosodyParams) > 0 {
		w := r.prosodyBlend
		if w <= 0 {
			w = 1.0
		}
		for k, v := range r.prosodyParams {
			merged[k] += w * v
		}
	}

	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if r.springs == nil {
		r.springs = map[string]*motionfx.Spring1D{}
	}

	out := make(map[string]float64, len(keys))
	for _, k := range keys {
		target := merged[k]
		params, hasDyn := r.dynamicsFor(k)
		if !hasDyn {
			out[k] = target
			continue
		}
		sp, ok := r.springs[k]
		if !ok {
			sp = motionfx.NewSpring1D(0, params)
			r.springs[k] = sp
		}
		if dt > 0 {
			out[k] = sp.Update(dt, target)
		} else {
			out[k] = sp.Value()
		}
	}
	return out
}

func (r *MotionFXRuntime) dynamicsFor(param string) (motionfx.DynamicsParams, bool) {
	if p, ok := r.paramDynamics[param]; ok {
		return p, true
	}
	if r.hasDefault {
		return r.defaultParams, true
	}
	return motionfx.DynamicsParams{}, false
}

// ApplySmear computes a velocity-driven DZI5 VertexOverride and optional ghost-trail
// echo offsets for partUUID using motionfx.ApplySmearToMesh.
func (r *MotionFXRuntime) ApplySmear(
	partUUID uint32,
	restVerts, prevVerts, curVerts [][2]float64,
	opts motionfx.SmearOptions,
) (VertexOverride, [][2]float64, error) {
	res, err := motionfx.ApplySmearToMesh(restVerts, prevVerts, curVerts, opts)
	if err != nil {
		return VertexOverride{}, nil, err
	}
	deltas := make([][2]float32, len(res.Deltas))
	for i, d := range res.Deltas {
		deltas[i] = [2]float32{float32(d[0]), float32(d[1])}
	}
	var echoes [][2]float64
	if len(res.EchoOffsets) > 0 {
		echoes = make([][2]float64, len(res.EchoOffsets))
		copy(echoes, res.EchoOffsets)
	}
	return VertexOverride{
		PartUUID: partUUID,
		Deltas:   deltas,
	}, echoes, nil
}

// Reset clears all spring filter states and resets live audio prosody state.
func (r *MotionFXRuntime) Reset() {
	if r == nil {
		return
	}
	clear(r.springs)
	r.prosodyParams = nil
	if r.prosodyEnabled {
		r.prosody = prosody.NewStreamChoreographer(r.prosodyOpts)
	} else {
		r.prosody = nil
	}
}

// RootPose specifies the world-space root position and orientation (radians)
// driving an XPBD hair/ribbon chain on the current frame.
type RootPose struct {
	Pos      [2]float64
	AngleRad float64
}

// HairChainWeight binds a mesh vertex to a chain particle index with a scalar weight.
type HairChainWeight struct {
	Node   int
	Weight float64
}

// HairChainSpec declares a binding between an Inochi2D Model Part and an XPBD hair chain.
type HairChainSpec struct {
	ChainID     string                  // Unique chain ID (also key in rootTargets).
	Part        string                  // Part name or "#UUID" (used when PartUUID == 0).
	PartUUID    uint32                  // Explicit Part UUID (takes precedence over Part).
	BoneName    string                  // Optional skeleton bone name attached to the chain root.
	Config      collision2d.ChainConfig // XPBD chain physics config (world-space RestPoints).
	SkinWeights [][]HairChainWeight     // Optional explicit per-vertex weights; auto-computed if empty.
}

// HairChainBinding holds the resolved runtime binding for one XPBD hair/ribbon chain.
type HairChainBinding struct {
	ChainID     string
	PartUUID    uint32
	RestVerts   [][2]float64 // Part rest vertices in world space
	WorldOffset [2]float64   // Accumulated rest-pose node translation
	BoneName    string
	Solver      *collision2d.ChainSolver
	RestNodes   [][2]float64
	SkinWeights [][]HairChainWeight
}

// HairCollisionPlayer simulates named XPBD hair/ribbon chains against a 2D capsule/circle
// collision field with Coulomb friction, emitting part-local DZI5 VertexOverrides ready for
// Renderer.RenderWithDeforms and ComposeVertexOverrides.
type HairCollisionPlayer struct {
	model    *Model
	field    *collision2d.Field
	bindings map[string]*HairChainBinding
	order    []string
}

// NewHairCollisionPlayer binds each HairChainSpec to its target Part in m, builds its
// XPBD collision2d.ChainSolver, and precomputes smooth segment-to-vertex skin weights
// when SkinWeights is not explicitly provided.
func NewHairCollisionPlayer(m *Model, field *collision2d.Field, chains []HairChainSpec) (*HairCollisionPlayer, error) {
	if m == nil {
		return nil, errors.New("hair collision player: nil model")
	}
	root, err := m.Tree()
	if err != nil {
		return nil, fmt.Errorf("hair collision player: read model tree: %w", err)
	}

	type partInfo struct {
		node        *Node
		worldOffset [2]float64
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
			restWorld := make([][2]float64, vCount)
			for i := 0; i < vCount; i++ {
				restWorld[i] = [2]float64{
					n.Mesh.Verts[2*i] + wx,
					n.Mesh.Verts[2*i+1] + wy,
				}
			}
			byID[n.ID] = partInfo{
				node:        n,
				worldOffset: [2]float64{wx, wy},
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
		return nil, fmt.Errorf("hair collision player: %w", err)
	}

	resolvePart := func(spec HairChainSpec) (partInfo, error) {
		if spec.PartUUID != 0 {
			if info, ok := byID[spec.PartUUID]; ok {
				return info, nil
			}
			return partInfo{}, fmt.Errorf("chain %q references unknown part UUID #%d", spec.ChainID, spec.PartUUID)
		}
		key := strings.TrimSpace(spec.Part)
		if key == "" {
			return partInfo{}, fmt.Errorf("chain %q requires Part or PartUUID", spec.ChainID)
		}
		if ids := byName[key]; len(ids) == 1 {
			return byID[ids[0]], nil
		} else if len(ids) > 1 {
			return partInfo{}, fmt.Errorf("chain %q references ambiguous part name %q (%d matching parts; use PartUUID)", spec.ChainID, key, len(ids))
		}
		rawID := strings.TrimPrefix(key, "#")
		if parsed, perr := strconv.ParseUint(rawID, 10, 32); perr == nil {
			if info, ok := byID[uint32(parsed)]; ok {
				return info, nil
			}
		}
		return partInfo{}, fmt.Errorf("chain %q references unknown model part %q", spec.ChainID, spec.Part)
	}

	bindings := make(map[string]*HairChainBinding, len(chains))
	order := make([]string, 0, len(chains))

	for _, spec := range chains {
		if strings.TrimSpace(spec.ChainID) == "" {
			return nil, errors.New("hair collision player: chain spec has empty ChainID")
		}
		if _, dup := bindings[spec.ChainID]; dup {
			return nil, fmt.Errorf("hair collision player: duplicate ChainID %q", spec.ChainID)
		}
		info, rerr := resolvePart(spec)
		if rerr != nil {
			return nil, fmt.Errorf("hair collision player: %w", rerr)
		}
		solver, serr := collision2d.NewChainSolver(spec.Config)
		if serr != nil {
			return nil, fmt.Errorf("hair collision player: chain %q: %w", spec.ChainID, serr)
		}

		restNodes := make([][2]float64, len(spec.Config.RestPoints))
		copy(restNodes, spec.Config.RestPoints)

		weights, werr := buildChainSkinWeights(info.restWorld, restNodes, spec.SkinWeights)
		if werr != nil {
			return nil, fmt.Errorf("hair collision player: chain %q: %w", spec.ChainID, werr)
		}

		restVerts := make([][2]float64, len(info.restWorld))
		copy(restVerts, info.restWorld)

		bindings[spec.ChainID] = &HairChainBinding{
			ChainID:     spec.ChainID,
			PartUUID:    info.node.ID,
			RestVerts:   restVerts,
			WorldOffset: info.worldOffset,
			BoneName:    spec.BoneName,
			Solver:      solver,
			RestNodes:   restNodes,
			SkinWeights: weights,
		}
		order = append(order, spec.ChainID)
	}
	sort.Strings(order)

	return &HairCollisionPlayer{
		model:    m,
		field:    field,
		bindings: bindings,
		order:    order,
	}, nil
}

// Field returns the active 2D collision field used by the player.
func (p *HairCollisionPlayer) Field() *collision2d.Field {
	if p == nil {
		return nil
	}
	return p.field
}

// SetField replaces the active 2D collision field.
func (p *HairCollisionPlayer) SetField(field *collision2d.Field) {
	if p != nil {
		p.field = field
	}
}

// Binding returns the resolved HairChainBinding for chainID, if present.
func (p *HairCollisionPlayer) Binding(chainID string) (*HairChainBinding, bool) {
	if p == nil {
		return nil, false
	}
	b, ok := p.bindings[chainID]
	return b, ok
}

// Reset restores every bound XPBD chain solver to its rest configuration.
func (p *HairCollisionPlayer) Reset() {
	if p == nil {
		return
	}
	for _, id := range p.order {
		p.bindings[id].Solver.Reset()
	}
}

// Step advances every XPBD hair/ribbon chain by dt seconds against updatedColliders
// (or the player's stored field if updatedColliders is nil) and converts chain node
// displacements into part-local DZI5 []VertexOverride sorted deterministically by PartUUID.
func (p *HairCollisionPlayer) Step(
	dt float64,
	rootTargets map[string]RootPose,
	updatedColliders *collision2d.Field,
) ([]VertexOverride, error) {
	if p == nil {
		return nil, errors.New("hair collision player is nil")
	}
	if math.IsNaN(dt) || math.IsInf(dt, 0) || dt < 0 {
		return nil, fmt.Errorf("hair collision player: invalid dt %g", dt)
	}
	if updatedColliders != nil {
		p.field = updatedColliders
	}
	if len(p.order) == 0 {
		return nil, nil
	}

	layers := make([][]VertexOverride, 0, len(p.order))
	for _, id := range p.order {
		b := p.bindings[id]
		rootPos := b.RestNodes[0]
		rootAngle := 0.0
		if rt, ok := rootTargets[b.ChainID]; ok {
			rootPos = rt.Pos
			rootAngle = rt.AngleRad
		} else if b.BoneName != "" {
			if rt, ok := rootTargets[b.BoneName]; ok {
				rootPos = rt.Pos
				rootAngle = rt.AngleRad
			}
		}

		curNodes := b.Solver.Step(dt, rootPos, rootAngle, p.field)
		deltas := make([][2]float32, len(b.RestVerts))
		for vi, weights := range b.SkinWeights {
			var dx, dy float64
			for _, w := range weights {
				dx += w.Weight * (curNodes[w.Node][0] - b.RestNodes[w.Node][0])
				dy += w.Weight * (curNodes[w.Node][1] - b.RestNodes[w.Node][1])
			}
			deltas[vi] = [2]float32{float32(dx), float32(dy)}
		}
		layers = append(layers, []VertexOverride{{
			PartUUID: b.PartUUID,
			Deltas:   deltas,
		}})
	}

	return ComposeVertexOverrides(layers...)
}

// TransformFieldWithPose returns a copy of base with every bone-attached collider
// (Collider.BoneName != "") transformed by its bone's world delta from bindPose to curPose.
func TransformFieldWithPose(base *collision2d.Field, bindPose, curPose *skeleton.Pose) *collision2d.Field {
	if base == nil {
		return nil
	}
	out := &collision2d.Field{
		Colliders: make([]collision2d.Collider, len(base.Colliders)),
	}
	copy(out.Colliders, base.Colliders)
	if bindPose == nil || curPose == nil {
		return out
	}

	for i := range out.Colliders {
		c := &out.Colliders[i]
		if c.BoneName == "" {
			continue
		}
		bindBW, ok1 := bindPose.Bones[c.BoneName]
		curBW, ok2 := curPose.Bones[c.BoneName]
		if !ok1 || !ok2 {
			continue
		}
		invBind, err := bindBW.World.Invert()
		if err != nil {
			continue
		}
		delta := curBW.World.Mul(invBind)
		c.A = delta.TransformPoint(c.A)
		c.B = delta.TransformPoint(c.B)
		_, _, _, sx, sy := delta.Decompose()
		scale := 0.5 * (math.Abs(sx) + math.Abs(sy))
		if scale > 1e-6 && !math.IsNaN(scale) && !math.IsInf(scale, 0) {
			c.Radius *= scale
		}
	}
	return out
}

// ComposeVertexOverrides merges one or more DZI5 VertexOverride layers (e.g., from
// SkeletonPlayer, HairCollisionPlayer, and MotionFXRuntime.ApplySmear) by PartUUID.
// Matching parts accumulate additive per-vertex deltas; vertex length mismatches return
// an error. Output is deterministically sorted by ascending PartUUID and never aliases inputs.
func ComposeVertexOverrides(layers ...[]VertexOverride) ([]VertexOverride, error) {
	merged := make(map[uint32][][2]float32)
	for _, layer := range layers {
		for _, ov := range layer {
			existing, ok := merged[ov.PartUUID]
			if !ok {
				cp := make([][2]float32, len(ov.Deltas))
				copy(cp, ov.Deltas)
				merged[ov.PartUUID] = cp
				continue
			}
			if len(existing) != len(ov.Deltas) {
				return nil, fmt.Errorf(
					"compose vertex overrides: part #%d vertex count mismatch (%d vs %d)",
					ov.PartUUID, len(existing), len(ov.Deltas),
				)
			}
			for i := range existing {
				existing[i][0] += ov.Deltas[i][0]
				existing[i][1] += ov.Deltas[i][1]
			}
		}
	}

	if len(merged) == 0 {
		return nil, nil
	}

	uuids := make([]uint32, 0, len(merged))
	for id := range merged {
		uuids = append(uuids, id)
	}
	slices.Sort(uuids)

	out := make([]VertexOverride, 0, len(uuids))
	for _, id := range uuids {
		out = append(out, VertexOverride{
			PartUUID: id,
			Deltas:   merged[id],
		})
	}
	return out, nil
}

func buildChainSkinWeights(
	restVerts [][2]float64,
	restNodes [][2]float64,
	explicit [][]HairChainWeight,
) ([][]HairChainWeight, error) {
	nVerts := len(restVerts)
	nNodes := len(restNodes)

	if len(explicit) > 0 {
		if len(explicit) != nVerts {
			return nil, fmt.Errorf("SkinWeights length %d != part vertex count %d", len(explicit), nVerts)
		}
		out := make([][]HairChainWeight, nVerts)
		for vi, ws := range explicit {
			sum := 0.0
			cleaned := make([]HairChainWeight, 0, len(ws))
			for _, w := range ws {
				if w.Node < 0 || w.Node >= nNodes {
					return nil, fmt.Errorf("SkinWeights[%d] references out-of-range node %d (nodes=%d)", vi, w.Node, nNodes)
				}
				if math.IsNaN(w.Weight) || math.IsInf(w.Weight, 0) || w.Weight < 0 {
					return nil, fmt.Errorf("SkinWeights[%d] has invalid weight %v", vi, w.Weight)
				}
				if w.Weight > 0 {
					cleaned = append(cleaned, w)
					sum += w.Weight
				}
			}
			if sum > 0 {
				inv := 1.0 / sum
				for j := range cleaned {
					cleaned[j].Weight *= inv
				}
			}
			out[vi] = cleaned
		}
		return out, nil
	}

	// Automatic smooth closest-segment linear skin weights from restVerts onto restNodes.
	out := make([][]HairChainWeight, nVerts)
	for vi, v := range restVerts {
		bestSeg := 0
		bestT := 0.0
		bestDistSq := math.Inf(1)

		for s := 0; s < nNodes-1; s++ {
			ax, ay := restNodes[s][0], restNodes[s][1]
			bx, by := restNodes[s+1][0], restNodes[s+1][1]
			abx, aby := bx-ax, by-ay
			lenSq := abx*abx + aby*aby
			t := 0.0
			if lenSq > 1e-18 {
				t = ((v[0]-ax)*abx + (v[1]-ay)*aby) / lenSq
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
			}
			px := ax + t*abx
			py := ay + t*aby
			dx, dy := v[0]-px, v[1]-py
			dSq := dx*dx + dy*dy
			if dSq < bestDistSq {
				bestDistSq = dSq
				bestSeg = s
				bestT = t
			}
		}

		w0 := 1.0 - bestT
		w1 := bestT
		switch {
		case w0 <= 1e-9:
			out[vi] = []HairChainWeight{{Node: bestSeg + 1, Weight: 1.0}}
		case w1 <= 1e-9:
			out[vi] = []HairChainWeight{{Node: bestSeg, Weight: 1.0}}
		default:
			out[vi] = []HairChainWeight{
				{Node: bestSeg, Weight: w0},
				{Node: bestSeg + 1, Weight: w1},
			}
		}
	}
	return out, nil
}
