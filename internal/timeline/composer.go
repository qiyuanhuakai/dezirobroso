package timeline

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
)

// ComposeOptions configures automatic artistic choreography for a single revision.
type ComposeOptions struct {
	RevisionID    string
	DurationMS    int64
	IncludeGuides *bool
	GuideOpacity  float64
	HoldFinalMS   int64
	Overlap       float64
	LayerFilter   []string
	Explode       *ExplodeConfig
}

type phaseSpec struct {
	id     string
	label  string
	weight float64
}

var composedPhases = []phaseSpec{
	{id: "guides", label: "构图辅助线", weight: 0.08},
	{id: "structure", label: "轮廓结构", weight: 0.14},
	{id: "lineart", label: "细节线稿", weight: 0.16},
	{id: "base_fills", label: "底色铺色", weight: 0.18},
	{id: "shadows", label: "明暗阴影", weight: 0.16},
	{id: "textures", label: "排线与干刷质感", weight: 0.12},
	{id: "highlights", label: "高光与氛围点缀", weight: 0.10},
	{id: "reveal", label: "隐藏辅助线与成图展示", weight: 0.06},
}

type scheduledItem struct {
	kind       string
	stageID    string
	layerID    string
	layerName  string
	layerIdx   int
	markIdx    int
	markID     string
	guideIndex *int
	style      pilot.RevealStyle
	easing     string
	complexity float64
	isPrimary  bool
	centerX    float64
	centerY    float64
	sortOrder  int
}

// Compose auto-choreographs a single revision into a multi-phase artistic painting timeline:
// guides -> structure -> detail lineart -> base fills -> shadows -> textures -> highlights -> hide guides & final reveal.
func Compose(rev pilot.Revision, projectID string, opts ComposeOptions) (Timeline, error) {
	if err := validateRevisionLayers(rev, opts.LayerFilter); err != nil {
		return Timeline{}, err
	}

	totalDuration := opts.DurationMS
	if totalDuration <= 0 {
		totalDuration = DefaultDurationMS
	}
	holdFinal := opts.HoldFinalMS
	switch {
	case holdFinal < 0:
		holdFinal = 0
	case holdFinal == 0:
		holdFinal = min(DefaultHoldFinalMS, totalDuration/8)
	case holdFinal > totalDuration/2:
		holdFinal = totalDuration / 2
	}

	includeGuides := len(rev.Brief.Guides) > 0
	if opts.IncludeGuides != nil {
		includeGuides = *opts.IncludeGuides && len(rev.Brief.Guides) > 0
	}
	guideOpacity := opts.GuideOpacity
	if guideOpacity <= 0 {
		guideOpacity = DefaultGuideOpacity
	}
	if guideOpacity > 1 {
		guideOpacity = 1
	}

	overlap := opts.Overlap
	if overlap == 0 {
		overlap = DefaultOverlap
	} else if overlap < 0 {
		overlap = 0
	} else if overlap > 0.5 {
		overlap = 0.5
	}

	filter := makeLayerFilter(opts.LayerFilter)
	layerBaseLum, shapeBaseLum := computeBaseLuminance(rev, filter)

	buckets := make(map[string][]scheduledItem, len(composedPhases))

	// Phase 1: Guides
	if includeGuides {
		for i, g := range rev.Brief.Guides {
			idx := i
			style := pilot.RevealContour
			if g.Stroke > 0 {
				style = pilot.RevealStroke
			}
			m, _ := pilot.MeasureOperation(pilot.Mark{Stage: pilot.Lineart, Path: g.Path, Stroke: g.Stroke, Color: DefaultGuideColor},
				pilot.Operation{Path: g.Path, Stroke: g.Stroke, Color: DefaultGuideColor})
			complexity := math.Sqrt(max(m.ArcLength, 16))
			buckets["guides"] = append(buckets["guides"], scheduledItem{
				kind:       EventGuideDraw,
				stageID:    "guides",
				guideIndex: &idx,
				style:      style,
				easing:     EasingEaseOut,
				complexity: clampFloat(complexity, 1.0, 5.0),
				sortOrder:  i,
			})
		}
	}

	// Classify all selected marks into artistic phases while preserving compositing independence.
	frozenIdx := 0
	for layerIdx, layer := range rev.Layers {
		allowed := layerAllowed(layer, filter)
		for markIdx, mark := range layer.Marks {
			op := rev.Frozen[frozenIdx]
			frozenIdx++
			if !allowed {
				continue
			}
			metrics, _ := pilot.MeasureOperation(mark, op)
			phase, style, easing := classifyMark(rev, layer, mark, op, metrics, layerBaseLum, shapeBaseLum)
			complexity := markComplexity(mark, op, metrics)
			cx := float64(metrics.Bounds.Min.X+metrics.Bounds.Max.X) * 0.5
			cy := float64(metrics.Bounds.Min.Y+metrics.Bounds.Max.Y) * 0.5
			buckets[phase] = append(buckets[phase], scheduledItem{
				kind:       EventMarkDraw,
				stageID:    phase,
				layerID:    layer.ID,
				layerName:  layer.Name,
				layerIdx:   layerIdx,
				markIdx:    markIdx,
				markID:     mark.ID,
				style:      style,
				easing:     easing,
				complexity: complexity,
				isPrimary:  mark.Source != "" || metrics.ArcLength >= float64(max(rev.Width, rev.Height))*0.28,
				centerX:    cx,
				centerY:    cy,
				sortOrder:  layerIdx*10000 + markIdx,
			})
		}
	}

	// Order each painting phase by human-artist focal-first sequence and smooth pen-flow chaining
	// while keeping final rendering strictly decoupled in bottom-to-top compositing order.
	for _, phaseID := range []string{"structure", "lineart", "base_fills", "shadows", "textures", "highlights"} {
		if items := buckets[phaseID]; len(items) > 1 {
			buckets[phaseID] = orderPhaseItems(phaseID, items)
		}
	}

	// Build active phase list and allocate time adaptively by blending artistic base weight (35%)
	// with actual stroke density/complexity demand (65%).
	paintBudget := totalDuration - holdFinal
	if paintBudget < 0 {
		paintBudget = 0
	}

	var guideHideMS int64
	if includeGuides && paintBudget > 0 {
		// Crisp guide dissolve (~2% of paint budget, clamped to 400..700ms) instead of a multi-second stall.
		guideHideMS = int64(math.Round(float64(paintBudget) * 0.02))
		if guideHideMS < 400 {
			guideHideMS = 400
		}
		if guideHideMS > 700 {
			guideHideMS = 700
		}
		if maxHide := paintBudget / 4; maxHide > 0 && guideHideMS > maxHide {
			guideHideMS = maxHide
		}
	}
	drawBudget := paintBudget - guideHideMS
	if drawBudget < 0 {
		drawBudget = 0
	}

	var drawPhases []phaseSpec
	for _, spec := range composedPhases {
		if spec.id == "reveal" {
			continue
		}
		if len(buckets[spec.id]) > 0 {
			drawPhases = append(drawPhases, spec)
		}
	}
	phaseDurations := allocatePhaseDurations(drawPhases, buckets, drawBudget)

	tl := Timeline{
		Format:          Format,
		Mode:            ModeComposed,
		ProjectID:       projectID,
		SourceRevision:  rev.ID,
		Canvas:          [2]int{rev.Width, rev.Height},
		TotalDurationMS: totalDuration,
		IncludeGuides:   includeGuides,
		GuideOpacity:    guideOpacity,
		GuideColor:      DefaultGuideColor,
		HoldFinalMS:     holdFinal,
	}

	var cursorMS int64
	eventNum := 0
	nextEventID := func(prefix string) string {
		eventNum++
		return fmt.Sprintf("ev-%04d-%s", eventNum, prefix)
	}

	for i, spec := range drawPhases {
		phaseStart := cursorMS
		var phaseEnd int64
		if i == len(drawPhases)-1 {
			phaseEnd = drawBudget
		} else {
			phaseEnd = min(drawBudget, phaseStart+phaseDurations[i])
		}
		if phaseEnd < phaseStart {
			phaseEnd = phaseStart
		}

		items := buckets[spec.id]
		phaseOverlap := overlap
		if spec.id == "guides" || len(items) <= 1 {
			phaseOverlap = min(phaseOverlap, 0.08)
		}
		allowFloor := spec.id != "guides" && phaseOverlap > 0
		scheduled := scheduleItemsRhythmic(items, phaseStart, phaseEnd, phaseOverlap, allowFloor)
		for _, sc := range scheduled {
			ev := TimelineEvent{
				ID:          nextEventID(sc.item.stageID),
				Kind:        sc.item.kind,
				StageID:     spec.id,
				RevisionID:  rev.ID,
				LayerID:     sc.item.layerID,
				MarkID:      sc.item.markID,
				GuideIndex:  sc.item.guideIndex,
				StartMS:     sc.startMS,
				EndMS:       sc.endMS,
				Easing:      sc.item.easing,
				RevealStyle: sc.item.style,
			}
			tl.Events = append(tl.Events, ev)
		}
		tl.Stages = append(tl.Stages, TimelineStage{
			ID:      spec.id,
			Label:   spec.label,
			StartMS: phaseStart,
			EndMS:   phaseEnd,
		})
		cursorMS = phaseEnd
	}

	if includeGuides {
		hideStart := cursorMS
		hideEnd := paintBudget
		if hideEnd < hideStart {
			hideEnd = hideStart
		}
		tl.Events = append(tl.Events, TimelineEvent{
			ID:      nextEventID("guide-hide"),
			Kind:    EventGuideHide,
			StageID: "reveal",
			StartMS: hideStart,
			EndMS:   hideEnd,
			Easing:  EasingEaseInOut,
		})
		tl.Stages = append(tl.Stages, TimelineStage{
			ID:      "reveal",
			Label:   "隐藏辅助线与成图展示",
			StartMS: hideStart,
			EndMS:   totalDuration,
		})
	} else if holdFinal > 0 || len(tl.Stages) == 0 {
		tl.Stages = append(tl.Stages, TimelineStage{
			ID:      "reveal",
			Label:   "成图展示",
			StartMS: cursorMS,
			EndMS:   totalDuration,
		})
	}

	if opts.Explode != nil {
		if err := ApplyExplode(&tl, opts.Explode); err != nil {
			return Timeline{}, err
		}
	}

	return tl, tl.Validate()
}

type scheduledWindow struct {
	item    scheduledItem
	startMS int64
	endMS   int64
}

// allocatePhaseDurations blends each drawing phase's artistic base weight (35%) with its
// effective stroke-density demand (65%), clamped to sensible bounds so dense lineart/highlights
// never rush into a blur and sparse guides/textures never drag.
func allocatePhaseDurations(phases []phaseSpec, buckets map[string][]scheduledItem, drawBudget int64) []int64 {
	n := len(phases)
	if n == 0 {
		return nil
	}
	if drawBudget <= 0 {
		return make([]int64, n)
	}
	if n == 1 {
		return []int64{drawBudget}
	}

	baseSum := 0.0
	demands := make([]float64, n)
	demandSum := 0.0
	for i, spec := range phases {
		baseSum += spec.weight
		items := buckets[spec.id]
		var wSum float64
		for _, it := range items {
			wSum += max(it.complexity, 0.7)
		}
		avgW := wSum / float64(max(len(items), 1))
		d := math.Pow(float64(len(items)), 0.85) * math.Pow(avgW, 0.35)
		if spec.id == "guides" {
			// Construction guides should feel brisk and architectural.
			d *= 0.55
		}
		demands[i] = d
		demandSum += d
	}
	if baseSum <= 0 {
		baseSum = 1
	}
	if demandSum <= 0 {
		demandSum = 1
	}

	shares := make([]float64, n)
	for i, spec := range phases {
		baseNorm := spec.weight / baseSum
		demandNorm := demands[i] / demandSum
		shares[i] = 0.35*baseNorm + 0.65*demandNorm
	}

	// Apply gentle artistic guardrails when 3+ phases are active, then renormalize cleanly.
	if n >= 3 {
		for pass := 0; pass < 2; pass++ {
			sum := 0.0
			for i, spec := range phases {
				switch spec.id {
				case "guides":
					shares[i] = clampFloat(shares[i], 0.04, 0.075)
				case "structure":
					shares[i] = clampFloat(shares[i], 0.12, 0.24)
				case "lineart":
					shares[i] = clampFloat(shares[i], 0.06, 0.34)
				case "textures":
					shares[i] = clampFloat(shares[i], 0.04, 0.16)
				}
				sum += shares[i]
			}
			if sum > 0 {
				for i := range shares {
					shares[i] /= sum
				}
			}
		}
	}

	durs := make([]int64, n)
	var assigned int64
	for i := range n {
		if i == n-1 {
			durs[i] = max(drawBudget-assigned, 0)
		} else {
			d := max(int64(math.Round(float64(drawBudget)*shares[i])), 1)
			if assigned+d > drawBudget {
				d = max(drawBudget-assigned, 0)
			}
			durs[i] = d
			assigned += d
		}
	}
	return durs
}

func scheduleItems(items []scheduledItem, startMS, endMS int64, overlap float64) []scheduledWindow {
	return scheduleItemsRhythmic(items, startMS, endMS, overlap, false)
}

// scheduleItemsRhythmic schedules items inside [startMS, endMS] with durations proportional to each
// mark's physical complexity. When allowFloor is true (normal artistic overlap mode), short marks
// receive a complexity-scaled minimum visible floor (tiny flicks ~150-210ms, medium ~240-360ms,
// long sweeping contours ~380-480ms) with bounded concurrency (~2x step) so phrasing stays musical.
// When overlap == 0 (allowFloor == false), events remain strictly sequential and non-overlapping.
func scheduleItemsRhythmic(items []scheduledItem, startMS, endMS int64, overlap float64, allowFloor bool) []scheduledWindow {
	n := len(items)
	if n == 0 {
		return nil
	}
	phaseSpan := endMS - startMS
	budget := float64(phaseSpan)
	if budget <= 0 {
		out := make([]scheduledWindow, n)
		for i, item := range items {
			out[i] = scheduledWindow{item: item, startMS: startMS, endMS: endMS}
		}
		return out
	}

	weights := make([]float64, n)
	var totalWeight float64
	for i, item := range items {
		w := item.complexity
		if w <= 0 {
			w = 1
		}
		weights[i] = w
		totalWeight += w
	}

	// Subtract adjacent overlap so the last item lands cleanly at endMS.
	var overlapWeight float64
	for i := 0; i < n-1; i++ {
		overlapWeight += overlap * min(weights[i], weights[i+1])
	}
	effectiveTotal := max(totalWeight-overlapWeight, 1e-6)
	unit := budget / effectiveTotal

	out := make([]scheduledWindow, n)
	pos := float64(startMS)
	for i, item := range items {
		baseDur := weights[i] * unit
		visDur := baseDur
		if allowFloor && phaseSpan > 0 {
			// Complexity-proportional floor: tiny flicks/ornaments ~150-210ms, medium ~240-360ms,
			// major sweeping contours/fills ~380-480ms. Cap expansion to keep concurrency clean (~2.3x step).
			wNorm := clampFloat((weights[i]-0.7)/(4.5-0.7), 0, 1)
			floorMS := 150.0 + 330.0*wNorm
			maxAllowed := max(baseDur*2.35, 165.0)
			if floorMS > maxAllowed {
				floorMS = maxAllowed
			}
			if visDur < floorMS {
				visDur = floorMS
			}
			if visDur > budget {
				visDur = budget
			}
		}

		s := int64(math.Round(pos))
		e := int64(math.Round(pos + visDur))
		if i == 0 {
			s = startMS
		}
		if i == n-1 {
			e = endMS
			if allowFloor {
				wantStart := endMS - int64(math.Round(visDur))
				if wantStart < s {
					s = max(startMS, wantStart)
				}
			}
		}
		if s < startMS {
			s = startMS
		}
		if e > endMS {
			e = endMS
			if allowFloor {
				s = max(startMS, e-int64(math.Round(visDur)))
			}
		}
		if e < s {
			e = s
		}
		if e == s && endMS > startMS {
			if e < endMS {
				e++
			} else if s > startMS {
				s--
			}
		}
		out[i] = scheduledWindow{item: item, startMS: s, endMS: e}
		if i < n-1 {
			step := baseDur - overlap*min(weights[i], weights[i+1])*unit
			if step < 0 {
				step = 0
			}
			pos += step
		}
	}
	return out
}

func computeBaseLuminance(rev pilot.Revision, filter map[string]bool) (map[string]float64, map[string]float64) {
	layerSum := make(map[string]float64)
	layerCount := make(map[string]int)
	shapeSum := make(map[string]float64)
	shapeCount := make(map[string]int)
	for _, layer := range rev.Layers {
		if !layerAllowed(layer, filter) {
			continue
		}
		for _, mark := range layer.Marks {
			if mark.Stage != pilot.Base {
				continue
			}
			lum := relativeLuminance(mark.Color)
			layerSum[layer.ID] += lum
			layerCount[layer.ID]++
			if mark.Source != "" {
				shapeSum[mark.Source] += lum
				shapeCount[mark.Source]++
			}
		}
	}
	layerLum := make(map[string]float64, len(layerSum))
	for id, sum := range layerSum {
		layerLum[id] = sum / float64(layerCount[id])
	}
	shapeLum := make(map[string]float64, len(shapeSum))
	for id, sum := range shapeSum {
		shapeLum[id] = sum / float64(shapeCount[id])
	}
	return layerLum, shapeLum
}

func classifyMark(
	rev pilot.Revision,
	layer pilot.Layer,
	mark pilot.Mark,
	op pilot.Operation,
	metrics pilot.MarkMetrics,
	layerBaseLum map[string]float64,
	shapeBaseLum map[string]float64,
) (phase string, style pilot.RevealStyle, easing string) {
	// Signature texture primitives (Hatch & DryBrush) always get the dedicated textures phase.
	if (mark.Hatch != nil && mark.OverridePath == "") || (mark.Dry != nil && mark.OverridePath == "") || op.DryBinding != "" && len(op.DryGrains) > 0 {
		return "textures", pilot.RevealStroke, EasingLinear
	}

	idLower := strings.ToLower(mark.ID)
	layerLower := strings.ToLower(layer.ID + " " + layer.Name)
	maxDim := max(metrics.Bounds.Dx(), metrics.Bounds.Dy())
	isTiny := maxDim > 0 && maxDim <= 14
	isSoft := op.Opacity != nil && *op.Opacity < 38000
	isStroked := op.Stroke > 0 || (mark.Pressure != nil && mark.OverridePath == "")
	isSmallOrnament := containsAny(idLower, "star", "spark", "petal", "blossom", "flower", "dot", "gleam", "ornament", "glint", "stud", "catch")

	switch mark.Stage {
	case pilot.Lineart:
		combined := idLower + " " + layerLower
		isBgOrProp := containsAny(combined, "branch", "twig", "blossom", "flower", "petal", "lantern", "tassel", "cord", "moon", "bg", "sky", "backdrop", "halo", "cloud", "prop")
		isFocalPortrait := !isBgOrProp &&
			!containsAny(idLower, "earring", "pendant", "hairpin", "stud", "hook", "hair", "fringe") &&
			containsAny(combined, "face", "head", "jaw", "chin", "neck", "ear", "collarbone", "eye", "brow", "eyebrow", "lash", "lid", "iris", "pupil", "nose", "mouth", "lip")
		majorThresholdW := max(rev.Width/4, 64)
		majorThresholdH := max(rev.Height/4, 64)
		isMajor := !isBgOrProp && (isFocalPortrait || mark.Source != "" || metrics.Bounds.Dx() >= majorThresholdW || metrics.Bounds.Dy() >= majorThresholdH)
		phase = "lineart"
		if isMajor {
			phase = "structure"
		}
		if isStroked {
			return phase, pilot.RevealStroke, EasingEaseOut
		}
		if isSmallOrnament || isTiny {
			if metrics.AspectRatio > 1.6 {
				return phase, pilot.RevealContour, EasingEaseOut
			}
			return phase, pilot.RevealRadial, EasingEaseOut
		}
		return phase, pilot.RevealContour, EasingEaseOut

	case pilot.Base:
		if isStroked {
			return "base_fills", pilot.RevealStroke, EasingEaseOut
		}
		if isSmallOrnament || isTiny {
			if metrics.AspectRatio > 1.8 {
				return "base_fills", pilot.RevealContour, EasingEaseOut
			}
			return "base_fills", pilot.RevealRadial, EasingEaseOut
		}
		if isRadialCandidate(idLower, layerLower, metrics) {
			return "base_fills", pilot.RevealRadial, EasingEaseInOut
		}
		return "base_fills", pilot.RevealWipe, EasingEaseInOut

	default: // pilot.Shade
		isHighlight := isHighlightMark(idLower, layerLower, mark, layer.ID, layerBaseLum, shapeBaseLum)
		phase = "shadows"
		if isHighlight {
			phase = "highlights"
		}
		if isStroked {
			return phase, pilot.RevealStroke, EasingEaseOut
		}
		if isSmallOrnament || isTiny {
			if metrics.AspectRatio > 1.8 {
				return phase, pilot.RevealContour, EasingEaseOut
			}
			return phase, pilot.RevealRadial, EasingEaseOut
		}
		if isSoft || containsAny(idLower, "blush", "cheek", "freckle") {
			return phase, pilot.RevealFade, EasingEaseInOut
		}
		if containsAny(idLower, "halo", "glow", "bloom", "moon", "orb") || isRadialCandidate(idLower, layerLower, metrics) {
			return phase, pilot.RevealRadial, EasingEaseInOut
		}
		return phase, pilot.RevealWipe, EasingEaseInOut
	}
}

func isRadialCandidate(idLower, layerLower string, metrics pilot.MarkMetrics) bool {
	if metrics.AspectRatio > 1.3 {
		return false
	}
	return containsAny(idLower, "halo", "moon", "sun", "orb", "medallion", "backdrop", "glow", "bloom", "iris", "pupil", "stud") ||
		containsAny(layerLower, "backdrop", "bg-sky", "glow")
}

func isHighlightMark(
	idLower, layerLower string,
	mark pilot.Mark,
	layerID string,
	layerBaseLum map[string]float64,
	shapeBaseLum map[string]float64,
) bool {
	hasShadowWord := containsAny(idLower, "shadow", "shade", "dark", "fold", "crease", "occlusion", "cast", "core", "blush", "cheek", "freckle", "depth", "mist", "under")
	hasHighlightWord := containsAny(idLower, "highlight", "rim", "spark", "gleam", "glow", "shine", "catch", "star", "petal", "light", "bloom", "spec", "dot", "glint", "halo-inset", "sheen", "bounce", "stud")
	if hasHighlightWord && !hasShadowWord {
		return true
	}
	if hasShadowWord && !hasHighlightWord {
		return false
	}
	if containsAny(layerLower, "rim-light", "highlight", "atmosphere", "glow", "spark") && !hasShadowWord {
		return true
	}
	lum := relativeLuminance(mark.Color)
	if mark.Clip != "" {
		if base, ok := shapeBaseLum[mark.Clip]; ok {
			return lum > base+0.04
		}
	}
	if base, ok := layerBaseLum[layerID]; ok {
		return lum > base+0.04
	}
	return lum >= 0.72
}

func containsAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func markComplexity(mark pilot.Mark, op pilot.Operation, metrics pilot.MarkMetrics) float64 {
	var score float64
	switch {
	case len(op.DryGrains) > 0:
		score = 0.9 + math.Sqrt(float64(len(op.DryGrains)))*0.30
	case len(op.HatchSlots) > 0:
		score = 1.0 + math.Sqrt(float64(len(op.HatchSlots)))*0.52
	case op.Stroke > 0 || mark.Pressure != nil:
		// Continuous length-proportional weight: ~15px flick -> 0.85, ~150px stroke -> 1.9, ~600px contour -> 3.6.
		score = 0.45 + math.Sqrt(max(metrics.ArcLength, 4))*0.13
	default:
		// Fill/shade weight scales smoothly with linear size sqrt(Area): ~12px star -> 0.85, ~250px fill -> 3.2.
		linearSize := math.Sqrt(max(metrics.Area, 9))
		score = 0.50 + math.Sqrt(linearSize)*0.17
	}
	return clampFloat(score, 0.7, 4.5)
}

func clampFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) || v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func orderPhaseItems(phase string, items []scheduledItem) []scheduledItem {
	// First sort by semantic artistic priority, then layer grouping, then document order.
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b scheduledItem) int {
		pa := semanticPriority(phase, a)
		pb := semanticPriority(phase, b)
		if pa != pb {
			return pa - pb
		}
		if a.layerIdx != b.layerIdx {
			return a.layerIdx - b.layerIdx
		}
		return a.markIdx - b.markIdx
	})

	// For lineart & structure phases, chain strokes within each (semanticPriority, layerID) group
	// using primary-first + nearest-neighbor spatial flow so the pen glides smoothly across adjacent strokes.
	if phase != "structure" && phase != "lineart" {
		return sorted
	}

	out := make([]scheduledItem, 0, len(sorted))
	i := 0
	for i < len(sorted) {
		p := semanticPriority(phase, sorted[i])
		lID := sorted[i].layerID
		j := i + 1
		for j < len(sorted) && semanticPriority(phase, sorted[j]) == p && sorted[j].layerID == lID {
			j++
		}
		group := sorted[i:j]
		if len(group) <= 2 {
			out = append(out, group...)
		} else {
			out = append(out, chainPenFlow(group)...)
		}
		i = j
	}
	return out
}

// chainPenFlow orders sibling strokes by primary long contours first, then greedy
// nearest-neighbor spatial chaining starting from the upper-left-most stroke.
func chainPenFlow(group []scheduledItem) []scheduledItem {
	var primary, detail []scheduledItem
	for _, item := range group {
		if item.isPrimary {
			primary = append(primary, item)
		} else {
			detail = append(detail, item)
		}
	}
	out := make([]scheduledItem, 0, len(group))
	if len(primary) > 0 {
		out = append(out, nearestNeighborChain(primary, nil)...)
	}
	if len(detail) > 0 {
		var anchor *scheduledItem
		if len(out) > 0 {
			last := out[len(out)-1]
			anchor = &last
		}
		out = append(out, nearestNeighborChain(detail, anchor)...)
	}
	return out
}

func nearestNeighborChain(items []scheduledItem, prev *scheduledItem) []scheduledItem {
	n := len(items)
	if n <= 1 {
		return items
	}
	used := make([]bool, n)
	out := make([]scheduledItem, 0, n)

	// Pick initial stroke: nearest to prev if continuing a group, else top-most / upper-left.
	startIdx := 0
	if prev != nil {
		bestDist := math.Inf(1)
		for i, it := range items {
			d := math.Hypot(it.centerX-prev.centerX, it.centerY-prev.centerY)
			if d < bestDist {
				bestDist = d
				startIdx = i
			}
		}
	} else {
		bestScore := math.Inf(1)
		for i, it := range items {
			score := it.centerY + 0.35*it.centerX
			if score < bestScore {
				bestScore = score
				startIdx = i
			}
		}
	}

	cur := startIdx
	used[cur] = true
	out = append(out, items[cur])

	for len(out) < n {
		cx, cy := items[cur].centerX, items[cur].centerY
		bestIdx := -1
		bestDist := math.Inf(1)
		for i, it := range items {
			if used[i] {
				continue
			}
			d := math.Hypot(it.centerX-cx, it.centerY-cy)
			if d < bestDist {
				bestDist = d
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			break
		}
		used[bestIdx] = true
		out = append(out, items[bestIdx])
		cur = bestIdx
	}
	return out
}

func semanticPriority(phase string, item scheduledItem) int {
	id := strings.ToLower(item.markID)
	layer := strings.ToLower(item.layerID + " " + item.layerName)
	combined := id + " " + layer

	switch phase {
	case "structure", "lineart":
		// 1. Face & head silhouette -> 2. Neck & ears -> 3. Eyes/brows/nose/mouth
		// -> 4. Front hair -> 5. Back hair & hairpins -> 6. Garment & collar -> 7. Props -> 8. Background
		if containsAny(id, "brow", "eyebrow") {
			return 28
		}
		if containsAny(id, "eye", "lash", "lid", "iris", "pupil") || containsAny(layer, "eye") {
			return 30
		}
		if containsAny(id, "nose") {
			return 32
		}
		if containsAny(id, "mouth", "lip") {
			return 34
		}
		if containsAny(combined, "face", "head", "jaw", "chin") && !containsAny(id, "hair", "fringe") {
			return 10
		}
		if containsAny(combined, "neck", "ear", "collarbone") && !containsAny(id, "earring", "pendant", "stud", "hook") {
			return 20
		}
		if containsAny(combined, "front-hair", "fringe", "bang", "wisp", "side-lock") {
			return 40
		}
		if containsAny(combined, "hairpin", "pin", "earring", "pendant", "stud", "hook", "pearl", "bun") {
			return 52
		}
		if containsAny(combined, "back-hair", "hair") {
			return 48
		}
		if containsAny(combined, "collar", "ornament", "clasp", "garment", "coat", "haori", "hanfu", "sleeve", "arm", "hand", "wrist", "finger", "palm", "cuff", "obi", "sash", "ribbon", "cloth", "jade") {
			return 60
		}
		if containsAny(combined, "lantern", "tassel", "cord", "prop") {
			return 72
		}
		if containsAny(combined, "branch", "twig", "blossom", "flower", "petal", "moon", "bg", "sky", "backdrop", "halo", "cloud") {
			return 82
		}
		return 65

	case "base_fills":
		// Backdrop/sky wash first -> skin -> back hair -> front hair -> eyes -> garment/arms -> props/botanicals
		if containsAny(combined, "bg-sky", "backdrop", "halo", "sky", "moon", "cloud") {
			return 10
		}
		if containsAny(combined, "face", "neck", "ear", "skin", "hand", "wrist", "finger", "palm") &&
			!containsAny(combined, "eye", "earring", "pendant") &&
			!containsAny(id, "sleeve", "cuff", "cloth", "fabric", "trim") {
			return 20
		}
		if containsAny(combined, "back-hair", "bun") {
			return 30
		}
		if containsAny(combined, "front-hair", "fringe", "hair") {
			return 35
		}
		if containsAny(combined, "eye", "sclera", "iris", "pupil") {
			return 40
		}
		if containsAny(combined, "collar", "garment", "coat", "haori", "hanfu", "sleeve", "arm", "cuff", "obi", "sash", "ribbon", "ornament", "pendant", "hairpin", "jade") {
			return 50
		}
		if containsAny(combined, "lantern", "branch", "blossom", "flower", "petal", "tassel") {
			return 62
		}
		return 55

	case "shadows":
		// Skin shadows/blush -> eye iris depth -> hair shadows -> garment/arm folds -> lantern core -> background depth
		if containsAny(combined, "face", "neck", "ear", "skin", "cheek", "blush", "nose", "mouth", "chin", "freckle", "hand", "wrist", "finger", "palm") &&
			!containsAny(combined, "eye") &&
			!containsAny(id, "sleeve", "cuff", "cloth", "fabric", "trim") {
			return 10
		}
		if containsAny(combined, "eye", "iris", "pupil", "lash") {
			return 20
		}
		if containsAny(combined, "front-hair", "fringe", "back-hair", "hair") {
			return 30
		}
		if containsAny(combined, "collar", "garment", "coat", "haori", "hanfu", "sleeve", "arm", "cuff", "obi", "sash", "ribbon", "pendant", "hairpin") {
			return 40
		}
		if containsAny(combined, "lantern", "branch", "blossom", "flower") {
			return 50
		}
		if containsAny(combined, "bg", "sky", "backdrop", "halo", "mist", "moon") {
			return 60
		}
		return 45

	case "textures":
		if containsAny(combined, "face", "cheek", "blush", "neck", "skin") {
			return 15
		}
		if containsAny(combined, "hair", "fringe") {
			return 25
		}
		if containsAny(combined, "garment", "coat", "haori", "hanfu", "sleeve", "arm", "cuff", "hand", "obi", "collar") {
			return 35
		}
		if containsAny(combined, "lantern", "branch", "blossom") {
			return 45
		}
		return 55

	case "highlights":
		// Eye catchlights first -> skin/lip/hand sheen -> hair sheen -> jewelry/lantern glow -> rim lighting -> floating petals/sparks/atmosphere
		if containsAny(combined, "eye", "catch", "iris", "pupil") {
			return 10
		}
		if containsAny(combined, "face", "cheek", "mouth", "lip", "chin", "nose", "hand", "wrist", "finger", "palm") &&
			!containsAny(combined, "rim") &&
			!containsAny(id, "sleeve", "cuff", "cloth", "fabric") {
			return 20
		}
		if containsAny(combined, "hair", "fringe", "crown", "sheen", "angel") && !containsAny(combined, "rim") {
			return 30
		}
		if containsAny(combined, "hairpin", "pendant", "stud", "earring", "collar", "ornament", "lantern", "glow", "bloom") && !containsAny(combined, "rim") {
			return 40
		}
		if containsAny(combined, "rim") {
			return 50
		}
		if containsAny(combined, "atmosphere", "petal", "spark", "star", "dot", "halo-inset", "bg", "moon") {
			return 60
		}
		return 45
	}
	return 50
}
