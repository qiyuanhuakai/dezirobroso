package timeline

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"

	"dezirobroso/internal/pilot"
)

// PlaybackOptions configures a stateful PlaybackEngine.
type PlaybackOptions struct {
	Scale       int
	LayerFilter []string
	ShowGuides  *bool
}

// FrameInfo summarizes playback metadata at an evaluated timestamp.
type FrameInfo struct {
	TimeMS       int64    `json:"time_ms"`
	NormalizedT  float64  `json:"normalized_t"`
	StageID      string   `json:"stage_id"`
	StageLabel   string   `json:"stage_label"`
	ActiveEvents []string `json:"active_events,omitempty"`
	Completed    int      `json:"completed_events"`
	Total        int      `json:"total_events"`
}

type indexedMark struct {
	layerID  string
	layerIdx int
	markIdx  int
	mark     pilot.Mark
	op       pilot.Operation
}

type variantSlotWindow struct {
	startMS      int64
	endMS        int64
	variantName  string
	activeGroups map[string]bool
	activeLayers map[string]bool
	hideLayers   map[string]bool
	showLayers   map[string]bool
}

// PlaybackEngine evaluates a Timeline against ProjectData and renders cached progressive frames.
type PlaybackEngine struct {
	proj         *ProjectData
	tl           Timeline
	opts         PlaybackOptions
	scale        int
	layerFilter  map[string]bool
	showGuides   bool
	guideColor   string
	guideAlpha   float64
	finalRev     pilot.Revision
	guideRev     pilot.Revision
	revMarks      map[string]map[string]indexedMark
	revOrder      map[string][]indexedMark
	revLayerMeta  map[string]map[string]pilot.Layer
	revGroups     map[string][]pilot.LayerGroup
	revColorSpace map[string]string
	layerMeta     map[string]pilot.Layer
	variantSlots []variantSlotWindow
	session      *pilot.ProgressiveSession

	// Lazy cache for post-painting 2.5D exploded-layer outro (cleared on ResetCache).
	explodeReady  bool
	explodeFinal  *image.NRGBA
	explodeLayers []explodedLayer
	panelCache    *layerPanelCache
}

// NewPlaybackEngine creates a PlaybackEngine bound to proj and tl with reusable session caching.
func NewPlaybackEngine(proj *ProjectData, tl Timeline, opts PlaybackOptions) (*PlaybackEngine, error) {
	if proj == nil || len(proj.Revisions) == 0 {
		return nil, fmt.Errorf("E_REVISION: project has no revisions")
	}
	if err := tl.Validate(); err != nil {
		return nil, err
	}
	finalRev, err := proj.FindRevision(tl.SourceRevision)
	if err != nil {
		return nil, err
	}
	if len(tl.GroupVariants) > 0 {
		finalRev, _, _, _, _ = applyGroupVariantsToRevision(finalRev, tl.GroupVariants)
	}
	if err := validateRevisionLayers(finalRev, opts.LayerFilter); err != nil {
		return nil, err
	}
	if tl.Canvas != [2]int{finalRev.Width, finalRev.Height} {
		return nil, fmt.Errorf("E_SCHEMA: timeline canvas %v does not match revision %s (%dx%d)",
			tl.Canvas, finalRev.ID, finalRev.Width, finalRev.Height)
	}
	if tl.BaseRevision != "" {
		if _, err := proj.FindRevision(tl.BaseRevision); err != nil {
			return nil, err
		}
	}

	scale := opts.Scale
	if scale == 0 {
		scale = 1
	}
	session, err := pilot.NewProgressiveSession(finalRev.Width, finalRev.Height, scale)
	if err != nil {
		return nil, err
	}

	showGuides := tl.IncludeGuides
	if opts.ShowGuides != nil {
		showGuides = *opts.ShowGuides
	}
	guideAlpha := tl.GuideOpacity
	if guideAlpha <= 0 {
		guideAlpha = DefaultGuideOpacity
	}
	guideColor := tl.GuideColor
	if guideColor == "" {
		guideColor = DefaultGuideColor
	}

	// Guide geometry comes from the first revision in range (if any), falling back to finalRev.
	guideRev := finalRev
	if tl.RevisionRange != nil && tl.RevisionRange[0] != "" {
		if r, err := proj.FindRevision(tl.RevisionRange[0]); err == nil && len(r.Brief.Guides) > 0 {
			guideRev = r
		}
	}

	filter := makeLayerFilter(opts.LayerFilter)
	layerMeta := make(map[string]pilot.Layer, len(finalRev.Layers))
	for _, layer := range finalRev.Layers {
		layerMeta[layer.ID] = layer
	}
	revMarks := make(map[string]map[string]indexedMark, len(proj.Revisions))
	revOrder := make(map[string][]indexedMark, len(proj.Revisions))
	revLayerMeta := make(map[string]map[string]pilot.Layer, len(proj.Revisions))
	revGroups := make(map[string][]pilot.LayerGroup, len(proj.Revisions))
	revColorSpace := make(map[string]string, len(proj.Revisions))
	for _, rev := range proj.Revisions {
		if len(tl.GroupVariants) > 0 && rev.ID == tl.SourceRevision {
			rev = finalRev
		}
		mMap := make(map[string]indexedMark, len(rev.Frozen))
		order := make([]indexedMark, 0, len(rev.Frozen))
		lMeta := make(map[string]pilot.Layer, len(rev.Layers))
		frozenIdx := 0
		for lIdx, layer := range rev.Layers {
			lMeta[layer.ID] = layer
			allowed := layerAllowedWithVariants(layer, filter, tl.IncludeVariants) && !rev.IsGroupHidden(layer.Group)
			for mIdx, mark := range layer.Marks {
				if frozenIdx >= len(rev.Frozen) {
					break
				}
				op := rev.Frozen[frozenIdx]
				frozenIdx++
				if !allowed {
					continue
				}
				im := indexedMark{
					layerID:  layer.ID,
					layerIdx: lIdx,
					markIdx:  mIdx,
					mark:     mark,
					op:       op,
				}
				mMap[mark.ID] = im
				order = append(order, im)
			}
		}
		revMarks[rev.ID] = mMap
		revOrder[rev.ID] = order
		revLayerMeta[rev.ID] = lMeta
		revGroups[rev.ID] = rev.Groups
		revColorSpace[rev.ID] = rev.Brief.ColorSpace
	}

	variantSlots := buildVariantSlotWindows(tl, layerMeta)

	return &PlaybackEngine{
		proj:          proj,
		tl:            tl,
		opts:          opts,
		scale:         scale,
		layerFilter:   filter,
		showGuides:    showGuides,
		guideColor:    guideColor,
		guideAlpha:    guideAlpha,
		finalRev:      finalRev,
		guideRev:      guideRev,
		revMarks:      revMarks,
		revOrder:      revOrder,
		revLayerMeta:  revLayerMeta,
		revGroups:     revGroups,
		revColorSpace: revColorSpace,
		layerMeta:     layerMeta,
		variantSlots:  variantSlots,
		session:       session,
	}, nil
}

// buildVariantSlotWindows derives deterministic [startMS, endMS) pose-swap windows
// from the variants stage events so PlaybackEngine cleanly swaps base & alternate layers.
func buildVariantSlotWindows(tl Timeline, layerMeta map[string]pilot.Layer) []variantSlotWindow {
	if !tl.IncludeVariants {
		return nil
	}
	var stageEnd int64 = -1
	for _, st := range tl.Stages {
		if st.ID == StageVariants {
			stageEnd = st.EndMS
			break
		}
	}
	var slots []variantSlotWindow
	for _, ev := range tl.Events {
		if ev.StageID != StageVariants {
			continue
		}
		vName := ev.VariantName
		vGroup := ev.VariantGroup
		if meta, ok := layerMeta[ev.LayerID]; ok {
			if vName == "" {
				vName = meta.VariantName
			}
			if vGroup == "" {
				vGroup = meta.VariantGroup
			}
		}
		if vName == "" {
			vName = ev.LayerID
		}
		if len(slots) == 0 || slots[len(slots)-1].variantName != vName {
			if len(slots) > 0 {
				slots[len(slots)-1].endMS = ev.StartMS
			}
			slots = append(slots, variantSlotWindow{
				startMS:      ev.StartMS,
				endMS:        ev.EndMS,
				variantName:  vName,
				activeGroups: make(map[string]bool),
				activeLayers: make(map[string]bool),
				hideLayers:   hideMapForVariant(tl.VariantSwaps, vName),
				showLayers:   hideMapForVariant(tl.VariantShows, vName),
			})
		}
		cur := &slots[len(slots)-1]
		if ev.EndMS > cur.endMS {
			cur.endMS = ev.EndMS
		}
		if ev.LayerID != "" {
			cur.activeLayers[ev.LayerID] = true
		}
		if vGroup != "" {
			cur.activeGroups[vGroup] = true
		}
	}
	if len(slots) > 0 && stageEnd > slots[len(slots)-1].endMS {
		slots[len(slots)-1].endMS = stageEnd
	}
	return slots
}

func (e *PlaybackEngine) activeVariantSlot(timeMS int64) *variantSlotWindow {
	for i := range e.variantSlots {
		s := &e.variantSlots[i]
		if timeMS >= s.startMS && timeMS < s.endMS {
			return s
		}
	}
	return nil
}

func (e *PlaybackEngine) layerVisibleAtSlot(layerID string, slot *variantSlotWindow) bool {
	if !e.tl.IncludeVariants {
		return true
	}
	meta, ok := e.layerMeta[layerID]
	if !ok {
		return true
	}
	if slot == nil {
		// Outside the variants stage (including reveal, PaintEndMS, and t=1.0),
		// hide all alternate and hidden layers and restore default base layers for exact 0-diff identity.
		return !meta.Alternate && !meta.Hidden
	}
	if meta.Hidden {
		return false
	}
	if slot.hideLayers[layerID] {
		return false
	}
	if slot.showLayers[layerID] {
		return true
	}
	if meta.Alternate {
		return slot.activeLayers[layerID]
	}
	// Hide default base layer when an alternate in the same VariantGroup is actively showcased.
	if meta.VariantGroup != "" && slot.activeGroups[meta.VariantGroup] && !slot.activeLayers[layerID] {
		return false
	}
	return true
}

func hideMapForVariant(swaps map[string][]string, variantName string) map[string]bool {
	ids := swaps[variantName]
	if len(ids) == 0 {
		return nil
	}
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// Timeline returns a copy of the engine's Timeline.
func (e *PlaybackEngine) Timeline() Timeline {
	return e.tl
}

// CanvasSize returns the scaled output pixel dimensions (width, height).
func (e *PlaybackEngine) CanvasSize() (width, height int) {
	return e.finalRev.Width * e.scale, e.finalRev.Height * e.scale
}

// ResetCache clears all cached mark masks, geometry, clips, prefix checkpoints, and explode layer bitmaps.
func (e *PlaybackEngine) ResetCache() {
	e.session.ResetCache()
	e.explodeReady = false
	e.explodeFinal = nil
	e.explodeLayers = nil
	e.panelCache = nil
}

type markEvalState struct {
	active       bool
	revID        string
	fromRevID    string
	progress     float64
	fadeOut      float64
	style        pilot.RevealStyle
	wipeAngleDeg float64
	autoAngle    bool
	reverse      bool
	modifying    bool
	modProgress  float64
}

// Evaluate computes the ProgressiveFrame (in exact bottom-to-top compositing order) and FrameInfo at timeMS.
func (e *PlaybackEngine) Evaluate(timeMS int64) (pilot.ProgressiveFrame, FrameInfo, error) {
	if timeMS < 0 {
		timeMS = 0
	}
	if timeMS > e.tl.TotalDurationMS {
		timeMS = e.tl.TotalDurationMS
	}

	normT := 1.0
	if e.tl.TotalDurationMS > 0 {
		normT = float64(timeMS) / float64(e.tl.TotalDurationMS)
	}

	info := FrameInfo{
		TimeMS:      timeMS,
		NormalizedT: normT,
		Total:       len(e.tl.Events),
	}
	for _, st := range e.tl.Stages {
		if timeMS >= st.StartMS && timeMS <= st.EndMS {
			info.StageID = st.ID
			info.StageLabel = st.Label
			break
		}
	}
	if info.StageID == "" && len(e.tl.Stages) > 0 {
		last := e.tl.Stages[len(e.tl.Stages)-1]
		info.StageID = last.ID
		info.StageLabel = last.Label
	}

	states := make(map[string]markEvalState, len(e.revMarks[e.finalRev.ID]))
	if e.tl.BaseRevision != "" {
		if baseOrder, ok := e.revOrder[e.tl.BaseRevision]; ok {
			for _, im := range baseOrder {
				states[im.mark.ID] = markEvalState{
					active:   true,
					revID:    e.tl.BaseRevision,
					progress: 1.0,
				}
			}
		}
	}

	guideProg := make([]float64, len(e.guideRev.Brief.Guides))
	guideOpacityFactor := 1.0
	activeRevID := e.finalRev.ID
	if e.tl.BaseRevision != "" {
		activeRevID = e.tl.BaseRevision
	} else if e.tl.RevisionRange != nil && e.tl.RevisionRange[0] != "" {
		activeRevID = e.tl.RevisionRange[0]
	}

	for _, ev := range e.tl.Events {
		if timeMS < ev.StartMS {
			continue
		}
		var raw float64
		if timeMS >= ev.EndMS || ev.EndMS <= ev.StartMS {
			raw = 1.0
			info.Completed++
		} else {
			raw = float64(timeMS-ev.StartMS) / float64(ev.EndMS-ev.StartMS)
			info.ActiveEvents = append(info.ActiveEvents, ev.ID)
		}
		p := applyEasing(raw, ev.Easing)

		if ev.RevisionID != "" {
			activeRevID = ev.RevisionID
		}

		wipeAngle := 0.0
		autoAngle := true
		if ev.WipeAngleDeg != nil {
			wipeAngle = *ev.WipeAngleDeg
			autoAngle = false
		}

		switch ev.Kind {
		case EventGuideDraw:
			if ev.GuideIndex != nil {
				idx := *ev.GuideIndex
				if idx >= 0 && idx < len(guideProg) {
					guideProg[idx] = p
				}
			}
		case EventGuideHide:
			guideOpacityFactor = max(0.0, 1.0-p)
		case EventMarkDraw:
			revID := ev.RevisionID
			if revID == "" {
				revID = e.finalRev.ID
			}
			states[ev.MarkID] = markEvalState{
				active:       true,
				revID:        revID,
				progress:     p,
				fadeOut:      0,
				style:        ev.RevealStyle,
				wipeAngleDeg: wipeAngle,
				autoAngle:    autoAngle,
			}
		case EventMarkErase:
			if p >= 1.0 {
				delete(states, ev.MarkID)
			} else {
				fromRev := ev.FromRevision
				if fromRev == "" {
					fromRev = states[ev.MarkID].revID
				}
				states[ev.MarkID] = markEvalState{
					active:       true,
					revID:        fromRev,
					progress:     1.0 - p,
					fadeOut:      0,
					style:        ev.RevealStyle,
					wipeAngleDeg: wipeAngle,
					autoAngle:    autoAngle,
					reverse:      true,
				}
			}
		case EventMarkModify:
			targetRev := ev.RevisionID
			if targetRev == "" {
				targetRev = e.finalRev.ID
			}
			if p >= 1.0 {
				states[ev.MarkID] = markEvalState{
					active:   true,
					revID:    targetRev,
					progress: 1.0,
				}
			} else {
				fromRev := ev.FromRevision
				if fromRev == "" {
					fromRev = states[ev.MarkID].revID
				}
				states[ev.MarkID] = markEvalState{
					active:       true,
					revID:        targetRev,
					fromRevID:    fromRev,
					progress:     1.0,
					style:        ev.RevealStyle,
					wipeAngleDeg: wipeAngle,
					autoAngle:    autoAngle,
					modifying:    true,
					modProgress:  p,
				}
			}
		}
	}

	// At exact end of timeline or once all events have completed, ensure reference compositing order is finalRev.
	if timeMS >= e.tl.PaintEndMS() || info.Completed == len(e.tl.Events) {
		activeRevID = e.finalRev.ID
	}
	if _, ok := e.revOrder[activeRevID]; !ok {
		activeRevID = e.finalRev.ID
	}

	// Assemble ProgressiveEntries in exact bottom-to-top document compositing order.
	refOrder := e.revOrder[activeRevID]
	activeSlot := e.activeVariantSlot(timeMS)
	entries := make([]pilot.ProgressiveEntry, 0, len(states))
	emitted := make(map[string]bool, len(states))

	// Collect any active marks absent from refOrder (e.g., erasing marks from an earlier revision)
	// so they can be interleaved at their original layer depth.
	type extraEntry struct {
		im    indexedMark
		state markEvalState
	}
	var extras []extraEntry
	refSet := e.revMarks[activeRevID]
	for markID, st := range states {
		if !st.active {
			continue
		}
		if _, inRef := refSet[markID]; inRef {
			continue
		}
		if mMap, ok := e.revMarks[st.revID]; ok {
			if im, ok := mMap[markID]; ok && e.layerVisibleAtSlot(im.layerID, activeSlot) {
				extras = append(extras, extraEntry{im: im, state: st})
			}
		}
	}
	slices.SortFunc(extras, func(a, b extraEntry) int {
		if a.im.layerIdx != b.im.layerIdx {
			return a.im.layerIdx - b.im.layerIdx
		}
		return a.im.markIdx - b.im.markIdx
	})

	extraCursor := 0
	for _, refIM := range refOrder {
		for extraCursor < len(extras) &&
			(extras[extraCursor].im.layerIdx < refIM.layerIdx ||
				(extras[extraCursor].im.layerIdx == refIM.layerIdx && extras[extraCursor].im.markIdx <= refIM.markIdx)) {
			ex := extras[extraCursor]
			extraCursor++
			entries = e.appendStateEntries(entries, ex.im.mark.ID, ex.state)
			emitted[ex.im.mark.ID] = true
		}
		if !e.layerVisibleAtSlot(refIM.layerID, activeSlot) {
			continue
		}
		if st, ok := states[refIM.mark.ID]; ok && st.active && !emitted[refIM.mark.ID] {
			entries = e.appendStateEntries(entries, refIM.mark.ID, st)
			emitted[refIM.mark.ID] = true
		}
	}
	for extraCursor < len(extras) {
		ex := extras[extraCursor]
		extraCursor++
		if !emitted[ex.im.mark.ID] {
			entries = e.appendStateEntries(entries, ex.im.mark.ID, ex.state)
			emitted[ex.im.mark.ID] = true
		}
	}

	var guides []pilot.GuideProgress
	if e.showGuides && guideOpacityFactor > 0 {
		for i, g := range e.guideRev.Brief.Guides {
			if guideProg[i] <= 0 {
				continue
			}
			guides = append(guides, pilot.GuideProgress{
				Index:    i,
				Guide:    g,
				Progress: guideProg[i],
				Opacity:  e.guideAlpha * guideOpacityFactor,
				Color:    e.guideColor,
			})
		}
	}

	activeLayers := e.revLayerMeta[activeRevID]
	if activeLayers == nil {
		activeLayers = e.layerMeta
	}
	activeGroups := e.revGroups[activeRevID]
	activeColorSpace := e.revColorSpace[activeRevID]
	frame := pilot.ProgressiveFrame{
		Width:      e.finalRev.Width,
		Height:     e.finalRev.Height,
		Scale:      e.scale,
		Entries:    entries,
		Guides:     guides,
		Layers:     activeLayers,
		Groups:     activeGroups,
		ColorSpace: activeColorSpace,
	}
	return frame, info, nil
}

func (e *PlaybackEngine) appendStateEntries(entries []pilot.ProgressiveEntry, markID string, st markEvalState) []pilot.ProgressiveEntry {
	if !st.active {
		return entries
	}
	if st.modifying {
		fromIM, hasFrom := e.lookupMark(st.fromRevID, markID)
		toIM, hasTo := e.lookupMark(st.revID, markID)
		if hasFrom && hasTo && isColorOrOpacityOnlyChange(fromIM.op, toIM.op) {
			blendedOp := interpolateOpColorOpacity(fromIM.op, toIM.op, st.modProgress)
			return append(entries, pilot.ProgressiveEntry{
				Key:      "", // transient interpolated color/opacity
				LayerID:  toIM.layerID,
				Mark:     toIM.mark,
				Op:       blendedOp,
				Progress: 1.0,
			})
		}
		if hasFrom {
			entries = append(entries, pilot.ProgressiveEntry{
				Key:      st.fromRevID + ":" + markID,
				LayerID:  fromIM.layerID,
				Mark:     fromIM.mark,
				Op:       fromIM.op,
				Progress: 1.0,
				FadeOut:  st.modProgress,
			})
		}
		if hasTo {
			entries = append(entries, pilot.ProgressiveEntry{
				Key:          st.revID + ":" + markID,
				LayerID:      toIM.layerID,
				Mark:         toIM.mark,
				Op:           toIM.op,
				Progress:     st.modProgress,
				FadeOut:      0,
				Style:        st.style,
				WipeAngleDeg: st.wipeAngleDeg,
				AutoAngle:    st.autoAngle,
			})
		}
		return entries
	}

	im, ok := e.lookupMark(st.revID, markID)
	if !ok {
		return entries
	}
	return append(entries, pilot.ProgressiveEntry{
		Key:          st.revID + ":" + markID,
		LayerID:      im.layerID,
		Mark:         im.mark,
		Op:           im.op,
		Progress:     st.progress,
		FadeOut:      st.fadeOut,
		Style:        st.style,
		WipeAngleDeg: st.wipeAngleDeg,
		AutoAngle:    st.autoAngle,
		Reverse:      st.reverse,
	})
}

func (e *PlaybackEngine) lookupMark(revID, markID string) (indexedMark, bool) {
	if mMap, ok := e.revMarks[revID]; ok {
		if im, found := mMap[markID]; found {
			return im, true
		}
	}
	return indexedMark{}, false
}

// RenderAt evaluates and renders the frame at timeMS in native scaled canvas dimensions (straight-alpha NRGBA).
func (e *PlaybackEngine) RenderAt(ctx context.Context, timeMS int64) (*image.NRGBA, FrameInfo, error) {
	if timeMS < 0 {
		timeMS = 0
	}
	if timeMS > e.tl.TotalDurationMS {
		timeMS = e.tl.TotalDurationMS
	}
	if e.tl.Explode.Enabled() && timeMS >= e.tl.PaintEndMS() {
		w, h := e.CanvasSize()
		return e.RenderViewportAt(ctx, timeMS, w, h, color.NRGBA{})
	}
	img, info, err := e.renderPaintingAt(ctx, timeMS)
	if err != nil {
		return nil, FrameInfo{}, err
	}
	if e.tl.Cursor.Active() {
		e.overlayPaintingCursor(img, timeMS, float64(e.scale), 0, 0)
	}
	return img, info, nil
}

func (e *PlaybackEngine) renderPaintingAt(ctx context.Context, timeMS int64) (*image.NRGBA, FrameInfo, error) {
	frame, info, err := e.Evaluate(timeMS)
	if err != nil {
		return nil, FrameInfo{}, err
	}
	img, err := e.session.RenderFrame(ctx, frame)
	if err != nil {
		return nil, FrameInfo{}, err
	}
	return img, info, nil
}

// RenderNormalized evaluates and renders at normalized playback time t in [0, 1].
func (e *PlaybackEngine) RenderNormalized(ctx context.Context, t float64) (*image.NRGBA, FrameInfo, error) {
	t = clampFloat(t, 0, 1)
	timeMS := int64(math.Round(t * float64(e.tl.TotalDurationMS)))
	if t >= 1.0 {
		timeMS = e.tl.TotalDurationMS
	}
	return e.RenderAt(ctx, timeMS)
}

func applyEasing(t float64, easing string) float64 {
	t = clampFloat(t, 0, 1)
	switch easing {
	case EasingEaseIn:
		return t * t
	case EasingEaseOut:
		inv := 1 - t
		return 1 - inv*inv
	case EasingEaseInOut:
		if t < 0.5 {
			return 2 * t * t
		}
		inv := -2*t + 2
		return 1 - (inv*inv)/2
	default:
		return t
	}
}

func isColorOrOpacityOnlyChange(a, b pilot.Operation) bool {
	return a.Path == b.Path &&
		a.ClipPath == b.ClipPath &&
		slices.Equal(a.ClipPaths, b.ClipPaths) &&
		slices.Equal(a.OcclusionPaths, b.OcclusionPaths) &&
		a.Gradient.Equal(b.Gradient) &&
		a.BlendMode == b.BlendMode &&
		a.BlurRadius == b.BlurRadius &&
		a.Texture.Equal(b.Texture) &&
		a.Stroke == b.Stroke &&
		a.StrokeCap == b.StrokeCap &&
		a.StrokeJoin == b.StrokeJoin &&
		slices.Equal(a.StrokeDash, b.StrokeDash) &&
		a.FillRule == b.FillRule &&
		a.PressureBinding == b.PressureBinding &&
		a.HatchBinding == b.HatchBinding &&
		slices.Equal(a.HatchSlots, b.HatchSlots) &&
		a.DryBinding == b.DryBinding &&
		slices.Equal(a.DryGrains, b.DryGrains) &&
		a.Mask.Equal(b.Mask) &&
		a.ColorAdjust.Equal(b.ColorAdjust) &&
		pilot.LayerEffectsEqual(a.Effects, b.Effects) &&
		a.Symbol.Equal(b.Symbol) &&
		a.Text.Equal(b.Text) &&
		a.Image.Equal(b.Image) &&
		a.Smudge.Equal(b.Smudge) &&
		a.Pattern.Equal(b.Pattern) &&
		slices.EqualFunc(a.PatternOps, b.PatternOps, func(x, y pilot.Operation) bool { return x.Equal(y) }) &&
		slices.EqualFunc(a.StampOps, b.StampOps, func(x, y pilot.Operation) bool { return x.Equal(y) }) &&
		a.StampImage.Equal(b.StampImage) &&
		a.Speedlines.Equal(b.Speedlines) &&
		a.Symmetry.Equal(b.Symmetry) &&
		a.Warp.Equal(b.Warp) &&
		a.BrushTexture.Equal(b.BrushTexture) &&
		a.Ribbon.Equal(b.Ribbon) &&
		a.RibbonFillPath == b.RibbonFillPath &&
		a.RibbonOutlinePath == b.RibbonOutlinePath &&
		a.ArtBrush.Equal(b.ArtBrush) &&
		slices.EqualFunc(a.ArtBrushOps, b.ArtBrushOps, func(x, y pilot.Operation) bool { return x.Equal(y) }) &&
		a.PathBlend.Equal(b.PathBlend) &&
		slices.EqualFunc(a.BlendSteps, b.BlendSteps, func(x, y pilot.Operation) bool { return x.Equal(y) }) &&
		a.Bubble.Equal(b.Bubble) &&
		a.BubblePath == b.BubblePath &&
		slices.Equal(a.TextSpans, b.TextSpans)
}

func interpolateOpColorOpacity(a, b pilot.Operation, t float64) pilot.Operation {
	out := b
	rgbA, errA := parseHexRGB(a.Color)
	rgbB, errB := parseHexRGB(b.Color)
	if errA == nil && errB == nil {
		r := uint8(math.Round(float64(rgbA[0]) + (float64(rgbB[0])-float64(rgbA[0]))*t))
		g := uint8(math.Round(float64(rgbA[1]) + (float64(rgbB[1])-float64(rgbA[1]))*t))
		bl := uint8(math.Round(float64(rgbA[2]) + (float64(rgbB[2])-float64(rgbA[2]))*t))
		out.Color = fmt.Sprintf("#%02x%02x%02x", r, g, bl)
	}
	opA := uint16(65535)
	if a.Opacity != nil {
		opA = *a.Opacity
	}
	opB := uint16(65535)
	if b.Opacity != nil {
		opB = *b.Opacity
	}
	if opA != opB {
		op := uint16(math.Round(float64(opA) + (float64(opB)-float64(opA))*t))
		out.Opacity = &op
	}
	return out
}
