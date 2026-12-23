package rigreview

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"sort"
	"strings"

	"dezirobroso/internal/gripkit"
)

// PropPenetrationOptions configures hand-prop occlusion, core penetration,
// and wrap-direction auditing.
type PropPenetrationOptions struct {
	PropNode              string             `json:"prop_node,omitempty"`
	Side                  string             `json:"side,omitempty"` // left|right|both
	Grasp                 gripkit.GraspKind  `json:"grasp,omitempty"`
	PalmFacing            gripkit.PalmFacing `json:"palm_facing,omitempty"`
	PropFacing            gripkit.PropFacing `json:"prop_facing,omitempty"`
	RimFraction           float64            `json:"rim_fraction,omitempty"`
	MaxCoreIntrusionRatio float64            `json:"max_core_intrusion_ratio,omitempty"`
	GridSize              int                `json:"grid_size,omitempty"`
}

// DefaultPropPenetrationOptions returns standard hand-prop penetration audit defaults.
func DefaultPropPenetrationOptions() PropPenetrationOptions {
	return PropPenetrationOptions{
		Side:                  "both",
		RimFraction:           0.22,
		MaxCoreIntrusionRatio: 0.18,
		GridSize:              128,
	}
}

func (o PropPenetrationOptions) withDefaults() PropPenetrationOptions {
	d := DefaultPropPenetrationOptions()
	if strings.TrimSpace(o.Side) == "" {
		o.Side = d.Side
	}
	if o.RimFraction <= 0 || o.RimFraction >= 0.5 {
		o.RimFraction = d.RimFraction
	}
	if o.MaxCoreIntrusionRatio <= 0 {
		o.MaxCoreIntrusionRatio = d.MaxCoreIntrusionRatio
	}
	if o.GridSize <= 0 {
		o.GridSize = d.GridSize
	}
	return o
}

// PropPenetrationFinding reports a single wrong-Z, core-penetration, or wrong-wrap finding.
type PropPenetrationFinding struct {
	Rule               string  `json:"rule"`     // wrong_z_occlusion|hand_prop_penetration|wrong_wrap_direction
	Severity           string  `json:"severity"` // error|warn
	Side               string  `json:"side"`
	Channel            string  `json:"channel"`
	FingerNode         string  `json:"finger_node"`
	PropNode           string  `json:"prop_node"`
	Parameter          string  `json:"parameter,omitempty"`
	CoreIntrusionRatio float64 `json:"core_intrusion_ratio,omitempty"`
	ActualZSort        float64 `json:"actual_zsort,omitempty"`
	PropZSort          float64 `json:"prop_zsort,omitempty"`
	ExpectedDepth      string  `json:"expected_depth,omitempty"`
	ActualWrapDir      string  `json:"actual_wrap_dir,omitempty"`
	ExpectedWrapDir    string  `json:"expected_wrap_dir,omitempty"`
	Detail             string  `json:"detail"`
}

// PropPenetrationReport summarizes hand-prop auditing against the chirality truth table.
type PropPenetrationReport struct {
	PropNode        string                   `json:"prop_node"`
	Grasp           gripkit.GraspKind        `json:"grasp"`
	PalmFacing      gripkit.PalmFacing       `json:"palm_facing"`
	PropFacing      gripkit.PropFacing       `json:"prop_facing"`
	TopologyL       *gripkit.GripTopology    `json:"topology_l,omitempty"`
	TopologyR       *gripkit.GripTopology    `json:"topology_r,omitempty"`
	CheckedChannels int                      `json:"checked_channels"`
	Findings        []PropPenetrationFinding `json:"findings,omitempty"`
	Passed          bool                     `json:"passed"`
	Summary         string                   `json:"summary"`
	// Internal snapshot for rendering the diagnostic map.
	evalParam  string
	evalKeyIdx int
}

// AuditHandPropPenetration audits a local .inp file for hand-prop penetration,
// wrong Z-occlusion, and reversed wrap direction.
func AuditHandPropPenetration(inpPath string, opts PropPenetrationOptions) (*PropPenetrationReport, error) {
	f, err := os.Open(inpPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return AuditHandPropPenetrationReader(f, opts)
}

func isPropPart(p *Part) bool {
	if p == nil || p.Type != "Part" || len(p.Mesh.Verts) < 6 || len(p.Mesh.Indices) < 3 {
		return false
	}
	nl := strings.ToLower(p.Name)
	return strings.HasPrefix(nl, "prop_") || strings.Contains(nl, "gamepad") ||
		strings.Contains(nl, "controller") || strings.Contains(nl, "sword") ||
		strings.Contains(nl, "mic") || strings.Contains(p.Name, "手柄") ||
		strings.Contains(p.Name, "剑") || strings.Contains(p.Name, "话筒")
}

func findPropPart(ctx *structuralContext, propName string) *Part {
	want := strings.ToLower(strings.TrimSpace(propName))
	var parts []*Part
	for _, n := range ctx.nodes {
		if n != nil && n.Type == "Part" {
			parts = append(parts, n)
		}
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].Name < parts[j].Name })

	if want != "" {
		// Exact match first, then substring match preferring non-empty meshes.
		var fallback *Part
		for _, p := range parts {
			if strings.ToLower(p.Name) == want {
				return p
			}
		}
		for _, p := range parts {
			if strings.Contains(strings.ToLower(p.Name), want) {
				if len(p.Mesh.Verts) >= 6 && len(p.Mesh.Indices) >= 3 {
					return p
				}
				if fallback == nil {
					fallback = p
				}
			}
		}
		return fallback
	}

	// Auto-discover prop_* with non-empty mesh (prefer gamepad if present).
	var first *Part
	for _, p := range parts {
		if !isPropPart(p) {
			continue
		}
		if strings.Contains(strings.ToLower(p.Name), "gamepad") || strings.Contains(p.Name, "手柄") {
			return p
		}
		if first == nil {
			first = p
		}
	}
	return first
}

func classifyHandChannel(name string) string {
	nl := strings.ToLower(name)
	// Skip non-hand parts, decorative finger accents, sockets, and prop body nodes.
	for _, skip := range []string{
		"socket", "attach", "prop_body", "gamepad_body", "back_body",
		"nail", "crease", "bridge", "thenar",
		"eye_", "hair_", "iris", "angel_ring", "ear_", "ear-", "skirt", "sleeve", "ribbon", "cape",
	} {
		if strings.Contains(nl, skip) {
			return ""
		}
	}
	if strings.Contains(nl, "thumb") || strings.Contains(name, "拇指") {
		return "thumb"
	}
	if strings.Contains(nl, "index") || strings.Contains(name, "食指") {
		return "index"
	}
	if strings.Contains(nl, "ulnar") || strings.Contains(nl, "middle") ||
		strings.Contains(nl, "finger_ring") || strings.Contains(nl, "ring_finger") ||
		strings.Contains(nl, "pinky") || strings.Contains(nl, "grip_front") ||
		strings.Contains(nl, "fingers_front") || strings.Contains(nl, "finger_") ||
		strings.Contains(name, "中指") || strings.Contains(name, "无名指") ||
		strings.Contains(name, "小指") || strings.Contains(name, "握持前指") {
		return "ulnar_fingers"
	}
	if strings.Contains(nl, "palm") || strings.Contains(nl, "hand_back") || strings.Contains(name, "手掌") {
		return "palm"
	}
	return ""
}

func hasPropMask(p *Part, propID uint32) bool {
	for _, mk := range p.Masks {
		if (propID == 0 || mk.Source == propID) && (mk.Mode == "Mask" || mk.Mode == "DodgeMask") {
			return true
		}
	}
	return false
}

func effectiveZSortForNode(n *Part, parents map[uint32]*Part, param *parameter, keyIdx int) float64 {
	// Sum zsort along parent chain + any matching parameter zsort binding at keyIdx.
	total := 0.0
	for cur := n; cur != nil; cur = parents[cur.ID] {
		total += cur.ZSort
		if param != nil {
			for _, b := range param.Bindings {
				if b.Node == cur.ID && b.Kind == "zsort" {
					if v, ok := scalarAt(b, keyIdx); ok {
						total += v
					}
				}
			}
		}
	}
	return total
}

func effectiveOpacityForNode(n *Part, param *parameter, keyIdx int) float64 {
	op := nodeOpacity(n)
	if param != nil {
		for _, b := range param.Bindings {
			if b.Node == n.ID && b.Kind == "opacity" {
				if v, ok := scalarAt(b, keyIdx); ok {
					op = v
				}
			}
		}
	}
	return op
}

func findSideWithParents(n *Part, parents map[uint32]*Part) string {
	for cur := n; cur != nil; cur = parents[cur.ID] {
		if s := detectSide(cur.Name); s != "" {
			return s
		}
		nl := strings.ToLower(cur.Name)
		isL := strings.Contains(nl, "_l_") || strings.Contains(nl, "-l-")
		isR := strings.Contains(nl, "_r_") || strings.Contains(nl, "-r-")
		if isL && !isR {
			return "L"
		}
		if isR && !isL {
			return "R"
		}
	}
	return ""
}

func pickEvalPoseForProp(ctx *structuralContext, prop *Part, grasp gripkit.GraspKind) (string, *parameter, int) {
	// If prop is visible at rest, check whether a dedicated Prop::* parameter activates it
	// or animates it further; prefer a matching active Prop::* parameter with opacity > 0.05.
	propLower := strings.ToLower(prop.Name)
	var bestParam *parameter
	bestKey := 0
	bestName := ""
	bestScore := -1

	for i := range ctx.model.Param {
		p := &ctx.model.Param[i]
		pl := strings.ToLower(p.Name)
		if len(p.Axis) == 0 || len(p.Axis[0]) == 0 {
			continue
		}
		score := 0
		if strings.HasPrefix(p.Name, "Prop::") {
			score += 2
		}
		if (strings.Contains(propLower, "gamepad") && (strings.Contains(pl, "gamepad") || strings.Contains(p.Name, "手柄"))) ||
			(strings.Contains(propLower, "mic") && (strings.Contains(pl, "mic") || strings.Contains(p.Name, "麦") || strings.Contains(p.Name, "话筒"))) ||
			(strings.Contains(propLower, "sword") && (strings.Contains(pl, "sword") || strings.Contains(p.Name, "剑"))) ||
			(grasp == gripkit.GraspTwoHandRim && (strings.Contains(pl, "gamepad") || strings.Contains(p.Name, "手柄"))) {
			score += 5
		}
		bindsProp := false
		for _, b := range p.Bindings {
			if b.Node == prop.ID {
				bindsProp = true
				break
			}
		}
		if bindsProp {
			score += 4
		}
		if score < 3 {
			continue
		}
		// Pick the key where prop opacity is highest (prefer non-zero key index).
		keyIdx := len(p.Axis[0]) - 1
		bestOp := -1.0
		for k := 0; k < len(p.Axis[0]); k++ {
			op := effectiveOpacityForNode(prop, p, k)
			if op > bestOp || (op == bestOp && k > keyIdx) {
				bestOp = op
				keyIdx = k
			}
		}
		if score > bestScore && bestOp > 0.01 {
			bestScore = score
			bestParam = p
			bestKey = keyIdx
			bestName = p.Name
		}
	}
	return bestName, bestParam, bestKey
}

type propGrid struct {
	size   int
	cx, cy float64
	pxSize float64
	minX   float64
	maxX   float64
	minY   float64
	maxY   float64
	rimL   float64
	rimR   float64
	mask   []bool
	core   []bool
	rim    []bool
}

func buildPropGrid(propPts []point, propIndices []int, extraPts []point, gridSize int, rimFraction float64, opaqueBounds *[2]float64) propGrid {
	pMinX, pMinY, pMaxX, pMaxY := vertsBounds(propPts)
	minX, minY, maxX, maxY := pMinX, pMinY, pMaxX, pMaxY
	if len(extraPts) > 0 {
		eMinX, eMinY, eMaxX, eMaxY := vertsBounds(extraPts)
		if eMinX < minX {
			minX = eMinX
		}
		if eMinY < minY {
			minY = eMinY
		}
		if eMaxX > maxX {
			maxX = eMaxX
		}
		if eMaxY > maxY {
			maxY = eMaxY
		}
	}
	span := math.Max(maxX-minX, maxY-minY)
	if span < 8 {
		span = 8
	}
	span *= 1.15
	cx := 0.5 * (minX + maxX)
	cy := 0.5 * (minY + maxY)
	pxSize := span / float64(gridSize)

	effMinX, effMaxX := pMinX, pMaxX
	if opaqueBounds != nil && opaqueBounds[1] > opaqueBounds[0] {
		effMinX, effMaxX = opaqueBounds[0], opaqueBounds[1]
	}
	pw := effMaxX - effMinX
	rimL := effMinX + rimFraction*pw
	rimR := effMaxX - rimFraction*pw

	mask := rasterizeMesh(propPts, propIndices, gridSize, cx, cy, pxSize)
	core := make([]bool, gridSize*gridSize)
	rim := make([]bool, gridSize*gridSize)
	half := float64(gridSize) * 0.5
	for gy := 0; gy < gridSize; gy++ {
		row := gy * gridSize
		for gx := 0; gx < gridSize; gx++ {
			if !mask[row+gx] {
				continue
			}
			wx := cx + (float64(gx)+0.5-half)*pxSize
			if wx <= rimL || wx >= rimR {
				rim[row+gx] = true
			} else {
				core[row+gx] = true
			}
		}
	}
	return propGrid{
		size:   gridSize,
		cx:     cx,
		cy:     cy,
		pxSize: pxSize,
		minX:   pMinX,
		maxX:   pMaxX,
		minY:   pMinY,
		maxY:   pMaxY,
		rimL:   rimL,
		rimR:   rimR,
		mask:   mask,
		core:   core,
		rim:    rim,
	}
}

func estimateHorizontalWrapDir(fingerPts []point, palmAnchor *[2]float64) (gripkit.WrapDirection, float64) {
	if len(fingerPts) < 2 {
		return "", 0
	}
	var fx, fy float64
	for _, p := range fingerPts {
		fx += p[0]
		fy += p[1]
	}
	fx /= float64(len(fingerPts))
	fy /= float64(len(fingerPts))

	if palmAnchor != nil {
		dx := fx - palmAnchor[0]
		if math.Abs(dx) >= 4.0 {
			if dx > 0 {
				return gripkit.WrapLeftToRight, dx
			}
			return gripkit.WrapRightToLeft, dx
		}
	}

	// Fallback: compare mean x of left-most vs right-most proximal/distal quartiles using y-span or bounding midpoint.
	minX, minY, maxX, maxY := vertsBounds(fingerPts)
	spanX := maxX - minX
	if spanX < 4.0 {
		return "", spanX
	}
	if maxY-minY > 1e-3 {
		// Assume upper/outer end near wrist anchor -> lower/inner tip not always known without palm;
		// rely on palmAnchor when available, return "" if ambiguous.
		return "", 0
	}
	return "", 0
}

type discoveredHandPart struct {
	part    *Part
	side    string // "L" or "R"
	channel string // palm|thumb|index|ulnar_fingers
	pts     []point
	zsort   float64
	opacity float64
}

func (g *propGrid) centroidOfMask(m []bool) (float64, float64, bool) {
	var sx, sy float64
	n := 0
	half := float64(g.size) * 0.5
	for gy := 0; gy < g.size; gy++ {
		row := gy * g.size
		for gx := 0; gx < g.size; gx++ {
			if m[row+gx] {
				sx += g.cx + (float64(gx)+0.5-half)*g.pxSize
				sy += g.cy + (float64(gy)+0.5-half)*g.pxSize
				n++
			}
		}
	}
	if n == 0 {
		return 0, 0, false
	}
	return sx / float64(n), sy / float64(n), true
}

func partCentroid(pts []point) ([2]float64, bool) {
	if len(pts) == 0 {
		return [2]float64{}, false
	}
	var sx, sy float64
	for _, p := range pts {
		sx += p[0]
		sy += p[1]
	}
	return [2]float64{sx / float64(len(pts)), sy / float64(len(pts))}, true
}

func collectHandParts(ctx *structuralContext, pose *poseState, evalParam *parameter, evalKeyIdx int, wantSide string) []discoveredHandPart {
	var out []discoveredHandPart
	for _, n := range ctx.nodes {
		if n == nil || n.Type != "Part" || len(n.Mesh.Verts) < 6 || len(n.Mesh.Indices) < 3 {
			continue
		}
		ch := classifyHandChannel(n.Name)
		if ch == "" {
			continue
		}
		side := findSideWithParents(n, ctx.parents)
		if side == "" {
			continue
		}
		if wantSide == "left" && side != "L" {
			continue
		}
		if wantSide == "right" && side != "R" {
			continue
		}
		w := worldAffineForNode(n, ctx.parents, pose)
		pts := transformedVerts(n, w, pose, evalKeyIdx)
		out = append(out, discoveredHandPart{
			part:    n,
			side:    side,
			channel: ch,
			pts:     pts,
			zsort:   effectiveZSortForNode(n, ctx.parents, evalParam, evalKeyIdx),
			opacity: effectiveOpacityForNode(n, evalParam, evalKeyIdx),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].side != out[j].side {
			return out[i].side < out[j].side
		}
		if out[i].channel != out[j].channel {
			return out[i].channel < out[j].channel
		}
		return out[i].part.Name < out[j].part.Name
	})
	return out
}

func sideAnchors(ctx *structuralContext, handParts []discoveredHandPart, pose *poseState, evalKeyIdx int) map[string]*[2]float64 {
	anchors := map[string]*[2]float64{}
	// Prefer palm Part centroid if present; fallback to Wrist/Forearm node world translation.
	for _, hp := range handParts {
		if hp.channel == "palm" {
			if c, ok := partCentroid(hp.pts); ok {
				cp := c
				anchors[hp.side] = &cp
			}
		}
	}
	for _, n := range ctx.nodes {
		if n == nil {
			continue
		}
		nl := strings.ToLower(n.Name)
		if !strings.Contains(nl, "wrist") && !strings.Contains(n.Name, "手腕") {
			continue
		}
		s := findSideWithParents(n, ctx.parents)
		if s == "" || anchors[s] != nil {
			continue
		}
		w := worldAffineForNode(n, ctx.parents, pose)
		wx, wy := w.apply(0, 0)
		anchors[s] = &[2]float64{wx, wy}
	}
	return anchors
}

func propOpaqueXBounds(prop *Part, propPts []point, alphas []textureAlphaBounds) *[2]float64 {
	if prop == nil || len(prop.Textures) == 0 || len(propPts) == 0 {
		return nil
	}
	tid := prop.Textures[0]
	if tid < 0 || tid >= len(alphas) || !alphas[tid].Decoded || !alphas[tid].HasOpaque || alphas[tid].Width <= 0 {
		return nil
	}
	pMinX, _, pMaxX, _ := vertsBounds(propPts)
	mw := pMaxX - pMinX
	if mw <= 0 {
		return nil
	}
	pxw := mw / float64(alphas[tid].Width)
	return &[2]float64{
		pMinX + float64(alphas[tid].MinX)*pxw,
		pMinX + float64(alphas[tid].MaxX+1)*pxw,
	}
}

// AuditHandPropPenetrationReader evaluates an .inp stream for hand-prop wrong-Z occlusion,
// core penetration, and reversed wrap direction using gripkit's chirality truth table.
func AuditHandPropPenetrationReader(r io.Reader, opts PropPenetrationOptions) (*PropPenetrationReport, error) {
	opts = opts.withDefaults()
	rawBytes, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	m, _, err := readModel(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, err
	}
	alphas := parseINPTextureAlphas(rawBytes, 16)
	ctx := newStructuralContext(&m)
	prop := findPropPart(ctx, opts.PropNode)
	if prop == nil {
		return nil, fmt.Errorf("rigreview: prop part %q not found", opts.PropNode)
	}

	grasp := opts.Grasp
	if grasp == "" {
		grasp = gripkit.ResolvePropAffordance(prop.Name).Kind
	}
	defPalm, defProp := gripkit.DefaultFacingsForGrasp(grasp, prop.Name)
	palm := opts.PalmFacing
	if palm == "" {
		palm = defPalm
	}
	propFacing := opts.PropFacing
	if propFacing == "" {
		propFacing = defProp
	}
	bi, err := gripkit.ResolveBilateralGripTopology(grasp, palm, propFacing)
	if err != nil {
		return nil, err
	}

	rep := &PropPenetrationReport{
		PropNode:   prop.Name,
		Grasp:      grasp,
		PalmFacing: bi.PalmFacing,
		PropFacing: bi.PropFacing,
	}
	wantSide := strings.ToLower(strings.TrimSpace(opts.Side))
	if wantSide == "" || wantSide == "both" || wantSide == "left" {
		l := bi.Left
		rep.TopologyL = &l
	}
	if wantSide == "both" || wantSide == "right" {
		rgt := bi.Right
		rep.TopologyR = &rgt
	}

	if len(prop.Mesh.Verts) < 6 || len(prop.Mesh.Indices) < 3 {
		rep.Passed = true
		rep.Summary = fmt.Sprintf("prop %q has empty mesh; skipped raster penetration check", prop.Name)
		return rep, nil
	}

	evalName, evalParam, evalKeyIdx := pickEvalPoseForProp(ctx, prop, grasp)
	rep.evalParam = evalName
	rep.evalKeyIdx = evalKeyIdx

	var pose *poseState
	if evalParam != nil {
		ps := buildPoseState(evalParam, evalKeyIdx)
		pose = &ps
	}

	propW := worldAffineForNode(prop, ctx.parents, pose)
	propPts := transformedVerts(prop, propW, pose, evalKeyIdx)
	propZ := effectiveZSortForNode(prop, ctx.parents, evalParam, evalKeyIdx)

	handParts := collectHandParts(ctx, pose, evalParam, evalKeyIdx, wantSide)
	anchors := sideAnchors(ctx, handParts, pose, evalKeyIdx)

	var allHandPts []point
	for _, hp := range handParts {
		allHandPts = append(allHandPts, hp.pts...)
	}
	grid := buildPropGrid(propPts, prop.Mesh.Indices, allHandPts, opts.GridSize, opts.RimFraction, propOpaqueXBounds(prop, propPts, alphas))

	wrapBySide := map[string]gripkit.WrapDirection{}
	for _, hp := range handParts {
		if hp.opacity <= 0.01 {
			continue
		}
		var topo *gripkit.GripTopology
		if hp.side == "L" {
			topo = rep.TopologyL
		} else {
			topo = rep.TopologyR
		}
		if topo == nil {
			continue
		}
		chSpec, ok := topo.Channel(hp.channel)
		if !ok {
			continue
		}
		rep.CheckedChannels++

		// Rule 1: wrong_z_occlusion (Inochi2D: more negative zsort = closer/in front).
		wrongZ := false
		if chSpec.Depth == gripkit.DepthBehindProp && hp.zsort < propZ-0.01 {
			wrongZ = true
			rep.Findings = append(rep.Findings, PropPenetrationFinding{
				Rule:          "wrong_z_occlusion",
				Severity:      "error",
				Side:          hp.side,
				Channel:       hp.channel,
				FingerNode:    hp.part.Name,
				PropNode:      prop.Name,
				Parameter:     evalName,
				ActualZSort:   hp.zsort,
				PropZSort:     propZ,
				ExpectedDepth: string(chSpec.Depth),
				Detail:        fmt.Sprintf("%s (%s/%s) zsort %.2f is in front of %s (%.2f) but topology requires %s", hp.part.Name, hp.side, hp.channel, hp.zsort, prop.Name, propZ, chSpec.Depth),
			})
		} else if (chSpec.Depth == gripkit.DepthInFrontOfProp || chSpec.Depth == gripkit.DepthRimEdge) && hp.zsort > propZ+0.01 {
			wrongZ = true
			rep.Findings = append(rep.Findings, PropPenetrationFinding{
				Rule:          "wrong_z_occlusion",
				Severity:      "error",
				Side:          hp.side,
				Channel:       hp.channel,
				FingerNode:    hp.part.Name,
				PropNode:      prop.Name,
				Parameter:     evalName,
				ActualZSort:   hp.zsort,
				PropZSort:     propZ,
				ExpectedDepth: string(chSpec.Depth),
				Detail:        fmt.Sprintf("%s (%s/%s) zsort %.2f is behind %s (%.2f) but topology requires %s", hp.part.Name, hp.side, hp.channel, hp.zsort, prop.Name, propZ, chSpec.Depth),
			})
		}

		// Rule 2: hand_prop_penetration (finger pixels intruding into prop core).
		checkCore := chSpec.Depth == gripkit.DepthRimEdge || (chSpec.Depth == gripkit.DepthBehindProp && wrongZ && !hasPropMask(hp.part, prop.ID))
		if checkCore {
			fMask := rasterizeMesh(hp.pts, hp.part.Mesh.Indices, grid.size, grid.cx, grid.cy, grid.pxSize)
			total := 0
			coreHits := 0
			for idx, hit := range fMask {
				if !hit {
					continue
				}
				total++
				if grid.core[idx] {
					coreHits++
				}
			}
			if total > 0 {
				ratio := float64(coreHits) / float64(total)
				if ratio > opts.MaxCoreIntrusionRatio {
					rep.Findings = append(rep.Findings, PropPenetrationFinding{
						Rule:               "hand_prop_penetration",
						Severity:           "error",
						Side:               hp.side,
						Channel:            hp.channel,
						FingerNode:         hp.part.Name,
						PropNode:           prop.Name,
						Parameter:          evalName,
						CoreIntrusionRatio: ratio,
						ActualZSort:        hp.zsort,
						PropZSort:          propZ,
						ExpectedDepth:      string(chSpec.Depth),
						Detail:             fmt.Sprintf("%s (%s/%s) intrudes %.1f%% into %s core zone (limit %.1f%%)", hp.part.Name, hp.side, hp.channel, ratio*100, prop.Name, opts.MaxCoreIntrusionRatio*100),
					})
				}
			}
		}

		// Rule 3: wrong_wrap_direction (horizontal wrap vector vs chirality truth table).
		if hp.channel == "ulnar_fingers" || hp.channel == "index" {
			if chSpec.WrapDir == gripkit.WrapLeftToRight || chSpec.WrapDir == gripkit.WrapRightToLeft {
				if actualDir, dx := estimateHorizontalWrapDir(hp.pts, anchors[hp.side]); actualDir != "" {
					if hp.channel == "ulnar_fingers" {
						wrapBySide[hp.side] = actualDir
					}
					if actualDir != chSpec.WrapDir {
						rep.Findings = append(rep.Findings, PropPenetrationFinding{
							Rule:            "wrong_wrap_direction",
							Severity:        "error",
							Side:            hp.side,
							Channel:         hp.channel,
							FingerNode:      hp.part.Name,
							PropNode:        prop.Name,
							Parameter:       evalName,
							ActualWrapDir:   string(actualDir),
							ExpectedWrapDir: string(chSpec.WrapDir),
							Detail:          fmt.Sprintf("%s (%s/%s) wraps %s (dx=%.1fpx) but %s topology expects %s", hp.part.Name, hp.side, hp.channel, actualDir, dx, grasp, chSpec.WrapDir),
						})
					}
				}
			}
		}
	}

	// Cross-hand mirror sanity check for bilateral horizontal grasps.
	if wL, okL := wrapBySide["L"]; okL {
		if wR, okR := wrapBySide["R"]; okR {
			if wL == wR && (bi.Left.FourFingerWrap == gripkit.WrapRightToLeft && bi.Right.FourFingerWrap == gripkit.WrapLeftToRight) {
				rep.Findings = append(rep.Findings, PropPenetrationFinding{
					Rule:            "wrong_wrap_direction",
					Severity:        "error",
					Side:            "both",
					Channel:         "ulnar_fingers",
					PropNode:        prop.Name,
					Parameter:       evalName,
					ActualWrapDir:   string(wL),
					ExpectedWrapDir: "L:right_to_left,R:left_to_right",
					Detail:          fmt.Sprintf("both hands wrap in identical direction (%s) instead of mirrored inward wraps", wL),
				})
			}
		}
	}

	errCount := 0
	for _, f := range rep.Findings {
		if f.Severity == "error" {
			errCount++
		}
	}
	rep.Passed = errCount == 0
	rep.Summary = fmt.Sprintf("prop %q (%s/%s/%s): checked %d hand channels, %d error(s), passed=%v",
		rep.PropNode, rep.Grasp, rep.PalmFacing, rep.PropFacing, rep.CheckedChannels, errCount, rep.Passed)
	return rep, nil
}

// RenderPropPenetrationMap writes a 512x512 diagnostic PNG illustrating prop core/rim zones,
// front vs behind finger channels, and magenta overlap highlights for penetration or wrong-Z.
func RenderPropPenetrationMap(inpPath string, report *PropPenetrationReport, outPath string, opts PropPenetrationOptions) error {
	data, err := os.ReadFile(inpPath)
	if err != nil {
		return err
	}
	pngBytes, err := RenderPropPenetrationMapBytes(data, report, opts)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, pngBytes, 0o644)
}

// RenderPropPenetrationMapBytes renders the 512x512 hand-prop penetration diagnostic PNG in memory.
func RenderPropPenetrationMapBytes(inpData []byte, report *PropPenetrationReport, opts PropPenetrationOptions) ([]byte, error) {
	opts = opts.withDefaults()
	if report == nil {
		r, err := AuditHandPropPenetrationReader(bytes.NewReader(inpData), opts)
		if err != nil {
			return nil, err
		}
		report = r
	}
	m, _, err := readModel(bytes.NewReader(inpData))
	if err != nil {
		return nil, err
	}
	alphas := parseINPTextureAlphas(inpData, 16)
	ctx := newStructuralContext(&m)
	prop := findPropPart(ctx, report.PropNode)

	const imgSize = 512
	img := image.NewRGBA(image.Rect(0, 0, imgSize, imgSize))
	bg := color.RGBA{20, 22, 28, 255}
	colCore := color.RGBA{112, 118, 128, 255}
	colRim := color.RGBA{40, 200, 220, 255}
	colFront := color.RGBA{56, 132, 255, 255}
	colBehind := color.RGBA{60, 196, 110, 255}
	colBad := color.RGBA{255, 0, 255, 255}
	colYellow := color.RGBA{255, 224, 32, 255}
	colHeader := color.RGBA{12, 14, 18, 255}
	colText := color.RGBA{235, 238, 244, 255}

	for y := 0; y < imgSize; y++ {
		for x := 0; x < imgSize; x++ {
			img.SetRGBA(x, y, bg)
		}
	}

	if prop != nil && len(prop.Mesh.Verts) >= 6 && len(prop.Mesh.Indices) >= 3 {
		var evalParam *parameter
		if report.evalParam != "" {
			if p, ok := ctx.paramByName[report.evalParam]; ok {
				evalParam = &p
			}
		}
		var pose *poseState
		if evalParam != nil {
			ps := buildPoseState(evalParam, report.evalKeyIdx)
			pose = &ps
		}
		propW := worldAffineForNode(prop, ctx.parents, pose)
		propPts := transformedVerts(prop, propW, pose, report.evalKeyIdx)
		propZ := effectiveZSortForNode(prop, ctx.parents, evalParam, report.evalKeyIdx)

		handParts := collectHandParts(ctx, pose, evalParam, report.evalKeyIdx, strings.ToLower(strings.TrimSpace(opts.Side)))
		var extra []point
		for _, hp := range handParts {
			extra = append(extra, hp.pts...)
		}
		grid := buildPropGrid(propPts, prop.Mesh.Indices, extra, imgSize, opts.RimFraction, propOpaqueXBounds(prop, propPts, alphas))

		// Draw prop base (core mid-gray, rim cyan).
		for y := 0; y < imgSize; y++ {
			row := y * imgSize
			for x := 0; x < imgSize; x++ {
				if grid.rim[row+x] {
					img.SetRGBA(x, y, colRim)
				} else if grid.core[row+x] {
					img.SetRGBA(x, y, colCore)
				}
			}
		}

		// Overlay hand channels; highlight penetration / wrong-Z overlaps in magenta.
		for _, hp := range handParts {
			if hp.opacity <= 0.01 {
				continue
			}
			var topo *gripkit.GripTopology
			if hp.side == "L" {
				topo = report.TopologyL
			} else {
				topo = report.TopologyR
			}
			if topo == nil {
				continue
			}
			chSpec, ok := topo.Channel(hp.channel)
			if !ok {
				continue
			}
			wrongZ := (chSpec.Depth == gripkit.DepthBehindProp && hp.zsort < propZ-0.01) ||
				((chSpec.Depth == gripkit.DepthInFrontOfProp || chSpec.Depth == gripkit.DepthRimEdge) && hp.zsort > propZ+0.01)
			fMask := rasterizeMesh(hp.pts, hp.part.Mesh.Indices, imgSize, grid.cx, grid.cy, grid.pxSize)
			for y := 0; y < imgSize; y++ {
				row := y * imgSize
				for x := 0; x < imgSize; x++ {
					if !fMask[row+x] {
						continue
					}
					if (wrongZ && grid.mask[row+x]) || (chSpec.Depth == gripkit.DepthRimEdge && grid.core[row+x]) {
						img.SetRGBA(x, y, colBad)
					} else if chSpec.Depth == gripkit.DepthBehindProp {
						img.SetRGBA(x, y, colBehind)
					} else {
						img.SetRGBA(x, y, colFront)
					}
				}
			}
		}
	}

	// Header label bar
	for y := 0; y < 20; y++ {
		for x := 0; x < imgSize; x++ {
			img.SetRGBA(x, y, colHeader)
		}
	}
	status := "PASS"
	if !report.Passed {
		status = fmt.Sprintf("FAIL(%d)", len(report.Findings))
	}
	title := fmt.Sprintf("PROP:%s %s %s", strings.ToUpper(report.PropNode), strings.ToUpper(string(report.PropFacing)), status)
	drawBitmapText(img, 8, 6, title, colText, imgSize-8)

	if !report.Passed {
		for t := 0; t < 5; t++ {
			for x := 0; x < imgSize; x++ {
				img.SetRGBA(x, t, colYellow)
				img.SetRGBA(x, imgSize-1-t, colYellow)
			}
			for y := 0; y < imgSize; y++ {
				img.SetRGBA(t, y, colYellow)
				img.SetRGBA(imgSize-1-t, y, colYellow)
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
