package turnaround

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"dezirobroso/internal/meshopt"
	"dezirobroso/internal/rigtransfer"
	"dezirobroso/internal/skeleton"
)

const (
	defaultMaxContourJumpPx = 4.0
	defaultCageSamples      = 48
	minFoldAreaRatio        = 1e-6
)

// DefaultSharedParams returns the standard continuous parameter names linked
// across front, side right, and mirrored side left views.
func DefaultSharedParams() []string {
	return []string{
		"Eye::BlinkL",
		"Eye::BlinkR",
		"Eye::GazeX",
		"Eye::GazeY",
		"Mouth::Open",
		"Mouth::Form",
		"Brow::YL",
		"Brow::YR",
		"Body::Breath",
		"Walk::Phase",
	}
}

// PartView describes a single part mesh belonging to one turnaround view.
type PartView struct {
	ID           string                    `json:"id"`
	Name         string                    `json:"name"`
	Role         string                    `json:"role"`
	RestVerts    [][2]float64              `json:"rest_verts"`
	Tris         [][3]int                  `json:"tris"`
	Boundary     [][2]float64              `json:"boundary,omitempty"`
	ParamDeforms map[string][][][2]float64 `json:"param_deforms,omitempty"`
	Skin         *skeleton.PartSkin        `json:"skin,omitempty"`
	Anchors      map[string][2]float64     `json:"anchors,omitempty"`
}

// TurnaroundOptions configures CompileTurnaround.
type TurnaroundOptions struct {
	HandoffYawDeg      float64  `json:"handoff_yaw_deg"`
	StaggerSpreadDeg   float64  `json:"stagger_spread_deg"`
	MirrorRightForLeft bool     `json:"mirror_right_for_left"`
	AlignAtHandoff     bool     `json:"align_at_handoff"`
	ARAPRelax          bool     `json:"arap_relax"`
	MaxContourJumpPx   float64  `json:"max_contour_jump_px"`
	SharedParams       []string `json:"shared_params,omitempty"`
}

// DefaultTurnaroundOptions returns recommended options for turnaround compilation.
func DefaultTurnaroundOptions() TurnaroundOptions {
	return TurnaroundOptions{
		HandoffYawDeg:      DefaultHandoffYawDeg,
		StaggerSpreadDeg:   DefaultStaggerSpreadDeg,
		MirrorRightForLeft: true,
		AlignAtHandoff:     true,
		ARAPRelax:          true,
		MaxContourJumpPx:   defaultMaxContourJumpPx,
		SharedParams:       DefaultSharedParams(),
	}
}

// ParamTargetBinding attaches a logical shared parameter to a concrete view part.
type ParamTargetBinding struct {
	PartID string   `json:"part_id"`
	Role   string   `json:"role"`
	View   ViewKind `json:"view"`
	Param  string   `json:"param"`
	Scale  float64  `json:"scale"`
	Offset float64  `json:"offset"`
	Phase  float64  `json:"phase"`
}

// SharedParamLink connects one logical parameter to front, side right, and
// optional mirrored side left target bindings.
type SharedParamLink struct {
	Param         string               `json:"param"`
	FrontTargets  []ParamTargetBinding `json:"front_targets,omitempty"`
	SideTargets   []ParamTargetBinding `json:"side_targets,omitempty"`
	MirrorTargets []ParamTargetBinding `json:"mirror_targets,omitempty"`
}

// SharedParamBus maps logical shared parameter names to view bindings so
// expressions, blinks, speech, and walk cycles stay phase-continuous across
// 0° → 90° → 0°.
type SharedParamBus struct {
	Params []string                   `json:"params"`
	Links  map[string]SharedParamLink `json:"links"`
}

// IsContinuous reports whether param is present in the bus, links at least one
// front target and one side target, and keeps identical phase across views.
func (b SharedParamBus) IsContinuous(param string) bool {
	link, ok := b.Links[param]
	if !ok || len(link.FrontTargets) == 0 || len(link.SideTargets) == 0 {
		return false
	}
	refPhase := link.FrontTargets[0].Phase
	for _, t := range link.FrontTargets {
		if math.Abs(t.Phase-refPhase) > 1e-9 {
			return false
		}
	}
	for _, t := range link.SideTargets {
		if math.Abs(t.Phase-refPhase) > 1e-9 {
			return false
		}
	}
	for _, t := range link.MirrorTargets {
		if math.Abs(t.Phase-refPhase) > 1e-9 {
			return false
		}
	}
	return true
}

// MirrorLeftSpec describes a horizontally mirrored SideRight subtree
// (scale_x = -1) covering negative yaw [-90°, -CutoverYawDeg].
type MirrorLeftSpec struct {
	SourceView      ViewKind           `json:"source_view"`
	TargetView      ViewKind           `json:"target_view"`
	SourcePartID    string             `json:"source_part_id"`
	TargetPartID    string             `json:"target_part_id"`
	Role            string             `json:"role"`
	ScaleX          float64            `json:"scale_x"`
	ScaleY          float64            `json:"scale_y"`
	PivotX          float64            `json:"pivot_x"`
	YawMinDeg       float64            `json:"yaw_min_deg"`
	YawMaxDeg       float64            `json:"yaw_max_deg"`
	CutoverYawDeg   float64            `json:"cutover_yaw_deg"`
	VisibilityKeys  []VisibilityKey    `json:"visibility_keys"`
	InvertParamSign map[string]float64 `json:"invert_param_sign,omitempty"`
}

// AlignedPart holds the handoff-aligned geometry and transferred rig data for
// one matched side part.
type AlignedPart struct {
	PartID             string                    `json:"part_id"`
	FrontPartID        string                    `json:"front_part_id"`
	Role               string                    `json:"role"`
	Side               string                    `json:"side"`
	View               ViewKind                  `json:"view"`
	HandoffYawDeg      float64                   `json:"handoff_yaw_deg"`
	RestVerts          [][2]float64              `json:"rest_verts"`
	Tris               [][3]int                  `json:"tris"`
	HandoffVerts       [][2]float64              `json:"handoff_verts"`
	HandoffDeltas      [][2]float64              `json:"handoff_deltas"`
	BeforeMaxJumpPx    float64                   `json:"before_max_jump_px"`
	AfterMaxJumpPx     float64                   `json:"after_max_jump_px"`
	FoldCount          int                       `json:"fold_count"`
	ARAPIterations     int                       `json:"arap_iterations,omitempty"`
	ARAPUsed           bool                      `json:"arap_used"`
	TransferredParams  map[string][][][2]float64 `json:"transferred_params,omitempty"`
	TransferredSkin    *skeleton.PartSkin        `json:"transferred_skin,omitempty"`
	TransferredAnchors map[string][2]float64     `json:"transferred_anchors,omitempty"`
}

// TurnaroundPlan is the compiled multi-view turnaround rig specification.
type TurnaroundPlan struct {
	Options        TurnaroundOptions   `json:"options"`
	HandoffEntries []HandoffEntry      `json:"handoff_entries"`
	AlignedParts   []AlignedPart       `json:"aligned_parts"`
	MirrorLeft     []MirrorLeftSpec    `json:"mirror_left,omitempty"`
	ParamBus       SharedParamBus      `json:"param_bus"`
	GhostingAudit  GhostingAuditReport `json:"ghosting_audit"`
}

// TurnaroundReport summarizes alignment quality, mirroring, and handoff audits.
type TurnaroundReport struct {
	MatchedRoles       int      `json:"matched_roles"`
	AlignedParts       int      `json:"aligned_parts"`
	BeforeMaxJumpPx    float64  `json:"before_max_jump_px"`
	AfterMaxJumpPx     float64  `json:"after_max_jump_px"`
	GhostingViolations int      `json:"ghosting_violations"`
	MirroredLeft       int      `json:"mirrored_left"`
	FoldCount          int      `json:"fold_count"`
	MatchedRoleNames   []string `json:"matched_role_names,omitempty"`
	UnmatchedFront     []string `json:"unmatched_front,omitempty"`
	UnmatchedSide      []string `json:"unmatched_side,omitempty"`
}

type matchedPair struct {
	front PartView
	side  PartView
	role  string
	sideS string
}

// CompileTurnaround compiles matched frontParts and sideRightParts into a
// turnaround plan with staggered stepped handoff visibility curves, MVC+RBF
// contour alignment with ARAP interior relaxation, optional mirrored left-view
// subtree specs, a phase-continuous SharedParamBus, and a ghosting audit.
func CompileTurnaround(frontParts, sideRightParts []PartView, opts TurnaroundOptions) (*TurnaroundPlan, *TurnaroundReport, error) {
	if opts.HandoffYawDeg <= 0 {
		opts.HandoffYawDeg = DefaultHandoffYawDeg
	}
	if opts.StaggerSpreadDeg <= 0 {
		opts.StaggerSpreadDeg = DefaultStaggerSpreadDeg
	}
	if opts.MaxContourJumpPx <= 0 {
		opts.MaxContourJumpPx = defaultMaxContourJumpPx
	}
	if len(opts.SharedParams) == 0 {
		opts.SharedParams = DefaultSharedParams()
	}

	pairs, unmatchedFront, unmatchedSide := matchParts(frontParts, sideRightParts)

	partRoles := make(map[string]string, len(pairs))
	for _, p := range pairs {
		partRoles[p.side.ID] = p.role
	}
	handoffEntries := StaggeredHandoffSchedule(partRoles, opts.HandoffYawDeg, opts.StaggerSpreadDeg)
	cutoverByPartID := make(map[string]float64, len(handoffEntries))
	for _, e := range handoffEntries {
		cutoverByPartID[e.PartID] = e.CutoverYawDeg
	}

	audit := AuditHandoffGhosting(handoffEntries, nil)

	report := &TurnaroundReport{
		MatchedRoles:       len(pairs),
		GhostingViolations: len(audit.Violations),
		UnmatchedFront:     unmatchedFront,
		UnmatchedSide:      unmatchedSide,
	}

	aligned := make([]AlignedPart, 0, len(pairs))
	for _, p := range pairs {
		report.MatchedRoleNames = append(report.MatchedRoleNames, p.role)
		cutover := cutoverByPartID[p.side.ID]
		ap, err := alignSidePartToFront(p.front, p.side, p.role, p.sideS, cutover, opts)
		if err != nil {
			return nil, nil, fmt.Errorf("turnaround: align part %q (role %q): %w", p.side.ID, p.role, err)
		}
		aligned = append(aligned, ap)
		if ap.BeforeMaxJumpPx > report.BeforeMaxJumpPx {
			report.BeforeMaxJumpPx = ap.BeforeMaxJumpPx
		}
		if ap.AfterMaxJumpPx > report.AfterMaxJumpPx {
			report.AfterMaxJumpPx = ap.AfterMaxJumpPx
		}
		report.FoldCount += ap.FoldCount
		if opts.AlignAtHandoff {
			report.AlignedParts++
		}
	}

	sort.Strings(report.MatchedRoleNames)

	var mirrorSpecs []MirrorLeftSpec
	if opts.MirrorRightForLeft {
		mirrorSpecs = buildMirrorLeftSpecs(pairs, cutoverByPartID, opts.SharedParams)
		report.MirroredLeft = len(mirrorSpecs)
	}

	paramBus := buildSharedParamBus(pairs, mirrorSpecs, opts.SharedParams)

	plan := &TurnaroundPlan{
		Options:        opts,
		HandoffEntries: handoffEntries,
		AlignedParts:   aligned,
		MirrorLeft:     mirrorSpecs,
		ParamBus:       paramBus,
		GhostingAudit:  audit,
	}
	return plan, report, nil
}

func matchParts(frontParts, sideParts []PartView) (pairs []matchedPair, unmatchedFront, unmatchedSide []string) {
	frontUsed := make([]bool, len(frontParts))
	sideUsed := make([]bool, len(sideParts))

	frontCats := make([]string, len(frontParts))
	frontSides := make([]string, len(frontParts))
	for i, fp := range frontParts {
		frontCats[i], frontSides[i] = classifyRole(fp.ID, fp.Role)
	}
	sideCats := make([]string, len(sideParts))
	sideSides := make([]string, len(sideParts))
	for i, sp := range sideParts {
		sideCats[i], sideSides[i] = classifyRole(sp.ID, sp.Role)
	}

	addPair := func(fi, si int) {
		frontUsed[fi] = true
		sideUsed[si] = true
		role := sideParts[si].Role
		if role == "" {
			role = frontParts[fi].Role
		}
		if role == "" {
			role = sideParts[si].ID
		}
		_, sideLbl := classifyRole(sideParts[si].ID, role)
		pairs = append(pairs, matchedPair{
			front: frontParts[fi],
			side:  sideParts[si],
			role:  role,
			sideS: sideLbl,
		})
	}

	matchPass := func(pred func(fi, si int) bool) {
		for si := range sideParts {
			if sideUsed[si] {
				continue
			}
			for fi := range frontParts {
				if frontUsed[fi] {
					continue
				}
				if pred(fi, si) {
					addPair(fi, si)
					break
				}
			}
		}
	}

	// Pass 1: exact ID match.
	matchPass(func(fi, si int) bool {
		return sideParts[si].ID != "" && sideParts[si].ID == frontParts[fi].ID
	})
	// Pass 2: exact Name match.
	matchPass(func(fi, si int) bool {
		return sideParts[si].Name != "" && sideParts[si].Name == frontParts[fi].Name
	})
	// Pass 3: exact Role match (case-insensitive).
	matchPass(func(fi, si int) bool {
		return sideParts[si].Role != "" && strings.EqualFold(sideParts[si].Role, frontParts[fi].Role)
	})
	// Pass 4: canonical role category + side match.
	matchPass(func(fi, si int) bool {
		return sideCats[si] == frontCats[fi] && sideSides[si] == frontSides[fi]
	})

	for fi, fp := range frontParts {
		if !frontUsed[fi] {
			unmatchedFront = append(unmatchedFront, fp.ID)
		}
	}
	for si, sp := range sideParts {
		if !sideUsed[si] {
			unmatchedSide = append(unmatchedSide, sp.ID)
		}
	}
	return pairs, unmatchedFront, unmatchedSide
}

func alignSidePartToFront(
	front, side PartView,
	role, sideLbl string,
	cutoverYaw float64,
	opts TurnaroundOptions,
) (AlignedPart, error) {
	ap := AlignedPart{
		PartID:        side.ID,
		FrontPartID:   front.ID,
		Role:          role,
		Side:          sideLbl,
		View:          ViewSideRight,
		HandoffYawDeg: cutoverYaw,
		RestVerts:     cloneVerts(side.RestVerts),
		Tris:          cloneTris(side.Tris),
		HandoffVerts:  cloneVerts(side.RestVerts),
		HandoffDeltas: make([][2]float64, len(side.RestVerts)),
	}

	if len(side.RestVerts) == 0 || len(front.RestVerts) == 0 {
		return ap, nil
	}

	frontBound := partBoundary(front)
	sideBound := partBoundary(side)
	if len(frontBound) < 3 || len(sideBound) < 3 {
		return ap, nil
	}

	cageSamples := defaultCageSamples
	frontCage := rigtransfer.ResampleClosedLoop(frontBound, cageSamples)
	sideCage := rigtransfer.ResampleClosedLoop(sideBound, cageSamples)

	ap.BeforeMaxJumpPx = maxContourJumpPx(sideCage, frontCage)
	ap.AfterMaxJumpPx = ap.BeforeMaxJumpPx

	if len(side.Tris) > 0 {
		if m, err := meshopt.ComputeMeshMetrics(side.RestVerts, side.RestVerts, side.Tris, minFoldAreaRatio); err == nil {
			ap.FoldCount = m.FoldedTriangles
		}
	}

	if !opts.AlignAtHandoff {
		return ap, nil
	}

	// Use rigtransfer (hybrid MVC + TPS RBF) to align cages and transfer any
	// existing rig data (ParamDeforms, Skin, Anchors) from front onto side.
	rtSrc := rigtransfer.PartSource{
		Name:         front.ID,
		RestVerts:    front.RestVerts,
		Tris:         front.Tris,
		Boundary:     frontBound,
		ParamDeforms: front.ParamDeforms,
		Skin:         front.Skin,
		Anchors:      front.Anchors,
	}
	rtDst := rigtransfer.PartTarget{
		Name:      side.ID,
		RestVerts: side.RestVerts,
		Tris:      side.Tris,
		Boundary:  sideBound,
	}
	rtOpts := rigtransfer.DefaultOptions()
	rtOpts.CageSamples = cageSamples
	rtOpts.Method = rigtransfer.MethodHybrid
	rtOpts.RepairFolds = true

	transferred, _, err := rigtransfer.TransferPart(rtSrc, rtDst, rtOpts)
	if err != nil {
		return ap, err
	}
	ap.TransferredParams = transferred.ParamDeforms
	ap.TransferredSkin = transferred.Skin
	ap.TransferredAnchors = transferred.Anchors

	if len(transferred.SrcCage) < 3 || len(transferred.DstCage) < 3 {
		return ap, nil
	}

	// Already tightly aligned — keep rest vertices untouched.
	if ap.BeforeMaxJumpPx <= 1e-6 {
		return ap, nil
	}

	// Compute MVC+cage-warped initial positions mapping side's cage -> aligned front cage.
	isBnd := boundaryVertexMask(len(side.RestVerts), side.Tris)
	mvcVerts := make([][2]float64, len(side.RestVerts))
	handles := make(map[int][2]float64)
	for i, v := range side.RestVerts {
		var mapped [2]float64
		if isBnd[i] {
			mapped = mapPointAlongCage(v, transferred.DstCage, transferred.SrcCage)
			handles[i] = mapped
		} else {
			w := rigtransfer.ComputeMVC(transferred.DstCage, v)
			mapped = rigtransfer.EvalMVC(w, transferred.SrcCage)
			if !finitePt(mapped) {
				mapped = v
			}
		}
		mvcVerts[i] = mapped
	}

	chosenVerts := mvcVerts
	chosenFolds := 0
	if len(side.Tris) > 0 {
		if m, err := meshopt.ComputeMeshMetrics(side.RestVerts, chosenVerts, side.Tris, minFoldAreaRatio); err == nil {
			chosenFolds = m.FoldedTriangles
		}
	}

	// Run 2D ARAP relaxation pinning the aligned contour handles to preserve
	// local triangle shape quality in the interior.
	if opts.ARAPRelax && len(side.Tris) > 0 && len(handles) > 0 {
		arapRes, err := meshopt.SolveARAP(side.RestVerts, mvcVerts, side.Tris, handles, meshopt.ARAPOptions{
			MaxIterations: 100,
			Tolerance:     1e-5,
			HandleWeight:  0, // exact hard contour pin
		})
		if err == nil {
			ap.ARAPUsed = true
			ap.ARAPIterations = arapRes.Iterations
			arapMetrics, mErr := meshopt.ComputeMeshMetrics(side.RestVerts, arapRes.Vertices, side.Tris, minFoldAreaRatio)
			if mErr == nil {
				chosenVerts = arapRes.Vertices
				chosenFolds = arapMetrics.FoldedTriangles
			}
		}
	}

	// If any triangles remain folded under extreme silhouette change, run
	// meshopt.HealMeshDeform to eliminate folds cleanly.
	if chosenFolds > 0 && len(side.Tris) > 0 {
		deltas := make([][2]float64, len(side.RestVerts))
		for i := range side.RestVerts {
			deltas[i] = [2]float64{
				chosenVerts[i][0] - side.RestVerts[i][0],
				chosenVerts[i][1] - side.RestVerts[i][1],
			}
		}
		if healed, err := meshopt.HealMeshDeform(side.RestVerts, deltas, side.Tris, meshopt.HealOptions{
			MinAreaRatio: minFoldAreaRatio,
		}); err == nil && healed.AfterFolds < chosenFolds {
			chosenVerts = healed.Vertices
			chosenFolds = healed.AfterFolds
			ap.ARAPIterations += healed.Iterations
		}
	}

	// Measure aligned contour jump against front boundary.
	alignedBound := extractAlignedBoundary(side, chosenVerts)
	alignedCage := rigtransfer.ResampleClosedLoop(alignedBound, cageSamples)
	afterJump := maxContourJumpPx(alignedCage, frontCage)

	ap.HandoffVerts = chosenVerts
	ap.HandoffDeltas = make([][2]float64, len(side.RestVerts))
	for i := range side.RestVerts {
		ap.HandoffDeltas[i] = [2]float64{
			chosenVerts[i][0] - side.RestVerts[i][0],
			chosenVerts[i][1] - side.RestVerts[i][1],
		}
	}
	ap.AfterMaxJumpPx = afterJump
	ap.FoldCount = chosenFolds
	return ap, nil
}

func buildMirrorLeftSpecs(pairs []matchedPair, cutoverByPartID map[string]float64, sharedParams []string) []MirrorLeftSpec {
	specs := make([]MirrorLeftSpec, 0, len(pairs))
	for _, p := range pairs {
		cut := cutoverByPartID[p.side.ID]
		if cut <= 0 {
			cut = DefaultHandoffYawDeg
		}
		invert := make(map[string]float64)
		for _, param := range sharedParams {
			if isHorizontalSignParam(param) {
				invert[param] = -1.0
			}
		}
		if len(invert) == 0 {
			invert = nil
		}
		specs = append(specs, MirrorLeftSpec{
			SourceView:   ViewSideRight,
			TargetView:   ViewSideLeft,
			SourcePartID: p.side.ID,
			TargetPartID: p.side.ID + "_mirror_left",
			Role:         p.role,
			ScaleX:       -1.0,
			ScaleY:       1.0,
			PivotX:       0.0,
			YawMinDeg:    -90.0,
			YawMaxDeg:    -cut,
			CutoverYawDeg: -cut,
			VisibilityKeys: []VisibilityKey{
				{YawDeg: -90.0, Opacity: 1.0, Interp: InterpStepped},
				{YawDeg: -cut, Opacity: 0.0, Interp: InterpStepped},
				{YawDeg: 0.0, Opacity: 0.0, Interp: InterpStepped},
			},
			InvertParamSign: invert,
		})
	}
	return specs
}

func buildSharedParamBus(pairs []matchedPair, mirrorSpecs []MirrorLeftSpec, sharedParams []string) SharedParamBus {
	mirrorBySource := make(map[string]MirrorLeftSpec, len(mirrorSpecs))
	for _, ms := range mirrorSpecs {
		mirrorBySource[ms.SourcePartID] = ms
	}

	bus := SharedParamBus{
		Params: append([]string(nil), sharedParams...),
		Links:  make(map[string]SharedParamLink, len(sharedParams)),
	}

	for _, param := range sharedParams {
		link := SharedParamLink{Param: param}
		for _, p := range pairs {
			if !paramAppliesToPair(param, p) {
				continue
			}
			link.FrontTargets = append(link.FrontTargets, ParamTargetBinding{
				PartID: p.front.ID,
				Role:   p.role,
				View:   ViewFront,
				Param:  param,
				Scale:  1.0,
				Offset: 0.0,
				Phase:  0.0,
			})
			link.SideTargets = append(link.SideTargets, ParamTargetBinding{
				PartID: p.side.ID,
				Role:   p.role,
				View:   ViewSideRight,
				Param:  param,
				Scale:  1.0,
				Offset: 0.0,
				Phase:  0.0,
			})
			if ms, ok := mirrorBySource[p.side.ID]; ok {
				scale := 1.0
				if inv, hasInv := ms.InvertParamSign[param]; hasInv {
					scale = inv
				}
				link.MirrorTargets = append(link.MirrorTargets, ParamTargetBinding{
					PartID: ms.TargetPartID,
					Role:   p.role,
					View:   ViewSideLeft,
					Param:  param,
					Scale:  scale,
					Offset: 0.0,
					Phase:  0.0,
				})
			}
		}

		// Ensure every shared param links all matched views even on minimal
		// single-part test rigs where no specialized role is present.
		if len(link.FrontTargets) == 0 && len(pairs) > 0 {
			for _, p := range pairs {
				link.FrontTargets = append(link.FrontTargets, ParamTargetBinding{
					PartID: p.front.ID,
					Role:   p.role,
					View:   ViewFront,
					Param:  param,
					Scale:  1.0,
					Offset: 0.0,
					Phase:  0.0,
				})
				link.SideTargets = append(link.SideTargets, ParamTargetBinding{
					PartID: p.side.ID,
					Role:   p.role,
					View:   ViewSideRight,
					Param:  param,
					Scale:  1.0,
					Offset: 0.0,
					Phase:  0.0,
				})
				if ms, ok := mirrorBySource[p.side.ID]; ok {
					scale := 1.0
					if inv, hasInv := ms.InvertParamSign[param]; hasInv {
						scale = inv
					}
					link.MirrorTargets = append(link.MirrorTargets, ParamTargetBinding{
						PartID: ms.TargetPartID,
						Role:   p.role,
						View:   ViewSideLeft,
						Param:  param,
						Scale:  scale,
						Offset: 0.0,
						Phase:  0.0,
					})
				}
			}
		}

		bus.Links[param] = link
	}
	return bus
}

func isHorizontalSignParam(param string) bool {
	p := strings.ToLower(param)
	return strings.Contains(p, "gazex") || strings.Contains(p, "yaw") || strings.Contains(p, "roll")
}

func paramAppliesToPair(param string, pair matchedPair) bool {
	p := strings.ToLower(param)
	cat, side := classifyRole(pair.side.ID, pair.role)
	switch {
	case strings.HasPrefix(p, "eye::"):
		if cat != "eye_far" && cat != "eye_near" {
			return false
		}
		if strings.HasSuffix(p, "l") && side == "R" {
			return false
		}
		if strings.HasSuffix(p, "r") && side == "L" {
			return false
		}
		return true
	case strings.HasPrefix(p, "mouth::"):
		return cat == "mouth"
	case strings.HasPrefix(p, "brow::"):
		if cat != "brow_far" && cat != "brow_near" {
			return false
		}
		if strings.HasSuffix(p, "l") && side == "R" {
			return false
		}
		if strings.HasSuffix(p, "r") && side == "L" {
			return false
		}
		return true
	case strings.HasPrefix(p, "body::"):
		return cat == "torso" || cat == "face" || cat == "arm" || cat == "hair"
	case strings.HasPrefix(p, "walk::"):
		return cat == "torso" || cat == "leg" || cat == "arm" || cat == "hair"
	default:
		return true
	}
}

func partBoundary(p PartView) [][2]float64 {
	if len(p.Boundary) >= 3 {
		return p.Boundary
	}
	return rigtransfer.ExtractOrderedBoundary(p.RestVerts, p.Tris)
}

func extractAlignedBoundary(orig PartView, deformedVerts [][2]float64) [][2]float64 {
	if len(orig.Tris) > 0 {
		b := rigtransfer.ExtractOrderedBoundary(deformedVerts, orig.Tris)
		if len(b) >= 3 {
			return b
		}
	}
	return deformedVerts
}

// maxContourJumpPx returns the symmetric Hausdorff distance between two closed
// contour polylines.
func maxContourJumpPx(a, b [][2]float64) float64 {
	d1 := directedHausdorff(a, b)
	d2 := directedHausdorff(b, a)
	if d2 > d1 {
		return d2
	}
	return d1
}

func directedHausdorff(from, to [][2]float64) float64 {
	if len(from) == 0 || len(to) == 0 {
		return 0
	}
	var maxD float64
	for _, p := range from {
		d := distToClosedPolyline(p, to)
		if d > maxD {
			maxD = d
		}
	}
	return maxD
}

func distToClosedPolyline(p [2]float64, poly [][2]float64) float64 {
	n := len(poly)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return math.Hypot(p[0]-poly[0][0], p[1]-poly[0][1])
	}
	best := math.Inf(1)
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		d := pointSegDist(p, poly[i], poly[j])
		if d < best {
			best = d
		}
	}
	return best
}

func pointSegDist(p, a, b [2]float64) float64 {
	abx := b[0] - a[0]
	aby := b[1] - a[1]
	lenSq := abx*abx + aby*aby
	if lenSq <= 1e-24 {
		return math.Hypot(p[0]-a[0], p[1]-a[1])
	}
	t := ((p[0]-a[0])*abx + (p[1]-a[1])*aby) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	px := a[0] + t*abx
	py := a[1] + t*aby
	return math.Hypot(p[0]-px, p[1]-py)
}

func boundaryVertexMask(numVerts int, tris [][3]int) []bool {
	mask := make([]bool, numVerts)
	if len(tris) == 0 {
		for i := range mask {
			mask[i] = true
		}
		return mask
	}
	type edge struct{ u, v int }
	counts := make(map[edge]int, len(tris)*2)
	add := func(a, b int) {
		if a > b {
			a, b = b, a
		}
		counts[edge{a, b}]++
	}
	for _, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= numVerts || b < 0 || b >= numVerts || c < 0 || c >= numVerts {
			continue
		}
		add(a, b)
		add(b, c)
		add(c, a)
	}
	for e, cnt := range counts {
		if cnt == 1 {
			mask[e.u] = true
			mask[e.v] = true
		}
	}
	return mask
}

// mapPointAlongCage projects pt onto the nearest segment of srcCage and
// linearly interpolates the corresponding segment on dstCage.
func mapPointAlongCage(pt [2]float64, srcCage, dstCage [][2]float64) [2]float64 {
	n := len(srcCage)
	if n == 0 || len(dstCage) != n {
		return pt
	}
	bestDist := math.Inf(1)
	bestIdx := 0
	bestT := 0.0
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		a := srcCage[i]
		b := srcCage[j]
		abx := b[0] - a[0]
		aby := b[1] - a[1]
		lenSq := abx*abx + aby*aby
		t := 0.0
		if lenSq > 1e-24 {
			t = ((pt[0]-a[0])*abx + (pt[1]-a[1])*aby) / lenSq
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
		}
		px := a[0] + t*abx
		py := a[1] + t*aby
		d := math.Hypot(pt[0]-px, pt[1]-py)
		if d < bestDist {
			bestDist = d
			bestIdx = i
			bestT = t
		}
	}
	j := (bestIdx + 1) % n
	da := dstCage[bestIdx]
	db := dstCage[j]
	return [2]float64{
		da[0] + bestT*(db[0]-da[0]),
		da[1] + bestT*(db[1]-da[1]),
	}
}

func finitePt(p [2]float64) bool {
	return !math.IsNaN(p[0]) && !math.IsInf(p[0], 0) && !math.IsNaN(p[1]) && !math.IsInf(p[1], 0)
}

func cloneVerts(src [][2]float64) [][2]float64 {
	if src == nil {
		return nil
	}
	out := make([][2]float64, len(src))
	copy(out, src)
	return out
}

func cloneTris(src [][3]int) [][3]int {
	if src == nil {
		return nil
	}
	out := make([][3]int, len(src))
	copy(out, src)
	return out
}
