package headturn

import (
	"errors"
	"fmt"
	"math"
)

// PartMesh describes a single 2D character part mesh to include in multi-angle
// head/body turn synthesis.
type PartMesh struct {
	// ID uniquely identifies this part in TurnGridResult maps.
	ID string `json:"id"`

	// Role is the caller-supplied semantic role string (e.g. "nose", "eye_L",
	// "ear_R", "hair_back") used to look up DefaultDepthForRole when Depth is nil.
	Role string `json:"role"`

	// RestVerts holds the part's rest-pose 2D vertices in canvas coordinates
	// (+X right, +Y down).
	RestVerts [][2]float64 `json:"rest_verts"`

	// Origin is the part's local origin in canvas coordinates (used as a
	// fallback side/position anchor when RestVerts is empty).
	Origin [2]float64 `json:"origin"`

	// Depth optionally overrides DefaultDepthForRole(Role).
	Depth *DepthSpec `json:"depth,omitempty"`
}

// LandmarkTarget pairs a rest-pose 2D canvas coordinate with an artist-drawn
// target position at a ReferencePose.
type LandmarkTarget struct {
	Rest   [2]float64 `json:"rest"`
	Target [2]float64 `json:"target"`
}

// ReferencePose defines an optional artist-drawn pose target at normalized
// (Yaw, Pitch) in [-1, 1] blended onto the analytical 2.5D projection via
// smooth zero-pinned 2D radial basis functions (RBF).
type ReferencePose struct {
	// Yaw and Pitch are normalized pose coordinates in [-1, 1].
	Yaw   float64 `json:"yaw"`
	Pitch float64 `json:"pitch"`

	// Weight scales this reference's influence (defaults to 1.0 when <= 0).
	Weight float64 `json:"weight,omitempty"`

	// Sigma controls the 2D pose-space Gaussian RBF radius in normalized
	// (Yaw, Pitch) units (defaults to 0.65 when <= 0).
	Sigma float64 `json:"sigma,omitempty"`

	// PartLandmarks maps part ID (or canonical role name if no ID matches) to
	// sparse 2D canvas landmark correspondences.
	PartLandmarks map[string][]LandmarkTarget `json:"part_landmarks,omitempty"`

	// GlobalLandmarks applies a smooth 2D spatial RBF correction to any part
	// without an explicit PartLandmarks entry.
	GlobalLandmarks []LandmarkTarget `json:"global_landmarks,omitempty"`
}

// TurnOptions configures the 3D Euler rotation envelope, weak-perspective
// camera model, grid density, and optional artist reference poses.
type TurnOptions struct {
	// HeadPivot is the 2D rotation center of the head in canvas coordinates.
	HeadPivot [2]float64 `json:"head_pivot"`

	// HeadRadiusX and HeadRadiusY are the horizontal and vertical head radii
	// in canvas units. When both are 0, they are auto-estimated from the "face"
	// part (or overall mesh bounds).
	HeadRadiusX float64 `json:"head_radius_x"`
	HeadRadiusY float64 `json:"head_radius_y"`

	// MaxYawDeg is the maximum horizontal head turn angle in degrees (default 35).
	MaxYawDeg float64 `json:"max_yaw_deg"`

	// MaxPitchDeg is the maximum vertical head tilt angle in degrees (default 25).
	MaxPitchDeg float64 `json:"max_pitch_deg"`

	// MaxRollDeg is the maximum in-plane roll angle in degrees (default 15).
	MaxRollDeg float64 `json:"max_roll_deg"`

	// PerspectiveDist is the weak-perspective camera distance D in head radii
	// (default 6.0), projecting via scale 1 / (1 - z/D).
	PerspectiveDist float64 `json:"perspective_dist"`

	// GridCols and GridRows select the 2D (Yaw x Pitch) deformation grid
	// resolution (default 3, 3; supports 3x3, 5x5, or any >= 2).
	GridCols int `json:"grid_cols"`
	GridRows int `json:"grid_rows"`

	// ReferencePoses supplies optional artist-drawn side/3/4 pose landmarks
	// smoothly blended via 2D spatial + pose-space RBF.
	ReferencePoses []ReferencePose `json:"reference_poses,omitempty"`
}

// DefaultTurnOptions returns TurnOptions populated with standard 2.5D head-turn
// defaults (35° yaw, 25° pitch, 15° roll, D=6.0, 3x3 grid).
func DefaultTurnOptions() TurnOptions {
	return TurnOptions{
		MaxYawDeg:       35.0,
		MaxPitchDeg:     25.0,
		MaxRollDeg:      15.0,
		PerspectiveDist: 6.0,
		GridCols:        3,
		GridRows:        3,
	}
}

// ZSortKey is a single 1D keyframe on the normalized Head::Yaw parameter
// specifying an additive Inochi2D zSort offset (negative = closer to camera,
// positive = farther behind).
type ZSortKey struct {
	Yaw    float64 `json:"yaw"`
	YawDeg float64 `json:"yaw_deg"`
	Delta  float64 `json:"delta"`
}

// ForeshortenReport summarizes a part's horizontal perspective foreshortening
// across the Yaw axis (evaluated at Pitch=0), directly matching the
// FAIL_EAR_YAW_NO_FORESHORTEN structural audit requirement.
type ForeshortenReport struct {
	PartID         string  `json:"part_id"`
	Role           string  `json:"role"`
	RestWidth      float64 `json:"rest_width"`
	NegYawWidth    float64 `json:"neg_yaw_width"`
	PosYawWidth    float64 `json:"pos_yaw_width"`
	NegYawRatio    float64 `json:"neg_yaw_ratio"`
	PosYawRatio    float64 `json:"pos_yaw_ratio"`
	FarSideYaw     float64 `json:"far_side_yaw"`
	FarWidthRatio  float64 `json:"far_width_ratio"`
	NearWidthRatio float64 `json:"near_width_ratio"`
	MaxDXSpanRatio float64 `json:"max_dx_span_ratio"`
	MonotonicFar   bool    `json:"monotonic_far"`
	PassesAudit    bool    `json:"passes_audit"`
}

// TurnGridResult holds the synthesized multi-angle deformation grids, 1D roll
// deformations, zSort occlusion flip tracks, and foreshortening audit reports.
type TurnGridResult struct {
	// YawKeys are the normalized horizontal grid sample coordinates in [-1, 1].
	YawKeys []float64 `json:"yaw_keys"`

	// PitchKeys are the normalized vertical grid sample coordinates in [-1, 1].
	PitchKeys []float64 `json:"pitch_keys"`

	// RollKeys are the normalized 1D roll sample coordinates in [-1, 1].
	RollKeys []float64 `json:"roll_keys"`

	// DeformGrids maps part ID -> [row][col][vertIdx][2]float64 canvas-space
	// deformation deltas (row indexes PitchKeys, col indexes YawKeys).
	DeformGrids map[string][][][][2]float64 `json:"deform_grids"`

	// RollDeforms maps part ID -> [rollIdx][vertIdx][2]float64 canvas-space
	// deformation deltas along RollKeys using MaxRollDeg.
	RollDeforms map[string][][][2]float64 `json:"roll_deforms"`

	// ZSortTracks maps part ID -> sorted 1D Yaw zSort occlusion flip keyframes
	// for lateral parts whose DepthSpec sets ZSortFlipYawDeg > 0.
	ZSortTracks map[string][]ZSortKey `json:"zsort_tracks"`

	// Foreshorten maps part ID -> ForeshortenReport summarizing horizontal
	// width compression and dx-span ratios along Yaw.
	Foreshorten map[string]ForeshortenReport `json:"foreshorten"`

	// ResolvedOptions records the TurnOptions after applying defaults and
	// optional auto-inferred head geometry.
	ResolvedOptions TurnOptions `json:"resolved_options"`
}

// ProjectPoint lifts a single 2D canvas vertex onto its 2.5D depth surface,
// rotates it by exact 3D Euler angles (Yaw, Pitch, Roll) given normalized
// inputs in [-1, 1], projects back via weak perspective 1/(1 - z/D), and
// returns the resulting canvas-space deformation delta [dx, dy].
func ProjectPoint(pt [2]float64, spec DepthSpec, yawNorm, pitchNorm, rollNorm float64, opts TurnOptions) [2]float64 {
	resolved := resolveProjectionParams(opts)
	return projectPointAnalytical(pt, spec.normalized(), yawNorm, pitchNorm, rollNorm, resolved)
}

// ProjectPart projects every vertex of part at the given normalized
// (Yaw, Pitch, Roll) angles, applying both the analytical 2.5D projection and
// any matching ReferencePoses RBF corrections.
func ProjectPart(part PartMesh, yawNorm, pitchNorm, rollNorm float64, opts TurnOptions) [][2]float64 {
	resolved := resolveProjectionParams(opts)
	spec := effectiveDepth(part)
	rbfs := buildPartReferenceRBFs(part, spec, resolved)
	out := make([][2]float64, len(part.RestVerts))
	for i, v := range part.RestVerts {
		d := projectPointAnalytical(v, spec, yawNorm, pitchNorm, rollNorm, resolved)
		if len(rbfs) > 0 && (yawNorm != 0 || pitchNorm != 0) {
			corr := evalReferenceCorrection(rbfs, v, yawNorm, pitchNorm)
			d[0] += corr[0]
			d[1] += corr[1]
		}
		out[i] = cleanZeroDelta(d)
	}
	return out
}

// SynthesizeGrid synthesizes coupled 2D (Yaw x Pitch) deformation grids, 1D
// Roll deformations, 1D zSort occlusion flip tracks, and foreshortening reports
// for all provided parts.
func SynthesizeGrid(parts []PartMesh, opts TurnOptions) (*TurnGridResult, error) {
	if len(parts) == 0 {
		return nil, errors.New("headturn: at least one PartMesh is required")
	}

	seen := make(map[string]struct{}, len(parts))
	for i, p := range parts {
		if p.ID == "" {
			return nil, fmt.Errorf("headturn: part[%d] has empty ID", i)
		}
		if _, dup := seen[p.ID]; dup {
			return nil, fmt.Errorf("headturn: duplicate part ID %q", p.ID)
		}
		seen[p.ID] = struct{}{}
		if !isFinite2(p.Origin) {
			return nil, fmt.Errorf("headturn: part %q has non-finite Origin", p.ID)
		}
		for vi, v := range p.RestVerts {
			if !isFinite2(v) {
				return nil, fmt.Errorf("headturn: part %q vertex[%d] is non-finite", p.ID, vi)
			}
		}
		if p.Depth != nil && !isFiniteDepth(*p.Depth) {
			return nil, fmt.Errorf("headturn: part %q has non-finite DepthSpec", p.ID)
		}
	}

	resolved, err := validateAndResolveOptions(parts, opts)
	if err != nil {
		return nil, err
	}

	yawKeys := uniformKeys(resolved.GridCols)
	pitchKeys := uniformKeys(resolved.GridRows)
	rollKeys := uniformKeys(resolved.GridCols)

	res := &TurnGridResult{
		YawKeys:         yawKeys,
		PitchKeys:       pitchKeys,
		RollKeys:        rollKeys,
		DeformGrids:     make(map[string][][][][2]float64, len(parts)),
		RollDeforms:     make(map[string][][][2]float64, len(parts)),
		ZSortTracks:     make(map[string][]ZSortKey),
		Foreshorten:     make(map[string]ForeshortenReport, len(parts)),
		ResolvedOptions: resolved,
	}

	for _, part := range parts {
		spec := effectiveDepth(part)
		rbfs := buildPartReferenceRBFs(part, spec, resolved)

		// 1. Synthesize 2D (Pitch x Yaw) coupled deformation grid.
		grid := make([][][][2]float64, len(pitchKeys))
		for r, pitch := range pitchKeys {
			row := make([][][2]float64, len(yawKeys))
			for c, yaw := range yawKeys {
				verts := make([][2]float64, len(part.RestVerts))
				for vi, v := range part.RestVerts {
					d := projectPointAnalytical(v, spec, yaw, pitch, 0, resolved)
					if len(rbfs) > 0 && (yaw != 0 || pitch != 0) {
						corr := evalReferenceCorrection(rbfs, v, yaw, pitch)
						d[0] += corr[0]
						d[1] += corr[1]
					}
					verts[vi] = cleanZeroDelta(d)
				}
				row[c] = verts
			}
			grid[r] = row
		}
		res.DeformGrids[part.ID] = grid

		// 2. Synthesize 1D Roll deformation track.
		rollTrack := make([][][2]float64, len(rollKeys))
		for ri, roll := range rollKeys {
			verts := make([][2]float64, len(part.RestVerts))
			for vi, v := range part.RestVerts {
				verts[vi] = cleanZeroDelta(projectPointAnalytical(v, spec, 0, 0, roll, resolved))
			}
			rollTrack[ri] = verts
		}
		res.RollDeforms[part.ID] = rollTrack

		// 3. Emit 1D zSort occlusion flip track when configured.
		side := inferPartSide(part, resolved.HeadPivot[0])
		if track := synthesizeZSortTrack(spec, side, resolved.MaxYawDeg); len(track) > 0 {
			res.ZSortTracks[part.ID] = track
		}

		// 4. Compute horizontal foreshortening audit report along Yaw (Pitch=0).
		res.Foreshorten[part.ID] = analyzeForeshortening(part, spec, side, yawKeys, rbfs, resolved)
	}

	return res, nil
}

func resolveProjectionParams(opts TurnOptions) TurnOptions {
	if opts.MaxYawDeg <= 0 {
		opts.MaxYawDeg = 35.0
	}
	if opts.MaxPitchDeg <= 0 {
		opts.MaxPitchDeg = 25.0
	}
	if opts.MaxRollDeg <= 0 {
		opts.MaxRollDeg = 15.0
	}
	if opts.PerspectiveDist <= 0 {
		opts.PerspectiveDist = 6.0
	}
	if opts.GridCols == 0 {
		opts.GridCols = 3
	}
	if opts.GridRows == 0 {
		opts.GridRows = 3
	}
	return opts
}

func validateAndResolveOptions(parts []PartMesh, opts TurnOptions) (TurnOptions, error) {
	if !isFinite2(opts.HeadPivot) {
		return opts, errors.New("headturn: HeadPivot must be finite")
	}
	if !isFinite(opts.HeadRadiusX) || !isFinite(opts.HeadRadiusY) ||
		!isFinite(opts.MaxYawDeg) || !isFinite(opts.MaxPitchDeg) ||
		!isFinite(opts.MaxRollDeg) || !isFinite(opts.PerspectiveDist) {
		return opts, errors.New("headturn: TurnOptions numeric parameters must be finite")
	}
	if opts.HeadRadiusX < 0 || opts.HeadRadiusY < 0 {
		return opts, errors.New("headturn: HeadRadiusX and HeadRadiusY must be non-negative")
	}
	if opts.GridCols < 0 || opts.GridCols == 1 {
		return opts, fmt.Errorf("headturn: GridCols must be 0 (default 3) or >= 2, got %d", opts.GridCols)
	}
	if opts.GridRows < 0 || opts.GridRows == 1 {
		return opts, fmt.Errorf("headturn: GridRows must be 0 (default 3) or >= 2, got %d", opts.GridRows)
	}

	for ri, ref := range opts.ReferencePoses {
		if !isFinite(ref.Yaw) || !isFinite(ref.Pitch) || !isFinite(ref.Weight) || !isFinite(ref.Sigma) {
			return opts, fmt.Errorf("headturn: ReferencePoses[%d] contains non-finite fields", ri)
		}
		for k, lms := range ref.PartLandmarks {
			for li, lm := range lms {
				if !isFinite2(lm.Rest) || !isFinite2(lm.Target) {
					return opts, fmt.Errorf("headturn: ReferencePoses[%d].PartLandmarks[%q][%d] is non-finite", ri, k, li)
				}
			}
		}
		for li, lm := range ref.GlobalLandmarks {
			if !isFinite2(lm.Rest) || !isFinite2(lm.Target) {
				return opts, fmt.Errorf("headturn: ReferencePoses[%d].GlobalLandmarks[%d] is non-finite", ri, li)
			}
		}
	}

	opts = resolveProjectionParams(opts)

	// Infer HeadRadiusX/HeadRadiusY (and HeadPivot if unset) when radii are 0.
	if opts.HeadRadiusX == 0 || opts.HeadRadiusY == 0 {
		cx, cy, rx, ry, ok := estimateHeadBounds(parts)
		if !ok {
			return opts, errors.New("headturn: HeadRadiusX/HeadRadiusY not specified and could not be inferred from part vertices")
		}
		if opts.HeadRadiusX == 0 && opts.HeadRadiusY == 0 && opts.HeadPivot == ([2]float64{0, 0}) {
			opts.HeadPivot = [2]float64{cx, cy}
		}
		if opts.HeadRadiusX == 0 {
			opts.HeadRadiusX = rx
		}
		if opts.HeadRadiusY == 0 {
			opts.HeadRadiusY = ry
		}
	}
	if opts.HeadRadiusX <= 0 || opts.HeadRadiusY <= 0 {
		return opts, errors.New("headturn: HeadRadiusX and HeadRadiusY must be positive")
	}
	return opts, nil
}

func estimateHeadBounds(parts []PartMesh) (cx, cy, rx, ry float64, ok bool) {
	computeBounds := func(onlyFace bool) (float64, float64, float64, float64, bool) {
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
		count := 0
		for _, p := range parts {
			if onlyFace && canonicalRole(p.Role) != "face" {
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
				count++
			}
		}
		if count == 0 || maxX <= minX || maxY <= minY {
			return 0, 0, 0, 0, false
		}
		return 0.5 * (minX + maxX), 0.5 * (minY + maxY), 0.5 * (maxX - minX), 0.5 * (maxY - minY), true
	}
	if cx, cy, rx, ry, ok = computeBounds(true); ok {
		return cx, cy, rx, ry, true
	}
	return computeBounds(false)
}

func effectiveDepth(part PartMesh) DepthSpec {
	if part.Depth != nil {
		return part.Depth.normalized()
	}
	return DefaultDepthForRole(part.Role).normalized()
}

// projectPointAnalytical performs the exact 2.5D surface lift -> inverse
// weak-perspective unprojection -> 3D Euler rotation (Yaw, then Pitch, then
// Roll) -> weak-perspective re-projection.
//
// Coordinate conventions (+X right, +Y down, +Z toward camera):
//   - Positive Yaw turns front features (+Z) toward +X (right) and back
//     features (-Z) toward -X (left); right-side features (+X) rotate away from
//     camera (far side, foreshortening), while left-side features (-X) rotate
//     toward camera (near side).
//   - Positive Pitch tilts front features (+Z) toward +Y (down) and back
//     features (-Z) toward -Y (up).
//   - Positive Roll rotates clockwise in the screen (X, Y) plane.
func projectPointAnalytical(pt [2]float64, spec DepthSpec, yawNorm, pitchNorm, rollNorm float64, opts TurnOptions) [2]float64 {
	if yawNorm == 0 && pitchNorm == 0 && rollNorm == 0 {
		return [2]float64{0, 0}
	}
	if opts.HeadRadiusX <= 0 || opts.HeadRadiusY <= 0 {
		return [2]float64{0, 0}
	}

	nx := (pt[0] - opts.HeadPivot[0]) / opts.HeadRadiusX
	ny := (pt[1] - opts.HeadPivot[1]) / opts.HeadRadiusY
	z0 := SurfaceZ(spec, nx, ny)

	d := opts.PerspectiveDist
	if d <= 0 {
		d = 6.0
	}

	// Unproject rest-pose canvas coordinates to 3D so (Yaw=0, Pitch=0, Roll=0)
	// reproduces the artist's rest pose with exact zero distortion.
	restDenom := clampMin(1.0-z0/d, 0.25)
	x0 := nx * restDenom
	y0 := ny * restDenom

	const degToRad = math.Pi / 180.0
	yaw := yawNorm * opts.MaxYawDeg * degToRad
	pitch := pitchNorm * opts.MaxPitchDeg * degToRad
	roll := rollNorm * opts.MaxRollDeg * degToRad

	// 1. Yaw rotation in (X, Z) plane.
	cy, sy := math.Cos(yaw), math.Sin(yaw)
	x1 := x0*cy + z0*sy
	y1 := y0
	z1 := -x0*sy + z0*cy

	// 2. Pitch rotation in (Y, Z) plane.
	cp, sp := math.Cos(pitch), math.Sin(pitch)
	x2 := x1
	y2 := y1*cp + z1*sp
	z2 := -y1*sp + z1*cp

	// 3. Roll rotation in (X, Y) plane.
	cr, sr := math.Cos(roll), math.Sin(roll)
	x3 := x2*cr - y2*sr
	y3 := x2*sr + y2*cr
	z3 := z2

	// Weak-perspective re-projection: 1 / (1 - z / D).
	projDenom := clampMin(1.0-z3/d, 0.25)
	nxProj := x3 / projDenom
	nyProj := y3 / projDenom

	scale := spec.ParallaxScale
	if scale <= 0 {
		scale = 1.0
	}
	dx := (nxProj - nx) * opts.HeadRadiusX * scale
	dy := (nyProj - ny) * opts.HeadRadiusY * scale
	return [2]float64{dx, dy}
}

func uniformKeys(n int) []float64 {
	keys := make([]float64, n)
	if n == 1 {
		keys[0] = 0
		return keys
	}
	for i := 0; i < n; i++ {
		v := -1.0 + 2.0*float64(i)/float64(n-1)
		if math.Abs(v) < 1e-12 {
			v = 0
		}
		keys[i] = v
	}
	return keys
}

func inferPartSide(part PartMesh, pivotX float64) int {
	if s := roleSide(part.Role); s != 0 {
		return s
	}
	if s := roleSide(part.ID); s != 0 {
		return s
	}
	cx := part.Origin[0]
	if len(part.RestVerts) > 0 {
		sum := 0.0
		for _, v := range part.RestVerts {
			sum += v[0]
		}
		cx = sum / float64(len(part.RestVerts))
	}
	const eps = 1e-6
	if cx < pivotX-eps {
		return -1
	}
	if cx > pivotX+eps {
		return 1
	}
	return 0
}

func synthesizeZSortTrack(spec DepthSpec, side int, maxYawDeg float64) []ZSortKey {
	if spec.ZSortFlipYawDeg <= 0 || side == 0 || maxYawDeg <= 0 {
		return nil
	}
	if spec.ZSortNearDelta == 0 && spec.ZSortFarDelta == 0 {
		return nil
	}
	// If the configured flip angle exceeds the maximum yaw range, the part
	// never reaches its flip threshold.
	if spec.ZSortFlipYawDeg > maxYawDeg {
		return nil
	}

	flipNorm := spec.ZSortFlipYawDeg / maxYawDeg

	// Positive Yaw turns left-side parts (side=-1) toward the camera (near)
	// and right-side parts (side=+1) away from the camera (far).
	var posDelta, negDelta float64
	if side < 0 {
		posDelta = spec.ZSortNearDelta
		negDelta = spec.ZSortFarDelta
	} else {
		posDelta = spec.ZSortFarDelta
		negDelta = spec.ZSortNearDelta
	}

	if flipNorm >= 1.0-1e-9 {
		return []ZSortKey{
			{Yaw: -1.0, YawDeg: -maxYawDeg, Delta: negDelta},
			{Yaw: 0.0, YawDeg: 0.0, Delta: 0.0},
			{Yaw: 1.0, YawDeg: maxYawDeg, Delta: posDelta},
		}
	}

	return []ZSortKey{
		{Yaw: -1.0, YawDeg: -maxYawDeg, Delta: negDelta},
		{Yaw: -flipNorm, YawDeg: -spec.ZSortFlipYawDeg, Delta: negDelta},
		{Yaw: 0.0, YawDeg: 0.0, Delta: 0.0},
		{Yaw: flipNorm, YawDeg: spec.ZSortFlipYawDeg, Delta: posDelta},
		{Yaw: 1.0, YawDeg: maxYawDeg, Delta: posDelta},
	}
}

func analyzeForeshortening(part PartMesh, spec DepthSpec, side int, yawKeys []float64, rbfs []partRefRBF, opts TurnOptions) ForeshortenReport {
	rep := ForeshortenReport{
		PartID: part.ID,
		Role:   part.Role,
	}
	if len(part.RestVerts) == 0 {
		return rep
	}

	minX, maxX := math.Inf(1), math.Inf(-1)
	for _, v := range part.RestVerts {
		if v[0] < minX {
			minX = v[0]
		}
		if v[0] > maxX {
			maxX = v[0]
		}
	}
	restW := maxX - minX
	rep.RestWidth = restW
	if restW <= 1e-9 {
		return rep
	}

	evalAtYaw := func(yaw float64) (width, dxSpan float64) {
		wMin, wMax := math.Inf(1), math.Inf(-1)
		dMin, dMax := math.Inf(1), math.Inf(-1)
		for _, v := range part.RestVerts {
			d := projectPointAnalytical(v, spec, yaw, 0, 0, opts)
			if len(rbfs) > 0 && yaw != 0 {
				corr := evalReferenceCorrection(rbfs, v, yaw, 0)
				d[0] += corr[0]
			}
			px := v[0] + d[0]
			if px < wMin {
				wMin = px
			}
			if px > wMax {
				wMax = px
			}
			if d[0] < dMin {
				dMin = d[0]
			}
			if d[0] > dMax {
				dMax = d[0]
			}
		}
		return wMax - wMin, dMax - dMin
	}

	negW, negSpan := evalAtYaw(-1.0)
	posW, posSpan := evalAtYaw(1.0)

	rep.NegYawWidth = negW
	rep.PosYawWidth = posW
	rep.NegYawRatio = negW / restW
	rep.PosYawRatio = posW / restW
	rep.MaxDXSpanRatio = math.Max(negSpan, posSpan) / restW

	switch {
	case side > 0:
		// Right-side part turns away from camera at Yaw = +1.
		rep.FarSideYaw = 1.0
		rep.FarWidthRatio = rep.PosYawRatio
		rep.NearWidthRatio = rep.NegYawRatio
	case side < 0:
		// Left-side part turns away from camera at Yaw = -1.
		rep.FarSideYaw = -1.0
		rep.FarWidthRatio = rep.NegYawRatio
		rep.NearWidthRatio = rep.PosYawRatio
	default:
		rep.FarSideYaw = 0.0
		rep.FarWidthRatio = math.Min(rep.NegYawRatio, rep.PosYawRatio)
		rep.NearWidthRatio = math.Max(rep.NegYawRatio, rep.PosYawRatio)
	}

	// Verify monotonic width decrease from Yaw=0 toward the far-side extreme.
	rep.MonotonicFar = checkMonotonicFar(evalAtYaw, restW, rep.FarSideYaw, yawKeys)
	rep.PassesAudit = rep.MaxDXSpanRatio >= 0.18 && rep.FarWidthRatio < 0.85
	return rep
}

func checkMonotonicFar(evalAtYaw func(float64) (float64, float64), restW, farSideYaw float64, yawKeys []float64) bool {
	if farSideYaw == 0 {
		// Centered part: check width strictly decreases from 0 toward both extremes.
		posW, _ := evalAtYaw(1.0)
		negW, _ := evalAtYaw(-1.0)
		return posW < restW && negW < restW
	}
	var samples []float64
	if farSideYaw > 0 {
		for _, k := range yawKeys {
			if k > 0 {
				samples = append(samples, k)
			}
		}
	} else {
		for i := len(yawKeys) - 1; i >= 0; i-- {
			if yawKeys[i] < 0 {
				samples = append(samples, yawKeys[i])
			}
		}
	}
	prevW := restW
	for _, y := range samples {
		w, _ := evalAtYaw(y)
		if w >= prevW {
			return false
		}
		prevW = w
	}
	return len(samples) > 0
}

// --- Smooth 2D Spatial + Pose-Space RBF Blending ---

type partRefRBF struct {
	yaw          float64
	pitch        float64
	weight       float64
	poseSigma    float64
	spatialSigma float64
	centers      [][2]float64
	wx           []float64
	wy           []float64
}

func buildPartReferenceRBFs(part PartMesh, spec DepthSpec, opts TurnOptions) []partRefRBF {
	if len(opts.ReferencePoses) == 0 {
		return nil
	}
	spatialSigma := math.Max(opts.HeadRadiusX, opts.HeadRadiusY) * 0.65
	if spatialSigma <= 0 {
		spatialSigma = 100.0
	}
	roleKey := canonicalRole(part.Role)

	var out []partRefRBF
	for _, ref := range opts.ReferencePoses {
		// Rest pose (0, 0) is exact identity by definition.
		if math.Hypot(ref.Yaw, ref.Pitch) < 1e-9 {
			continue
		}
		landmarks := selectLandmarks(ref, part.ID, part.Role, roleKey)
		if len(landmarks) == 0 {
			continue
		}

		n := len(landmarks)
		centers := make([][2]float64, n)
		resX := make([]float64, n)
		resY := make([]float64, n)
		for i, lm := range landmarks {
			centers[i] = lm.Rest
			base := projectPointAnalytical(lm.Rest, spec, ref.Yaw, ref.Pitch, 0, opts)
			resX[i] = (lm.Target[0] - lm.Rest[0]) - base[0]
			resY[i] = (lm.Target[1] - lm.Rest[1]) - base[1]
		}

		wx, wy := solveGaussianRBF2D(centers, resX, resY, spatialSigma)
		weight := ref.Weight
		if weight <= 0 {
			weight = 1.0
		}
		poseSigma := ref.Sigma
		if poseSigma <= 0 {
			poseSigma = 0.65
		}
		out = append(out, partRefRBF{
			yaw:          ref.Yaw,
			pitch:        ref.Pitch,
			weight:       weight,
			poseSigma:    poseSigma,
			spatialSigma: spatialSigma,
			centers:      centers,
			wx:           wx,
			wy:           wy,
		})
	}
	return out
}

func selectLandmarks(ref ReferencePose, partID, rawRole, canonRole string) []LandmarkTarget {
	if len(ref.PartLandmarks) > 0 {
		if lms := ref.PartLandmarks[partID]; len(lms) > 0 {
			return lms
		}
		if lms := ref.PartLandmarks[rawRole]; len(lms) > 0 {
			return lms
		}
		if lms := ref.PartLandmarks[canonRole]; len(lms) > 0 {
			return lms
		}
	}
	return ref.GlobalLandmarks
}

// solveGaussianRBF2D solves (K + lambda*I) * w = rhs for 2D Gaussian radial
// basis centers with Tikhonov ridge regularization so duplicate or clustered
// landmarks remain strictly well-conditioned with zero NaN/Inf.
func solveGaussianRBF2D(centers [][2]float64, rhsX, rhsY []float64, sigma float64) ([]float64, []float64) {
	n := len(centers)
	if n == 0 {
		return nil, nil
	}
	invTwoS2 := 1.0 / (2.0 * sigma * sigma)
	const ridge = 1e-6

	if n == 1 {
		scale := 1.0 / (1.0 + ridge)
		return []float64{rhsX[0] * scale}, []float64{rhsY[0] * scale}
	}

	mat := make([][]float64, n)
	for i := 0; i < n; i++ {
		row := make([]float64, n+2)
		for j := 0; j < n; j++ {
			dx := centers[i][0] - centers[j][0]
			dy := centers[i][1] - centers[j][1]
			val := math.Exp(-(dx*dx + dy*dy) * invTwoS2)
			if i == j {
				val += ridge
			}
			row[j] = val
		}
		row[n] = rhsX[i]
		row[n+1] = rhsY[i]
		mat[i] = row
	}

	// Gaussian elimination with partial pivoting on augmented [K + λI | rhsX | rhsY].
	for col := 0; col < n; col++ {
		pivotRow := col
		maxAbs := math.Abs(mat[col][col])
		for r := col + 1; r < n; r++ {
			if v := math.Abs(mat[r][col]); v > maxAbs {
				maxAbs = v
				pivotRow = r
			}
		}
		if maxAbs < 1e-15 {
			continue
		}
		if pivotRow != col {
			mat[col], mat[pivotRow] = mat[pivotRow], mat[col]
		}
		piv := mat[col][col]
		for r := col + 1; r < n; r++ {
			factor := mat[r][col] / piv
			if factor == 0 {
				continue
			}
			for c := col; c < n+2; c++ {
				mat[r][c] -= factor * mat[col][c]
			}
		}
	}

	wx := make([]float64, n)
	wy := make([]float64, n)
	for i := n - 1; i >= 0; i-- {
		piv := mat[i][i]
		if math.Abs(piv) < 1e-15 {
			continue
		}
		sx := mat[i][n]
		sy := mat[i][n+1]
		for j := i + 1; j < n; j++ {
			sx -= mat[i][j] * wx[j]
			sy -= mat[i][j] * wy[j]
		}
		wx[i] = sx / piv
		wy[i] = sy / piv
	}
	return wx, wy
}

// evalReferenceCorrection blends all active ReferencePose spatial RBFs at the
// query canvas point and normalized (yaw, pitch) pose using a smooth
// zero-pinned 2D Gaussian pose-space kernel.
func evalReferenceCorrection(rbfs []partRefRBF, pt [2]float64, yaw, pitch float64) [2]float64 {
	u2 := yaw*yaw + pitch*pitch
	if u2 == 0 || len(rbfs) == 0 {
		return [2]float64{0, 0}
	}

	var sumX, sumY, totalW float64
	for _, rbf := range rbfs {
		bw := poseKernelWeight(yaw, pitch, rbf.yaw, rbf.pitch, rbf.poseSigma) * rbf.weight
		if bw <= 1e-12 {
			continue
		}
		rx, ry := evalSpatialRBF2D(rbf, pt)
		sumX += bw * rx
		sumY += bw * ry
		totalW += bw
	}
	if totalW > 1.0 {
		sumX /= totalW
		sumY /= totalW
	}
	return [2]float64{sumX, sumY}
}

// poseKernelWeight evaluates a C-infinity zero-pinned 2D Gaussian RBF in pose
// space: exactly 0 at (0, 0), exactly 1 at (refYaw, refPitch), non-negative
// everywhere, and smoothly coupled across diagonal corners.
func poseKernelWeight(yaw, pitch, refYaw, refPitch, sigma float64) float64 {
	u2 := yaw*yaw + pitch*pitch
	r2 := refYaw*refYaw + refPitch*refPitch
	if u2 == 0 || r2 == 0 {
		return 0
	}
	du := yaw - refYaw
	dp := pitch - refPitch
	g := math.Exp(-(du*du + dp*dp) / (2.0 * sigma * sigma))
	tau2 := 0.1225 * r2 // (0.35 * ||ref||)^2
	pin := (u2 / (u2 + tau2)) * ((r2 + tau2) / r2)
	return g * pin
}

func evalSpatialRBF2D(rbf partRefRBF, pt [2]float64) (float64, float64) {
	invTwoS2 := 1.0 / (2.0 * rbf.spatialSigma * rbf.spatialSigma)
	var sx, sy float64
	for i, c := range rbf.centers {
		dx := pt[0] - c[0]
		dy := pt[1] - c[1]
		phi := math.Exp(-(dx*dx + dy*dy) * invTwoS2)
		sx += rbf.wx[i] * phi
		sy += rbf.wy[i] * phi
	}
	return sx, sy
}

func clampMin(v, minVal float64) float64 {
	if v < minVal {
		return minVal
	}
	return v
}

func cleanZeroDelta(d [2]float64) [2]float64 {
	if d[0] == 0 {
		d[0] = 0
	}
	if d[1] == 0 {
		d[1] = 0
	}
	return d
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFinite2(p [2]float64) bool {
	return isFinite(p[0]) && isFinite(p[1])
}

func isFiniteDepth(s DepthSpec) bool {
	return isFinite(s.BaseZ) &&
		isFinite(s.Curvature) &&
		isFinite(s.ParallaxScale) &&
		isFinite(s.ZSortFlipYawDeg) &&
		isFinite(s.ZSortNearDelta) &&
		isFinite(s.ZSortFarDelta)
}
