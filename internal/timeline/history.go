package timeline

import (
	"fmt"
	"math"
	"reflect"
	"slices"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

// HistoryOptions configures timeline construction from workspace history or revision diffs.
type HistoryOptions struct {
	Mode            string
	FromRevision    string
	ToRevision      string
	DurationMS      int64
	IncludeGuides   *bool
	IncludeVariants bool
	HoldFinalMS     int64
	LayerFilter     []string
	Cursor          *CursorConfig
	Explode         *ExplodeConfig
}

type revMarkEntry struct {
	layerID  string
	layerIdx int
	markIdx  int
	mark     pilot.Mark
	op       pilot.Operation
}

type histEventDraft struct {
	kind         string
	stageID      string
	revisionID   string
	fromRevision string
	layerID      string
	markID       string
	guideIndex   *int
	style        pilot.RevealStyle
	easing       string
	action       string
	requestID    string
	timestamp    string
	complexity   float64
}

type histStageDraft struct {
	id     string
	label  string
	events []histEventDraft
}

// BuildFromHistory builds a ModeHistory timeline from recorded workspace history
// (timeline/history.jsonl), falling back seamlessly to revision-chain diffs when
// records are absent.
func BuildFromHistory(proj *ProjectData, opts HistoryOptions) (Timeline, error) {
	opts.Mode = ModeHistory
	return buildHistoryTimeline(proj, opts)
}

// BuildFromRevisions builds a ModeRevision timeline by diffing adjacent saved revisions.
func BuildFromRevisions(proj *ProjectData, opts HistoryOptions) (Timeline, error) {
	opts.Mode = ModeRevision
	return buildHistoryTimeline(proj, opts)
}

func buildHistoryTimeline(proj *ProjectData, opts HistoryOptions) (Timeline, error) {
	if proj == nil || len(proj.Revisions) == 0 {
		return Timeline{}, fmt.Errorf("E_REVISION: project has no revisions")
	}
	mode := opts.Mode
	if mode == "" {
		mode = ModeHistory
	}
	if mode != ModeHistory && mode != ModeRevision {
		return Timeline{}, fmt.Errorf("E_SCHEMA: unsupported history timeline mode %q", mode)
	}

	fromIdx := 0
	if opts.FromRevision != "" {
		idx := slices.IndexFunc(proj.Revisions, func(r pilot.Revision) bool { return r.ID == opts.FromRevision })
		if idx < 0 {
			return Timeline{}, fmt.Errorf("E_REVISION: revision %q not found", opts.FromRevision)
		}
		fromIdx = idx
	}
	toIdx := len(proj.Revisions) - 1
	if opts.ToRevision != "" {
		idx := slices.IndexFunc(proj.Revisions, func(r pilot.Revision) bool { return r.ID == opts.ToRevision })
		if idx < 0 {
			return Timeline{}, fmt.Errorf("E_REVISION: revision %q not found", opts.ToRevision)
		}
		toIdx = idx
	}
	if fromIdx > toIdx {
		return Timeline{}, fmt.Errorf("E_SCHEMA: from revision %q is after to revision %q", proj.Revisions[fromIdx].ID, proj.Revisions[toIdx].ID)
	}

	revs := proj.Revisions[fromIdx : toIdx+1]
	firstRev := revs[0]
	finalRev := revs[len(revs)-1]
	if err := validateRevisionLayers(finalRev, opts.LayerFilter); err != nil {
		return Timeline{}, err
	}

	filter := makeLayerFilter(opts.LayerFilter)
	historyByRev := make(map[int]workspace.HistoryRecord, len(proj.History))
	if mode == ModeHistory {
		for _, rec := range proj.History {
			if rec.Revision > 0 {
				historyByRev[rec.Revision] = rec
			}
		}
	}

	includeGuides := len(firstRev.Brief.Guides) > 0
	if opts.IncludeGuides != nil {
		includeGuides = *opts.IncludeGuides && len(firstRev.Brief.Guides) > 0
	}

	var stages []histStageDraft
	var baseRevision string

	// Guides draw at start if present on initial revision.
	if includeGuides {
		guideStage := histStageDraft{id: "guides", label: "构图辅助线"}
		for i, g := range firstRev.Brief.Guides {
			idx := i
			style := pilot.RevealContour
			if g.Stroke > 0 {
				style = pilot.RevealStroke
			}
			guideStage.events = append(guideStage.events, histEventDraft{
				kind:       EventGuideDraw,
				stageID:    "guides",
				revisionID: firstRev.ID,
				guideIndex: &idx,
				style:      style,
				easing:     EasingEaseOut,
				complexity: 1.5,
			})
		}
		if len(guideStage.events) > 0 {
			stages = append(stages, guideStage)
		}
	}

	if fromIdx == 0 {
		// Animate initial revision r001 in from empty canvas.
		initRev := revs[0]
		initMarks := indexRevisionMarks(initRev, filter)
		initStage := histStageDraft{id: initRev.ID, label: fmt.Sprintf("初始版本 %s", initRev.ID)}
		rec, hasRec := historyByRev[1]
		emitted := make(map[string]bool, len(initMarks))

		if hasRec && len(rec.Actions) > 0 {
			for _, act := range rec.Actions {
				for _, markID := range act.MarkIDs {
					entry, ok := initMarks[markID]
					if !ok || emitted[markID] {
						continue
					}
					emitted[markID] = true
					initStage.events = append(initStage.events, makeDrawDraft(initRev, entry, initStage.id, act.Op, rec.RequestID, rec.Timestamp))
				}
			}
		}
		// Emit any remaining marks in document order.
		for _, entry := range orderedMarks(initRev, filter) {
			if emitted[entry.mark.ID] {
				continue
			}
			emitted[entry.mark.ID] = true
			initStage.events = append(initStage.events, makeDrawDraft(initRev, entry, initStage.id, "init", rec.RequestID, rec.Timestamp))
		}
		if len(initStage.events) > 0 {
			stages = append(stages, initStage)
		}
	} else {
		// Partial range: start from firstRev already drawn.
		baseRevision = firstRev.ID
	}

	// Process each subsequent revision transition prev -> next.
	for i := 1; i < len(revs); i++ {
		prevRev := revs[i-1]
		nextRev := revs[i]
		revNum := fromIdx + i + 1
		rec, hasRec := historyByRev[revNum]

		stage := buildTransitionStage(prevRev, nextRev, filter, rec, hasRec)
		if len(stage.events) > 0 {
			stages = append(stages, stage)
		}
	}

	// Count total visual events for auto-duration estimation.
	totalEvents := 0
	for _, st := range stages {
		totalEvents += len(st.events)
	}

	totalDuration := opts.DurationMS
	if totalDuration <= 0 {
		auto := int64(totalEvents)*180 + DefaultHoldFinalMS
		if auto < 6000 {
			auto = 6000
		}
		if auto > 45000 {
			auto = 45000
		}
		totalDuration = auto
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

	guideHideWeight := 0.0
	if includeGuides {
		guideHideWeight = max(1.5, float64(totalEvents)*0.05)
	}

	paintBudget := totalDuration - holdFinal
	if paintBudget < 0 {
		paintBudget = 0
	}

	stageWeights := make([]float64, len(stages))
	weightSum := guideHideWeight
	for i, st := range stages {
		var w float64
		for _, ev := range st.events {
			w += max(ev.complexity, 1.0)
		}
		if w == 0 {
			w = 1.0
		}
		stageWeights[i] = w
		weightSum += w
	}
	if weightSum <= 0 {
		weightSum = 1
	}

	revRange := [2]string{firstRev.ID, finalRev.ID}
	tl := Timeline{
		Format:          Format,
		Mode:            mode,
		ProjectID:       proj.ProjectID,
		SourceRevision:  finalRev.ID,
		BaseRevision:    baseRevision,
		RevisionRange:   &revRange,
		Canvas:          [2]int{finalRev.Width, finalRev.Height},
		TotalDurationMS: totalDuration,
		IncludeGuides:   includeGuides,
		GuideOpacity:    DefaultGuideOpacity,
		GuideColor:      DefaultGuideColor,
		HoldFinalMS:     holdFinal,
	}

	var cursorMS int64
	evSeq := 0
	nextID := func(stageID string) string {
		evSeq++
		return fmt.Sprintf("ev-%04d-%s", evSeq, stageID)
	}

	for i, st := range stages {
		var stageEnd int64
		if !includeGuides && i == len(stages)-1 {
			stageEnd = paintBudget
		} else {
			share := int64(math.Round(float64(paintBudget) * (stageWeights[i] / weightSum)))
			stageEnd = min(paintBudget, cursorMS+max(share, 1))
		}
		stageStart := cursorMS
		if stageEnd < stageStart {
			stageEnd = stageStart
		}

		items := make([]scheduledItem, len(st.events))
		for j, ev := range st.events {
			items[j] = scheduledItem{complexity: max(ev.complexity, 1.0)}
		}
		overlap := 0.08
		if len(items) <= 1 {
			overlap = 0
		}
		windows := scheduleItems(items, stageStart, stageEnd, overlap)
		for j, ev := range st.events {
			w := windows[j]
			tl.Events = append(tl.Events, TimelineEvent{
				ID:           nextID(st.id),
				Kind:         ev.kind,
				StageID:      st.id,
				RevisionID:   ev.revisionID,
				FromRevision: ev.fromRevision,
				LayerID:      ev.layerID,
				MarkID:       ev.markID,
				GuideIndex:   ev.guideIndex,
				StartMS:      w.startMS,
				EndMS:        w.endMS,
				Easing:       ev.easing,
				RevealStyle:  ev.style,
				Action:       ev.action,
				RequestID:    ev.requestID,
				Timestamp:    ev.timestamp,
			})
		}
		tl.Stages = append(tl.Stages, TimelineStage{
			ID:      st.id,
			Label:   st.label,
			StartMS: stageStart,
			EndMS:   stageEnd,
		})
		cursorMS = stageEnd
	}

	if includeGuides {
		hideStart := cursorMS
		hideEnd := paintBudget
		if hideEnd < hideStart {
			hideEnd = hideStart
		}
		tl.Events = append(tl.Events, TimelineEvent{
			ID:      nextID("reveal"),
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

	tl.IncludeVariants = opts.IncludeVariants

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

	return tl, tl.Validate()
}

func buildTransitionStage(
	prevRev, nextRev pilot.Revision,
	filter map[string]bool,
	rec workspace.HistoryRecord,
	hasRec bool,
) histStageDraft {
	prevMarks := indexRevisionMarks(prevRev, filter)
	nextMarks := indexRevisionMarks(nextRev, filter)

	added := make(map[string]revMarkEntry)
	removed := make(map[string]revMarkEntry)
	modified := make(map[string][2]revMarkEntry)

	for id, prev := range prevMarks {
		next, ok := nextMarks[id]
		if !ok {
			removed[id] = prev
			continue
		}
		if !prev.op.Equal(next.op) || !reflect.DeepEqual(prev.mark, next.mark) || prev.layerID != next.layerID {
			modified[id] = [2]revMarkEntry{prev, next}
		}
	}
	for id, next := range nextMarks {
		if _, ok := prevMarks[id]; !ok {
			added[id] = next
		}
	}

	label := fmt.Sprintf("版本 %s", nextRev.ID)
	if hasRec && rec.Kind == "restore" && rec.RestoreSource > 0 {
		label = fmt.Sprintf("回退至 r%03d (%s)", rec.RestoreSource, nextRev.ID)
	} else if nextRev.Edit != nil && nextRev.Edit.Request != "" {
		label = fmt.Sprintf("%s · %s", nextRev.ID, nextRev.Edit.Request)
	}

	stage := histStageDraft{id: nextRev.ID, label: label}
	if len(added) == 0 && len(removed) == 0 && len(modified) == 0 {
		return stage
	}

	emittedAdded := make(map[string]bool, len(added))
	emittedRemoved := make(map[string]bool, len(removed))
	emittedModified := make(map[string]bool, len(modified))

	if hasRec && rec.Kind == "commit" && len(rec.Actions) > 0 {
		for _, act := range rec.Actions {
			switch act.Op {
			case "add_layer", "add_marks":
				for _, id := range act.MarkIDs {
					if entry, ok := added[id]; ok && !emittedAdded[id] {
						emittedAdded[id] = true
						stage.events = append(stage.events, makeDrawDraft(nextRev, entry, stage.id, act.Op, rec.RequestID, rec.Timestamp))
					}
				}
			case "remove_mark":
				for _, id := range act.MarkIDs {
					if entry, ok := removed[id]; ok && !emittedRemoved[id] {
						emittedRemoved[id] = true
						stage.events = append(stage.events, makeEraseDraft(prevRev, entry, stage.id, act.Op, rec.RequestID, rec.Timestamp))
					}
				}
			case "remove_layer":
				// Collect marks from action.MarkIDs first, then any remaining removed marks on that layer.
				for _, id := range act.MarkIDs {
					if entry, ok := removed[id]; ok && !emittedRemoved[id] {
						emittedRemoved[id] = true
						stage.events = append(stage.events, makeEraseDraft(prevRev, entry, stage.id, act.Op, rec.RequestID, rec.Timestamp))
					}
				}
				for _, entry := range orderedMarks(prevRev, filter) {
					if entry.layerID == act.LayerID && !emittedRemoved[entry.mark.ID] {
						if rem, ok := removed[entry.mark.ID]; ok {
							emittedRemoved[entry.mark.ID] = true
							stage.events = append(stage.events, makeEraseDraft(prevRev, rem, stage.id, act.Op, rec.RequestID, rec.Timestamp))
						}
					}
				}
			default:
				for _, id := range act.MarkIDs {
					if pair, ok := modified[id]; ok && !emittedModified[id] {
						emittedModified[id] = true
						stage.events = append(stage.events, makeModifyDraft(prevRev, nextRev, pair[0], pair[1], stage.id, act.Op, rec.RequestID, rec.Timestamp))
					}
				}
			}
		}
	}

	// Reconcile any un-emitted diffs deterministically (fallback for legacy revisions or indirect shape edits).
	actionName := ""
	if hasRec && rec.Kind == "restore" {
		actionName = "restore"
	}
	for _, entry := range orderedMarks(prevRev, filter) {
		id := entry.mark.ID
		if rem, ok := removed[id]; ok && !emittedRemoved[id] {
			emittedRemoved[id] = true
			act := actionName
			if act == "" {
				act = "remove_mark"
			}
			stage.events = append(stage.events, makeEraseDraft(prevRev, rem, stage.id, act, rec.RequestID, rec.Timestamp))
		}
	}
	for _, entry := range orderedMarks(nextRev, filter) {
		id := entry.mark.ID
		if pair, ok := modified[id]; ok && !emittedModified[id] {
			emittedModified[id] = true
			act := actionName
			if act == "" {
				act = "modify_mark"
			}
			stage.events = append(stage.events, makeModifyDraft(prevRev, nextRev, pair[0], pair[1], stage.id, act, rec.RequestID, rec.Timestamp))
		}
	}
	for _, entry := range orderedMarks(nextRev, filter) {
		id := entry.mark.ID
		if add, ok := added[id]; ok && !emittedAdded[id] {
			emittedAdded[id] = true
			act := actionName
			if act == "" {
				act = "add_marks"
			}
			stage.events = append(stage.events, makeDrawDraft(nextRev, add, stage.id, act, rec.RequestID, rec.Timestamp))
		}
	}
	return stage
}

func makeDrawDraft(rev pilot.Revision, entry revMarkEntry, stageID, action, reqID, ts string) histEventDraft {
	metrics, _ := pilot.MeasureOperation(entry.mark, entry.op)
	style, easing := defaultRevealForMark(entry.mark, entry.op, metrics)
	return histEventDraft{
		kind:       EventMarkDraw,
		stageID:    stageID,
		revisionID: rev.ID,
		layerID:    entry.layerID,
		markID:     entry.mark.ID,
		style:      style,
		easing:     easing,
		action:     action,
		requestID:  reqID,
		timestamp:  ts,
		complexity: markComplexity(entry.mark, entry.op, metrics),
	}
}

func makeEraseDraft(prevRev pilot.Revision, entry revMarkEntry, stageID, action, reqID, ts string) histEventDraft {
	metrics, _ := pilot.MeasureOperation(entry.mark, entry.op)
	style, _ := defaultRevealForMark(entry.mark, entry.op, metrics)
	return histEventDraft{
		kind:         EventMarkErase,
		stageID:      stageID,
		fromRevision: prevRev.ID,
		layerID:      entry.layerID,
		markID:       entry.mark.ID,
		style:        style,
		easing:       EasingEaseIn,
		action:       action,
		requestID:    reqID,
		timestamp:    ts,
		complexity:   max(1.0, markComplexity(entry.mark, entry.op, metrics)*0.7),
	}
}

func makeModifyDraft(prevRev, nextRev pilot.Revision, before, after revMarkEntry, stageID, action, reqID, ts string) histEventDraft {
	metrics, _ := pilot.MeasureOperation(after.mark, after.op)
	style, _ := defaultRevealForMark(after.mark, after.op, metrics)
	return histEventDraft{
		kind:         EventMarkModify,
		stageID:      stageID,
		revisionID:   nextRev.ID,
		fromRevision: prevRev.ID,
		layerID:      after.layerID,
		markID:       after.mark.ID,
		style:        style,
		easing:       EasingEaseInOut,
		action:       action,
		requestID:    reqID,
		timestamp:    ts,
		complexity:   max(1.2, markComplexity(after.mark, after.op, metrics)*0.85),
	}
}

func defaultRevealForMark(mark pilot.Mark, op pilot.Operation, metrics pilot.MarkMetrics) (pilot.RevealStyle, string) {
	if (mark.Hatch != nil && mark.OverridePath == "") || (mark.Dry != nil && mark.OverridePath == "") || len(op.DryGrains) > 0 {
		return pilot.RevealStroke, EasingLinear
	}
	if op.Stroke > 0 || (mark.Pressure != nil && mark.OverridePath == "") {
		return pilot.RevealStroke, EasingEaseOut
	}
	maxDim := max(metrics.Bounds.Dx(), metrics.Bounds.Dy())
	if maxDim > 0 && maxDim <= 12 {
		return pilot.RevealFade, EasingEaseInOut
	}
	if mark.Stage == pilot.Lineart {
		return pilot.RevealContour, EasingEaseOut
	}
	return pilot.RevealWipe, EasingEaseInOut
}

func indexRevisionMarks(rev pilot.Revision, filter map[string]bool) map[string]revMarkEntry {
	out := make(map[string]revMarkEntry, len(rev.Frozen))
	idx := 0
	for layerIdx, layer := range rev.Layers {
		allowed := layerAllowed(layer, filter)
		for markIdx, mark := range layer.Marks {
			if idx >= len(rev.Frozen) {
				break
			}
			op := rev.Frozen[idx]
			idx++
			if !allowed {
				continue
			}
			out[mark.ID] = revMarkEntry{
				layerID:  layer.ID,
				layerIdx: layerIdx,
				markIdx:  markIdx,
				mark:     mark,
				op:       op,
			}
		}
	}
	return out
}

func orderedMarks(rev pilot.Revision, filter map[string]bool) []revMarkEntry {
	out := make([]revMarkEntry, 0, len(rev.Frozen))
	idx := 0
	for layerIdx, layer := range rev.Layers {
		allowed := layerAllowed(layer, filter)
		for markIdx, mark := range layer.Marks {
			if idx >= len(rev.Frozen) {
				break
			}
			op := rev.Frozen[idx]
			idx++
			if !allowed {
				continue
			}
			out = append(out, revMarkEntry{
				layerID:  layer.ID,
				layerIdx: layerIdx,
				markIdx:  markIdx,
				mark:     mark,
				op:       op,
			})
		}
	}
	return out
}
