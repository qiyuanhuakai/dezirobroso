package timeline

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
)

// ComposeOptions configures automatic artistic choreography for a single revision.
type ComposeOptions struct {
	RevisionID      string
	DurationMS      int64
	IncludeGuides   *bool
	IncludeVariants bool
	GuideOpacity    float64
	HoldFinalMS     int64
	Overlap         float64
	LayerFilter     []string
	Cursor          *CursorConfig
	Explode         *ExplodeConfig
	LayerPanel      *LayerPanelConfig
	GroupVariants   []GroupVariant
	VariantSwaps    map[string][]string
	VariantShows    map[string][]string
	VariantLabels   map[string]string
	VariantOrder    []string
	// PhaseTiming optionally pins step lengths and compresses inconspicuous steps.
	PhaseTiming PhaseTiming
	// MaxConcurrency caps the average number of strokes in flight when DurationMS <= 0
	// (duration derived from the artwork). Zero uses DefaultMaxConcurrency.
	MaxConcurrency float64
}

// PhaseTiming lets callers pin how long each painting step lasts and squeeze
// inconspicuous steps together. The zero value keeps the fully automatic behaviour.
type PhaseTiming struct {
	// Durations pins absolute per-phase durations in milliseconds (phase id -> ms).
	// The special id "reveal" pins the whole reveal window (guide dissolve + final hold).
	Durations map[string]int64
	// Shares pins a phase's share (0, 1] of the drawing budget (phase id -> share).
	Shares map[string]float64
	// Merge compresses groups of adjacent phases into a single stage.
	Merge [][]string
	// AutoCompress detects inconspicuous phases (mostly low-opacity marks) and compresses them.
	AutoCompress bool
	// CompressScale scales the time demand of compressed groups (default DefaultCompressScale).
	CompressScale float64
	// CompressOpacity is the normalized opacity below which a mark counts as inconspicuous.
	CompressOpacity float64
	// CompressRatio is the weight fraction of inconspicuous marks above which a phase is compressed.
	CompressRatio float64
}

const (
	// DefaultCompressScale keeps compressed groups brisk without turning them into a single pop.
	DefaultCompressScale = 0.4
	// DefaultCompressOpacity treats marks below 12% opacity as visually negligible.
	DefaultCompressOpacity = 0.12
	// DefaultCompressRatio compresses a phase once half of its weight is inconspicuous.
	DefaultCompressRatio = 0.5
)

const (
	// DefaultMaxConcurrency caps how many strokes may be in flight at once when the duration
	// is derived from the artwork. 2.5 still read as too fast on a 500-stroke painting;
	// 1.8 keeps every stroke followable without dragging.
	DefaultMaxConcurrency = 1.8
	// MinAutoDurationMS and MaxAutoDurationMS bound content-derived durations.
	MinAutoDurationMS = DefaultDurationMS
	MaxAutoDurationMS = 600_000
)

const revealPhaseID = "reveal"

func knownPhaseIDs() []string {
	ids := make([]string, 0, len(composedPhases))
	for _, spec := range composedPhases {
		ids = append(ids, spec.id)
	}
	if !slices.Contains(ids, revealPhaseID) {
		ids = append(ids, revealPhaseID)
	}
	return ids
}

func isKnownPhase(id string) bool {
	if id == revealPhaseID {
		return true
	}
	for _, spec := range composedPhases {
		if spec.id == id {
			return true
		}
	}
	return false
}

func resolvePhaseTiming(pt PhaseTiming) PhaseTiming {
	if pt.CompressScale <= 0 {
		pt.CompressScale = DefaultCompressScale
	}
	if pt.CompressScale > 1 {
		pt.CompressScale = 1
	}
	if pt.CompressOpacity <= 0 {
		pt.CompressOpacity = DefaultCompressOpacity
	}
	if pt.CompressOpacity > 1 {
		pt.CompressOpacity = 1
	}
	if pt.CompressRatio <= 0 {
		pt.CompressRatio = DefaultCompressRatio
	}
	if pt.CompressRatio > 1 {
		pt.CompressRatio = 1
	}
	return pt
}

// groupKeys returns the canonical "a+b" ids of the declared merge groups, ordered by
// composed phase order, so callers may pin a whole compressed group by its id.
func (pt PhaseTiming) groupKeys() map[string]bool {
	order := make(map[string]int, len(composedPhases))
	for i, spec := range composedPhases {
		order[spec.id] = i
	}
	out := make(map[string]bool, len(pt.Merge))
	for _, group := range pt.Merge {
		ids := slices.Clone(group)
		slices.SortFunc(ids, func(a, b string) int { return order[a] - order[b] })
		out[strings.Join(ids, "+")] = true
	}
	return out
}

func (pt PhaseTiming) validate() error {
	seen := make(map[string]bool, len(composedPhases))
	for gi, group := range pt.Merge {
		if len(group) < 2 {
			return fmt.Errorf("E_SCHEMA: phase merge group %d needs at least 2 phases", gi+1)
		}
		for _, id := range group {
			if !isKnownPhase(id) || id == revealPhaseID {
				return fmt.Errorf("E_SCHEMA: unknown or non-mergeable phase %q in merge group %d (expected one of %s)", id, gi+1, strings.Join(knownPhaseIDs(), ", "))
			}
			if seen[id] {
				return fmt.Errorf("E_SCHEMA: phase %q appears in more than one merge group", id)
			}
			seen[id] = true
		}
	}
	groupKeys := pt.groupKeys()
	for id, ms := range pt.Durations {
		if !isKnownPhase(id) && !groupKeys[id] {
			return fmt.Errorf("E_SCHEMA: unknown phase %q in phase durations (expected one of %s, or a declared -phase-merge group id)", id, strings.Join(knownPhaseIDs(), ", "))
		}
		if ms <= 0 {
			return fmt.Errorf("E_SCHEMA: phase %q duration must be positive, got %dms", id, ms)
		}
	}
	for id, share := range pt.Shares {
		if !isKnownPhase(id) && !groupKeys[id] {
			return fmt.Errorf("E_SCHEMA: unknown phase %q in phase shares (expected one of %s, or a declared -phase-merge group id)", id, strings.Join(knownPhaseIDs(), ", "))
		}
		if id == revealPhaseID {
			return errors.New("E_SCHEMA: phase \"reveal\" only accepts an absolute duration")
		}
		if !(share > 0 && share <= 1) {
			return fmt.Errorf("E_SCHEMA: phase %q share must be in (0, 1], got %v", id, share)
		}
		if _, dup := pt.Durations[id]; dup {
			return fmt.Errorf("E_SCHEMA: phase %q has both a pinned duration and a pinned share", id)
		}
	}
	return nil
}

// markIsInconspicuous reports whether revealing a mark barely changes the picture:
// very low opacity washes/glows (and faint dry-brush stamps) still cost timeline
// events but are almost invisible to viewers, so they are prime compression candidates.
func markIsInconspicuous(mark pilot.Mark, op pilot.Operation, opacityThreshold float64) bool {
	if op.Opacity != nil {
		return float64(*op.Opacity)/65535.0 < opacityThreshold
	}
	if mark.Dry != nil && mark.OverridePath == "" {
		return float64(mark.Dry.Opacity)/65535.0 < opacityThreshold
	}
	return false
}

func phaseInconspicuousRatio(items []scheduledItem) float64 {
	var total, low float64
	for _, it := range items {
		w := max(it.complexity, 0.7)
		total += w
		if it.inconspicuous {
			low += w
		}
	}
	if total <= 0 {
		return 0
	}
	return low / total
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
	{id: StageVariants, label: "差分绘制", weight: 0.10},
	{id: "reveal", label: "隐藏辅助线与成图展示", weight: 0.06},
}

type scheduledItem struct {
	kind           string
	stageID        string
	layerID        string
	layerName      string
	layerIdx       int
	markIdx        int
	markID         string
	guideIndex     *int
	style          pilot.RevealStyle
	easing         string
	complexity     float64
	isPrimary      bool
	centerX        float64
	centerY        float64
	sortOrder      int
	variantGroup   string
	variantName    string
	variantSlotIdx int
	stageRank      int
	// inconspicuous marks barely change the picture when revealed (very low opacity).
	inconspicuous bool
}

// Compose auto-choreographs a single revision into a multi-phase artistic painting timeline:
// guides -> structure -> detail lineart -> base fills -> shadows -> textures -> highlights -> hide guides & final reveal.
func Compose(rev pilot.Revision, projectID string, opts ComposeOptions) (Timeline, error) {
	if len(opts.GroupVariants) > 0 {
		for i, gv := range opts.GroupVariants {
			if strings.TrimSpace(gv.Name) == "" {
				return Timeline{}, fmt.Errorf("E_SCHEMA: group_variants[%d] requires name", i)
			}
			if len(gv.ShowGroups) == 0 {
				return Timeline{}, fmt.Errorf("E_SCHEMA: group_variants[%d] (%q) requires at least one show_groups entry", i, gv.Name)
			}
		}
		var gvSwaps map[string][]string
		var gvShows map[string][]string
		var gvLabels map[string]string
		var gvOrder []string
		rev, gvSwaps, gvShows, gvLabels, gvOrder = applyGroupVariantsToRevision(rev, opts.GroupVariants)
		opts.IncludeVariants = true
		mergedSwaps := cloneVariantSwaps(opts.VariantSwaps)
		if len(gvSwaps) > 0 {
			if mergedSwaps == nil {
				mergedSwaps = make(map[string][]string, len(gvSwaps))
			}
			for k, v := range gvSwaps {
				mergedSwaps[k] = append(mergedSwaps[k], v...)
			}
		}
		opts.VariantSwaps = mergedSwaps
		mergedShows := cloneVariantSwaps(opts.VariantShows)
		if len(gvShows) > 0 {
			if mergedShows == nil {
				mergedShows = make(map[string][]string, len(gvShows))
			}
			for k, v := range gvShows {
				mergedShows[k] = append(mergedShows[k], v...)
			}
		}
		opts.VariantShows = mergedShows
		mergedLabels := cloneStringMap(opts.VariantLabels)
		if len(gvLabels) > 0 {
			if mergedLabels == nil {
				mergedLabels = make(map[string]string, len(gvLabels))
			}
			for k, v := range gvLabels {
				if _, exists := mergedLabels[k]; !exists {
					mergedLabels[k] = v
				}
			}
		}
		opts.VariantLabels = mergedLabels
		if len(opts.VariantOrder) == 0 {
			opts.VariantOrder = gvOrder
		} else {
			combined := make([]string, 0, len(gvOrder)+len(opts.VariantOrder))
			combined = append(combined, gvOrder...)
			for _, name := range opts.VariantOrder {
				if !slices.Contains(combined, name) {
					combined = append(combined, name)
				}
			}
			opts.VariantOrder = combined
		}
	}
	if err := validateRevisionLayers(rev, opts.LayerFilter); err != nil {
		return Timeline{}, err
	}
	timing := resolvePhaseTiming(opts.PhaseTiming)
	if err := timing.validate(); err != nil {
		return Timeline{}, err
	}

	// A non-positive duration means "derive it from the artwork": every stroke keeps its
	// readable window and each stage is sized so at most MaxConcurrency strokes overlap.
	// A pinned duration keeps the historical behaviour of squeezing the artwork into a budget.
	autoDuration := opts.DurationMS <= 0
	if autoDuration && len(timing.Shares) > 0 {
		return Timeline{}, errors.New("E_SCHEMA: percentage phase durations need an explicit duration (a content-derived duration cannot honour shares)")
	}
	maxConcurrency := opts.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = DefaultMaxConcurrency
	}
	if maxConcurrency < 1 {
		maxConcurrency = 1
	}
	totalDuration := opts.DurationMS
	holdFinal := opts.HoldFinalMS
	if !autoDuration {
		holdFinal = resolveHoldFinalMS(holdFinal, totalDuration)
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
	variantSlotOrder := make(map[string]int)
	nextVariantSlot := 0
	for _, name := range opts.VariantOrder {
		if name == "" {
			continue
		}
		if _, exists := variantSlotOrder[name]; !exists {
			variantSlotOrder[name] = nextVariantSlot
			nextVariantSlot++
		}
	}
	frozenIdx := 0
	for layerIdx, layer := range rev.Layers {
		groupHidden := rev.IsGroupHidden(layer.Group)
		allowed := layerAllowed(layer, filter) && !groupHidden
		isVariantLayer := false
		if !allowed && opts.IncludeVariants && layer.Alternate && !layer.ReferenceOnly && !layer.Hidden && !groupHidden && (len(filter) == 0 || filter[layer.ID]) {
			isVariantLayer = true
		}
		var slotKey string
		var slotIdx int
		if isVariantLayer {
			slotKey = layer.VariantName
			if slotKey == "" {
				slotKey = layer.ID
			}
			var exists bool
			slotIdx, exists = variantSlotOrder[slotKey]
			if !exists {
				slotIdx = nextVariantSlot
				variantSlotOrder[slotKey] = slotIdx
				nextVariantSlot++
			}
		}
		for markIdx, mark := range layer.Marks {
			op := rev.Frozen[frozenIdx]
			frozenIdx++
			if !allowed && !isVariantLayer {
				continue
			}
			metrics, _ := pilot.MeasureOperation(mark, op)
			phase, style, easing := classifyMark(rev, layer, mark, op, metrics, layerBaseLum, shapeBaseLum)
			complexity := markComplexity(mark, op, metrics)
			cx := float64(metrics.Bounds.Min.X+metrics.Bounds.Max.X) * 0.5
			cy := float64(metrics.Bounds.Min.Y+metrics.Bounds.Max.Y) * 0.5
			if isVariantLayer {
				stageRank := 2
				switch phase {
				case "guides", "structure", "lineart":
					stageRank = 0
				case "base_fills":
					stageRank = 1
				case "shadows", "textures":
					stageRank = 2
				case "highlights":
					stageRank = 3
				}
				buckets[StageVariants] = append(buckets[StageVariants], scheduledItem{
					kind:           EventMarkDraw,
					stageID:        StageVariants,
					layerID:        layer.ID,
					layerName:      layer.Name,
					layerIdx:       layerIdx,
					markIdx:        markIdx,
					markID:         mark.ID,
					style:          style,
					easing:         easing,
					complexity:     complexity,
					isPrimary:      mark.Source != "" || metrics.ArcLength >= float64(max(rev.Width, rev.Height))*0.28,
					centerX:        cx,
					centerY:        cy,
					sortOrder:      layerIdx*10000 + markIdx,
					variantGroup:   layer.VariantGroup,
					variantName:    slotKey,
					variantSlotIdx: slotIdx,
					stageRank:      stageRank,
					inconspicuous:  markIsInconspicuous(mark, op, timing.CompressOpacity),
				})
				continue
			}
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

				inconspicuous: markIsInconspicuous(mark, op, timing.CompressOpacity),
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
	if items := buckets[StageVariants]; len(items) > 1 {
		// Group alternate pose layers cleanly by variant slot (e.g. outfit:petal -> outfit:summer),
		// drawing Lineart -> Flat Base -> 3D Shading -> Highlights top-to-bottom inside each slot.
		slices.SortStableFunc(items, func(a, b scheduledItem) int {
			if a.variantSlotIdx != b.variantSlotIdx {
				return a.variantSlotIdx - b.variantSlotIdx
			}
			if a.stageRank != b.stageRank {
				return a.stageRank - b.stageRank
			}
			if math.Abs(a.centerY-b.centerY) > 12 {
				if a.centerY < b.centerY {
					return -1
				}
				return 1
			}
			if a.layerIdx != b.layerIdx {
				return a.layerIdx - b.layerIdx
			}
			return a.markIdx - b.markIdx
		})
		buckets[StageVariants] = items
	}

	// Build the active phase list and scheduling groups first: a content-derived duration
	// needs the grouped stroke inventory before it can size the timeline.
	var drawPhases []phaseSpec
	for _, spec := range composedPhases {
		if spec.id == revealPhaseID {
			continue
		}
		if len(buckets[spec.id]) > 0 {
			drawPhases = append(drawPhases, spec)
		}
	}

	groups, err := resolvePhaseGroups(drawPhases, buckets, timing)
	if err != nil {
		return Timeline{}, err
	}

	var paintBudget, guideHideMS, drawBudget int64
	var phaseDurations []int64
	if autoDuration {
		// Size every stage from its own strokes: no stage is starved to pay for another.
		consumed := make(map[string]bool, len(timing.Durations))
		for i := range groups {
			fixed, err := resolveGroupFixedMS(&groups[i], timing, 0, consumed)
			if err != nil {
				return Timeline{}, err
			}
			groups[i].fixedMS = fixed
		}
		for id := range timing.Durations {
			if id != revealPhaseID && !consumed[id] {
				return Timeline{}, fmt.Errorf("E_SCHEMA: phase %q has no events in this revision and cannot be pinned", id)
			}
		}
		phaseDurations = autoGroupDurations(groups, overlap, timing, maxConcurrency)
		drawBudget = 0
		for _, d := range phaseDurations {
			drawBudget += d
		}
		guideHideMS = guideHideDuration(drawBudget, includeGuides)
		if revealMS := timing.Durations[revealPhaseID]; revealMS > 0 {
			holdFinal = max(revealMS-guideHideMS, 0)
		} else {
			holdFinal = resolveHoldFinalMS(holdFinal, drawBudget+guideHideMS)
		}
		paintBudget = drawBudget + guideHideMS
		totalDuration = paintBudget + holdFinal
		if totalDuration > MaxAutoDurationMS {
			// Too much artwork for one film: scale every stage down proportionally and let the
			// reported per-stage concurrency show that the pace is now above the target.
			scale := float64(MaxAutoDurationMS) / float64(totalDuration)
			drawBudget = 0
			for i := range phaseDurations {
				phaseDurations[i] = max(int64(math.Round(float64(phaseDurations[i])*scale)), 1)
				drawBudget += phaseDurations[i]
			}
			paintBudget = drawBudget + guideHideMS
			totalDuration = min(paintBudget+holdFinal, MaxAutoDurationMS)
		}
		totalDuration = roundUpSecond(totalDuration)
		if totalDuration < MinAutoDurationMS {
			totalDuration = MinAutoDurationMS
		}
	} else {
		// Pinned duration: allocate time adaptively by blending artistic base weight (35%)
		// with stroke density demand (65%).
		paintBudget = max(totalDuration-holdFinal, 0)
		guideHideMS = guideHideDuration(paintBudget, includeGuides)
		if revealMS := timing.Durations[revealPhaseID]; revealMS > 0 {
			// A pinned reveal window covers both the guide dissolve and the final hold.
			for range 4 {
				holdFinal = max(revealMS-guideHideMS, 0)
				paintBudget = max(totalDuration-holdFinal, 0)
				guideHideMS = guideHideDuration(paintBudget, includeGuides)
			}
		}
		drawBudget = max(paintBudget-guideHideMS, 0)
		consumed := make(map[string]bool, len(timing.Durations)+len(timing.Shares))
		for i := range groups {
			fixed, err := resolveGroupFixedMS(&groups[i], timing, drawBudget, consumed)
			if err != nil {
				return Timeline{}, err
			}
			groups[i].fixedMS = fixed
		}
		for id := range timing.Durations {
			if id != revealPhaseID && !consumed[id] {
				return Timeline{}, fmt.Errorf("E_SCHEMA: phase %q has no events in this revision and cannot be pinned", id)
			}
		}
		for id := range timing.Shares {
			if !consumed[id] {
				return Timeline{}, fmt.Errorf("E_SCHEMA: phase %q has no events in this revision and cannot be pinned", id)
			}
		}
		phaseDurations, err = allocateGroupDurations(groups, buckets, drawBudget, timing)
		if err != nil {
			return Timeline{}, err
		}
	}

	tl := Timeline{
		Format:          Format,
		Mode:            ModeComposed,
		ProjectID:       projectID,
		SourceRevision:  rev.ID,
		Canvas:          [2]int{rev.Width, rev.Height},
		TotalDurationMS: totalDuration,
		IncludeGuides:   includeGuides,
		IncludeVariants: opts.IncludeVariants,
		GuideOpacity:    guideOpacity,
		GuideColor:      DefaultGuideColor,
		HoldFinalMS:     holdFinal,
		GroupVariants:   cloneGroupVariants(opts.GroupVariants),
		VariantSwaps:    cloneVariantSwaps(opts.VariantSwaps),
		VariantShows:    cloneVariantSwaps(opts.VariantShows),
		VariantLabels:   cloneStringMap(opts.VariantLabels),
	}

	var cursorMS int64
	eventNum := 0
	nextEventID := func(prefix string) string {
		eventNum++
		return fmt.Sprintf("ev-%04d-%s", eventNum, prefix)
	}

	for i, g := range groups {
		phaseStart := cursorMS
		phaseEnd := min(drawBudget, phaseStart+phaseDurations[i])
		if phaseEnd < phaseStart {
			phaseEnd = phaseStart
		}

		items := g.items
		isGuides := len(g.members) == 1 && g.members[0].id == "guides"
		isVariants := len(g.members) == 1 && g.members[0].id == StageVariants
		phaseOverlap := overlap
		if isGuides || len(items) <= 1 {
			phaseOverlap = min(phaseOverlap, 0.08)
		}
		allowFloor := !isGuides && phaseOverlap > 0
		var scheduled []scheduledWindow
		if isVariants {
			scheduled = scheduleVariantSlots(items, phaseStart, phaseEnd, phaseOverlap, allowFloor)
		} else {
			scheduled = scheduleItemsRhythmic(items, phaseStart, phaseEnd, phaseOverlap, allowFloor)
		}
		for _, sc := range scheduled {
			ev := TimelineEvent{
				ID:           nextEventID(g.id),
				Kind:         sc.item.kind,
				StageID:      g.id,
				RevisionID:   rev.ID,
				LayerID:      sc.item.layerID,
				VariantGroup: sc.item.variantGroup,
				VariantName:  sc.item.variantName,
				MarkID:       sc.item.markID,
				GuideIndex:   sc.item.guideIndex,
				StartMS:      sc.startMS,
				EndMS:        sc.endMS,
				Easing:       sc.item.easing,
				RevealStyle:  sc.item.style,
			}
			tl.Events = append(tl.Events, ev)
		}
		tl.Stages = append(tl.Stages, TimelineStage{
			ID:      g.id,
			Label:   g.label,
			StartMS: phaseStart,
			EndMS:   phaseEnd,
		})
		cursorMS = phaseEnd
	}

	if includeGuides {
		hideStart := cursorMS
		hideEnd := min(paintBudget, hideStart+guideHideMS)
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

	// The final hold absorbs any slack left over by pinned phase durations.
	tl.HoldFinalMS = max(totalDuration-cursorMS-guideHideMS, 0)

	if opts.Cursor != nil {
		if err := ApplyCursor(&tl, opts.Cursor); err != nil {
			return Timeline{}, err
		}
	}

	if opts.Explode != nil {
		if err := ApplyExplode(&tl, opts.Explode); err != nil {
			return Timeline{}, err
		}
	}
	if opts.LayerPanel != nil {
		if err := ApplyLayerPanel(&tl, opts.LayerPanel); err != nil {
			return Timeline{}, err
		}
	}

	return tl, tl.Validate()
}

func cloneVariantSwaps(src map[string][]string) map[string][]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string][]string, len(src))
	for k, v := range src {
		if len(v) > 0 {
			out[k] = slices.Clone(v)
		}
	}
	return out
}

func cloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// scheduleVariantSlots splits the variants stage across distinct pose slots (e.g. wave -> fist),
// reserving a brief pose-showcase hold (~700ms) at the end of each slot before swapping to the next.
func scheduleVariantSlots(items []scheduledItem, startMS, endMS int64, overlap float64, allowFloor bool) []scheduledWindow {
	if len(items) == 0 {
		return nil
	}
	type slotBucket struct {
		items  []scheduledItem
		weight float64
	}
	var slots []slotBucket
	for _, it := range items {
		if len(slots) == 0 || slots[len(slots)-1].items[0].variantSlotIdx != it.variantSlotIdx {
			slots = append(slots, slotBucket{})
		}
		b := &slots[len(slots)-1]
		b.items = append(b.items, it)
		b.weight += max(it.complexity, 0.7)
	}
	totalSpan := max(endMS-startMS, 0)
	totalWeight := 0.0
	for _, s := range slots {
		totalWeight += s.weight
	}
	if totalWeight <= 0 {
		totalWeight = 1
	}

	out := make([]scheduledWindow, 0, len(items))
	cursor := startMS
	for i, s := range slots {
		var slotEnd int64
		if i == len(slots)-1 {
			slotEnd = endMS
		} else {
			// Blend equal slot share (35%) with complexity share (65%) so every pose gets screen time.
			share := 0.35/float64(len(slots)) + 0.65*(s.weight/totalWeight)
			dur := max(int64(math.Round(float64(totalSpan)*share)), 1)
			slotEnd = min(endMS, cursor+dur)
		}
		slotSpan := max(slotEnd-cursor, 0)
		var baseHold int64 = 750
		if strings.HasPrefix(s.items[0].variantName, "outfit:") {
			baseHold = 2000
		}
		poseHold := min(baseHold, slotSpan/4)
		drawEnd := max(cursor, slotEnd-poseHold)
		out = append(out, scheduleItemsRhythmic(s.items, cursor, drawEnd, overlap, allowFloor)...)
		cursor = slotEnd
	}
	return out
}

type scheduledWindow struct {
	item    scheduledItem
	startMS int64
	endMS   int64
}

// guideHideDuration returns the crisp guide dissolve length (~2% of the paint budget,
// clamped to 400..700ms) instead of a multi-second stall.
func guideHideDuration(paintBudget int64, includeGuides bool) int64 {
	if !includeGuides || paintBudget <= 0 {
		return 0
	}
	hide := int64(math.Round(float64(paintBudget) * 0.02))
	if hide < 400 {
		hide = 400
	}
	if hide > 700 {
		hide = 700
	}
	if maxHide := paintBudget / 4; maxHide > 0 && hide > maxHide {
		hide = maxHide
	}
	return hide
}

// phaseGroup is one scheduling unit: a single composed phase, or several adjacent phases
// compressed into a single stage.
type phaseGroup struct {
	id         string
	label      string
	members    []phaseSpec
	items      []scheduledItem
	compressed bool
	fixedMS    int64 // > 0 when the caller pinned this group's length
}

// resolvePhaseGroups turns the active phases into scheduling groups, honouring explicit
// merge groups and (optionally) auto-compressing runs of inconspicuous phases.
func resolvePhaseGroups(drawPhases []phaseSpec, buckets map[string][]scheduledItem, pt PhaseTiming) ([]phaseGroup, error) {
	pos := make(map[string]int, len(drawPhases))
	byID := make(map[string]phaseSpec, len(drawPhases))
	for i, spec := range drawPhases {
		pos[spec.id] = i
		byID[spec.id] = spec
	}

	claimed := make(map[string]int, len(drawPhases))
	explicit := make([][]string, len(pt.Merge))
	for gi, group := range pt.Merge {
		idxs := make([]int, 0, len(group))
		for _, id := range group {
			p, ok := pos[id]
			if !ok {
				return nil, fmt.Errorf("E_SCHEMA: phase %q has no events in this revision and cannot be merged", id)
			}
			idxs = append(idxs, p)
		}
		slices.Sort(idxs)
		for i := 1; i < len(idxs); i++ {
			if idxs[i] != idxs[i-1]+1 {
				return nil, fmt.Errorf("E_SCHEMA: merge group %v must contain adjacent phases in composed order", group)
			}
		}
		ids := make([]string, len(idxs))
		for i, p := range idxs {
			ids[i] = drawPhases[p].id
			claimed[ids[i]] = gi
		}
		explicit[gi] = ids
	}

	emitted := make([]bool, len(pt.Merge))
	groups := make([]phaseGroup, 0, len(drawPhases))
	for i := 0; i < len(drawPhases); i++ {
		spec := drawPhases[i]
		if gi, ok := claimed[spec.id]; ok {
			if emitted[gi] {
				continue
			}
			emitted[gi] = true
			groups = append(groups, newPhaseGroup(byID, explicit[gi], buckets, true))
			continue
		}
		if pt.AutoCompress && phaseInconspicuousRatio(buckets[spec.id]) >= pt.CompressRatio {
			run := []string{spec.id}
			for j := i + 1; j < len(drawPhases); j++ {
				next := drawPhases[j]
				if _, ok := claimed[next.id]; ok {
					break
				}
				if phaseInconspicuousRatio(buckets[next.id]) < pt.CompressRatio {
					break
				}
				run = append(run, next.id)
				i = j
			}
			groups = append(groups, newPhaseGroup(byID, run, buckets, true))
			continue
		}
		groups = append(groups, newPhaseGroup(byID, []string{spec.id}, buckets, false))
	}
	return groups, nil
}

func newPhaseGroup(byID map[string]phaseSpec, ids []string, buckets map[string][]scheduledItem, compressed bool) phaseGroup {
	g := phaseGroup{compressed: compressed}
	labels := make([]string, 0, len(ids))
	for _, id := range ids {
		spec := byID[id]
		g.members = append(g.members, spec)
		g.items = append(g.items, buckets[id]...)
		labels = append(labels, spec.label)
	}
	g.id = strings.Join(ids, "+")
	g.label = strings.Join(labels, " + ")
	return g
}

// resolveGroupFixedMS resolves a pinned length for one group. Either the group id
// (e.g. "textures+highlights") or any member phase id may be used as the key; pinning
// more than one of them is ambiguous and rejected.
func resolveGroupFixedMS(g *phaseGroup, pt PhaseTiming, drawBudget int64, consumed map[string]bool) (int64, error) {
	keys := make([]string, 0, len(g.members)+1)
	keys = append(keys, g.id)
	for _, m := range g.members {
		if m.id != g.id {
			keys = append(keys, m.id)
		}
	}
	var hits []string
	for _, k := range keys {
		if _, ok := pt.Durations[k]; ok {
			hits = append(hits, k)
		}
		if _, ok := pt.Shares[k]; ok {
			hits = append(hits, k)
		}
	}
	if len(hits) == 0 {
		return 0, nil
	}
	if len(hits) > 1 {
		return 0, fmt.Errorf("E_SCHEMA: phase group %q has conflicting pinned lengths (%s); pin only one key", g.id, strings.Join(hits, ", "))
	}
	key := hits[0]
	consumed[key] = true
	if ms, ok := pt.Durations[key]; ok {
		return ms, nil
	}
	return max(int64(math.Round(float64(drawBudget)*pt.Shares[key])), 1), nil
}

func phaseDemand(id string, items []scheduledItem) float64 {
	var wSum float64
	for _, it := range items {
		wSum += max(it.complexity, 0.7)
	}
	avgW := wSum / float64(max(len(items), 1))
	d := math.Pow(float64(len(items)), 0.85) * math.Pow(avgW, 0.35)
	if id == "guides" {
		// Construction guides should feel brisk and architectural.
		d *= 0.55
	}
	return d
}

// allocateGroupDurations honours pinned group lengths first, then splits the remaining budget
// across unpinned groups by blending each group's artistic base weight (35%) with its
// stroke-density demand (65%), clamped to sensible bounds so dense lineart never rushes into
// a blur and sparse steps never drag. Compressed groups have their demand scaled down.
func allocateGroupDurations(groups []phaseGroup, buckets map[string][]scheduledItem, drawBudget int64, pt PhaseTiming) ([]int64, error) {
	n := len(groups)
	if n == 0 {
		return nil, nil
	}
	durs := make([]int64, n)
	if drawBudget <= 0 {
		for _, g := range groups {
			if g.fixedMS > 0 {
				return nil, fmt.Errorf("E_SCHEMA: phase %q is pinned to %dms but the drawing budget is 0ms", g.id, g.fixedMS)
			}
		}
		return durs, nil
	}

	var fixedSum int64
	var pool []int
	for i, g := range groups {
		if g.fixedMS > 0 {
			durs[i] = g.fixedMS
			fixedSum += g.fixedMS
			continue
		}
		pool = append(pool, i)
	}
	if fixedSum > drawBudget {
		return nil, fmt.Errorf("E_SCHEMA: pinned phase durations (%dms) exceed the drawing budget (%dms); raise -duration or shorten pinned phases", fixedSum, drawBudget)
	}
	remaining := drawBudget - fixedSum
	if len(pool) == 0 {
		return durs, nil
	}
	if len(pool) == 1 {
		durs[pool[0]] = remaining
		return durs, nil
	}

	baseSum := 0.0
	demands := make([]float64, len(pool))
	demandSum := 0.0
	for k, gi := range pool {
		g := groups[gi]
		w := 0.0
		d := 0.0
		for _, m := range g.members {
			w += m.weight
			d += phaseDemand(m.id, buckets[m.id])
		}
		if g.compressed {
			d *= pt.CompressScale
		}
		baseSum += w
		demands[k] = d
		demandSum += d
	}
	if baseSum <= 0 {
		baseSum = 1
	}
	if demandSum <= 0 {
		demandSum = 1
	}

	shares := make([]float64, len(pool))
	for k, gi := range pool {
		g := groups[gi]
		w := 0.0
		for _, m := range g.members {
			w += m.weight
		}
		shares[k] = 0.35*(w/baseSum) + 0.65*(demands[k]/demandSum)
	}

	// Apply gentle artistic guardrails to single-phase groups when 3+ groups compete,
	// then renormalize cleanly.
	if len(pool) >= 3 {
		for pass := 0; pass < 2; pass++ {
			sum := 0.0
			for k, gi := range pool {
				g := groups[gi]
				if len(g.members) == 1 {
					switch g.members[0].id {
					case "guides":
						shares[k] = clampFloat(shares[k], 0.04, 0.075)
					case "structure":
						shares[k] = clampFloat(shares[k], 0.12, 0.24)
					case "lineart":
						shares[k] = clampFloat(shares[k], 0.06, 0.34)
					case "textures":
						shares[k] = clampFloat(shares[k], 0.04, 0.16)
					}
				}
				sum += shares[k]
			}
			if sum > 0 {
				for k := range shares {
					shares[k] /= sum
				}
			}
		}
	}

	var assigned int64
	for k, gi := range pool {
		if k == len(pool)-1 {
			durs[gi] = max(remaining-assigned, 0)
			continue
		}
		d := max(int64(math.Round(float64(remaining)*shares[k])), 1)
		if assigned+d > remaining {
			d = max(remaining-assigned, 0)
		}
		durs[gi] = d
		assigned += d
	}
	return durs, nil
}

// resolveHoldFinalMS normalizes the final reveal hold against the available budget.
func resolveHoldFinalMS(holdFinal, total int64) int64 {
	switch {
	case holdFinal < 0:
		return 0
	case holdFinal == 0:
		return min(DefaultHoldFinalMS, total/8)
	case holdFinal > total/2:
		return total / 2
	}
	return holdFinal
}

// roundUpSecond rounds a duration up to a whole second so reports stay readable.
func roundUpSecond(ms int64) int64 {
	if ms <= 0 {
		return ms
	}
	return ((ms + 999) / 1000) * 1000
}

// strokeFloorMS is the visible window a stroke needs to read clearly, scaled by its
// complexity weight: tiny flicks ~160ms, medium strokes ~260-360ms, long sweeping
// hero contours up to ~680ms.
func strokeFloorMS(weight float64) float64 {
	wNorm := clampFloat((weight-0.7)/(4.5-0.7), 0, 1)
	return 160.0 + 520.0*math.Pow(wNorm, 1.15)
}

// denseFloorCapMS is the window a crowded stage can still guarantee per stroke.
func denseFloorCapMS(weight float64) float64 {
	wNorm := clampFloat((weight-0.7)/(4.5-0.7), 0, 1)
	return 165.0 + 185.0*wNorm
}

// autoGroupDurations sizes each group from its own strokes so every stroke keeps its
// readable window at the requested concurrency, instead of squeezing stages into a
// pinned total. Pinned group lengths still win.
func autoGroupDurations(groups []phaseGroup, overlap float64, pt PhaseTiming, maxConcurrency float64) []int64 {
	out := make([]int64, len(groups))
	for i, g := range groups {
		if g.fixedMS > 0 {
			out[i] = g.fixedMS
			continue
		}
		need := groupReadableMS(g, overlap, maxConcurrency)
		if g.compressed {
			need = int64(math.Round(float64(need) * pt.CompressScale))
		}
		out[i] = max(need, 1)
	}
	return out
}

// groupReadableMS is the wall time a group needs so its strokes stay legible: the summed
// stroke windows divided by the concurrency the scheduler can sustain.
func groupReadableMS(g phaseGroup, overlap float64, maxConcurrency float64) int64 {
	isGuides := len(g.members) == 1 && g.members[0].id == "guides"
	isVariants := len(g.members) == 1 && g.members[0].id == StageVariants
	var strokeSum float64
	for _, it := range g.items {
		if isGuides {
			// Construction guides stay brisk and architectural: they get the crowded-stage
			// window, not the generous hero-contour glide.
			strokeSum += denseFloorCapMS(max(it.complexity, 0.7))
			continue
		}
		strokeSum += strokeFloorMS(max(it.complexity, 0.7))
	}
	phaseOverlap := overlap
	if isGuides || len(g.items) <= 1 {
		phaseOverlap = min(phaseOverlap, 0.08)
	}
	var wall float64
	if !isGuides && phaseOverlap > 0 {
		wall = strokeSum / maxConcurrency
	} else {
		// Strictly sequential scheduling keeps one stroke in flight minus the small overlap.
		wall = strokeSum * (1 - phaseOverlap)
	}
	if isVariants {
		wall += 700 * float64(variantSlotCount(g.items))
	}
	return int64(math.Ceil(wall))
}

func variantSlotCount(items []scheduledItem) int {
	n := 0
	for i, it := range items {
		if i == 0 || items[i-1].variantSlotIdx != it.variantSlotIdx {
			n++
		}
	}
	return n
}

// StagePace reports how crowded a stage is. Concurrency is the average number of strokes
// in flight (summed stroke windows divided by the stage span); above DefaultMaxConcurrency
// a stage reads as a blur and wants a longer duration.
type StagePace struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	StartMS     int64   `json:"start_ms"`
	EndMS       int64   `json:"end_ms"`
	DurationMS  int64   `json:"duration_ms"`
	Events      int     `json:"events"`
	StrokeMS    int64   `json:"stroke_ms"`
	Concurrency float64 `json:"concurrency"`
}

// StagePaces summarizes per-stage pacing so callers can see which stage is too dense.
func (tl Timeline) StagePaces() []StagePace {
	events := make(map[string]int, len(tl.Stages))
	stroke := make(map[string]int64, len(tl.Stages))
	for _, ev := range tl.Events {
		events[ev.StageID]++
		if d := ev.EndMS - ev.StartMS; d > 0 {
			stroke[ev.StageID] += d
		}
	}
	out := make([]StagePace, 0, len(tl.Stages))
	for _, st := range tl.Stages {
		dur := st.EndMS - st.StartMS
		pace := StagePace{
			ID: st.ID, Label: st.Label, StartMS: st.StartMS, EndMS: st.EndMS,
			DurationMS: dur, Events: events[st.ID], StrokeMS: stroke[st.ID],
		}
		if dur > 0 {
			pace.Concurrency = float64(stroke[st.ID]) / float64(dur)
		}
		out = append(out, pace)
	}
	return out
}
func scheduleItems(items []scheduledItem, startMS, endMS int64, overlap float64) []scheduledWindow {
	return scheduleItemsRhythmic(items, startMS, endMS, overlap, false)
}

// scheduleItemsRhythmic schedules items inside [startMS, endMS] with durations proportional to each
// mark's physical complexity. When allowFloor is true (normal artistic overlap mode), marks receive
// a complexity-scaled minimum visible floor (tiny details ~160-250ms, medium contours ~260-360ms,
// long sweeping hero contours ~380-680ms) with bounded concurrency so phrasing stays readable and musical.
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
			// Complexity-proportional visible glide floor:
			// tiny flicks/details ~160-240ms, medium strokes ~260-360ms, long sweeping contours ~380-680ms.
			// Bound expansion proportionally to baseDur so dense stages keep clean concurrency while
			// generous stages let hero contours glide visibly across many frames.
			floorMS := strokeFloorMS(weights[i])
			maxAllowed := max(baseDur*4.0, denseFloorCapMS(weights[i]))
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
		if !layerAllowed(layer, filter) || rev.IsGroupHidden(layer.Group) {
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
	combined := idLower + " " + layerLower
	idToks := semanticTokens(idLower)
	combToks := semanticTokens(combined)

	maxDim := max(metrics.Bounds.Dx(), metrics.Bounds.Dy())
	isTiny := maxDim > 0 && maxDim <= 14
	isSoft := op.Opacity != nil && *op.Opacity < 38000
	isStroked := op.Stroke > 0 || (mark.Pressure != nil && mark.OverridePath == "")
	isSmallOrnament := hasWord(idToks, "star", "spark", "blossom", "flower", "dot", "gleam", "ornament", "glint", "stud", "catch", "catchlight") ||
		isFloralPetal(idToks)

	switch mark.Stage {
	case pilot.Lineart:
		phase = classifyLineartPhase(rev, idToks, combToks, combined, mark, metrics)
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
		isHighlight := isHighlightMark(idLower, layerLower, idToks, mark, layer.ID, layerBaseLum, shapeBaseLum)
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
		if isSoft || hasWord(idToks, "blush", "cheek", "freckle") {
			return phase, pilot.RevealFade, EasingEaseInOut
		}
		if hasWord(idToks, "halo", "glow", "bloom", "moon", "orb") || isRadialCandidate(idLower, layerLower, metrics) {
			return phase, pilot.RevealRadial, EasingEaseInOut
		}
		return phase, pilot.RevealWipe, EasingEaseInOut
	}
}

// classifyLineartPhase splits lineart cleanly into two artistic passes:
//   - "structure": focal head/face, ears/brows/eyes/nose/mouth, neck/chest/torso, front/framing hair,
//     and core figure silhouette (bodice, hands, arms, legs) — drawn FIRST.
//   - "lineart": back hair, layered sleeves/cuffs/skirts/train/ribbons, ornaments/corsage/hairpins,
//     footwear/shoes/outsoles, and props/background — drawn SECOND.
func classifyLineartPhase(
	rev pilot.Revision,
	idToks, combToks []string,
	combined string,
	mark pilot.Mark,
	metrics pilot.MarkMetrics,
) string {
	// 1. Secondary / outer passes ALWAYS stay in "lineart" (never pull shoes, back hair, ruffles,
	//    ornaments, or background ahead of the face & figure!).
	if isBgOrPropSemantic(combToks, combined) ||
		isFootwearSemantic(combToks) ||
		isOrnamentSemantic(combToks) ||
		isGarmentLayerSemantic(combToks, idToks, combined) ||
		isBackHairSemantic(combToks, combined) {
		return "lineart"
	}

	// 2. Focal portrait head/features, front hair, and core figure ALWAYS enter "structure".
	if isFaceHeadSemantic(combToks) ||
		isFacialFeatureSemantic(combToks) ||
		isNeckChestTorsoSemantic(combToks) ||
		isFrontHairSemantic(combToks, combined) ||
		isCoreFigureSemantic(combToks) {
		return "structure"
	}

	// 3. Fallback for unnamed/abstract artwork: major silhouette contours go to "structure".
	majorThresholdW := max(rev.Width/4, 64)
	majorThresholdH := max(rev.Height/4, 64)
	if mark.Source != "" || metrics.Bounds.Dx() >= majorThresholdW || metrics.Bounds.Dy() >= majorThresholdH {
		return "structure"
	}
	return "lineart"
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
	idToks []string,
	mark pilot.Mark,
	layerID string,
	layerBaseLum map[string]float64,
	shapeBaseLum map[string]float64,
) bool {
	hasShadowWord := containsAny(idLower, "shadow", "shade", "dark", "fold", "crease", "occlusion", "cast", "core", "blush", "cheek", "freckle", "depth", "mist", "under")
	hasHighlightWord := hasWord(idToks, "highlight", "rim", "spark", "gleam", "glow", "shine", "catch", "catchlight", "star", "light", "bloom", "spec", "specular", "dot", "glint", "sheen", "bounce", "stud") ||
		containsAny(idLower, "halo-inset") ||
		isFloralPetal(idToks)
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

func semanticTokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
}

func hasWord(tokens []string, words ...string) bool {
	for _, t := range tokens {
		for _, w := range words {
			if t == w || t == w+"s" || t == w+"es" {
				return true
			}
		}
	}
	return false
}

// isFloralPetal reports whether "petal" appears as a floral ornament rather than a
// costume/project prefix on a body, garment, or shoe part (e.g. "petal-leg-left", "petal-shoe-left").
func isFloralPetal(tokens []string) bool {
	if !hasWord(tokens, "petal") {
		return false
	}
	if hasWord(tokens, "leg", "hand", "arm", "wrist", "finger", "palm", "shoe", "outsole", "boot", "sock",
		"skirt", "sleeve", "cuff", "dress", "bodice", "train", "body", "face", "head", "hair", "neck", "chest", "torso") {
		return false
	}
	return true
}

func isFaceHeadSemantic(toks []string) bool {
	return hasWord(toks, "face", "head", "jaw", "chin", "forehead") &&
		!hasWord(toks, "hair", "fringe", "bang", "hairpin")
}

func isFacialFeatureSemantic(toks []string) bool {
	return hasWord(toks, "ear", "brow", "eyebrow", "eye", "lash", "eyelash", "lid", "eyelid", "iris", "pupil", "sclera", "nose", "mouth", "lip") &&
		!hasWord(toks, "earring", "pendant", "hairpin", "pin", "stud", "hook")
}

func isNeckChestTorsoSemantic(toks []string) bool {
	return hasWord(toks, "neck", "chest", "collarbone", "shoulder", "torso")
}

func isFrontHairSemantic(toks []string, combined string) bool {
	return hasWord(toks, "fringe", "bang", "crown", "temple", "wisp") ||
		containsAny(combined, "front-hair", "front_hair", "side-hair", "side_hair", "long-lock", "long_lock", "side-lock", "side_lock")
}

func isBackHairSemantic(toks []string, combined string) bool {
	return hasWord(toks, "rear", "bun", "ponytail", "twintail") ||
		containsAny(combined, "back-hair", "back_hair", "backhair")
}

func isCoreFigureSemantic(toks []string) bool {
	return hasWord(toks, "bodice", "hand", "wrist", "finger", "palm", "arm", "leg", "thigh", "knee", "ankle", "calf", "body")
}

func isGarmentLayerSemantic(combToks, idToks []string, combined string) bool {
	// If a layer is e.g. "left-arm" holding both a sleeve fill and a bare hand mark,
	// let explicit hand/skin marks stay with core figure/skin rather than garment.
	if hasWord(idToks, "hand", "wrist", "finger", "palm", "skin") && !hasWord(idToks, "sleeve", "cuff", "cloth", "fabric", "trim", "ribbon") {
		return false
	}
	return hasWord(combToks, "sleeve", "cuff", "collar", "skirt", "train", "dress", "garment", "hanfu", "coat", "haori", "obi", "sash", "ribbon", "cloak", "cape", "frill", "ruffle", "lace", "cloth", "fabric") ||
		containsAny(combined, "middle-skirt", "middle_skirt", "undershadow")
}

func isOrnamentSemantic(toks []string) bool {
	return hasWord(toks, "corsage", "hairpin", "pin", "pendant", "earring", "ornament", "clasp", "jade", "pearl", "stud", "hook", "brooch", "flower", "blossom") ||
		isFloralPetal(toks)
}

func isFootwearSemantic(toks []string) bool {
	return hasWord(toks, "shoe", "outsole", "boot", "sock", "heel", "sandal", "slipper")
}

func isBgOrPropSemantic(toks []string, combined string) bool {
	return hasWord(toks, "branch", "twig", "lantern", "tassel", "cord", "moon", "bg", "sky", "backdrop", "halo", "cloud", "prop") ||
		containsAny(combined, "bg-sky", "bg-branch")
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
	if len(items) <= 1 {
		return slices.Clone(items)
	}
	// Keep each semantic layer cohesive (visited once per phase instead of ping-ponging
	// back and forth across unrelated layers when sibling marks match different keywords).
	layerPrio := make(map[string]int, 32)
	for _, it := range items {
		p := semanticPriority(phase, it)
		if cur, ok := layerPrio[it.layerID]; !ok || p < cur {
			layerPrio[it.layerID] = p
		}
	}

	// Sort by cohesive layer priority -> layer stack order -> within-layer semantic priority -> mark order.
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b scheduledItem) int {
		if a.layerID != b.layerID {
			if la, lb := layerPrio[a.layerID], layerPrio[b.layerID]; la != lb {
				return la - lb
			}
			if a.layerIdx != b.layerIdx {
				return a.layerIdx - b.layerIdx
			}
			return strings.Compare(a.layerID, b.layerID)
		}
		if pa, pb := semanticPriority(phase, a), semanticPriority(phase, b); pa != pb {
			return pa - pb
		}
		return a.markIdx - b.markIdx
	})

	// Chain strokes within each contiguous (layerID, semanticPriority) group using spatial flow
	// so the brush glides naturally across adjacent strokes instead of teleporting across the canvas.
	out := make([]scheduledItem, 0, len(sorted))
	i := 0
	for i < len(sorted) {
		p := semanticPriority(phase, sorted[i])
		lID := sorted[i].layerID
		j := i + 1
		for j < len(sorted) && sorted[j].layerID == lID && semanticPriority(phase, sorted[j]) == p {
			j++
		}
		group := sorted[i:j]
		if len(group) <= 2 {
			out = append(out, group...)
		} else if phase == "structure" || phase == "lineart" {
			out = append(out, chainPenFlow(group)...)
		} else {
			out = append(out, nearestNeighborChain(group, nil)...)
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
	idToks := semanticTokens(id)
	combToks := semanticTokens(combined)

	switch phase {
	case "structure", "lineart":
		// Full-body top-to-bottom focal order:
		// 1. Face & head -> 2. Ears -> 3. Brows/eyes/nose/mouth -> 4. Neck/chest/torso
		// -> 5. Front/framing hair -> 6. Core figure (bodice, hands, arms, legs)
		// -> 7. Back hair -> 8. Sleeves/cuffs/skirts/train/ribbons
		// -> 9. Ornaments/corsage/hairpins/pendants -> 10. Shoes/outsoles -> 11. Props/background.
		if isBgOrPropSemantic(combToks, combined) {
			if hasWord(combToks, "lantern", "tassel", "cord", "prop") {
				return 86
			}
			return 92
		}
		if isFootwearSemantic(combToks) {
			return 78
		}
		if isOrnamentSemantic(combToks) {
			if hasWord(combToks, "corsage") {
				return 68
			}
			return 72
		}
		if isBackHairSemantic(combToks, combined) {
			return 56
		}
		if isGarmentLayerSemantic(combToks, idToks, combined) {
			switch {
			case hasWord(combToks, "sleeve", "cuff"):
				return 60
			case hasWord(combToks, "skirt", "dress", "garment", "hanfu", "coat", "haori", "collar") || containsAny(combined, "middle-skirt", "undershadow"):
				return 62
			case hasWord(combToks, "train"):
				return 64
			default:
				return 66
			}
		}
		if hasWord(combToks, "brow", "eyebrow") {
			return 18
		}
		if hasWord(combToks, "eye", "lash", "eyelash", "lid", "eyelid", "iris", "pupil", "sclera") {
			return 20
		}
		if hasWord(combToks, "nose") {
			return 22
		}
		if hasWord(combToks, "mouth", "lip") {
			return 24
		}
		if isFaceHeadSemantic(combToks) {
			return 10
		}
		if hasWord(combToks, "ear") && !hasWord(combToks, "earring") {
			return 14
		}
		if isNeckChestTorsoSemantic(combToks) {
			if hasWord(combToks, "neck", "collarbone") {
				return 28
			}
			return 30
		}
		if isFrontHairSemantic(combToks, combined) {
			switch {
			case hasWord(combToks, "fringe", "bang"):
				return 36
			case hasWord(combToks, "crown"):
				return 38
			case hasWord(combToks, "temple"):
				return 40
			default:
				return 42
			}
		}
		if hasWord(combToks, "bodice") {
			return 46
		}
		if hasWord(combToks, "hand", "wrist", "finger", "palm", "arm") {
			return 48
		}
		if hasWord(combToks, "leg", "thigh", "knee", "ankle", "body") || (hasWord(combToks, "calf") && !containsAny(combined, "幼鲸", "鲸")) {
			return 50
		}
		if hasWord(combToks, "hair") {
			return 56
		}
		return 74

	case "base_fills":
		// Backdrop/sky wash -> face/ear/neck/chest/hands/legs skin -> brows/eyes/nose/mouth
		// -> front hair -> back hair -> bodice/sleeves/skirts/train -> ornaments/hairpins -> shoes -> props.
		if hasWord(combToks, "backdrop", "halo", "sky", "moon", "cloud") || containsAny(combined, "bg-sky") {
			return 10
		}
		if isBgOrPropSemantic(combToks, combined) {
			return 86
		}
		if isFootwearSemantic(combToks) {
			return 78
		}
		if isOrnamentSemantic(combToks) {
			return 72
		}
		if isFacialFeatureSemantic(combToks) && !hasWord(combToks, "ear") {
			return 30
		}
		if (isFaceHeadSemantic(combToks) || isNeckChestTorsoSemantic(combToks) || hasWord(combToks, "ear", "skin")) &&
			!isGarmentLayerSemantic(combToks, idToks, combined) {
			return 20
		}
		if (hasWord(combToks, "hand", "wrist", "finger", "palm", "leg", "thigh", "knee", "ankle") || (hasWord(combToks, "calf") && !containsAny(combined, "幼鲸", "鲸"))) &&
			!isGarmentLayerSemantic(combToks, idToks, combined) {
			return 24
		}
		if isFrontHairSemantic(combToks, combined) {
			return 36
		}
		if isBackHairSemantic(combToks, combined) || hasWord(combToks, "hair") {
			return 40
		}
		if hasWord(combToks, "bodice") {
			return 48
		}
		if isGarmentLayerSemantic(combToks, idToks, combined) {
			switch {
			case hasWord(combToks, "sleeve", "cuff", "collar"):
				return 52
			case hasWord(combToks, "skirt", "dress", "garment", "hanfu", "coat", "haori") || containsAny(combined, "middle-skirt", "undershadow"):
				return 56
			case hasWord(combToks, "train"):
				return 60
			default:
				return 64
			}
		}
		return 66

	case "shadows":
		// Face/ear/neck/chest/hands/legs skin -> brows/eyes/nose/mouth -> front hair -> back hair
		// -> bodice/sleeves/skirts/train -> ornaments -> shoes -> props -> background depth.
		if isBgOrPropSemantic(combToks, combined) {
			if hasWord(combToks, "lantern", "branch", "twig", "prop") {
				return 76
			}
			return 84
		}
		if isFootwearSemantic(combToks) {
			return 68
		}
		if isOrnamentSemantic(combToks) {
			return 62
		}
		if hasWord(combToks, "brow", "eyebrow", "eye", "iris", "pupil", "lash", "eyelash", "lid", "eyelid", "sclera") {
			return 22
		}
		if (isFaceHeadSemantic(combToks) || isNeckChestTorsoSemantic(combToks) || hasWord(combToks, "ear", "skin", "cheek", "blush", "nose", "mouth", "lip", "freckle")) &&
			!isGarmentLayerSemantic(combToks, idToks, combined) {
			return 12
		}
		if (hasWord(combToks, "hand", "wrist", "finger", "palm", "leg", "thigh", "knee", "ankle") || (hasWord(combToks, "calf") && !containsAny(combined, "幼鲸", "鲸"))) &&
			!isGarmentLayerSemantic(combToks, idToks, combined) {
			return 16
		}
		if isFrontHairSemantic(combToks, combined) {
			return 30
		}
		if isBackHairSemantic(combToks, combined) || hasWord(combToks, "hair") {
			return 34
		}
		if hasWord(combToks, "bodice") {
			return 44
		}
		if isGarmentLayerSemantic(combToks, idToks, combined) {
			switch {
			case hasWord(combToks, "sleeve", "cuff", "collar"):
				return 48
			case hasWord(combToks, "skirt", "dress", "garment", "hanfu", "coat", "haori") || containsAny(combined, "middle-skirt", "undershadow"):
				return 52
			case hasWord(combToks, "train"):
				return 56
			default:
				return 58
			}
		}
		return 60

	case "textures":
		if isFaceHeadSemantic(combToks) || isNeckChestTorsoSemantic(combToks) || hasWord(combToks, "cheek", "blush", "skin") {
			return 15
		}
		if isFrontHairSemantic(combToks, combined) || isBackHairSemantic(combToks, combined) || hasWord(combToks, "hair") {
			return 25
		}
		if hasWord(combToks, "bodice") || isGarmentLayerSemantic(combToks, idToks, combined) || isCoreFigureSemantic(combToks) {
			return 35
		}
		if isFootwearSemantic(combToks) || isOrnamentSemantic(combToks) {
			return 42
		}
		if isBgOrPropSemantic(combToks, combined) {
			return 50
		}
		return 55

	case "highlights":
		// Eye catchlights -> skin/lip/face/body sheen -> front hair sheen -> back hair sheen
		// -> garment/bodice/skirts sheen -> ornaments/hairpins/lantern glow -> shoes -> rim lighting -> atmosphere/bg.
		if hasWord(combToks, "rim") {
			return 68
		}
		if hasWord(combToks, "atmosphere", "spark", "star", "dot", "bg", "moon", "sky") || containsAny(combined, "halo-inset") {
			return 76
		}
		if hasWord(combToks, "eye", "catch", "catchlight", "iris", "pupil") {
			return 10
		}
		if (isFaceHeadSemantic(combToks) || isNeckChestTorsoSemantic(combToks) || hasWord(combToks, "ear", "cheek", "mouth", "lip", "nose", "hand", "wrist", "finger", "palm", "leg", "skin")) &&
			!isGarmentLayerSemantic(combToks, idToks, combined) && !isFootwearSemantic(combToks) {
			return 20
		}
		if isFrontHairSemantic(combToks, combined) || hasWord(combToks, "angel", "sheen") {
			return 28
		}
		if isBackHairSemantic(combToks, combined) || hasWord(combToks, "hair") {
			return 32
		}
		if hasWord(combToks, "bodice") || isGarmentLayerSemantic(combToks, idToks, combined) {
			return 42
		}
		if isOrnamentSemantic(combToks) || hasWord(combToks, "lantern", "glow", "bloom") {
			return 50
		}
		if isFootwearSemantic(combToks) {
			return 58
		}
		return 60
	}
	return 50
}
