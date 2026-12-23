package rigreview

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// StructuralIssue reports a deterministic structural, kinematic, prop-swap,
// occlusion, or runtime-compatibility defect detected without rendering.
type StructuralIssue struct {
	Rule      string  `json:"rule"`
	Severity  string  `json:"severity"` // "error" or "warn"
	Parameter string  `json:"parameter,omitempty"`
	Part      string  `json:"part,omitempty"`
	NodeID    uint32  `json:"node_id,omitempty"`
	Value     float64 `json:"value,omitempty"`
	Limit     float64 `json:"limit,omitempty"`
	Detail    string  `json:"detail"`
}

// Parameter alias groups supporting both Chinese and English naming conventions.
var (
	mouthOpenAliases = []string{"张口", "MouthOpen"}
	crouchAliases    = []string{"身体起伏与屈膝", "BodySquat", "BodyBounce", "BodyCrouch"}
	kneeBendAliases  = []string{"左膝弯曲", "右膝弯曲", "KneeBend_L", "KneeBend_R"}
)

type thighSpan struct {
	minX, maxX, minY float64
}

type structuralContext struct {
	model       *model
	nodes       map[uint32]*Part
	parents     map[uint32]*Part
	worldXY     map[uint32][2]float64
	paramByName map[string]parameter
	thighSpans  map[string]thighSpan
}

func nodeOpacity(p *Part) float64 {
	if p.Opacity == nil {
		return 1.0
	}
	return *p.Opacity
}

func nodeTrans(p *Part) (float64, float64) {
	if len(p.Transform.Trans) < 2 {
		return 0, 0
	}
	return p.Transform.Trans[0], p.Transform.Trans[1]
}

func outfitPrefix(name string) string {
	nl := strings.ToLower(name)
	for _, pref := range []string{"spring", "petal", "summer"} {
		if strings.HasPrefix(nl, pref) {
			return pref
		}
	}
	return "base"
}

func scalarAt(b binding, idx int) (float64, bool) {
	var grid [][]float64
	if err := json.Unmarshal(b.Values, &grid); err != nil || len(grid) == 0 {
		return 0, false
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(grid) {
		idx = len(grid) - 1
	}
	if len(grid[idx]) == 0 {
		return 0, false
	}
	return grid[idx][0], true
}

func deformPeakDisp(b binding, verts []float64, keyIdx int, yMaxWorld float64, wy float64) (float64, bool) {
	var frames [][][][]float64
	if err := json.Unmarshal(b.Values, &frames); err != nil || len(frames) == 0 {
		return 0, false
	}
	if keyIdx < 0 {
		keyIdx = 0
	}
	if keyIdx >= len(frames) {
		keyIdx = len(frames) - 1
	}
	if len(frames[keyIdx]) == 0 {
		return 0, false
	}
	row := frames[keyIdx][0]
	nVerts := len(verts) / 2
	if len(row) != nVerts {
		return 0, false
	}
	peak := 0.0
	for i := 0; i < nVerts; i++ {
		if len(row[i]) < 2 {
			continue
		}
		if !math.IsInf(yMaxWorld, 1) {
			yv := verts[2*i+1] + wy
			if yv > yMaxWorld {
				continue
			}
		}
		d := math.Hypot(row[i][0], row[i][1])
		if d > peak {
			peak = d
		}
	}
	return peak, true
}

func deformBottomY(b binding, verts []float64, keyIdx int, wy float64) (float64, bool) {
	var frames [][][][]float64
	if err := json.Unmarshal(b.Values, &frames); err != nil || len(frames) == 0 {
		return 0, false
	}
	if keyIdx < 0 {
		keyIdx = 0
	}
	if keyIdx >= len(frames) {
		keyIdx = len(frames) - 1
	}
	if len(frames[keyIdx]) == 0 {
		return 0, false
	}
	row := frames[keyIdx][0]
	nVerts := len(verts) / 2
	if len(row) != nVerts || nVerts == 0 {
		return 0, false
	}
	maxY := -math.MaxFloat64
	for i := 0; i < nVerts; i++ {
		if len(row[i]) < 2 {
			continue
		}
		y := verts[2*i+1] + wy + row[i][1]
		if y > maxY {
			maxY = y
		}
	}
	return maxY, maxY > -math.MaxFloat64/2
}

func newStructuralContext(m *model) *structuralContext {
	ctx := &structuralContext{
		model:       m,
		nodes:       map[uint32]*Part{},
		parents:     map[uint32]*Part{},
		worldXY:     map[uint32][2]float64{},
		paramByName: map[string]parameter{},
		thighSpans:  map[string]thighSpan{},
	}

	var walk func(n, par *Part, px, py float64)
	walk = func(n, par *Part, px, py float64) {
		if n == nil {
			return
		}
		tx, ty := nodeTrans(n)
		wx, wy := px+tx, py+ty
		ctx.nodes[n.ID] = n
		if par != nil {
			ctx.parents[n.ID] = par
		}
		ctx.worldXY[n.ID] = [2]float64{wx, wy}
		for _, c := range n.Children {
			walk(c, n, wx, wy)
		}
	}
	walk(m.Nodes, nil, 0, 0)

	// Group thigh bounds by outfit prefix so spring/petal/summer stay separated.
	for _, n := range ctx.nodes {
		if n.Type != "Part" || len(n.Mesh.Verts) < 6 {
			continue
		}
		if !strings.Contains(strings.ToLower(n.Name), "thigh") {
			continue
		}
		w := ctx.worldXY[n.ID]
		x0, x1, y0 := math.MaxFloat64, -math.MaxFloat64, math.MaxFloat64
		for i := 0; i < len(n.Mesh.Verts)/2; i++ {
			x := n.Mesh.Verts[2*i] + w[0]
			y := n.Mesh.Verts[2*i+1] + w[1]
			x0 = math.Min(x0, x)
			x1 = math.Max(x1, x)
			y0 = math.Min(y0, y)
		}
		key := outfitPrefix(n.Name)
		cur, ok := ctx.thighSpans[key]
		if !ok {
			ctx.thighSpans[key] = thighSpan{x0, x1, y0}
		} else {
			ctx.thighSpans[key] = thighSpan{
				minX: math.Min(cur.minX, x0),
				maxX: math.Max(cur.maxX, x1),
				minY: math.Min(cur.minY, y0),
			}
		}
	}

	for _, p := range m.Param {
		ctx.paramByName[p.Name] = p
	}
	return ctx
}

func inspectStructural(m *model) []StructuralIssue {
	var issues []StructuralIssue
	if m == nil || m.Nodes == nil {
		return issues
	}
	ctx := newStructuralContext(m)
	issues = append(issues, checkRuntimeCompat(ctx)...)
	issues = append(issues, checkMouthDoubleLayer(ctx)...)
	issues = append(issues, checkPropSwapIncomplete(ctx)...)
	issues = append(issues, checkCrouchFootAndShoe(ctx)...)
	issues = append(issues, checkLegBowRotation(ctx)...)
	issues = append(issues, checkSkirtUpdraft(ctx)...)
	issues = append(issues, checkUnmaskedUndershadow(ctx)...)
	issues = append(issues, checkSleeveWindClip(ctx)...)
	issues = append(issues, checkHairRootDetachment(ctx)...)
	issues = append(issues, checkEyeFXVisibleWhenClosed(ctx)...)
	issues = append(issues, checkAccessoryBehindLimb(ctx)...)
	issues = append(issues, checkOutfitMissingShoes(ctx)...)
	issues = append(issues, checkPropSwapBaseHandVisible(ctx)...)
	return issues
}

// checkRuntimeCompat verifies Inochi2D v0.8.7 runtime compatibility guards across all params.
func checkRuntimeCompat(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	for _, p := range ctx.model.Param {
		for _, b := range p.Bindings {
			n := ctx.nodes[b.Node]
			pname := ""
			if n != nil {
				pname = n.Name
			}
			if b.Interpolate == "Stepped" {
				issues = append(issues, StructuralIssue{
					Rule: "runtime_compat_stepped", Severity: "error",
					Parameter: p.Name, Part: pname, NodeID: b.Node,
					Detail: "interpolate_mode=Stepped breaks Inochi2D v0.8.7; use Nearest or Linear",
				})
			}
			if strings.HasPrefix(b.Kind, "transform.rot.") || strings.HasPrefix(b.Kind, "transform.scale.") {
				issues = append(issues, StructuralIssue{
					Rule: "runtime_compat_transform_name", Severity: "error",
					Parameter: p.Name, Part: pname, NodeID: b.Node,
					Detail: fmt.Sprintf("non-official transform property %q; use transform.r.* / transform.s.*", b.Kind),
				})
			}
			if b.Kind == "opacity" && n != nil && nodeOpacity(n) <= 0.001 {
				issues = append(issues, StructuralIssue{
					Rule: "runtime_compat_zero_opacity", Severity: "error",
					Parameter: p.Name, Part: pname, NodeID: b.Node, Value: nodeOpacity(n),
					Detail: "node has base opacity=0 with animated opacity binding; Multiplicative mode suppresses visibility",
				})
			}
		}
	}
	return issues
}

// checkMouthDoubleLayer detects closed mouth linework overlapping open mouth contour at max open.
func checkMouthDoubleLayer(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	for _, openName := range mouthOpenAliases {
		p, ok := ctx.paramByName[openName]
		if !ok || len(p.Axis) == 0 || len(p.Axis[0]) < 2 {
			continue
		}
		lastIdx := len(p.Axis[0]) - 1
		closedOp := map[string]float64{}
		openOp := map[string]float64{}
		for _, b := range p.Bindings {
			if b.Kind != "opacity" {
				continue
			}
			n := ctx.nodes[b.Node]
			if n == nil {
				continue
			}
			v, okV := scalarAt(b, lastIdx)
			if !okV {
				continue
			}
			nl := strings.ToLower(n.Name)
			if nl == "lip_upper_line" || nl == "mouth_line_closed" {
				closedOp[n.Name] = v
			} else if nl == "lip_upper_color" || nl == "mouth_cavity" {
				openOp[n.Name] = v
			}
		}
		for cn, cv := range closedOp {
			for on, ov := range openOp {
				if cv > 0.08 && ov > 0.08 {
					issues = append(issues, StructuralIssue{
						Rule: "mouth_double_layer", Severity: "error",
						Parameter: openName, Part: cn + "+" + on,
						Value: cv, Limit: 0.08,
						Detail: fmt.Sprintf("closed line %s (%.2f) overlaps open contour %s (%.2f) at max open", cn, cv, on, ov),
					})
				}
			}
		}
	}
	return issues
}

// checkPropSwapIncomplete detects Prop::* params that hide a hand and bend the elbow
// without hiding the default forearm mesh.
func checkPropSwapIncomplete(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	for _, p := range ctx.model.Param {
		if !strings.HasPrefix(p.Name, "Prop::") || len(p.Axis) == 0 || len(p.Axis[0]) < 2 {
			continue
		}
		lastIdx := len(p.Axis[0]) - 1
		hidHand := map[string]bool{}
		bentElbow := map[string]bool{}
		hidDefaultFA := map[string]bool{}
		usesSandwichGrip := map[string]bool{}
		for _, b := range p.Bindings {
			n := ctx.nodes[b.Node]
			if n == nil {
				continue
			}
			nl := strings.ToLower(n.Name)
			if b.Kind == "opacity" {
				if v, ok := scalarAt(b, lastIdx); ok && v >= 0.5 && strings.HasPrefix(nl, "grip_") {
					if strings.HasSuffix(nl, "_l") {
						usesSandwichGrip["L"] = true
					}
					if strings.HasSuffix(nl, "_r") {
						usesSandwichGrip["R"] = true
					}
				}
				if v, ok := scalarAt(b, lastIdx); ok && v <= 0.05 {
					if strings.Contains(nl, "common_l_hand") || strings.Contains(nl, "finger_") && strings.HasSuffix(nl, "_l") {
						hidHand["L"] = true
					}
					if strings.Contains(nl, "common_r_hand") || strings.Contains(nl, "finger_") && strings.HasSuffix(nl, "_r") {
						hidHand["R"] = true
					}
					if strings.Contains(nl, "left-forearm-default") {
						hidDefaultFA["L"] = true
					}
					if strings.Contains(nl, "right-forearm-default") {
						hidDefaultFA["R"] = true
					}
				}
			}
			if b.Kind == "transform.r.z" && strings.HasPrefix(n.Name, "Elbow_") {
				if v, ok := scalarAt(b, lastIdx); ok && math.Abs(v) > 0.35 {
					if strings.HasSuffix(n.Name, "_L") {
						bentElbow["L"] = true
					}
					if strings.HasSuffix(n.Name, "_R") {
						bentElbow["R"] = true
					}
				}
			}
		}
		for _, side := range []string{"L", "R"} {
			if usesSandwichGrip[side] {
				// v0.4.47 HandSocket + sandwich grip keeps real forearm bones visible!
				continue
			}
			if hidHand[side] && bentElbow[side] && !hidDefaultFA[side] {
				faName := "spring-left-forearm-default"
				if side == "R" {
					faName = "spring-right-forearm-default"
				}
				exists := false
				for _, n := range ctx.nodes {
					if strings.Contains(strings.ToLower(n.Name), strings.TrimPrefix(faName, "spring-")) {
						exists = true
						break
					}
				}
				if exists {
					issues = append(issues, StructuralIssue{
						Rule: "prop_swap_incomplete", Severity: "error",
						Parameter: p.Name, Part: faName,
						Detail: fmt.Sprintf("prop hides %s hand and bends Elbow_%s (>0.35 rad) without hiding %s", side, side, faName),
					})
				}
			}
		}
	}
	return issues
}

// checkCrouchFootAndShoe detects ankle vertical drift and cumulative shoe squash
// on crouch parameters (身体起伏与屈膝 / BodySquat / BodyBounce).
func checkCrouchFootAndShoe(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	type jointVal struct{ ty, rz, sy float64 }
	for _, crouchName := range crouchAliases {
		p, ok := ctx.paramByName[crouchName]
		if !ok || len(p.Axis) == 0 || len(p.Axis[0]) < 2 {
			continue
		}
		getJV := func(uid uint32, idx int) jointVal {
			jv := jointVal{sy: 1.0}
			for _, b := range p.Bindings {
				if b.Node != uid {
					continue
				}
				v, okV := scalarAt(b, idx)
				if !okV {
					continue
				}
				switch b.Kind {
				case "transform.t.y":
					jv.ty = v
				case "transform.r.z":
					jv.rz = v
				case "transform.s.y":
					jv.sy = v
				}
			}
			return jv
		}
		for _, n := range ctx.nodes {
			if !strings.HasSuffix(n.Name, "Hip_L") && !strings.HasSuffix(n.Name, "Hip_R") {
				continue
			}
			var knee, ank *Part
			for _, c := range n.Children {
				if strings.Contains(c.Name, "Knee_") {
					knee = c
					for _, gc := range c.Children {
						if strings.Contains(gc.Name, "Ankle_") {
							ank = gc
							break
						}
					}
					break
				}
			}
			if knee == nil || ank == nil {
				continue
			}
			kTx, kTy := nodeTrans(knee)
			aTx, aTy := nodeTrans(ank)
			keyIdxList := []int{0}
			if crouchName == "BodyCrouch" {
				keyIdxList = []int{len(p.Axis[0]) - 1}
			}
			for _, ki := range keyIdxList {
				h := getJV(n.ID, ki)
				// Accumulate ancestor transform.t.y (e.g. TorsoRoot PelvisTY) for hierarchical rigs.
				for anc := ctx.parents[n.ID]; anc != nil; anc = ctx.parents[anc.ID] {
					h.ty += getJV(anc.ID, ki).ty
				}
				k := getJV(knee.ID, ki)
				a := getJV(ank.ID, ki)
				rotY := func(x, y, rz float64) float64 {
					return x*math.Sin(rz) + y*math.Cos(rz)
				}
				restAnkY := kTy + aTy
				curAnkY := h.ty + rotY(kTx, kTy*h.sy, h.rz) + rotY(aTx, aTy*h.sy*k.sy, h.rz+k.rz)
				deltaAnkY := curAnkY - restAnkY
				if math.Abs(deltaAnkY) > 6.0 {
					issues = append(issues, StructuralIssue{
						Rule: "crouch_foot_lift", Severity: "error",
						Parameter: p.Name, Part: n.Name, NodeID: n.ID,
						Value: math.Round(deltaAnkY*100) / 100, Limit: 6.0,
						Detail: fmt.Sprintf("ankle shifts vertically by %.2f px at crouch key (should stay planted within ±6 px)", deltaAnkY),
					})
				}
				netSY := h.sy * k.sy * a.sy
				if math.Abs(netSY-1.0) > 0.04 {
					issues = append(issues, StructuralIssue{
						Rule: "crouch_shoe_squash", Severity: "error",
						Parameter: p.Name, Part: ank.Name, NodeID: ank.ID,
						Value: math.Round(netSY*1000) / 1000, Limit: 0.04,
						Detail: fmt.Sprintf("cumulative Hip*Knee*Ankle scale.y=%.3f squashes shoe (must stay 1.00±0.04)", netSY),
					})
				}
			}
		}
	}
	return issues
}

// checkLegBowRotation flags excessive front-view knee Z rotation (>0.14 rad).
func checkLegBowRotation(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	for _, kn := range kneeBendAliases {
		p, ok := ctx.paramByName[kn]
		if !ok || len(p.Axis) == 0 {
			continue
		}
		for _, b := range p.Bindings {
			if b.Kind != "transform.r.z" {
				continue
			}
			n := ctx.nodes[b.Node]
			if n == nil || !strings.Contains(n.Name, "Knee_") {
				continue
			}
			for ki := range p.Axis[0] {
				if v, okV := scalarAt(b, ki); okV && math.Abs(v) > 0.14 {
					issues = append(issues, StructuralIssue{
						Rule: "leg_bow_rotation", Severity: "error",
						Parameter: kn, Part: n.Name, NodeID: n.ID,
						Value: math.Round(math.Abs(v)*1000) / 1000, Limit: 0.14,
						Detail: fmt.Sprintf("%s rotates Knee by %.3f rad (>0.14 rad looks bow-legged in front view)", kn, math.Abs(v)),
					})
					break
				}
			}
		}
	}
	return issues
}

// checkSkirtUpdraft flags skirt/petticoat bottom lifting above thigh top + 20px on ClothWindY max.
func checkSkirtUpdraft(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	p, ok := ctx.paramByName["ClothWindY"]
	if !ok || len(p.Axis) == 0 || len(p.Axis[0]) < 2 {
		return issues
	}
	lastIdx := len(p.Axis[0]) - 1
	coverBottom := map[string]float64{}
	for _, b := range p.Bindings {
		if b.Kind != "deform" {
			continue
		}
		n := ctx.nodes[b.Node]
		if n == nil || n.Type != "Part" {
			continue
		}
		nl := strings.ToLower(n.Name)
		if !(strings.Contains(nl, "skirt_pleat_cl") || strings.Contains(nl, "skirt_pleat_cr") || strings.Contains(nl, "inner_petticoat") || strings.Contains(nl, "middle-skirt")) {
			continue
		}
		w := ctx.worldXY[n.ID]
		if bot, okB := deformBottomY(b, n.Mesh.Verts, lastIdx, w[1]); okB {
			pref := outfitPrefix(n.Name)
			if cur, okC := coverBottom[pref]; !okC || bot > cur {
				coverBottom[pref] = bot
			}
		}
	}
	for pref, bot := range coverBottom {
		ts, okT := ctx.thighSpans[pref]
		if !okT {
			continue
		}
		if bot < ts.minY+20.0 {
			issues = append(issues, StructuralIssue{
				Rule: "skirt_updraft_thigh_exposure", Severity: "error",
				Parameter: "ClothWindY", Part: pref + "_skirt",
				Value: math.Round((bot-ts.minY)*10) / 10, Limit: 20.0,
				Detail: fmt.Sprintf("front skirt/petticoat bottom (y=%.1f) lifts above thigh top (y=%.1f) + 20px", bot, ts.minY),
			})
		}
	}
	return issues
}

// checkUnmaskedUndershadow flags floating undershadow overhanging thigh X-span without mask or fade.
func checkUnmaskedUndershadow(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	windYFaded := map[uint32]bool{}
	if p, ok := ctx.paramByName["ClothWindY"]; ok && len(p.Axis) > 0 && len(p.Axis[0]) >= 2 {
		lastIdx := len(p.Axis[0]) - 1
		for _, b := range p.Bindings {
			if b.Kind == "opacity" {
				if v, okV := scalarAt(b, lastIdx); okV && v <= 0.35 {
					windYFaded[b.Node] = true
				}
			}
		}
	}
	for _, n := range ctx.nodes {
		if n.Type != "Part" || len(n.Mesh.Verts) < 6 {
			continue
		}
		nl := strings.ToLower(n.Name)
		if !strings.Contains(nl, "undershadow") || len(n.Masks) > 0 || windYFaded[n.ID] {
			continue
		}
		pref := outfitPrefix(n.Name)
		ts, okT := ctx.thighSpans[pref]
		if !okT {
			continue
		}
		w := ctx.worldXY[n.ID]
		x0, x1 := math.MaxFloat64, -math.MaxFloat64
		for i := 0; i < len(n.Mesh.Verts)/2; i++ {
			x := n.Mesh.Verts[2*i] + w[0]
			x0 = math.Min(x0, x)
			x1 = math.Max(x1, x)
		}
		excess := math.Max(ts.minX-x0, x1-ts.maxX)
		if excess > 12.0 {
			issues = append(issues, StructuralIssue{
				Rule: "unmasked_undershadow", Severity: "error",
				Part: n.Name, NodeID: n.ID,
				Value: math.Round(excess*10) / 10, Limit: 12.0,
				Detail: fmt.Sprintf("unmasked undershadow overhangs thigh X-span by %.1f px without ClothWindY fade", excess),
			})
		}
	}
	return issues
}

// checkSleeveWindClip flags sleeve/frill/cape deform displacements exceeding 24px under ClothWindX/Y.
func checkSleeveWindClip(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	for _, wn := range []string{"ClothWindX", "ClothWindY"} {
		p, ok := ctx.paramByName[wn]
		if !ok || len(p.Axis) == 0 {
			continue
		}
		for _, b := range p.Bindings {
			if b.Kind != "deform" {
				continue
			}
			n := ctx.nodes[b.Node]
			if n == nil || n.Type != "Part" {
				continue
			}
			nl := strings.ToLower(n.Name)
			if !(strings.Contains(nl, "frill") || strings.Contains(nl, "sleeve") || strings.Contains(nl, "cape")) {
				continue
			}
			w := ctx.worldXY[n.ID]
			peak := 0.0
			for ki := range p.Axis[0] {
				if d, okD := deformPeakDisp(b, n.Mesh.Verts, ki, math.Inf(1), w[1]); okD && d > peak {
					peak = d
				}
			}
			if peak > 24.0 {
				issues = append(issues, StructuralIssue{
					Rule: "sleeve_wind_clip", Severity: "error",
					Parameter: wn, Part: n.Name, NodeID: n.ID,
					Value: math.Round(peak*10) / 10, Limit: 24.0,
					Detail: fmt.Sprintf("%s displaces %s by %.1f px (>24 px clips through arm)", wn, n.Name, peak),
				})
			}
		}
	}
	return issues
}

// checkHairRootDetachment flags upper hair/sidelock root movement (>6px) under HairWindX/Y.
// It inspects both the part's own top 25% root band (when mesh height > 20px) and the legacy
// world y < -1020 band so synthetic rigs around -1100..-900 remain covered.
func checkHairRootDetachment(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	for _, wn := range []string{"HairWindX", "HairWindY"} {
		p, ok := ctx.paramByName[wn]
		if !ok || len(p.Axis) == 0 {
			continue
		}
		for _, b := range p.Bindings {
			if b.Kind != "deform" {
				continue
			}
			n := ctx.nodes[b.Node]
			if n == nil || n.Type != "Part" || len(n.Mesh.Verts) < 6 {
				continue
			}
			nl := strings.ToLower(n.Name)
			if !(strings.Contains(nl, "sidelock") || strings.Contains(nl, "temple") || strings.Contains(nl, "bang")) {
				continue
			}
			w := ctx.worldXY[n.ID]
			minY, maxY := math.MaxFloat64, -math.MaxFloat64
			for i := 0; i < len(n.Mesh.Verts)/2; i++ {
				yv := n.Mesh.Verts[2*i+1] + w[1]
				minY = math.Min(minY, yv)
				maxY = math.Max(maxY, yv)
			}
			yLimit := -1020.0
			if maxY-minY > 20.0 {
				bandTop := minY + 0.25*(maxY-minY)
				if bandTop > yLimit {
					yLimit = bandTop
				}
			}
			peak := 0.0
			for ki := range p.Axis[0] {
				if d, okD := deformPeakDisp(b, n.Mesh.Verts, ki, yLimit, w[1]); okD && d > peak {
					peak = d
				}
			}
			if peak > 6.0 {
				issues = append(issues, StructuralIssue{
					Rule: "hair_root_detachment", Severity: "error",
					Parameter: wn, Part: n.Name, NodeID: n.ID,
					Value: math.Round(peak*10) / 10, Limit: 6.0,
					Detail: fmt.Sprintf("%s displaces upper hair/ear root region (y<=%.1f) of %s by %.1f px (>6 px)", wn, yLimit, n.Name, peak),
				})
			}
		}
	}
	return issues
}

// checkEyeFXVisibleWhenClosed flags eye_fx_sparkle/heart/star parts that fail to fade to <=0.05
// when the corresponding eye blink parameter or smile-eye (笑眼) reaches max key 1.0.
func checkEyeFXVisibleWhenClosed(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	opacityAtLast := func(pName string, nodeID uint32) (float64, bool) {
		p, ok := ctx.paramByName[pName]
		if !ok || len(p.Axis) == 0 || len(p.Axis[0]) < 2 {
			return 1.0, false
		}
		lastIdx := len(p.Axis[0]) - 1
		for _, b := range p.Bindings {
			if b.Node == nodeID && b.Kind == "opacity" {
				return scalarAt(b, lastIdx)
			}
		}
		return 1.0, false
	}
	for _, n := range ctx.nodes {
		if n.Type != "Part" {
			continue
		}
		nl := strings.ToLower(n.Name)
		if !(strings.HasPrefix(nl, "eye_fx_sparkle_") || strings.HasPrefix(nl, "eye_fx_heart_") || strings.HasPrefix(nl, "eye_fx_star_")) {
			continue
		}
		blinkParam := "画面左眼眨眼"
		if strings.HasSuffix(nl, "_r") {
			blinkParam = "画面右眼眨眼"
		}
		for _, checkParam := range []string{blinkParam, "笑眼"} {
			if _, exists := ctx.paramByName[checkParam]; !exists {
				continue
			}
			op, bound := opacityAtLast(checkParam, n.ID)
			if !bound || op > 0.05 {
				issues = append(issues, StructuralIssue{
					Rule: "eyefx_visible_when_closed", Severity: "error",
					Parameter: checkParam, Part: n.Name, NodeID: n.ID,
					Value: math.Round(op*1000) / 1000, Limit: 0.05,
					Detail: fmt.Sprintf("%s stays visible (opacity=%.2f) when %s=1.0", n.Name, op, checkParam),
				})
			}
		}
	}
	return issues
}

// checkAccessoryBehindLimb flags bracelet parts whose zsort renders behind matching-side forearm or hand parts.
func checkAccessoryBehindLimb(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	for _, n := range ctx.nodes {
		if n.Type != "Part" || !strings.Contains(strings.ToLower(n.Name), "bracelet") {
			continue
		}
		nl := strings.ToLower(n.Name)
		side := ""
		if strings.Contains(nl, "left") || strings.HasSuffix(nl, "_l") {
			side = "left"
		} else if strings.Contains(nl, "right") || strings.HasSuffix(nl, "_r") {
			side = "right"
		}
		if side == "" {
			continue
		}
		for _, ch := range ctx.nodes {
			if ch == nil || ch.Type != "Part" || ch.ID == n.ID {
				continue
			}
			cn := strings.ToLower(ch.Name)
			if side == "left" && !(strings.Contains(cn, "left-forearm-default") || strings.Contains(cn, "common_l_hand_palm_back")) {
				continue
			}
			if side == "right" && !(strings.Contains(cn, "right-forearm-default") || strings.Contains(cn, "common_r_hand_palm_back")) {
				continue
			}
			// In Inochi2D, lower zsort renders in front of higher zsort.
			if n.ZSort >= ch.ZSort {
				issues = append(issues, StructuralIssue{
					Rule: "accessory_behind_limb", Severity: "error",
					Part: n.Name, NodeID: n.ID,
					Value: n.ZSort, Limit: ch.ZSort,
					Detail: fmt.Sprintf("%s (zsort=%.2f) renders behind %s (zsort=%.2f)", n.Name, n.ZSort, ch.Name, ch.ZSort),
				})
			}
		}
	}
	return issues
}

// checkOutfitMissingShoes verifies every 衣装切换 outfit key keeps at least one left and one right shoe visible.
func checkOutfitMissingShoes(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	p, ok := ctx.paramByName["衣装切换"]
	if !ok || len(p.Axis) == 0 || len(p.Axis[0]) < 2 {
		return issues
	}
	kCount := len(p.Axis[0])
	opBindings := map[uint32]binding{}
	for _, b := range p.Bindings {
		if b.Kind == "opacity" {
			opBindings[b.Node] = b
		}
	}
	for ki := 0; ki < kCount; ki++ {
		hasLeft, hasRight := false, false
		for _, n := range ctx.nodes {
			if n == nil || n.Type != "Part" {
				continue
			}
			nl := strings.ToLower(n.Name)
			if !strings.Contains(nl, "shoe") {
				continue
			}
			op := nodeOpacity(n)
			if b, bound := opBindings[n.ID]; bound {
				if v, okV := scalarAt(b, ki); okV {
					op = v
				}
			}
			if op > 0.5 {
				if strings.Contains(nl, "left") || strings.HasSuffix(nl, "_l") {
					hasLeft = true
				}
				if strings.Contains(nl, "right") || strings.HasSuffix(nl, "_r") {
					hasRight = true
				}
			}
		}
		if !hasLeft {
			issues = append(issues, StructuralIssue{
				Rule: "outfit_missing_shoes", Severity: "error",
				Parameter: "衣装切换", Part: "shoe_left",
				Value: float64(ki), Limit: 1.0,
				Detail: fmt.Sprintf("衣装切换 key index %d (val=%.2f) has no visible left shoe (opacity>0.5)", ki, p.Axis[0][ki]),
			})
		}
		if !hasRight {
			issues = append(issues, StructuralIssue{
				Rule: "outfit_missing_shoes", Severity: "error",
				Parameter: "衣装切换", Part: "shoe_right",
				Value: float64(ki), Limit: 1.0,
				Detail: fmt.Sprintf("衣装切换 key index %d (val=%.2f) has no visible right shoe (opacity>0.5)", ki, p.Axis[0][ki]),
			})
		}
	}
	return issues
}

// checkPropSwapBaseHandVisible flags common_<side>_hand_palm_back parts that stay visible when a
// hand/prop swap parameter reaches 1.0 (causes overlapping double hands).
func checkPropSwapBaseHandVisible(ctx *structuralContext) []StructuralIssue {
	var issues []StructuralIssue
	specs := []struct {
		param string
		sides []string
	}{
		{"左手高位挥手", []string{"l"}},
		{"右手持麦演唱", []string{"r"}},
		{"Prop::Sword", []string{"l"}},
		{"Prop::Gamepad", []string{"l", "r"}},
	}
	for _, sp := range specs {
		p, ok := ctx.paramByName[sp.param]
		if !ok || len(p.Axis) == 0 || len(p.Axis[0]) < 2 {
			continue
		}
		lastIdx := len(p.Axis[0]) - 1
		opBindings := map[uint32]binding{}
		for _, b := range p.Bindings {
			if b.Kind == "opacity" {
				opBindings[b.Node] = b
			}
		}
		for _, n := range ctx.nodes {
			if n == nil || n.Type != "Part" {
				continue
			}
			nl := strings.ToLower(n.Name)
			matchSide := ""
			for _, side := range sp.sides {
				if strings.Contains(nl, "common_"+side+"_hand_palm_back") {
					matchSide = side
					break
				}
			}
			if matchSide == "" {
				continue
			}
			b, bound := opBindings[n.ID]
			op := nodeOpacity(n)
			if bound {
				if v, okV := scalarAt(b, lastIdx); okV {
					op = v
				} else {
					bound = false
				}
			}
			if !bound || op > 0.05 {
				issues = append(issues, StructuralIssue{
					Rule: "prop_swap_base_hand_visible", Severity: "error",
					Parameter: sp.param, Part: n.Name, NodeID: n.ID,
					Value: math.Round(op*1000) / 1000, Limit: 0.05,
					Detail: fmt.Sprintf("%s stays visible (bound=%v opacity=%.2f) when %s=1.0", n.Name, bound, op, sp.param),
				})
			}
		}
	}
	return issues
}
