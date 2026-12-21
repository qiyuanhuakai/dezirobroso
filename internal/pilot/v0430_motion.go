package pilot

import (
	"context"
	"dezirobroso/internal/castshadow"
	"dezirobroso/internal/collision2d"
	"dezirobroso/internal/headturn"
	"dezirobroso/internal/motionfx"
	"dezirobroso/internal/prosody"
	"dezirobroso/internal/retarget"
	"dezirobroso/internal/skeleton"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// ============================================================================
// #1 Second-Order MotionFX & Hierarchical Overlap Integration
// ============================================================================

// MotionFXRigOptions configures ApplyMotionFXToRig.
type MotionFXRigOptions struct {
	Preset          string                   `json:"preset,omitempty"`            // "snappy"|"bouncy"|"heavy"|"anticipated"|"hair_soft"
	Dynamics        *motionfx.DynamicsParams `json:"dynamics,omitempty"`          // Explicit spring override (takes precedence over Preset)
	OverlapDelaySec float64                  `json:"overlap_delay_sec,omitempty"` // >0 enables hierarchical follow-through overlap
	OverlapGain     float64                  `json:"overlap_gain,omitempty"`      // Amplitude multiplier per depth (default 1.12)
	AnimationFilter []string                 `json:"animation_filter,omitempty"`  // Optional allow-list of animation names; empty processes all
	FPS             float64                  `json:"fps,omitempty"`               // Evaluation rate in Hz (default from animation timestep, fallback 60)
}

// MotionFXReport summarizes the changes applied by ApplyMotionFXToRig.
type MotionFXReport struct {
	Preset             string                  `json:"preset,omitempty"`
	Dynamics           motionfx.DynamicsParams `json:"dynamics"`
	AnimationsModified []string                `json:"animations_modified,omitempty"`
	LanesFiltered      int                     `json:"lanes_filtered"`
	OverlapChains      int                     `json:"overlap_chains,omitempty"`
	OverlapLanesAdded  int                     `json:"overlap_lanes_added,omitempty"`
	SmearNote          string                  `json:"smear_note,omitempty"`
}

// ApplyMotionFXToRig applies second-order spring-damper dynamics filtering
// (motionfx.FilterTrack) and optional hierarchical follow-through overlap
// (motionfx.ApplyHierarchicalOverlap) to .inp "animations" lanes on a deep copy
// of rig, preserving animation metadata and clamping values to each parameter's
// valid range.
func ApplyMotionFXToRig(rig *InochiRig, opts MotionFXRigOptions) (*InochiRig, *MotionFXReport, error) {
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}

	dyn, presetName, err := resolveMotionFXParams(opts.Preset, opts.Dynamics)
	if err != nil {
		return nil, nil, err
	}
	if opts.OverlapDelaySec < 0 || math.IsNaN(opts.OverlapDelaySec) || math.IsInf(opts.OverlapDelaySec, 0) {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: overlap_delay_sec must be finite and >= 0")
	}
	if opts.OverlapGain < 0 || math.IsNaN(opts.OverlapGain) || math.IsInf(opts.OverlapGain, 0) {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: overlap_gain must be finite and >= 0")
	}
	if opts.FPS < 0 || math.IsNaN(opts.FPS) || math.IsInf(opts.FPS, 0) {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: fps must be finite and >= 0")
	}

	out, err := deepCloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	paramRanges := buildRigParamRanges(out.Parameters)
	filterSet := make(map[string]bool, len(opts.AnimationFilter))
	for _, name := range opts.AnimationFilter {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			filterSet[trimmed] = true
		}
	}

	chains := buildMotionFXOverlapChains(out)

	report := &MotionFXReport{
		Preset:    presetName,
		Dynamics:  dyn,
		SmearNote: "Velocity smear frames are evaluated dynamically at render time via motionfx.ApplySmearToMesh / inochi.MotionFXRuntime.",
	}

	for ai := range out.Animations {
		anim := &out.Animations[ai]
		if len(filterSet) > 0 && !filterSet[anim.Name] {
			continue
		}

		timestep := float64(anim.Timestep)
		if timestep <= 0 {
			timestep = float64(defaultInochiAnimTimestep)
		}
		fps := 1.0 / timestep
		if opts.FPS > 0 {
			fps = opts.FPS
			timestep = 1.0 / fps
			anim.Timestep = float32(timestep)
		}

		animChanged := false

		// 1. Filter every existing animation lane through second-order spring dynamics.
		for li := range anim.Lanes {
			lane := &anim.Lanes[li]
			if len(lane.Frames) < 2 {
				continue
			}

			startFrame := lane.Frames[0].Frame
			endFrame := lane.Frames[len(lane.Frames)-1].Frame
			if endFrame <= startFrame {
				continue
			}

			count := endFrame - startFrame + 1
			times := make([]float64, count)
			vals := make([]float64, count)
			seg := 0
			for k := 0; k < count; k++ {
				f := startFrame + k
				times[k] = float64(f) * timestep
				for seg < len(lane.Frames)-2 && lane.Frames[seg+1].Frame < f {
					seg++
				}
				f0, f1 := lane.Frames[seg].Frame, lane.Frames[seg+1].Frame
				v0, v1 := float64(lane.Frames[seg].Value), float64(lane.Frames[seg+1].Value)
				if f <= f0 || f1 == f0 {
					vals[k] = v0
				} else if f >= f1 {
					vals[k] = v1
				} else {
					alpha := float64(f-f0) / float64(f1-f0)
					vals[k] = v0 + alpha*(v1-v0)
				}
			}

			filtered := motionfx.FilterTrack(times, vals, dyn)
			lo, hi, hasRange := lookupParamRange(paramRanges, lane.Param, lane.Axis)
			newFrames := make([]InochiAnimationFrame, count)
			for k := 0; k < count; k++ {
				v := filtered[k]
				if hasRange {
					v = clampSkel(v, lo, hi)
				} else if math.IsNaN(v) || math.IsInf(v, 0) {
					v = 0
				}
				newFrames[k] = InochiAnimationFrame{
					Frame: startFrame + k,
					Value: float32(v),
				}
			}
			lane.Frames = newFrames
			report.LanesFiltered++
			animChanged = true
		}

		// 2. Optional hierarchical follow-through overlap propagation across chains.
		if opts.OverlapDelaySec > 0 && len(chains) > 0 {
			gain := opts.OverlapGain
			if gain <= 0 {
				gain = 1.12
			}
			overlapOpts := motionfx.OverlapOptions{
				DelaySecPerDepth: opts.OverlapDelaySec,
				GainPerDepth:     gain,
				DefaultDynamics:  dyn,
				FPS:              fps,
			}

			laneIdxByParam := make(map[string]int, len(anim.Lanes))
			for li, lane := range anim.Lanes {
				if lane.Axis == 0 {
					laneIdxByParam[lane.Param] = li
				}
			}

			for _, ch := range chains {
				rootLaneIdx, ok := laneIdxByParam[ch.rootParam]
				if !ok || len(anim.Lanes[rootLaneIdx].Frames) < 2 {
					continue
				}
				rootFrames := anim.Lanes[rootLaneIdx].Frames
				rootTrack := make([]motionfx.Keyframe, len(rootFrames))
				for i, fr := range rootFrames {
					rootTrack[i] = motionfx.Keyframe{
						Time:  float64(fr.Frame) * timestep,
						Value: float64(fr.Value),
					}
				}
				tracks, err := motionfx.ApplyHierarchicalOverlap(ch.nodes, rootTrack, overlapOpts)
				if err != nil {
					return nil, nil, fmt.Errorf("E_INOCHI_RIG: motionfx overlap on animation %q: %w", anim.Name, err)
				}
				report.OverlapChains++

				for _, node := range ch.nodes {
					if node.ParentID == "" {
						continue
					}
					paramKey, ok := ch.nodeToParam[node.ID]
					if !ok || paramKey == "" {
						continue
					}
					kfs := tracks[node.ID]
					if len(kfs) == 0 {
						continue
					}
					lo, hi, hasRange := lookupParamRange(paramRanges, paramKey, 0)
					frames := make([]InochiAnimationFrame, 0, len(kfs))
					lastFrame := -1
					for _, kf := range kfs {
						fr := int(math.Round(kf.Time / timestep))
						if fr < 0 {
							fr = 0
						}
						if fr > maxInochiAnimLength {
							break
						}
						if fr <= lastFrame {
							continue
						}
						lastFrame = fr
						v := kf.Value
						if hasRange {
							v = clampSkel(v, lo, hi)
						} else if math.IsNaN(v) || math.IsInf(v, 0) {
							v = 0
						}
						frames = append(frames, InochiAnimationFrame{
							Frame: fr,
							Value: float32(v),
						})
					}
					if len(frames) == 0 {
						continue
					}
					if last := frames[len(frames)-1].Frame; last > anim.Length {
						anim.Length = last
					}
					if existingIdx, exists := laneIdxByParam[paramKey]; exists {
						anim.Lanes[existingIdx].Frames = frames
					} else {
						laneIdxByParam[paramKey] = len(anim.Lanes)
						anim.Lanes = append(anim.Lanes, InochiAnimationLane{
							Param:         paramKey,
							Axis:          0,
							Interpolation: "Linear",
							MergeMode:     "Forced",
							Frames:        frames,
						})
						report.OverlapLanesAdded++
					}
					animChanged = true
				}
			}
		}

		if animChanged {
			report.AnimationsModified = append(report.AnimationsModified, anim.Name)
		}
	}

	return out, report, nil
}

func resolveMotionFXParams(preset string, override *motionfx.DynamicsParams) (motionfx.DynamicsParams, string, error) {
	if override != nil {
		if err := override.Validate(); err != nil {
			return motionfx.DynamicsParams{}, "", fmt.Errorf("E_INOCHI_RIG: %w", err)
		}
		return *override, "custom", nil
	}
	key := strings.ToLower(strings.TrimSpace(preset))
	switch key {
	case "", "hair_soft":
		return motionfx.PresetHairSoft, "hair_soft", nil
	case "snappy":
		return motionfx.PresetSnappy, "snappy", nil
	case "bouncy":
		return motionfx.PresetBouncy, "bouncy", nil
	case "heavy":
		return motionfx.PresetHeavy, "heavy", nil
	case "anticipated":
		return motionfx.PresetAnticipated, "anticipated", nil
	default:
		return motionfx.DynamicsParams{}, "", fmt.Errorf("E_INOCHI_RIG: unknown motionfx preset %q (want snappy, bouncy, heavy, anticipated, or hair_soft)", preset)
	}
}

type paramAxisRange struct {
	min, max float64
}

func buildRigParamRanges(params []InochiParameter) map[string][2]*paramAxisRange {
	out := make(map[string][2]*paramAxisRange, len(params)*2)
	for _, p := range params {
		var axes [2]*paramAxisRange
		kx := p.Keys
		if len(kx) == 0 {
			kx = []float32{-1, 0, 1}
		}
		axes[0] = &paramAxisRange{min: float64(kx[0]), max: float64(kx[len(kx)-1])}
		if len(p.KeysY) >= 2 {
			axes[1] = &paramAxisRange{min: float64(p.KeysY[0]), max: float64(p.KeysY[len(p.KeysY)-1])}
		}
		if p.ID != "" {
			out[p.ID] = axes
		}
		out[p.Name] = axes
	}
	return out
}

func lookupParamRange(ranges map[string][2]*paramAxisRange, paramKey string, axis int) (lo, hi float64, ok bool) {
	if axis < 0 || axis > 1 {
		return 0, 0, false
	}
	axes, found := ranges[paramKey]
	if !found || axes[axis] == nil {
		return 0, 0, false
	}
	return axes[axis].min, axes[axis].max, true
}

type overlapChainSpec struct {
	rootParam   string
	nodes       []motionfx.ChainNode
	nodeToParam map[string]string
}

// buildMotionFXOverlapChains derives hierarchical follow-through chains from
// rig.Groups and rig.Skeleton.Bones mapped onto existing rig parameters.
func buildMotionFXOverlapChains(rig *InochiRig) []overlapChainSpec {
	paramKeyForTarget := make(map[string]string)
	for _, p := range rig.Parameters {
		pk := p.ID
		if pk == "" {
			pk = p.Name
		}
		for _, ch := range p.Channels {
			if _, exists := paramKeyForTarget[ch.PartID]; !exists {
				paramKeyForTarget[ch.PartID] = pk
			}
		}
	}

	var chains []overlapChainSpec

	// 1. Derive chains from InochiGroup hierarchy.
	if len(rig.Groups) > 0 {
		groupByID := make(map[string]InochiGroup, len(rig.Groups))
		groupByName := make(map[string]string, len(rig.Groups))
		for _, g := range rig.Groups {
			groupByID[g.ID] = g
			if g.Name != "" {
				groupByName[g.Name] = g.ID
			}
		}
		resolveParent := func(parent string) string {
			if parent == "" || parent == "root" {
				return ""
			}
			if _, ok := groupByID[parent]; ok {
				return parent
			}
			return groupByName[parent]
		}
		children := make(map[string][]string)
		var roots []string
		for _, g := range rig.Groups {
			pid := resolveParent(g.Parent)
			if pid == "" {
				roots = append(roots, g.ID)
			} else {
				children[pid] = append(children[pid], g.ID)
			}
		}
		for _, rid := range roots {
			rootParam := paramKeyForTarget[rid]
			if rootParam == "" {
				continue
			}
			var nodes []motionfx.ChainNode
			nodeToParam := make(map[string]string)
			visited := make(map[string]bool)
			var walk func(id, parent string)
			walk = func(id, parent string) {
				if visited[id] {
					return
				}
				visited[id] = true
				nodes = append(nodes, motionfx.ChainNode{ID: id, ParentID: parent})
				if pk := paramKeyForTarget[id]; pk != "" {
					nodeToParam[id] = pk
				}
				for _, cid := range children[id] {
					walk(cid, id)
				}
			}
			walk(rid, "")
			if len(nodes) > 1 && len(nodeToParam) > 1 {
				chains = append(chains, overlapChainSpec{
					rootParam:   rootParam,
					nodes:       nodes,
					nodeToParam: nodeToParam,
				})
			}
		}
	}

	// 2. Derive chains from rig.Skeleton bone hierarchy when bone parameters exist.
	if rig.Skeleton != nil && len(rig.Skeleton.Bones) > 0 {
		paramKeyForBone := make(map[string]string)
		for _, p := range rig.Parameters {
			pk := p.ID
			if pk == "" {
				pk = p.Name
			}
			if strings.HasPrefix(p.ID, "skel:bone:") {
				paramKeyForBone[strings.TrimPrefix(p.ID, "skel:bone:")] = pk
			} else if strings.HasPrefix(p.Name, "Bone::") {
				paramKeyForBone[strings.TrimPrefix(p.Name, "Bone::")] = pk
			}
		}
		children := make(map[string][]string)
		var roots []string
		for _, b := range rig.Skeleton.Bones {
			if b.Parent == "" {
				roots = append(roots, b.Name)
			} else {
				children[b.Parent] = append(children[b.Parent], b.Name)
			}
		}
		for _, rootBone := range roots {
			rootParam := paramKeyForBone[rootBone]
			if rootParam == "" {
				continue
			}
			var nodes []motionfx.ChainNode
			nodeToParam := make(map[string]string)
			visited := make(map[string]bool)
			var walk func(bn, parent string)
			walk = func(bn, parent string) {
				if visited[bn] {
					return
				}
				visited[bn] = true
				nodes = append(nodes, motionfx.ChainNode{ID: bn, ParentID: parent})
				if pk := paramKeyForBone[bn]; pk != "" {
					nodeToParam[bn] = pk
				}
				for _, cb := range children[bn] {
					walk(cb, bn)
				}
			}
			walk(rootBone, "")
			if len(nodes) > 1 && len(nodeToParam) > 1 {
				chains = append(chains, overlapChainSpec{
					rootParam:   rootParam,
					nodes:       nodes,
					nodeToParam: nodeToParam,
				})
			}
		}
	}

	return chains
}

// ============================================================================
// #2 2.5D Multi-Angle Head-Turn & View-Synthesis Integration
// ============================================================================

// HeadTurnRigOptions configures SynthesizeHeadTurnRig.
type HeadTurnRigOptions struct {
	MaxYawDeg       float64                  `json:"max_yaw_deg,omitempty"`
	MaxPitchDeg     float64                  `json:"max_pitch_deg,omitempty"`
	MaxRollDeg      float64                  `json:"max_roll_deg,omitempty"`
	PerspectiveDist float64                  `json:"perspective_dist,omitempty"`
	GridCols        int                      `json:"grid_cols,omitempty"`        // 3 (3x3) or 5 (5x5), default 3
	GridRows        int                      `json:"grid_rows,omitempty"`        // 3 (3x3) or 5 (5x5), default 3
	HeadPivot       *[2]float64              `json:"head_pivot,omitempty"`       // Auto-computed from face/head bounds if nil
	HeadRadiusX     float64                  `json:"head_radius_x,omitempty"`    // Auto-computed if <= 0
	HeadRadiusY     float64                  `json:"head_radius_y,omitempty"`    // Auto-computed if <= 0
	ReferencePoses  []headturn.ReferencePose `json:"reference_poses,omitempty"`  // Optional artist reference poses
	RoleOverrides   map[string]string        `json:"role_overrides,omitempty"`   // Optional partID -> semantic role
	IncludeRoll     bool                     `json:"include_roll,omitempty"`     // Emit 1D Head::Roll deform parameter
	ParamName2D     string                   `json:"param_name_2d,omitempty"`    // Default "Head::YawPitch"
	ZSortParamName  string                   `json:"zsort_param_name,omitempty"` // Default "Head::Yaw"
	MeshGridCols    int                      `json:"mesh_grid_cols,omitempty"`   // Default 4 for parts lacking a mesh
	MeshGridRows    int                      `json:"mesh_grid_rows,omitempty"`   // Default 4 for parts lacking a mesh
}

// SynthesizeHeadTurnRig extracts resting-visible part meshes from rev, runs
// headturn.SynthesizeGrid to produce coupled 2D (Head::Yaw x Head::Pitch)
// perspective deformation grids and 1D zSort occlusion flip tracks, and merges
// them cleanly into a copy of rig without clobbering unrelated parameters.
func SynthesizeHeadTurnRig(ctx context.Context, rev *Revision, rig *InochiRig, opts HeadTurnRigOptions) (*InochiRig, *headturn.TurnGridResult, error) {
	if rev == nil {
		return nil, nil, errors.New("E_SCHEMA: nil revision")
	}
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil, motionError("", "head-turn synthesis needs enabled motion parts")
	}

	out, err := deepCloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}
	if out.Meshes == nil {
		out.Meshes = make(map[string]InochiGrid, len(layout.drawings))
	}

	vis := filterRestingMotionDrawings(rev, layout, rig)
	meshCols := opts.MeshGridCols
	if meshCols < 2 || meshCols > 32 {
		meshCols = 4
	}
	meshRows := opts.MeshGridRows
	if meshRows < 2 || meshRows > 32 {
		meshRows = 4
	}

	pass := rasterPass{scale: 1}
	partMeshes := make([]headturn.PartMesh, 0, len(layout.drawings))
	for _, d := range layout.drawings {
		part := d.part
		if vis.hiddenSet[part.ID] {
			continue
		}

		var bounds image.Rectangle
		if rig.Rest != nil {
			if r, ok := rig.Rest[part.ID]; ok {
				bounds = r.rect(1)
			}
		}
		if bounds.Empty() {
			rgba, rerr := renderMotionTexture(ctx, *rev, d, &pass, nil)
			if rerr != nil {
				return nil, nil, rerr
			}
			bounds = alphaBounds(rgba)
		}
		if bounds.Empty() {
			continue
		}

		grid, hasGrid := out.Meshes[part.ID]
		if !hasGrid {
			grid = InochiGrid{Columns: meshCols, Rows: meshRows}
			out.Meshes[part.ID] = grid
		}

		m := grid.mesh(float64(bounds.Min.X), float64(bounds.Min.Y), float64(bounds.Max.X), float64(bounds.Max.Y))
		verts := make([][2]float64, len(m.Vertices)/2)
		for i := range verts {
			verts[i] = [2]float64{m.Vertices[2*i], m.Vertices[2*i+1]}
		}

		origin := [2]float64{
			float64(bounds.Min.X) + float64(bounds.Dx())/2.0,
			float64(bounds.Min.Y) + float64(bounds.Dy())/2.0,
		}
		if pv := out.Pivots[part.ID]; len(pv) == 2 {
			origin = [2]float64{float64(pv[0]), float64(pv[1])}
		}

		role := ""
		if opts.RoleOverrides != nil {
			role = opts.RoleOverrides[part.ID]
		}
		if role == "" {
			role = vis.partRoles[part.ID]
		}
		if role == "" {
			role = classifyRevisionPartRole(part.Name, "", nil)
		}

		partMeshes = append(partMeshes, headturn.PartMesh{
			ID:        part.ID,
			Role:      role,
			RestVerts: verts,
			Origin:    origin,
		})
	}
	if len(partMeshes) == 0 {
		return nil, nil, motionError("", "head-turn synthesis found no resting-visible parts")
	}

	turnOpts := headturn.TurnOptions{
		MaxYawDeg:       opts.MaxYawDeg,
		MaxPitchDeg:     opts.MaxPitchDeg,
		MaxRollDeg:      opts.MaxRollDeg,
		PerspectiveDist: opts.PerspectiveDist,
		GridCols:        opts.GridCols,
		GridRows:        opts.GridRows,
		HeadRadiusX:     opts.HeadRadiusX,
		HeadRadiusY:     opts.HeadRadiusY,
		ReferencePoses:  opts.ReferencePoses,
	}
	if opts.HeadPivot != nil {
		turnOpts.HeadPivot = *opts.HeadPivot
	} else if opts.HeadRadiusX > 0 && opts.HeadRadiusY > 0 {
		// Compute face/head center automatically when radii are explicit but pivot is unset.
		turnOpts.HeadPivot = estimateHeadPivotFromMeshes(partMeshes)
	}

	turnRes, err := headturn.SynthesizeGrid(partMeshes, turnOpts)
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: headturn: %w", err)
	}

	// 1. Emit coupled 2D Head::Yaw x Head::Pitch DeformationParameterBinding.
	// InochiParameter stores 2D offsets flattened in X-major order (Y varies fastest):
	//   flat index = col * len(PitchKeys) + row
	paramName2D := strings.TrimSpace(opts.ParamName2D)
	if paramName2D == "" {
		paramName2D = "Head::YawPitch"
	}
	yawKeys32 := float64sToFloat32s(turnRes.YawKeys)
	pitchKeys32 := float64sToFloat32s(turnRes.PitchKeys)
	deforms2D := make([]InochiDeformation, 0, len(partMeshes))
	for _, pm := range partMeshes {
		grid := turnRes.DeformGrids[pm.ID]
		if len(grid) != len(turnRes.PitchKeys) {
			continue
		}
		offsets := make([][][]float32, 0, len(turnRes.YawKeys)*len(turnRes.PitchKeys))
		for c := range turnRes.YawKeys {
			for r := range turnRes.PitchKeys {
				offsets = append(offsets, deltasToFloat32(grid[r][c]))
			}
		}
		deforms2D = append(deforms2D, InochiDeformation{
			PartID:          pm.ID,
			Offsets:         offsets,
			InterpolateMode: "Linear",
		})
	}
	if len(deforms2D) > 0 {
		p2d := InochiParameter{
			ID:           "headturn:yaw_pitch",
			Name:         paramName2D,
			MergeMode:    "Additive",
			Keys:         yawKeys32,
			Default:      float32Ptr(0),
			KeysY:        pitchKeys32,
			DefaultY:     float32Ptr(0),
			Deformations: deforms2D,
		}
		upsertInochiParameter(out, p2d)
	}

	// 2. Emit 1D zSort occlusion flip channels along Head::Yaw.
	if len(turnRes.ZSortTracks) > 0 {
		zSortParamName := strings.TrimSpace(opts.ZSortParamName)
		if zSortParamName == "" {
			zSortParamName = "Head::Yaw"
		}
		mergeHeadTurnZSortChannels(out, zSortParamName, turnRes.ZSortTracks)
	}

	// 3. Optional 1D Head::Roll deformations.
	if opts.IncludeRoll && len(turnRes.RollKeys) >= 2 {
		rollKeys32 := float64sToFloat32s(turnRes.RollKeys)
		rollDeforms := make([]InochiDeformation, 0, len(partMeshes))
		for _, pm := range partMeshes {
			track := turnRes.RollDeforms[pm.ID]
			if len(track) != len(turnRes.RollKeys) {
				continue
			}
			offsets := make([][][]float32, len(track))
			for i, frame := range track {
				offsets[i] = deltasToFloat32(frame)
			}
			rollDeforms = append(rollDeforms, InochiDeformation{
				PartID:          pm.ID,
				Offsets:         offsets,
				InterpolateMode: "Linear",
			})
		}
		if len(rollDeforms) > 0 {
			upsertInochiParameter(out, InochiParameter{
				ID:           "headturn:roll",
				Name:         "Head::Roll",
				MergeMode:    "Additive",
				Keys:         rollKeys32,
				Default:      float32Ptr(0),
				Deformations: rollDeforms,
			})
		}
	}

	return out, turnRes, nil
}

func estimateHeadPivotFromMeshes(parts []headturn.PartMesh) [2]float64 {
	boundsOf := func(faceOnly bool) (cx, cy float64, ok bool) {
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		n := 0
		for _, p := range parts {
			r := strings.ToLower(strings.TrimSpace(p.Role))
			if faceOnly && r != "face" && r != "head" {
				continue
			}
			for _, v := range p.RestVerts {
				if v[0] < minX {
					minX = v[0]
				}
				if v[0] > maxX {
					maxX = v[0]
				}
				if v[1] < minY {
					minY = v[1]
				}
				if v[1] > maxY {
					maxY = v[1]
				}
				n++
			}
		}
		if n == 0 {
			return 0, 0, false
		}
		return 0.5 * (minX + maxX), 0.5 * (minY + maxY), true
	}
	if cx, cy, ok := boundsOf(true); ok {
		return [2]float64{cx, cy}
	}
	cx, cy, _ := boundsOf(false)
	return [2]float64{cx, cy}
}

func upsertInochiParameter(rig *InochiRig, param InochiParameter) {
	for i := range rig.Parameters {
		if rig.Parameters[i].Name == param.Name || (param.ID != "" && rig.Parameters[i].ID == param.ID) {
			rig.Parameters[i] = param
			return
		}
	}
	rig.Parameters = append(rig.Parameters, param)
}

func mergeHeadTurnZSortChannels(rig *InochiRig, paramName string, tracks map[string][]headturn.ZSortKey) {
	partIDs := make([]string, 0, len(tracks))
	for pid := range tracks {
		if len(tracks[pid]) > 0 {
			partIDs = append(partIDs, pid)
		}
	}
	sort.Strings(partIDs)
	if len(partIDs) == 0 {
		return
	}

	// Check if an existing 1D parameter with paramName can receive the z_sort channels.
	existingIdx := -1
	for i := range rig.Parameters {
		if rig.Parameters[i].Name == paramName {
			existingIdx = i
			break
		}
	}

	if existingIdx >= 0 && len(rig.Parameters[existingIdx].KeysY) == 0 {
		p := &rig.Parameters[existingIdx]
		keys := p.Keys
		if len(keys) == 0 {
			keys = []float32{-1, 0, 1}
		}
		lo, hi := float64(keys[0]), float64(keys[len(keys)-1])
		for _, pid := range partIDs {
			vals := make([]float32, len(keys))
			for ki, k := range keys {
				yawNorm := 0.0
				if hi > lo {
					yawNorm = 2.0*(float64(k)-lo)/(hi-lo) - 1.0
				}
				vals[ki] = float32(clampSkel(evalZSortTrack(tracks[pid], yawNorm), -10000, 10000))
			}
			upsertChannel(p, InochiChannel{
				PartID:          pid,
				Property:        "z_sort",
				Values:          vals,
				InterpolateMode: "Nearest",
			})
		}
		return
	}

	// Avoid clobbering an existing 2D parameter of the same name.
	targetName := paramName
	if existingIdx >= 0 {
		targetName = paramName + "::ZSort"
	}

	// Collect union of normalized yaw key coordinates across all tracks.
	rawKeys := []float64{-1, 0, 1}
	for _, pid := range partIDs {
		for _, k := range tracks[pid] {
			rawKeys = append(rawKeys, clampSkel(k.Yaw, -1, 1))
		}
	}
	sort.Float64s(rawKeys)
	uniqKeys := make([]float64, 0, len(rawKeys))
	for _, k := range rawKeys {
		if len(uniqKeys) == 0 || k-uniqKeys[len(uniqKeys)-1] > 1e-4 {
			uniqKeys = append(uniqKeys, k)
		}
	}

	channels := make([]InochiChannel, 0, len(partIDs))
	for _, pid := range partIDs {
		vals := make([]float32, len(uniqKeys))
		for ki, yaw := range uniqKeys {
			vals[ki] = float32(clampSkel(evalZSortTrack(tracks[pid], yaw), -10000, 10000))
		}
		channels = append(channels, InochiChannel{
			PartID:          pid,
			Property:        "z_sort",
			Values:          vals,
			InterpolateMode: "Nearest",
		})
	}

	upsertInochiParameter(rig, InochiParameter{
		ID:       "headturn:zsort",
		Name:     targetName,
		Keys:     float64sToFloat32s(uniqKeys),
		Default:  float32Ptr(0),
		Channels: channels,
	})
}

func upsertChannel(p *InochiParameter, ch InochiChannel) {
	for i := range p.Channels {
		if p.Channels[i].PartID == ch.PartID && p.Channels[i].Property == ch.Property {
			p.Channels[i] = ch
			return
		}
	}
	p.Channels = append(p.Channels, ch)
}

func evalZSortTrack(keys []headturn.ZSortKey, yaw float64) float64 {
	if len(keys) == 0 {
		return 0
	}
	if yaw <= keys[0].Yaw {
		return keys[0].Delta
	}
	last := len(keys) - 1
	if yaw >= keys[last].Yaw {
		return keys[last].Delta
	}
	for i := 0; i < last; i++ {
		if yaw >= keys[i].Yaw && yaw <= keys[i+1].Yaw {
			span := keys[i+1].Yaw - keys[i].Yaw
			if span <= 1e-9 {
				return keys[i+1].Delta
			}
			alpha := (yaw - keys[i].Yaw) / span
			return keys[i].Delta + alpha*(keys[i+1].Delta-keys[i].Delta)
		}
	}
	return keys[last].Delta
}

// ============================================================================
// #3 Dynamic Cast Shadow & Self-Shadowing Compiler Integration
// ============================================================================

// PreviewCastShadows rasterizes resting-visible parts of rev, discovers/applies
// cast-shadow rules (explicit rules > rig.CastShadows/AutoCastShadows > auto
// anime defaults), and composites a pure-Go Multiply + receiver-Mask preview
// shifted by lightShift = (Light::X, Light::Y).
func PreviewCastShadows(ctx context.Context, rev *Revision, rig *InochiRig, rules []castshadow.CastRule, lightShift [2]float64) (*image.NRGBA, []castshadow.CastRule, error) {
	if rev == nil {
		return nil, nil, errors.New("E_SCHEMA: nil revision")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil, motionError("", "cast-shadow preview needs enabled motion parts")
	}

	vis := filterRestingMotionDrawings(rev, layout, rig)
	pass := rasterPass{scale: 1}

	fullImgs := make(map[string]*image.NRGBA, len(layout.drawings))
	croppedImgs := make(map[string]*image.NRGBA, len(layout.drawings))
	partRoles := make(map[string]string, len(layout.drawings))
	visibleOrder := make([]string, 0, len(layout.drawings))

	for _, d := range layout.drawings {
		part := d.part
		if vis.hiddenSet[part.ID] {
			continue
		}
		rgba, rerr := renderMotionTexture(ctx, *rev, d, &pass, nil)
		if rerr != nil {
			return nil, nil, rerr
		}
		b := alphaBounds(rgba)
		if b.Empty() {
			continue
		}
		fullImgs[part.ID] = rgba
		croppedImgs[part.ID] = rgba.SubImage(b).(*image.NRGBA)
		role := vis.partRoles[part.ID]
		if role == "" {
			role = classifyRevisionPartRole(part.Name, "", nil)
		}
		if role != "" {
			partRoles[part.ID] = role
		}
		visibleOrder = append(visibleOrder, part.ID)
	}

	effectiveRules, err := resolveEffectiveCastRules(rules, rig, partRoles)
	if err != nil {
		return nil, nil, err
	}

	// Group active rules by receiver ID.
	rulesByReceiver := make(map[string][]castshadow.CastRule)
	appliedRules := make([]castshadow.CastRule, 0, len(effectiveRules))
	for _, r := range effectiveRules {
		nr := r.Normalized()
		if fullImgs[nr.CasterID] == nil || fullImgs[nr.ReceiverID] == nil {
			continue
		}
		rulesByReceiver[nr.ReceiverID] = append(rulesByReceiver[nr.ReceiverID], nr)
		appliedRules = append(appliedRules, nr)
	}

	canvas := image.NewNRGBA(image.Rect(0, 0, rev.Width, rev.Height))
	for _, pid := range visibleOrder {
		layerImg := fullImgs[pid]
		if recvRules := rulesByReceiver[pid]; len(recvRules) > 0 {
			shaded := cloneNRGBAZeroOrigin(layerImg)
			for _, rule := range recvRules {
				artifact, serr := castshadow.SynthesizeShadow(croppedImgs[rule.CasterID], rule)
				if serr != nil {
					return nil, nil, fmt.Errorf("E_INOCHI_RIG: cast shadow %q: %w", rule.Name, serr)
				}
				comp, cerr := castshadow.CompositeShadowPreview(shaded, nil, artifact, lightShift)
				if cerr != nil {
					return nil, nil, fmt.Errorf("E_INOCHI_RIG: composite shadow %q: %w", rule.Name, cerr)
				}
				shaded = comp
			}
			layerImg = shaded
		}
		alphaOverNRGBA(canvas, layerImg)
	}

	return canvas, appliedRules, nil
}

// CompileCastShadowsIntoINP synthesizes stock Inochi2D v0.8.7 Multiply + Mask
// cast-shadow Part nodes (inheriting caster transforms/deforms and optional
// Light::X / Light::Y shift bindings) directly into scene during INP export.
func CompileCastShadowsIntoINP(
	ctx context.Context,
	rig InochiRig,
	layout motionLayout,
	baked []bakedInochiPart,
	anCtx inochiAutoNormalContext,
	scene *inochiScene,
	partNodes map[string]*inochiNode,
	partBounds map[string]image.Rectangle,
	partOrder map[string]int,
	appendTexture func(pngBytes []byte) (uint32, error),
	factor float64,
) error {
	if !rig.AutoCastShadows && len(rig.CastShadows) == 0 {
		return nil
	}

	bakedByID := make(map[string]bakedInochiPart, len(layout.drawings))
	partRoles := make(map[string]string, len(layout.drawings))
	for idx, d := range layout.drawings {
		pid := d.part.ID
		bakedByID[pid] = baked[idx]
		if anCtx.hiddenParts[pid] {
			continue
		}
		if role := resolveInochiPartRole(pid, d.part.Name, anCtx); role != "" {
			partRoles[pid] = role
		}
	}

	rules, err := resolveEffectiveCastRules(nil, &rig, partRoles)
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		return nil
	}

	// Build absolute ZSort map for every node currently in scene.root so shadow
	// nodes land accurately at receiverAbsZ + ZSortOffset regardless of groups.
	nodeAbsZ := make(map[uint32]float64)
	var collectAbsZ func(n *inochiNode, parentZ float64)
	collectAbsZ = func(n *inochiNode, parentZ float64) {
		z := parentZ + n.ZSort
		nodeAbsZ[n.ID] = z
		for _, ch := range n.Children {
			collectAbsZ(ch, z)
		}
	}
	collectAbsZ(scene.root, 0)

	allocShadowNodeID := func(key string) uint32 {
		id := psdFileID("inochi-cast-shadow", key)
		for scene.idOwners[id] != "" || id == 0 || id >= inochiUnsetID-2 {
			id++
		}
		scene.idOwners[id] = "castshadow:" + key
		return id
	}

	type lightBindingSpec struct {
		nodeID uint32
		shift  float32
	}
	var lightBindings []lightBindingSpec

	for ri, rawRule := range rules {
		rule := rawRule.Normalized()
		casterNode := partNodes[rule.CasterID]
		receiverNode := partNodes[rule.ReceiverID]
		casterBaked, hasBaked := bakedByID[rule.CasterID]
		if casterNode == nil || receiverNode == nil || !hasBaked || casterBaked.straight == nil {
			continue
		}

		// Scale blur radius for high-DPI raster scales.
		scaledRule := rule
		if factor > 1.0 && scaledRule.BlurRadiusPx > 0 {
			scaledRule.BlurRadiusPx = int(math.Round(float64(scaledRule.BlurRadiusPx) * factor))
		}

		artifact, serr := castshadow.SynthesizeShadow(casterBaked.straight, scaledRule)
		if serr != nil {
			return fmt.Errorf("E_INOCHI_RIG: cast shadow %q: %w", rule.Name, serr)
		}

		// INP 0.8 expects premultiplied PNG textures in TEX_SECT.
		premult, perr := premultiplyAndEncodePart(ctx, artifact.Image, artifact.Image.Bounds())
		if perr != nil {
			return fmt.Errorf("E_INOCHI_RIG: cast shadow %q encode: %w", rule.Name, perr)
		}
		texSlot, terr := appendTexture(premult.png)
		if terr != nil {
			return terr
		}

		cb := partBounds[rule.CasterID]
		pivotX := float64(cb.Min.X) + float64(cb.Dx())/2.0
		pivotY := float64(cb.Min.Y) + float64(cb.Dy())/2.0
		if pv := rig.Pivots[rule.CasterID]; len(pv) == 2 {
			pivotX, pivotY = float64(pv[0])*factor, float64(pv[1])*factor
		}
		pad := float64(artifact.PadLeft)
		x0 := float64(cb.Min.X) - pivotX - pad
		y0 := float64(cb.Min.Y) - pivotY - pad
		x1 := float64(cb.Max.X) - pivotX + pad
		y1 := float64(cb.Max.Y) - pivotY + pad

		mesh := inochiMesh{
			Vertices: []float64{x0, y0, x0, y1, x1, y0, x1, y1},
			UV:       []float64{0, 0, 0, 1, 1, 0, 1, 1},
			Indices:  []int{0, 1, 2, 2, 1, 3},
		}
		if grid, hasGrid := rig.Meshes[rule.CasterID]; hasGrid && rule.InheritDeforms {
			mesh = grid.mesh(x0, y0, x1, y1)
		}

		parent := scene.root
		if grp, ok := scene.parents[rule.CasterID]; ok && grp.Node != nil {
			parent = grp.Node
		}

		shadowID := allocShadowNodeID(fmt.Sprintf("%d/%s/%s->%s", ri, rule.Name, rule.CasterID, rule.ReceiverID))
		tx := casterNode.Transform.Translation[0] + rule.OffsetX*factor
		ty := casterNode.Transform.Translation[1] + rule.OffsetY*factor
		shadowNode := newInochiNode(shadowID, rule.Name, "Part", [2]float64{tx, ty})

		// Place shadow directly in front of receiver (more negative zSort) while
		// remaining strictly behind the next integer layer.
		recvAbsZ := float64(-partOrder[rule.ReceiverID])
		if z, ok := nodeAbsZ[receiverNode.ID]; ok {
			recvAbsZ = z
		}
		parentAbsZ := nodeAbsZ[parent.ID]
		shadowNode.ZSort = recvAbsZ + artifact.ZSortOffset - parentAbsZ

		shadowNode.inochiDrawable = &inochiDrawable{
			Mesh:          mesh,
			Textures:      [3]uint32{texSlot, inochiUnsetID, inochiUnsetID},
			BlendMode:     artifact.BlendMode, // "Multiply" (stock Inochi2D v0.8.7)
			MaskThreshold: 0.5,
			Opacity:       float32(rule.Opacity),
			Masks:         []inochiMask{{Source: receiverNode.ID, Mode: castshadow.DefaultMaskMode}},
		}
		parent.Children = append(parent.Children, shadowNode)

		// Inherit caster parameter transforms & deformations so the shadow tracks motion.
		if rule.InheritDeforms {
			for pi := range scene.parameters {
				p := &scene.parameters[pi]
				existingCount := len(p.Bindings)
				for bi := 0; bi < existingCount; bi++ {
					b := p.Bindings[bi]
					if b.NodeID != casterNode.ID {
						continue
					}
					switch b.Name {
					case "deform", "transform.t.x", "transform.t.y", "transform.r.z", "transform.s.x", "transform.s.y":
						cloned := cloneInochiBinding(b, shadowNode.ID)
						p.Bindings = append(p.Bindings, cloned)
					}
				}
			}
		}

		if rule.LightShiftPx > 0 {
			lightBindings = append(lightBindings, lightBindingSpec{
				nodeID: shadowNode.ID,
				shift:  float32(rule.LightShiftPx * factor),
			})
		}
	}

	// Wire dynamic Light::X and Light::Y translation shift bindings for all active shadows.
	if len(lightBindings) > 0 {
		usedParamIDs := make(map[uint32]bool, len(scene.parameters))
		for _, p := range scene.parameters {
			usedParamIDs[p.ID] = true
		}
		ensureLightParam := func(name, idSeed string) *inochiParameter {
			for i := range scene.parameters {
				if scene.parameters[i].Name == name {
					return &scene.parameters[i]
				}
			}
			pid := 1<<31 | psdFileID("inochi-parameter", idSeed)
			for usedParamIDs[pid] || pid >= inochiUnsetID-2 {
				pid++
			}
			usedParamIDs[pid] = true
			scene.parameters = append(scene.parameters, inochiParameter{
				ID:       pid,
				Name:     name,
				Vector:   false,
				Min:      [2]float32{-1, 0},
				Max:      [2]float32{1, 1},
				Defaults: [2]float32{0, 0},
				Axes:     [2][]float32{{0, 0.5, 1}, {0}},
			})
			return &scene.parameters[len(scene.parameters)-1]
		}

		lightX := ensureLightParam("Light::X", "castshadow:light_x")
		lightY := ensureLightParam("Light::Y", "castshadow:light_y")

		for _, lb := range lightBindings {
			// Matching castshadow.ShadowOffset:
			//   dx = OffsetX - lx * LightShiftPx -> at lx=-1: +shift, lx=0: 0, lx=+1: -shift
			//   dy = OffsetY + ly * LightShiftPx -> at ly=-1: -shift, ly=0: 0, ly=+1: +shift
			addLightAxisBinding(lightX, lb.nodeID, "transform.t.x", lb.shift, -lb.shift)
			addLightAxisBinding(lightY, lb.nodeID, "transform.t.y", -lb.shift, lb.shift)
		}
	}

	return nil
}

func addLightAxisBinding(p *inochiParameter, nodeID uint32, prop string, atMin, atMax float32) {
	nx := len(p.Axes[0])
	ny := len(p.Axes[1])
	if nx == 0 || ny == 0 {
		return
	}
	vals := make([][]float32, nx)
	isSet := make([][]bool, nx)
	for ix, u := range p.Axes[0] {
		v := atMin + u*(atMax-atMin)
		row := make([]float32, ny)
		setRow := make([]bool, ny)
		for iy := range ny {
			row[iy] = v
			setRow[iy] = true
		}
		vals[ix] = row
		isSet[ix] = setRow
	}
	p.Bindings = append(p.Bindings, inochiBinding{
		NodeID:          nodeID,
		Name:            prop,
		Values:          vals,
		IsSet:           isSet,
		InterpolateMode: "Linear",
	})
}

func cloneInochiBinding(b inochiBinding, targetNodeID uint32) inochiBinding {
	out := inochiBinding{
		NodeID:          targetNodeID,
		Name:            b.Name,
		InterpolateMode: b.InterpolateMode,
	}
	if b.Values != nil {
		out.Values = make([][]float32, len(b.Values))
		for i := range b.Values {
			out.Values[i] = append([]float32(nil), b.Values[i]...)
		}
	}
	if b.IsSet != nil {
		out.IsSet = make([][]bool, len(b.IsSet))
		for i := range b.IsSet {
			out.IsSet[i] = append([]bool(nil), b.IsSet[i]...)
		}
	}
	if b.DeformValues != nil {
		out.DeformValues = make([][][][2]float32, len(b.DeformValues))
		for i := range b.DeformValues {
			out.DeformValues[i] = make([][][2]float32, len(b.DeformValues[i]))
			for j := range b.DeformValues[i] {
				out.DeformValues[i][j] = append([][2]float32(nil), b.DeformValues[i][j]...)
			}
		}
	}
	return out
}

func resolveEffectiveCastRules(explicit []castshadow.CastRule, rig *InochiRig, partRoles map[string]string) ([]castshadow.CastRule, error) {
	type pair struct{ caster, receiver string }
	seen := make(map[pair]bool)
	var out []castshadow.CastRule

	if len(explicit) > 0 {
		for i, r := range explicit {
			nr := r.Normalized()
			if err := nr.Validate(); err != nil {
				return nil, fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d]: %w", i, err)
			}
			k := pair{nr.CasterID, nr.ReceiverID}
			if !seen[k] {
				seen[k] = true
				out = append(out, nr)
			}
		}
		return out, nil
	}

	if rig != nil {
		for i, raw := range rig.CastShadows {
			r, err := raw.ToCastRule()
			if err != nil {
				return nil, fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d]: %w", i, err)
			}
			k := pair{r.CasterID, r.ReceiverID}
			if !seen[k] {
				seen[k] = true
				out = append(out, r)
			}
		}
		if rig.AutoCastShadows || len(rig.CastShadows) == 0 {
			for _, auto := range castshadow.DefaultAnimeCastRules(partRoles) {
				k := pair{auto.CasterID, auto.ReceiverID}
				if !seen[k] {
					seen[k] = true
					out = append(out, auto)
				}
			}
		}
		return out, nil
	}

	return castshadow.DefaultAnimeCastRules(partRoles), nil
}

// ============================================================================
// #4 Acoustic Prosody-to-Performance Choreographer Integration
// ============================================================================

// ChoreographWAVIntoRig reads a WAV audio file, extracts acoustic prosody,
// choreographs a 13-channel Inochi2D performance, and writes an InochiAnimation
// mapped onto matching parameters in a copy of rig.
func ChoreographWAVIntoRig(wavPath string, rig *InochiRig, animName string, opts prosody.ChoreographOptions) (*InochiRig, *prosody.Performance, error) {
	if strings.TrimSpace(wavPath) == "" {
		return nil, nil, errors.New("E_SCHEMA: wavPath is required")
	}
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}

	samples, sampleRate, err := prosody.ReadWAVFile(wavPath)
	if err != nil {
		return nil, nil, fmt.Errorf("E_SCHEMA: %w", err)
	}
	track, err := prosody.AnalyzePCM(samples, sampleRate, prosody.AnalyzeOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("E_SCHEMA: %w", err)
	}
	perf, err := prosody.Choreograph(track, opts)
	if err != nil {
		return nil, nil, fmt.Errorf("E_SCHEMA: %w", err)
	}

	out, err := deepCloneInochiRig(rig)
	if err != nil {
		return nil, perf, err
	}

	name := strings.TrimSpace(animName)
	if name == "" {
		base := strings.TrimSuffix(filepath.Base(wavPath), filepath.Ext(wavPath))
		if base == "" {
			base = "Prosody"
		}
		name = "Prosody::" + base
	}

	fps := perf.FPS
	if fps <= 0 {
		fps = 30.0
	}
	timestep := float32(1.0 / fps)

	type targetRef struct {
		paramKey string
		axis     int
		lo, hi   float64
	}
	findParamForChannel := func(ch string) (targetRef, bool) {
		// 1. Direct exact (case-insensitive) match on Name or ID.
		for _, p := range out.Parameters {
			pk := p.ID
			if pk == "" {
				pk = p.Name
			}
			if strings.EqualFold(p.Name, ch) || (p.ID != "" && strings.EqualFold(p.ID, ch)) {
				kx := p.Keys
				if len(kx) == 0 {
					kx = []float32{-1, 0, 1}
				}
				return targetRef{paramKey: pk, axis: 0, lo: float64(kx[0]), hi: float64(kx[len(kx)-1])}, true
			}
		}

		// 2. Coupled 2D & common alias fallbacks.
		type aliasSpec struct {
			names []string
			axis  int
		}
		var aliases []aliasSpec
		switch ch {
		case prosody.ChanHeadYaw:
			aliases = []aliasSpec{{[]string{"Head::YawPitch", "Head::XY", "Head::Yaw-Pitch"}, 0}}
		case prosody.ChanHeadPitch:
			aliases = []aliasSpec{{[]string{"Head::YawPitch", "Head::XY", "Head::Yaw-Pitch"}, 1}}
		case prosody.ChanEyeGazeX:
			aliases = []aliasSpec{{[]string{"Eye::Gaze", "Eye::XY", "Gaze X"}, 0}}
		case prosody.ChanEyeGazeY:
			aliases = []aliasSpec{{[]string{"Eye::Gaze", "Eye::XY", "Gaze Y"}, 1}}
		case prosody.ChanEyeBlinkL, prosody.ChanEyeBlinkR:
			aliases = []aliasSpec{{[]string{"Eye::Blink", "Blink"}, 0}}
		case prosody.ChanBrowYL, prosody.ChanBrowYR:
			aliases = []aliasSpec{{[]string{"Brow::Y", "Brows"}, 0}}
		case prosody.ChanMouthOpen:
			aliases = []aliasSpec{{[]string{"Mouth", "MouthOpen"}, 0}}
		case prosody.ChanBodyBreath:
			aliases = []aliasSpec{{[]string{"Breath"}, 0}}
		}
		for _, al := range aliases {
			for _, candidate := range al.names {
				for _, p := range out.Parameters {
					if !strings.EqualFold(p.Name, candidate) && !strings.EqualFold(p.ID, candidate) {
						continue
					}
					if al.axis == 1 && len(p.KeysY) < 2 {
						continue
					}
					pk := p.ID
					if pk == "" {
						pk = p.Name
					}
					keys := p.Keys
					if al.axis == 1 {
						keys = p.KeysY
					}
					if len(keys) == 0 {
						keys = []float32{-1, 0, 1}
					}
					return targetRef{paramKey: pk, axis: al.axis, lo: float64(keys[0]), hi: float64(keys[len(keys)-1])}, true
				}
			}
		}
		return targetRef{}, false
	}

	type laneKey struct {
		param string
		axis  int
	}
	seenLanes := make(map[laneKey]bool)
	lanes := make([]InochiAnimationLane, 0, len(prosody.AllChannels()))
	maxFrame := 1

	for _, ch := range prosody.AllChannels() {
		kfs := perf.Channels[ch]
		if len(kfs) == 0 {
			continue
		}
		ref, ok := findParamForChannel(ch)
		if !ok {
			continue
		}
		lk := laneKey{param: ref.paramKey, axis: ref.axis}
		if seenLanes[lk] {
			continue
		}
		seenLanes[lk] = true

		frames := make([]InochiAnimationFrame, 0, len(kfs))
		for fi, kf := range kfs {
			if fi > maxInochiAnimLength {
				break
			}
			v := clampSkel(kf.Value, ref.lo, ref.hi)
			frames = append(frames, InochiAnimationFrame{
				Frame: fi,
				Value: float32(v),
			})
		}
		if len(frames) == 0 {
			continue
		}
		if last := frames[len(frames)-1].Frame; last > maxFrame {
			maxFrame = last
		}
		lanes = append(lanes, InochiAnimationLane{
			Param:         ref.paramKey,
			Axis:          ref.axis,
			Interpolation: "Linear",
			MergeMode:     "Forced",
			Frames:        frames,
		})
	}

	// Ensure animation creation always succeeds cleanly even on a rig lacking
	// standard parameter names by adding a subtle root Body::Breath stub param.
	if len(lanes) == 0 {
		stubName := prosody.ChanBodyBreath
		stubID := "prosody:body_breath"
		upsertInochiParameter(out, InochiParameter{
			ID:      stubID,
			Name:    stubName,
			Keys:    []float32{-1, 0, 1},
			Default: float32Ptr(0),
			Channels: []InochiChannel{{
				PartID:   "root",
				Property: "translate_y",
				Values:   []float32{2, 0, -2},
			}},
		})
		kfs := perf.Channels[prosody.ChanBodyBreath]
		frames := make([]InochiAnimationFrame, 0, max(len(kfs), 1))
		for fi, kf := range kfs {
			if fi > maxInochiAnimLength {
				break
			}
			frames = append(frames, InochiAnimationFrame{
				Frame: fi,
				Value: float32(clampSkel(kf.Value, -1, 1)),
			})
		}
		if len(frames) == 0 {
			frames = []InochiAnimationFrame{{Frame: 0, Value: 0}}
		}
		if last := frames[len(frames)-1].Frame; last > maxFrame {
			maxFrame = last
		}
		lanes = append(lanes, InochiAnimationLane{
			Param:         stubID,
			Axis:          0,
			Interpolation: "Linear",
			MergeMode:     "Forced",
			Frames:        frames,
		})
	}

	anim := InochiAnimation{
		Name:     name,
		Timestep: timestep,
		Length:   maxFrame,
		Lanes:    lanes,
	}
	upsertInochiAnimation(out, anim)

	return out, perf, nil
}

// ============================================================================
// #5 Cross-Character 2D Motion Retargeting Integration
// ============================================================================

// RetargetPresetIntoRig retargets either customIR (if non-nil) or a built-in
// retarget preset (presetName) onto rig.Skeleton, stores the retargeted clip in
// rig.Skeleton.Clips, and bakes FK angles + matching ParamTracks into stock
// .inp "animations".
func RetargetPresetIntoRig(rev *Revision, rig *InochiRig, presetName string, customIR *retarget.MotionClipIR, opts retarget.RetargetOptions) (*InochiRig, *retarget.RetargetResult, error) {
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}
	if rig.Skeleton == nil || len(rig.Skeleton.Bones) == 0 {
		return nil, nil, errors.New("E_INOCHI_RIG: rig has no skeleton for motion retargeting")
	}

	var ir *retarget.MotionClipIR
	if customIR != nil {
		ir = customIR
	} else {
		preset, ok := retarget.PresetByName(presetName)
		if !ok {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: unknown retarget preset %q (available: %s)", presetName, strings.Join(retarget.PresetNames(), ", "))
		}
		ir = preset
	}

	out, err := deepCloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	res, err := retarget.RetargetClip(ir, out.Skeleton, opts)
	if err != nil {
		return nil, nil, fmt.Errorf("E_INOCHI_RIG: retarget: %w", err)
	}
	if res == nil || res.Clip == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: retarget produced empty clip")
	}

	// Ensure ParamTracks from RetargetResult are carried on the skeleton clip.
	if len(res.ParamTracks) > 0 {
		if res.Clip.ParamTracks == nil {
			res.Clip.ParamTracks = make(map[string][]skeleton.ParamKeyframe, len(res.ParamTracks))
		}
		for pname, keys := range res.ParamTracks {
			if len(res.Clip.ParamTracks[pname]) > 0 {
				continue
			}
			skKeys := make([]skeleton.ParamKeyframe, len(keys))
			for i, k := range keys {
				skKeys[i] = skeleton.ParamKeyframe{
					Time:   k.Time,
					Value:  k.Value,
					Interp: k.Interp,
				}
			}
			res.Clip.ParamTracks[pname] = skKeys
		}
	}

	// Upsert retargeted clip into out.Skeleton.Clips.
	replacedClip := false
	for i := range out.Skeleton.Clips {
		if out.Skeleton.Clips[i].Name == res.Clip.Name {
			out.Skeleton.Clips[i] = *res.Clip
			replacedClip = true
			break
		}
	}
	if !replacedClip {
		out.Skeleton.Clips = append(out.Skeleton.Clips, *res.Clip)
	}

	// Bake FK angles + matching ParamTracks into out.Animations immediately so
	// callers inspecting rig.Animations see the baked clip and WriteInochi exports
	// valid stock .inp animations without dangling parameter references.
	fps := opts.SampleFPS
	if fps <= 0 {
		fps = 30.0
	}
	baked, err := skeleton.BakeClipToFKAngles(out.Skeleton, *res.Clip, fps)
	if err != nil {
		return nil, res, fmt.Errorf("E_INOCHI_RIG: bake retargeted clip %q: %w", res.Clip.Name, err)
	}

	// Determine which bones will actually receive "skel:bone:<bn>" parameters
	// during compileSkeletonIntoRig (matching inochi_skeleton.go's exact logic)
	// plus any bone parameters already present on out.Parameters.
	availableBoneParams := determineBakedBoneParams(rev, out)
	existingParams := make(map[string]string, len(out.Parameters)*2)
	for _, p := range out.Parameters {
		pk := p.ID
		if pk == "" {
			pk = p.Name
		}
		if p.ID != "" {
			existingParams[p.ID] = pk
		}
		existingParams[p.Name] = pk
	}
	paramRanges := buildRigParamRanges(out.Parameters)

	type laneKey struct {
		param string
		axis  int
	}
	seenLanes := make(map[laneKey]bool)
	var lanes []InochiAnimationLane
	maxFrame := max(baked.FrameCount-1, 1)

	order, _ := out.Skeleton.TopologicalOrder()
	for _, bn := range order {
		paramKey, ok := availableBoneParams[bn]
		if !ok {
			continue
		}
		samples := baked.BoneTracks[bn]
		if len(samples) == 0 {
			continue
		}
		lk := laneKey{param: paramKey, axis: 0}
		if seenLanes[lk] {
			continue
		}
		seenLanes[lk] = true

		frames := make([]InochiAnimationFrame, 0, len(samples))
		for _, sm := range samples {
			if sm.Frame < 0 || sm.Frame > maxInochiAnimLength {
				continue
			}
			val := clampSkel(sm.DeltaRotationDeg, -180, 180)
			frames = append(frames, InochiAnimationFrame{
				Frame: sm.Frame,
				Value: float32(val),
			})
		}
		if len(frames) == 0 {
			continue
		}
		if last := frames[len(frames)-1].Frame; last > maxFrame {
			maxFrame = last
		}
		lanes = append(lanes, InochiAnimationLane{
			Param:         paramKey,
			Axis:          0,
			Interpolation: "Linear",
			MergeMode:     "Forced",
			Frames:        frames,
		})
	}

	paramTrackNames := make([]string, 0, len(baked.ParamTracks))
	for pn := range baked.ParamTracks {
		paramTrackNames = append(paramTrackNames, pn)
	}
	sort.Strings(paramTrackNames)
	for _, pn := range paramTrackNames {
		paramKey, ok := existingParams[pn]
		if !ok {
			continue
		}
		lk := laneKey{param: paramKey, axis: 0}
		if seenLanes[lk] {
			continue
		}
		seenLanes[lk] = true

		lo, hi, hasRange := lookupParamRange(paramRanges, paramKey, 0)
		samples := baked.ParamTracks[pn]
		frames := make([]InochiAnimationFrame, 0, len(samples))
		for fi, kf := range samples {
			if fi > maxInochiAnimLength {
				break
			}
			v := kf.Value
			if hasRange {
				v = clampSkel(v, lo, hi)
			}
			frames = append(frames, InochiAnimationFrame{
				Frame: fi,
				Value: float32(v),
			})
		}
		if len(frames) == 0 {
			continue
		}
		if last := frames[len(frames)-1].Frame; last > maxFrame {
			maxFrame = last
		}
		lanes = append(lanes, InochiAnimationLane{
			Param:         paramKey,
			Axis:          0,
			Interpolation: "Linear",
			MergeMode:     "Forced",
			Frames:        frames,
		})
	}

	if len(lanes) > 0 {
		upsertInochiAnimation(out, InochiAnimation{
			Name:     res.Clip.Name,
			Timestep: float32(1.0 / fps),
			Length:   maxFrame,
			Lanes:    lanes,
		})
	}

	return out, res, nil
}

func determineBakedBoneParams(rev *Revision, rig *InochiRig) map[string]string {
	out := make(map[string]string)
	for _, p := range rig.Parameters {
		pk := p.ID
		if pk == "" {
			pk = p.Name
		}
		if strings.HasPrefix(p.ID, "skel:bone:") {
			out[strings.TrimPrefix(p.ID, "skel:bone:")] = pk
		} else if strings.HasPrefix(p.Name, "Bone::") {
			out[strings.TrimPrefix(p.Name, "Bone::")] = pk
		}
	}
	if rig.Skeleton == nil {
		return out
	}

	// Match compileSkeletonIntoRig's rigid-part discovery so we only reference
	// "skel:bone:<bn>" parameters that compileSkeletonIntoRig will actually emit.
	partByKey := make(map[string]string)
	if rev != nil {
		if layout, err := rev.resolveMotion(); err == nil {
			nameCount := make(map[string]int, len(layout.drawings))
			for _, d := range layout.drawings {
				partByKey[d.part.ID] = d.part.ID
				if d.part.Name != "" {
					nameCount[d.part.Name]++
				}
			}
			for _, d := range layout.drawings {
				if d.part.Name != "" && nameCount[d.part.Name] == 1 {
					if _, exists := partByKey[d.part.Name]; !exists {
						partByKey[d.part.Name] = d.part.ID
					}
				}
			}
		}
	}

	assignedParts := make(map[string]bool)
	for _, g := range rig.Groups {
		for _, pid := range g.Parts {
			assignedParts[pid] = true
		}
	}

	boneHasContent := make(map[string]bool)
	for skinKey, ps := range rig.Skeleton.Skin {
		partID := skinKey
		if len(partByKey) > 0 {
			partID = partByKey[skinKey]
			if partID == "" {
				continue
			}
		}
		if assignedParts[partID] {
			continue
		}
		boneSet := make(map[string]bool)
		for _, vi := range ps.Vertices {
			for _, bw := range vi.Weights {
				if bw.Weight > 1e-6 {
					boneSet[bw.Bone] = true
				}
			}
		}
		if len(boneSet) == 1 {
			for bn := range boneSet {
				boneHasContent[bn] = true
			}
		}
	}

	boneByName := make(map[string]skeleton.Bone, len(rig.Skeleton.Bones))
	for _, b := range rig.Skeleton.Bones {
		boneByName[b.Name] = b
	}
	if order, err := rig.Skeleton.TopologicalOrder(); err == nil {
		for i := len(order) - 1; i >= 0; i-- {
			bn := order[i]
			if boneHasContent[bn] {
				if p := boneByName[bn].Parent; p != "" {
					boneHasContent[p] = true
				}
			}
		}
	}

	for bn := range boneHasContent {
		if _, exists := out[bn]; !exists {
			out[bn] = "skel:bone:" + bn
		}
	}
	return out
}

// ============================================================================
// #6 2D Hair/Sleeve Anti-Clipping Collision Audit & Clamping Integration
// ============================================================================

// CollisionAuditOptions configures AuditAndClampCollisions.
type CollisionAuditOptions struct {
	Clamp            bool              `json:"clamp,omitempty"`              // Clamp pendulum Gain/OutputScale to SafeMaxAngleDeg/RequestedMaxAngleDeg
	RoleOverrides    map[string]string `json:"role_overrides,omitempty"`     // Optional partID -> semantic role
	ParticleRadiusPx float64           `json:"particle_radius_px,omitempty"` // Hair/pendulum collision radius (default 4.0)
	DefaultSwingDeg  float64           `json:"default_swing_deg,omitempty"`  // Fallback requested max swing angle (default 45.0)
}

// PendulumCollisionAudit records collision findings and optional clamping for
// a single InochiPendulum.
type PendulumCollisionAudit struct {
	PendulumID   string                       `json:"pendulum_id"`
	PendulumName string                       `json:"pendulum_name"`
	ParameterID  string                       `json:"parameter_id"`
	Audit        collision2d.SwingAuditResult `json:"audit"`
	Clamped      bool                         `json:"clamped,omitempty"`
	ScaleFactor  float64                      `json:"scale_factor,omitempty"`
	OriginalGain float32                      `json:"original_gain,omitempty"`
	ClampedGain  float32                      `json:"clamped_gain,omitempty"`
}

// CollisionRigReport summarizes body colliders and pendulum swing audits.
type CollisionRigReport struct {
	ColliderCount int                      `json:"collider_count"`
	Colliders     []collision2d.Collider   `json:"colliders,omitempty"`
	Audits        []PendulumCollisionAudit `json:"audits,omitempty"`
	ClippedCount  int                      `json:"clipped_count"`
	ClampedCount  int                      `json:"clamped_count"`
}

// AuditAndClampCollisions extracts part bounds and semantic roles from rev,
// synthesizes body colliders via collision2d.AutoBodyColliders, audits every
// pendulum in rig via collision2d.AuditAndClampSwing, and when opts.Clamp is
// true scales colliding pendulums' Gain / OutputScale to safe collision-free
// ranges on a deep copy of rig.
func AuditAndClampCollisions(ctx context.Context, rev *Revision, rig *InochiRig, opts CollisionAuditOptions) (*InochiRig, *CollisionRigReport, error) {
	if rev == nil {
		return nil, nil, errors.New("E_SCHEMA: nil revision")
	}
	if rig == nil {
		return nil, nil, errors.New("E_INOCHI_RIG: nil rig")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil, motionError("", "collision audit needs enabled motion parts")
	}

	vis := filterRestingMotionDrawings(rev, layout, rig)
	pass := rasterPass{scale: 1}

	partBounds := make(map[string][4]float64, len(layout.drawings))
	partRoles := make(map[string]string, len(layout.drawings))

	for _, d := range layout.drawings {
		part := d.part
		if vis.hiddenSet[part.ID] {
			continue
		}
		var b image.Rectangle
		if rig.Rest != nil {
			if r, ok := rig.Rest[part.ID]; ok {
				b = r.rect(1)
			}
		}
		if b.Empty() {
			rgba, rerr := renderMotionTexture(ctx, *rev, d, &pass, nil)
			if rerr != nil {
				return nil, nil, rerr
			}
			b = alphaBounds(rgba)
		}
		if b.Empty() {
			continue
		}
		partBounds[part.ID] = [4]float64{
			float64(b.Min.X),
			float64(b.Min.Y),
			float64(b.Max.X),
			float64(b.Max.Y),
		}

		role := ""
		if opts.RoleOverrides != nil {
			role = opts.RoleOverrides[part.ID]
		}
		if role == "" {
			role = vis.partRoles[part.ID]
		}
		if role == "" {
			role = classifyRevisionPartRole(part.Name, "", nil)
		}
		if role != "" {
			partRoles[part.ID] = role
		}
	}

	field := collision2d.AutoBodyColliders(partBounds, partRoles)

	out, err := deepCloneInochiRig(rig)
	if err != nil {
		return nil, nil, err
	}

	particleRadius := opts.ParticleRadiusPx
	if particleRadius <= 0 || math.IsNaN(particleRadius) || math.IsInf(particleRadius, 0) {
		particleRadius = 4.0
	}
	defaultSwingDeg := opts.DefaultSwingDeg
	if defaultSwingDeg <= 0 || math.IsNaN(defaultSwingDeg) || math.IsInf(defaultSwingDeg, 0) {
		defaultSwingDeg = 45.0
	}

	paramByKey := make(map[string]InochiParameter, len(out.Parameters)*2)
	for _, p := range out.Parameters {
		if p.ID != "" {
			paramByKey[p.ID] = p
		}
		paramByKey[p.Name] = p
	}

	report := &CollisionRigReport{
		ColliderCount: len(field.Colliders),
		Colliders:     slices.Clone(field.Colliders),
		Audits:        make([]PendulumCollisionAudit, 0, len(out.Pendulums)),
	}

	for i := range out.Pendulums {
		p := &out.Pendulums[i]
		if len(p.Anchor) != 2 || p.Length <= 0 {
			continue
		}
		pivot := [2]float64{float64(p.Anchor[0]), float64(p.Anchor[1])}
		gravDir := 1.0
		if p.Gravity < 0 {
			gravDir = -1.0
		}

		// Sample along the pendulum body (skipping root attachment at t=0).
		fractions := []float64{0.35, 0.55, 0.75, 0.9, 1.0}
		samples := make([][2]float64, len(fractions))
		for fi, frac := range fractions {
			samples[fi] = [2]float64{
				pivot[0],
				pivot[1] + gravDir*float64(p.Length)*frac,
			}
		}

		requestedDeg := estimatePendulumSwingDeg(*p, paramByKey, defaultSwingDeg)
		audit := collision2d.AuditAndClampSwing(collision2d.SwingSpec{
			PartID:               p.ID,
			Pivot:                pivot,
			SamplePoints:         samples,
			RequestedMaxAngleDeg: requestedDeg,
			ParticleRadius:       particleRadius,
		}, field)

		entry := PendulumCollisionAudit{
			PendulumID:   p.ID,
			PendulumName: p.Name,
			ParameterID:  p.Parameter,
			Audit:        audit,
			OriginalGain: p.Gain,
			ClampedGain:  p.Gain,
			ScaleFactor:  1.0,
		}
		if audit.Clipped {
			report.ClippedCount++
			if opts.Clamp && audit.RequestedMaxAngleDeg > 0 {
				ratio := clampSkel(audit.SafeMaxAngleDeg/audit.RequestedMaxAngleDeg, 0, 1)
				p.Gain = float32(float64(p.Gain) * ratio)
				if p.OutputScale != nil {
					p.OutputScale[0] *= ratio
					p.OutputScale[1] *= ratio
				}
				entry.Clamped = true
				entry.ScaleFactor = ratio
				entry.ClampedGain = p.Gain
				report.ClampedCount++
			}
		}
		report.Audits = append(report.Audits, entry)
	}

	return out, report, nil
}

func estimatePendulumSwingDeg(p InochiPendulum, paramByKey map[string]InochiParameter, defaultSwingDeg float64) float64 {
	if param, ok := paramByKey[p.Parameter]; ok {
		maxRad := 0.0
		for _, ch := range param.Channels {
			if ch.Property == "rotate_z" {
				for _, v := range ch.Values {
					if a := math.Abs(float64(v)); a > maxRad {
						maxRad = a
					}
				}
			}
		}
		if maxRad > 1e-4 {
			deg := maxRad * 180.0 / math.Pi
			if deg > 180 {
				deg = 180
			}
			return deg
		}
	}
	scale := math.Abs(float64(p.Gain))
	if p.OutputScale != nil {
		osMax := math.Max(math.Abs(p.OutputScale[0]), math.Abs(p.OutputScale[1]))
		if osMax > 0 {
			scale = osMax
		}
	}
	if scale <= 0 {
		scale = 1.0
	}
	return clampSkel(defaultSwingDeg*scale, 5.0, 90.0)
}

// ============================================================================
// Shared Helpers
// ============================================================================

func deepCloneInochiRig(rig *InochiRig) (*InochiRig, error) {
	raw, err := json.Marshal(rig)
	if err != nil {
		return nil, fmt.Errorf("E_INOCHI_RIG: clone rig: %w", err)
	}
	var out InochiRig
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("E_INOCHI_RIG: clone rig: %w", err)
	}
	return &out, nil
}

func upsertInochiAnimation(rig *InochiRig, anim InochiAnimation) {
	for i := range rig.Animations {
		if rig.Animations[i].Name == anim.Name {
			rig.Animations[i] = anim
			return
		}
	}
	rig.Animations = append(rig.Animations, anim)
}

func float64sToFloat32s(src []float64) []float32 {
	out := make([]float32, len(src))
	for i, v := range src {
		out[i] = float32(v)
	}
	return out
}

func cloneNRGBAZeroOrigin(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		so := src.PixOffset(b.Min.X, b.Min.Y+y)
		do := dst.PixOffset(0, y)
		copy(dst.Pix[do:do+b.Dx()*4], src.Pix[so:so+b.Dx()*4])
	}
	return dst
}

func alphaOverNRGBA(dst, src *image.NRGBA) {
	if dst == nil || src == nil {
		return
	}
	db, sb := dst.Bounds(), src.Bounds()
	inter := db.Intersect(sb)
	if inter.Empty() {
		return
	}
	for y := inter.Min.Y; y < inter.Max.Y; y++ {
		for x := inter.Min.X; x < inter.Max.X; x++ {
			so := src.PixOffset(x, y)
			sa := float64(src.Pix[so+3]) / 255.0
			if sa <= 0 {
				continue
			}
			do := dst.PixOffset(x, y)
			da := float64(dst.Pix[do+3]) / 255.0
			outA := sa + da*(1.0-sa)
			if outA <= 0 {
				continue
			}
			for c := 0; c < 3; c++ {
				sc := float64(src.Pix[so+c]) / 255.0
				dc := float64(dst.Pix[do+c]) / 255.0
				oc := (sc*sa + dc*da*(1.0-sa)) / outA
				dst.Pix[do+c] = uint8(math.Round(clampSkel(oc, 0, 1) * 255.0))
			}
			dst.Pix[do+3] = uint8(math.Round(clampSkel(outA, 0, 1) * 255.0))
		}
	}
}
