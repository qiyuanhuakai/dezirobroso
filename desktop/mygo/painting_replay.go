package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"dezirobroso/internal/motionpreview"
	"dezirobroso/internal/timeline"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type replayLayerItem struct {
	id        string
	name      string
	alternate bool
	enabled   bool
	defaultOn bool
}

type replayRenderJob struct {
	generation uint64
	timeMS     int64
	engine     *timeline.PlaybackEngine
}

type studioReplay struct {
	projectPath string
	revisionID  string
	title       string

	proj   *timeline.ProjectData
	tl     timeline.Timeline
	engine *timeline.PlaybackEngine

	canvas ui.Element
	bitmap *ui.Bitmap
	image  *image.NRGBA
	info   timeline.FrameInfo
	zoom   float32
	pan    ui.Point

	mode       string
	timeMS     int64
	playing    bool
	finished   bool
	speed      float64
	speedLabel string
	playStart  time.Time
	playBaseMS int64
	timer      *time.Timer
	ticket     uint64

	layers        []replayLayerItem
	sidebarTab    string // "stages" | "layers" | "timeline"
	showGuides    bool
	hasGuides     bool
	durationMS    int64
	overlap       float64
	durationDraft string
	overlapDraft  string
	customTL      bool

	explodeEnabled    bool
	explodeDurationMS int64
	explodeDurDraft   string
	explodeStyle      string
	explodeStyleLabel string
	explodeReassemble bool
	explodeMaxLayers  int
	explodeMaxDraft   string

	cursorEnabled    bool
	cursorStyle      string
	cursorStyleLabel string
	cursorTrail      bool
	includeVariants  bool

	// Motion preview appended after the painting and explode frames on export.
	// It only affects MP4 export, never the interactive scrub.
	motionEnabled     bool
	motionModelDraft  string
	motionTakeDraft   string
	motionCanvasDraft string
	motionDurDraft    string
	motionBlendDraft  string
	motionPhysics     bool
	motionDurationMS  int64
	motionBlendMS     int64

	ctx       context.Context
	cancel    context.CancelFunc
	jobs      chan replayRenderJob
	renderGen uint64
	rendering bool

	exportResolution string
	exporting        bool
	exportProgress   string
	exportCancel     context.CancelFunc
	message          string
}

var replaySpeedChoices = []struct {
	label string
	value float64
}{
	{"0.5×", 0.5},
	{"1×", 1.0},
	{"2×", 2.0},
	{"4×", 4.0},
	{"8×", 8.0},
}

var replayResolutionChoices = []struct {
	label string
	spec  string
}{
	{"原画尺寸", "native"},
	{"720p", "720p"},
	{"1080p", "1080p"},
}

var replayExplodeStyleChoices = []struct {
	label string
	style string
}{
	{"等轴 2.5D", timeline.ExplodeStyleIsometric},
	{"水平扇展", timeline.ExplodeStyleHorizontal},
	{"斜向层叠", timeline.ExplodeStyleCascade},
	{"长卷扫视", timeline.ExplodeStyleSweep},
	{"多排展墙", timeline.ExplodeStyleShelf},
}

var replayCursorStyleChoices = []struct {
	label string
	style string
}{
	{"画笔", timeline.CursorStyleBrush},
	{"钢笔", timeline.CursorStylePen},
	{"笔刷环", timeline.CursorStyleRing},
}

func replayCursorStyleLabels() []string {
	out := make([]string, len(replayCursorStyleChoices))
	for i, c := range replayCursorStyleChoices {
		out[i] = c.label
	}
	return out
}

func replayCursorLabelFor(styleName string) string {
	for _, c := range replayCursorStyleChoices {
		if c.style == styleName {
			return c.label
		}
	}
	return replayCursorStyleChoices[0].label
}

func replayCursorStyleForLabel(label string) string {
	for _, c := range replayCursorStyleChoices {
		if c.label == label {
			return c.style
		}
	}
	return timeline.CursorStyleBrush
}

func replayExplodeStyleLabels() []string {
	out := make([]string, len(replayExplodeStyleChoices))
	for i, c := range replayExplodeStyleChoices {
		out[i] = c.label
	}
	return out
}

func replayExplodeLabelFor(styleName string) string {
	for _, c := range replayExplodeStyleChoices {
		if c.style == styleName {
			return c.label
		}
	}
	return replayExplodeStyleChoices[0].label
}

func replayExplodeStyleForLabel(label string) string {
	for _, c := range replayExplodeStyleChoices {
		if c.label == label {
			return c.style
		}
	}
	return timeline.ExplodeStyleIsometric
}

func replaySpeedLabels() []string {
	out := make([]string, len(replaySpeedChoices))
	for i, c := range replaySpeedChoices {
		out[i] = c.label
	}
	return out
}

func replayResolutionLabels() []string {
	out := make([]string, len(replayResolutionChoices))
	for i, c := range replayResolutionChoices {
		out[i] = c.label
	}
	return out
}

func (s *studio) canOpenReplay() bool {
	return !s.shut && !s.busy && !s.opening && !s.outputBusy &&
		s.frame != nil && s.frame.request == s.request &&
		s.edit == nil && s.restore == nil && s.export == nil
}

func (s *studio) openReplay() {
	if !s.canOpenReplay() {
		return
	}
	projectPath := s.frame.request.path
	revID := s.frame.snapshot.Revision.ID
	title := s.frame.snapshot.Revision.Brief.Title
	if title == "" {
		title = filepath.Base(projectPath)
	}
	s.pickArmed = false

	if s.window == nil {
		proj, err := timeline.LoadProject(context.Background(), projectPath)
		if err != nil {
			s.message = err.Error()
			return
		}
		r, err := newStudioReplay(projectPath, revID, title, proj)
		if err != nil {
			s.message = err.Error()
			return
		}
		s.closeReplay()
		s.replay = r
		s.submitReplayRender(r)
		return
	}

	window := s.window
	ctx := s.startRasterOperation()
	go func() {
		proj, err := timeline.LoadProject(ctx, projectPath)
		var r *studioReplay
		if err == nil {
			r, err = newStudioReplay(projectPath, revID, title, proj)
		}
		window.Update(func() {
			defer s.refresh()
			if !s.finishRasterOperation(err) {
				if r != nil {
					r.close()
				}
				return
			}
			s.closeReplay()
			s.replay = r
			go s.replayWorker(r, window)
			s.submitReplayRender(r)
		})
	}()
}

func (s *studio) closeReplay() {
	if r := s.replay; r != nil {
		if r.exporting {
			r.exporting = false
			r.exportProgress = ""
			s.outputBusy = false
			s.outputCancel = nil
		}
		r.close()
		s.replay = nil
	}
}

func newStudioReplay(projectPath, revID, title string, proj *timeline.ProjectData) (*studioReplay, error) {
	rev, err := proj.FindRevision(revID)
	if err != nil {
		rev, err = proj.FindRevision("")
		if err != nil {
			return nil, err
		}
		revID = rev.ID
	}

	hasGuides := len(rev.Brief.Guides) > 0
	if !hasGuides && len(proj.Revisions) > 0 && len(proj.Revisions[0].Brief.Guides) > 0 {
		hasGuides = true
	}

	layers := make([]replayLayerItem, 0, len(rev.Layers))
	for i := len(rev.Layers) - 1; i >= 0; i-- {
		layer := rev.Layers[i]
		if layer.ReferenceOnly {
			continue
		}
		name := layer.Name
		if name == "" {
			name = layer.ID
		}
		def := !layer.Alternate
		layers = append(layers, replayLayerItem{
			id:        layer.ID,
			name:      name,
			alternate: layer.Alternate,
			enabled:   def,
			defaultOn: def,
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	r := &studioReplay{
		projectPath:       projectPath,
		revisionID:        revID,
		title:             title,
		proj:              proj,
		zoom:              1,
		mode:              timeline.ModeComposed,
		speed:             1.0,
		speedLabel:        "1×",
		layers:            layers,
		sidebarTab:        "stages",
		showGuides:        hasGuides,
		hasGuides:         hasGuides,
		durationMS:        0, // 0 = derive the painting length from the artwork
		overlap:           timeline.DefaultOverlap,
		durationDraft:     "",
		overlapDraft:      fmt.Sprintf("%.2f", timeline.DefaultOverlap),
		explodeDurationMS: 8000,
		explodeDurDraft:   "8",
		explodeStyle:      timeline.ExplodeStyleIsometric,
		explodeStyleLabel: replayExplodeStyleChoices[0].label,
		explodeReassemble: true,
		explodeMaxDraft:   "0",
		cursorStyle:       timeline.CursorStyleBrush,
		cursorStyleLabel:  replayCursorStyleChoices[0].label,
		cursorTrail:       true,
		motionBlendDraft:  "0.5",
		motionBlendMS:     500,
		ctx:               ctx,
		cancel:            cancel,
		jobs:              make(chan replayRenderJob, 1),
		exportResolution:  replayResolutionChoices[0].label,
	}
	if err := r.rebuildEngine(false); err != nil {
		cancel()
		return nil, err
	}
	return r, nil
}

func (r *studioReplay) close() {
	r.pause()
	if r.exportCancel != nil {
		r.exportCancel()
		r.exportCancel = nil
	}
	if r.cancel != nil {
		r.cancel()
	}
}

func (r *studioReplay) fit() {
	r.zoom, r.pan = 1, ui.Point{}
}

func (r *studioReplay) selectedLayerFilter() []string {
	matchesDefault := true
	var selected []string
	for _, item := range r.layers {
		if item.enabled != item.defaultOn {
			matchesDefault = false
		}
		if item.enabled {
			selected = append(selected, item.id)
		}
	}
	if matchesDefault {
		return nil
	}
	return selected
}

func (r *studioReplay) enabledLayerCount() int {
	n := 0
	for _, item := range r.layers {
		if item.enabled {
			n++
		}
	}
	return n
}

func (r *studioReplay) playbackOptions() timeline.PlaybackOptions {
	guides := r.showGuides
	return timeline.PlaybackOptions{
		Scale:       1,
		LayerFilter: r.selectedLayerFilter(),
		ShowGuides:  &guides,
	}
}

func (r *studioReplay) cursorConfig() *timeline.CursorConfig {
	if !r.cursorEnabled {
		return nil
	}
	trail := r.cursorTrail
	return &timeline.CursorConfig{
		Enabled:   true,
		Style:     r.cursorStyle,
		ShowTrail: &trail,
	}
}

func (r *studioReplay) explodeConfig() *timeline.ExplodeConfig {
	if !r.explodeEnabled || r.explodeDurationMS <= 0 {
		return nil
	}
	reassemble := r.explodeReassemble
	return &timeline.ExplodeConfig{
		DurationMS: r.explodeDurationMS,
		Style:      r.explodeStyle,
		Reassemble: &reassemble,
		MaxLayers:  r.explodeMaxLayers,
	}
}

func (r *studioReplay) rebuildEngine(keepCustom bool) error {
	var tl timeline.Timeline
	var err error
	guides := r.showGuides
	filter := r.selectedLayerFilter()
	cursorCfg := r.cursorConfig()
	explodeCfg := r.explodeConfig()

	if keepCustom && r.customTL {
		tl = r.tl
	} else {
		r.customTL = false
		switch r.mode {
		case timeline.ModeHistory:
			tl, err = timeline.BuildFromHistory(r.proj, timeline.HistoryOptions{
				ToRevision:      r.revisionID,
				DurationMS:      r.durationMS,
				IncludeGuides:   &guides,
				IncludeVariants: r.includeVariants,
				LayerFilter:     filter,
				Cursor:          cursorCfg,
				Explode:         explodeCfg,
			})
		case timeline.ModeRevision:
			tl, err = timeline.BuildFromRevisions(r.proj, timeline.HistoryOptions{
				ToRevision:      r.revisionID,
				DurationMS:      r.durationMS,
				IncludeGuides:   &guides,
				IncludeVariants: r.includeVariants,
				LayerFilter:     filter,
				Cursor:          cursorCfg,
				Explode:         explodeCfg,
			})
		default:
			rev, findErr := r.proj.FindRevision(r.revisionID)
			if findErr != nil {
				return findErr
			}
			ov := r.overlap
			if ov == 0 {
				ov = -1 // explicit strict sequential (0 overlap)
			}
			tl, err = timeline.Compose(rev, r.proj.ProjectID, timeline.ComposeOptions{
				RevisionID:      r.revisionID,
				DurationMS:      r.durationMS,
				IncludeGuides:   &guides,
				IncludeVariants: r.includeVariants,
				Overlap:         ov,
				LayerFilter:     filter,
				Cursor:          cursorCfg,
				Explode:         explodeCfg,
			})
		}
		if err != nil {
			return err
		}
	}

	engine, err := timeline.NewPlaybackEngine(r.proj, tl, r.playbackOptions())
	if err != nil {
		return err
	}
	r.tl = tl
	r.engine = engine
	r.timeMS = min(max(r.timeMS, 0), tl.TotalDurationMS)
	r.finished = tl.TotalDurationMS > 0 && r.timeMS >= tl.TotalDurationMS
	if _, info, evalErr := engine.Evaluate(r.timeMS); evalErr == nil {
		r.info = info
	}
	return nil
}

func (r *studioReplay) strokeStops() []int64 {
	stops := make([]int64, 0, len(r.tl.Events)+2)
	stops = append(stops, 0)
	for _, ev := range r.tl.Events {
		t := min(max(ev.EndMS, 0), r.tl.TotalDurationMS)
		stops = append(stops, t)
	}
	if r.tl.TotalDurationMS > 0 {
		stops = append(stops, r.tl.TotalDurationMS)
	}
	slices.Sort(stops)
	return slices.Compact(stops)
}

func (r *studioReplay) stageTargetMS(index int) int64 {
	if index < 0 || index >= len(r.tl.Stages) {
		return 0
	}
	st := r.tl.Stages[index]
	if st.ID == "reveal" {
		return st.EndMS
	}
	if st.ID == timeline.StageLayerExplode && st.EndMS > st.StartMS {
		// Jump into peak showcase (~45%) so clicking "拆层爆炸" displays fanned-out 2.5D layers immediately.
		return st.StartMS + (st.EndMS-st.StartMS)*45/100
	}
	// Stage ranges may share boundary timestamps (stage[i-1].EndMS == stage[i].StartMS).
	// Offset by 1 ms when non-empty so Evaluate resolves strictly inside stage[i].
	if index > 0 && st.EndMS > st.StartMS {
		return st.StartMS + 1
	}
	return st.StartMS
}

func (r *studioReplay) pause() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.ticket++
	r.playing = false
}

func (r *studioReplay) play(now time.Time) {
	if r.tl.TotalDurationMS <= 0 {
		return
	}
	if r.finished || r.timeMS >= r.tl.TotalDurationMS {
		r.timeMS = 0
		r.finished = false
	}
	r.playStart = now
	r.playBaseMS = r.timeMS
	r.playing = true
	r.finished = false
}

// tick advances playback using wall-clock elapsed time scaled by playback speed.
func (r *studioReplay) tick(now time.Time) bool {
	if !r.playing {
		return false
	}
	elapsed := max(0, now.Sub(r.playStart))
	nextMS := r.playBaseMS + int64(math.Round(float64(elapsed)/float64(time.Millisecond)*r.speed))
	if nextMS >= r.tl.TotalDurationMS {
		r.timeMS = r.tl.TotalDurationMS
		r.pause()
		r.finished = true
		return true
	}
	if nextMS == r.timeMS {
		return false
	}
	r.timeMS = nextMS
	return true
}

func (r *studioReplay) applySpeed(now time.Time) {
	for _, c := range replaySpeedChoices {
		if c.label == r.speedLabel {
			if r.playing {
				r.tick(now)
				r.playStart = now
				r.playBaseMS = r.timeMS
			}
			r.speed = c.value
			return
		}
	}
}

func (r *studioReplay) resolutionSpec() string {
	for _, c := range replayResolutionChoices {
		if c.label == r.exportResolution {
			return c.spec
		}
	}
	return "native"
}

func (s *studio) replayWorker(r *studioReplay, window *mygo.Window) {
	for {
		select {
		case <-r.ctx.Done():
			return
		case job := <-r.jobs:
			if r.ctx.Err() != nil {
				return
			}
			img, info, err := job.engine.RenderAt(r.ctx, job.timeMS)
			if r.ctx.Err() != nil {
				return
			}
			window.Update(func() {
				if s.shut || s.replay != r || job.generation != r.renderGen {
					return
				}
				r.rendering = false
				if err != nil {
					r.message = err.Error()
					s.refreshFrame()
					return
				}
				r.applyRenderedFrame(img, info)
				r.canvas.Repaint()
				s.refreshFrame()
			})
		}
	}
}

func (r *studioReplay) applyRenderedFrame(img *image.NRGBA, info timeline.FrameInfo) {
	r.image = img
	r.info = info
	if r.bitmap == nil {
		r.bitmap = ui.NewBitmap(img)
	} else {
		r.bitmap.Update(img)
	}
}

func (s *studio) submitReplayRender(r *studioReplay) {
	if r == nil || r.engine == nil {
		return
	}
	if _, info, err := r.engine.Evaluate(r.timeMS); err == nil {
		r.info = info
	}
	if s.window == nil {
		img, info, err := r.engine.RenderAt(r.ctx, r.timeMS)
		if err != nil {
			r.message = err.Error()
			return
		}
		r.applyRenderedFrame(img, info)
		return
	}
	r.renderGen++
	r.rendering = true
	job := replayRenderJob{
		generation: r.renderGen,
		timeMS:     r.timeMS,
		engine:     r.engine,
	}
	select {
	case <-r.jobs:
	default:
	}
	r.jobs <- job
}

func (s *studio) seekReplayMS(r *studioReplay, ms int64) {
	ms = min(max(ms, 0), r.tl.TotalDurationMS)
	r.timeMS = ms
	r.finished = r.tl.TotalDurationMS > 0 && ms >= r.tl.TotalDurationMS
	r.message = ""
	s.submitReplayRender(r)
	s.refreshFrame()
}

func (s *studio) stepReplayStroke(r *studioReplay, delta int) {
	r.pause()
	stops := r.strokeStops()
	if len(stops) == 0 {
		return
	}
	target := r.timeMS
	if delta > 0 {
		for _, t := range stops {
			if t > r.timeMS {
				target = t
				break
			}
		}
	} else if delta < 0 {
		for i := len(stops) - 1; i >= 0; i-- {
			if stops[i] < r.timeMS {
				target = stops[i]
				break
			}
		}
	}
	s.seekReplayMS(r, target)
}

func (s *studio) jumpReplayStage(r *studioReplay, stageIndex int) {
	r.pause()
	s.seekReplayMS(r, r.stageTargetMS(stageIndex))
}

func (s *studio) switchReplayMode(r *studioReplay, mode string) {
	if r.mode == mode && !r.customTL {
		return
	}
	r.pause()
	prevMode := r.mode
	r.mode = mode
	r.timeMS = 0
	r.message = ""
	if err := r.rebuildEngine(false); err != nil {
		r.mode = prevMode
		r.message = err.Error()
		return
	}
	s.submitReplayRender(r)
}

func (s *studio) applyReplayLayerFilter(r *studioReplay, changedIdx int) {
	if r.enabledLayerCount() == 0 && changedIdx >= 0 && changedIdx < len(r.layers) {
		r.layers[changedIdx].enabled = true
		r.message = "至少保留一个可见图层。"
		return
	}
	r.pause()
	r.message = ""
	if err := r.rebuildEngine(r.customTL); err != nil {
		r.message = err.Error()
		return
	}
	s.submitReplayRender(r)
}

func (s *studio) resetReplayLayers(r *studioReplay) {
	r.pause()
	for i := range r.layers {
		r.layers[i].enabled = r.layers[i].defaultOn
	}
	r.message = ""
	if err := r.rebuildEngine(r.customTL); err != nil {
		r.message = err.Error()
		return
	}
	s.submitReplayRender(r)
}

func (s *studio) applyReplayGuides(r *studioReplay) {
	r.pause()
	r.message = ""
	if err := r.rebuildEngine(r.customTL); err != nil {
		r.message = err.Error()
		return
	}
	s.submitReplayRender(r)
}

func (s *studio) applyReplayTiming(r *studioReplay) {
	r.pause()
	draft := strings.TrimSpace(r.durationDraft)
	// An empty draft (or "auto") lets the timeline size itself from the artwork.
	var durationMS int64
	if draft != "" && !strings.EqualFold(draft, "auto") {
		sec, err := strconv.ParseFloat(draft, 64)
		if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 1 || sec > 600 {
			r.message = "回放时长须留空（按画面自动推算）或在 1 到 600 秒之间。"
			return
		}
		durationMS = int64(math.Round(sec * 1000))
	}
	overlap := r.overlap
	if r.mode == timeline.ModeComposed {
		ov, ovErr := strconv.ParseFloat(strings.TrimSpace(r.overlapDraft), 64)
		if ovErr != nil || math.IsNaN(ov) || math.IsInf(ov, 0) || ov < 0 || ov > 0.5 {
			r.message = "重叠比例须在 0 到 0.5 之间。"
			return
		}
		overlap = ov
	}
	r.durationMS = durationMS
	r.overlap = overlap
	if durationMS > 0 {
		r.durationDraft = formatSecondsDraft(durationMS)
	} else {
		r.durationDraft = ""
	}
	r.overlapDraft = fmt.Sprintf("%.2f", r.overlap)
	if r.explodeEnabled {
		if err := r.parseExplodeSettings(); err != nil {
			r.message = err.Error()
			return
		}
	}
	r.message = ""
	if err := r.rebuildEngine(false); err != nil {
		r.message = err.Error()
		return
	}
	s.submitReplayRender(r)
}

func (r *studioReplay) parseExplodeSettings() error {
	sec, err := strconv.ParseFloat(strings.TrimSpace(r.explodeDurDraft), 64)
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 1 || sec > 60 {
		return errors.New("拆层爆炸时长须在 1 到 60 秒之间。")
	}
	maxText := strings.TrimSpace(r.explodeMaxDraft)
	maxLayers := 0
	if maxText != "" {
		parsed, parseErr := strconv.Atoi(maxText)
		if parseErr != nil || parsed < 0 || parsed > 256 {
			return errors.New("合并层数须为 0 到 256 的整数（0 表示全部原层）。")
		}
		maxLayers = parsed
	}
	r.explodeDurationMS = int64(math.Round(sec * 1000))
	r.explodeDurDraft = formatSecondsDraft(r.explodeDurationMS)
	r.explodeMaxLayers = maxLayers
	r.explodeMaxDraft = strconv.Itoa(maxLayers)
	return nil
}

// parseMotionSettings validates the motion preview drafts and stores them.
// An empty duration means "play the take once", matching the CLI default.
func (r *studioReplay) parseMotionSettings() error {
	if !r.motionEnabled {
		return nil
	}
	if strings.TrimSpace(r.motionModelDraft) == "" {
		return errors.New("请先选择动态预览模型（.inp 或 .dzpet）。")
	}
	durMS := int64(0)
	if text := strings.TrimSpace(r.motionDurDraft); text != "" {
		sec, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec > 600 {
			return errors.New("动态预览时长须在 0 到 600 秒之间（留空表示按动作时间线播一遍）。")
		}
		durMS = int64(math.Round(sec * 1000))
	}
	if durMS == 0 && strings.TrimSpace(r.motionTakeDraft) == "" {
		return errors.New("动态预览需要动作时间线，或填写预览时长。")
	}
	blendMS := int64(0)
	if text := strings.TrimSpace(r.motionBlendDraft); text != "" {
		sec, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec > 30 {
			return errors.New("动态预览过渡须在 0 到 30 秒之间。")
		}
		blendMS = int64(math.Round(sec * 1000))
	}
	if spec := strings.TrimSpace(r.motionCanvasDraft); spec != "" {
		if _, _, err := motionpreview.ParseCanvasSpec(spec); err != nil {
			return err
		}
	}
	r.motionDurationMS = durMS
	r.motionBlendMS = blendMS
	return nil
}

// motionPostSegment builds the post segment for ExportVideo. It loads the model
// and take, so it must not run on the UI thread.
func (r *studioReplay) motionPostSegment(ctx context.Context) (*timeline.PostSegment, error) {
	matteRGB, err := timeline.ParseMatteRGB("")
	if err != nil {
		return nil, err
	}
	canvasW, canvasH := 0, 0
	if spec := strings.TrimSpace(r.motionCanvasDraft); spec != "" {
		if canvasW, canvasH, err = motionpreview.ParseCanvasSpec(spec); err != nil {
			return nil, err
		}
	}
	return motionpreview.Build(ctx, motionpreview.Options{
		Model:    strings.TrimSpace(r.motionModelDraft),
		Take:     strings.TrimSpace(r.motionTakeDraft),
		Duration: time.Duration(r.motionDurationMS) * time.Millisecond,
		Loop:     1,
		Physics:  r.motionPhysics,
		CanvasW:  canvasW,
		CanvasH:  canvasH,
		Blend:    motionpreview.BlendFrames(time.Duration(r.motionBlendMS)*time.Millisecond, timeline.DefaultFPS),
		FPS:      timeline.DefaultFPS,
		MatteRGB: matteRGB,
	})
}

func (s *studio) applyReplayMotion(r *studioReplay) {
	r.pause()
	if err := r.parseMotionSettings(); err != nil {
		r.message = err.Error()
		return
	}
	r.message = "动态预览设置已应用，导出 MP4 时生效。"
}

func (s *studio) chooseReplayMotionFile(r *studioReplay, take bool) {
	window := s.window
	if window == nil || s.opening || r.exporting {
		return
	}
	r.pause()
	s.opening = true
	title := "选择动态预览模型"
	filters := []mygo.FileFilter{{Name: "Inochi2D 模型", Extensions: []string{"inp", "dzpet"}}}
	if take {
		title = "选择动作时间线 JSON"
		filters = []mygo.FileFilter{{Name: "动作时间线 JSON", Extensions: []string{"json"}}}
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  window,
			Title:   title,
			Filters: filters,
		})
		window.Update(func() {
			defer s.refresh()
			s.opening = false
			if s.shut || s.replay != r {
				return
			}
			if err != nil {
				r.message = err.Error()
				return
			}
			if len(paths) == 0 {
				return
			}
			if take {
				r.motionTakeDraft = paths[0]
			} else {
				r.motionModelDraft = paths[0]
			}
			r.message = ""
		})
	}()
}

func (s *studio) applyReplayExplodeStyle(r *studioReplay) {
	r.explodeStyle = replayExplodeStyleForLabel(r.explodeStyleLabel)
	s.applyReplayExplode(r)
}

func (s *studio) applyReplayCursorStyle(r *studioReplay) {
	r.cursorStyle = replayCursorStyleForLabel(r.cursorStyleLabel)
	s.applyReplayCursor(r)
}

func (s *studio) applyReplayCursor(r *studioReplay) {
	r.pause()
	r.message = ""
	if r.customTL {
		cp := r.tl
		if err := timeline.ApplyCursor(&cp, r.cursorConfig()); err != nil {
			r.message = err.Error()
			return
		}
		r.tl = cp
		if err := r.rebuildEngine(true); err != nil {
			r.message = err.Error()
			return
		}
	} else {
		if err := r.rebuildEngine(false); err != nil {
			r.message = err.Error()
			return
		}
	}
	s.submitReplayRender(r)
}

func (s *studio) applyReplayVariants(r *studioReplay) {
	r.pause()
	r.message = ""
	if err := r.rebuildEngine(false); err != nil {
		r.message = err.Error()
		return
	}
	s.submitReplayRender(r)
}

func (s *studio) applyReplayExplode(r *studioReplay) {
	r.pause()
	if r.explodeEnabled {
		if err := r.parseExplodeSettings(); err != nil {
			r.message = err.Error()
			return
		}
	}
	r.message = ""
	if r.customTL {
		cp := r.tl
		if err := timeline.ApplyExplode(&cp, r.explodeConfig()); err != nil {
			r.message = err.Error()
			return
		}
		r.tl = cp
		if err := r.rebuildEngine(true); err != nil {
			r.message = err.Error()
			return
		}
	} else {
		if err := r.rebuildEngine(false); err != nil {
			r.message = err.Error()
			return
		}
	}
	s.submitReplayRender(r)
}

func (s *studio) loadReplayTimelineFile(r *studioReplay, path string) {
	r.pause()
	tl, err := timeline.LoadTimeline(path)
	if err != nil {
		r.message = err.Error()
		return
	}
	guides := tl.IncludeGuides
	opts := timeline.PlaybackOptions{
		Scale:       1,
		LayerFilter: r.selectedLayerFilter(),
		ShowGuides:  &guides,
	}
	engine, err := timeline.NewPlaybackEngine(r.proj, tl, opts)
	if err != nil {
		r.message = err.Error()
		return
	}
	r.tl = tl
	r.engine = engine
	r.mode = tl.Mode
	r.showGuides = tl.IncludeGuides
	r.includeVariants = tl.IncludeVariants
	if tl.Cursor.Active() {
		r.cursorEnabled = true
		r.cursorStyle = tl.Cursor.ResolvedStyle()
		r.cursorStyleLabel = replayCursorLabelFor(r.cursorStyle)
		r.cursorTrail = tl.Cursor.ShouldShowTrail()
	} else {
		r.cursorEnabled = false
	}
	paintDur := tl.PaintEndMS()
	if paintDur <= 0 {
		paintDur = tl.TotalDurationMS
	}
	r.durationMS = paintDur
	r.durationDraft = formatSecondsDraft(paintDur)
	if tl.Explode.Enabled() {
		r.explodeEnabled = true
		r.explodeDurationMS = tl.Explode.DurationMS
		r.explodeDurDraft = formatSecondsDraft(tl.Explode.DurationMS)
		r.explodeStyle = tl.Explode.ResolvedStyle()
		r.explodeStyleLabel = replayExplodeLabelFor(r.explodeStyle)
		r.explodeReassemble = tl.Explode.ShouldReassemble()
		r.explodeMaxLayers = tl.Explode.MaxLayers
		r.explodeMaxDraft = strconv.Itoa(tl.Explode.MaxLayers)
	} else {
		r.explodeEnabled = false
	}
	r.customTL = true
	r.timeMS = 0
	r.finished = false
	r.message = "已载入 " + filepath.Base(path)
	s.submitReplayRender(r)
}

func (s *studio) saveReplayTimelineFile(r *studioReplay, path string) {
	if err := timeline.SaveTimeline(path, r.tl, true); err != nil {
		r.message = err.Error()
		return
	}
	r.message = "已保存 " + filepath.Base(path)
}

func (s *studio) chooseLoadReplayTimeline(r *studioReplay) {
	window := s.window
	if window == nil || s.opening || r.exporting {
		return
	}
	r.pause()
	s.opening = true
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  window,
			Title:   "载入绘画时间线 JSON",
			Filters: []mygo.FileFilter{{Name: "绘画时间线 JSON", Extensions: []string{"json"}}},
		})
		window.Update(func() {
			defer s.refresh()
			s.opening = false
			if s.shut || s.replay != r {
				return
			}
			if err != nil {
				r.message = err.Error()
			} else if len(paths) > 0 {
				s.loadReplayTimelineFile(r, paths[0])
			}
		})
	}()
}

func (s *studio) chooseSaveReplayTimeline(r *studioReplay) {
	window := s.window
	if window == nil || s.opening || r.exporting {
		return
	}
	r.pause()
	defaultPath := filepath.Join(filepath.Dir(r.projectPath), r.revisionID+"-painting-timeline.json")
	s.opening = true
	go func() {
		chosen, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      window,
			Title:       "保存绘画时间线 JSON",
			DefaultPath: defaultPath,
			Filters:     []mygo.FileFilter{{Name: "绘画时间线 JSON", Extensions: []string{"json"}}},
		})
		window.Update(func() {
			defer s.refresh()
			s.opening = false
			if s.shut || s.replay != r {
				return
			}
			if err != nil {
				r.message = err.Error()
			} else if chosen != "" {
				if filepath.Ext(chosen) == "" {
					chosen += ".json"
				}
				s.saveReplayTimelineFile(r, chosen)
			}
		})
	}()
}

func (s *studio) exportReplayVideoDialog(r *studioReplay) {
	window := s.window
	if window == nil || s.opening || r.exporting {
		return
	}
	r.pause()
	suggested := filepath.Join(filepath.Dir(r.projectPath), fmt.Sprintf("%s-replay-%s.mp4", r.revisionID, r.mode))
	s.opening = true
	go func() {
		chosen, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      window,
			Title:       "导出绘画回放 MP4",
			DefaultPath: suggested,
			Filters:     []mygo.FileFilter{{Name: "MP4 视频", Extensions: []string{"mp4"}}},
		})
		window.Update(func() {
			defer s.refresh()
			s.opening = false
			if s.shut || s.replay != r {
				return
			}
			if err != nil {
				r.message = err.Error()
				return
			}
			if chosen == "" {
				return
			}
			if filepath.Ext(chosen) == "" {
				chosen += ".mp4"
			}
			s.startReplayVideoExport(r, chosen)
		})
	}()
}

func (s *studio) startReplayVideoExport(r *studioReplay, outPath string) {
	window := s.window
	if window == nil || r.exporting {
		return
	}
	// Use a dedicated PlaybackEngine so video export never shares session caches with the interactive worker.
	exportEngine, err := timeline.NewPlaybackEngine(r.proj, r.tl, r.playbackOptions())
	if err != nil {
		r.message = err.Error()
		return
	}
	ctx, cancel := context.WithCancel(r.ctx)
	r.exporting = true
	r.exportCancel = cancel
	r.exportProgress = "正在准备导出 MP4…"
	r.message = ""
	s.outputBusy = true
	s.outputCancel = cancel
	resSpec := r.resolutionSpec()
	go func() {
		defer cancel()
		var report timeline.VideoExportReport
		var expErr error
		var post *timeline.PostSegment
		if r.motionEnabled {
			if err := r.parseMotionSettings(); err != nil {
				expErr = err
			} else {
				post, expErr = r.motionPostSegment(ctx)
			}
		}
		if expErr == nil {
			report, expErr = timeline.ExportVideo(ctx, exportEngine, timeline.VideoExportOptions{
				Out:        outPath,
				FPS:        timeline.DefaultFPS,
				Resolution: resSpec,
				Overwrite:  true,
				Post:       post,
				OnProgress: func(done, total int) {
					window.Update(func() {
						if s.shut || s.replay != r || !r.exporting {
							return
						}
						r.exportProgress = fmt.Sprintf("正在导出 MP4 · %d / %d 帧", done, total)
						s.refreshFrame()
					})
				},
			})
		}
		window.Update(func() {
			defer s.refresh()
			if s.shut || s.replay != r {
				return
			}
			r.exporting = false
			r.exportCancel = nil
			r.exportProgress = ""
			s.outputBusy = false
			s.outputCancel = nil
			if errors.Is(expErr, context.Canceled) {
				r.message = "已取消 MP4 导出。"
			} else if errors.Is(expErr, os.ErrExist) {
				r.message = "目标文件已存在。请选择一个新文件名。"
			} else if expErr != nil {
				r.message = expErr.Error()
			} else {
				r.message = fmt.Sprintf("已导出 %s（%d×%d · %d 帧）", filepath.Base(report.File), report.Size[0], report.Size[1], report.Frames)
			}
		})
	}()
}

func (s *studio) scheduleReplayTick(r *studioReplay) {
	window := s.window
	if window == nil || !r.playing {
		return
	}
	ticket := r.ticket
	r.timer = time.AfterFunc(33*time.Millisecond, func() {
		window.Update(func() {
			if s.shut || s.replay != r || !r.playing || ticket != r.ticket {
				return
			}
			changed := r.tick(time.Now())
			if changed {
				s.submitReplayRender(r)
			}
			if r.playing {
				s.scheduleReplayTick(r)
				s.refreshFrame()
			} else {
				s.refresh()
			}
		})
	})
}

func (s *studio) toggleReplayPlay(r *studioReplay) {
	if r.playing {
		r.tick(time.Now())
		r.pause()
		s.submitReplayRender(r)
		return
	}
	r.play(time.Now())
	s.submitReplayRender(r)
	s.scheduleReplayTick(r)
}

func formatSecondsDraft(ms int64) string {
	if ms%1000 == 0 {
		return strconv.FormatInt(ms/1000, 10)
	}
	return fmt.Sprintf("%.1f", float64(ms)/1000.0)
}

func replayTimecode(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	return fmt.Sprintf("%02d:%02d.%02d", ms/60000, (ms/1000)%60, (ms%1000)/10)
}

func (s *studio) replayView() {
	r := s.replay
	if r == nil {
		return
	}
	disabled := s.opening || r.exporting

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// Top header bar (mirrors stagePanel, keeps s.frame intact for instant return).
		ui.Row().Style(style.Height(56), style.Width(style.Percent(100)), s.headerBackground(), style.Gap(8), style.Padding(0, 14, 0, 14), style.Align(style.Center)).Children(func() {
			s.button("replay-close", "返回画稿", false).Disabled(disabled).OnClick(func() {
				defer s.refresh()
				s.closeReplay()
			})
			ui.Text("绘画回放").Style(style.FontWeight(style.Bold), style.FontSize(17))
			ui.Box().Style(style.Width(1), style.Height(21), style.Background(style.Palette.Border), style.Margin(0, 4))
			ui.Text(r.title+" · "+r.revisionID).Style(style.FontSize(15), style.Overflow(style.Clip))
			ui.Spacer()
			s.button("replay-zoom-out", "−", false).Style(style.Width(30)).Label("缩小").OnClick(func() {
				defer s.refresh()
				r.zoom = max(.35, r.zoom/1.25)
			})
			s.button("replay-fit", fmt.Sprintf("%d%%", int(math.Round(float64(r.zoom*100)))), false).
				Style(style.Width(68)).Label("适应画布").OnClick(func() {
				defer s.refresh()
				r.fit()
			})
			s.button("replay-zoom-in", "+", false).Style(style.Width(30)).Label("放大").OnClick(func() {
				defer s.refresh()
				r.zoom = min(5, r.zoom*1.25)
			})
			s.settingsButton()
		})
		ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))

		// Main split: left canvas + transport bar, right 278px control sidebar.
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)), style.Align(style.Stretch)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
				// Canvas
				box := ui.Box().Key("replay-canvas").Style(
					style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)),
					style.Background(style.Palette.Background), style.Overflow(style.Clip),
				).Label("回放画布")
				s.panCanvas(box, &r.pan)
				r.canvas = box
				box.Draw(func(p *ui.Painter, rect ui.Rect) {
					w, h := r.engine.CanvasSize()
					if w <= 0 || h <= 0 {
						return
					}
					doc, scale := documentRect(rect, image.Rect(0, 0, w, h), r.zoom, r.pan)
					if scale <= 0 {
						return
					}
					p.Clip(rect, 0, func() {
						p.Fill(ui.Rect{X: doc.X - 1, Y: doc.Y - 1, W: doc.W + 2, H: doc.H + 2}, p.Theme().Border, 0)
						checker(p, doc, scale)
						if r.bitmap != nil {
							p.Image(r.bitmap, doc, ui.FillBox)
						}
					})
				})

				ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))

				// Scrub bar row
				ui.Row().Style(style.Height(36), style.Padding(0, 12), style.Gap(10), style.Align(style.Center), s.chrome()).Children(func() {
					s.liveCaption(func() string { return replayTimecode(r.timeMS) }).Style(style.Width(64))
					maxMS := max(1.0, float64(r.tl.TotalDurationMS))
					scrub := ui.NewSignal(float64(r.timeMS))
					ui.Watch(s.frameUI.Get, func(_, _ int) {
						target := float64(r.timeMS)
						if scrub.Peek() != target {
							scrub.Set(target)
						}
					})
					ui.Watch(scrub.Get, func(next, _ float64) {
						ms := int64(math.Round(next))
						if ms != r.timeMS {
							r.pause()
							s.seekReplayMS(r, ms)
						}
					})
					s.themedSlider(scrub, 0, maxMS, 0, "回放进度").Key("replay-scrub").Style(style.Grow(1)).Disabled(disabled || r.tl.TotalDurationMS <= 0)
					s.liveCaption(func() string { return replayTimecode(r.tl.TotalDurationMS) }).Style(style.Width(64))
				})

				// Transport controls row
				ui.Row().Style(style.Height(46), style.Padding(0, 12), style.Gap(8), style.Align(style.Center), s.chrome()).Children(func() {
					s.button("replay-prev-stroke", "上一笔", false).
						Disabled(func() bool { s.frameUI.Get(); return disabled || r.timeMS <= 0 }).OnClick(func() {
						defer s.refresh()
						s.stepReplayStroke(r, -1)
					})
					playLabel := "播放"
					if r.playing {
						playLabel = "暂停"
					}
					s.button("replay-play", playLabel, true).Disabled(disabled || r.tl.TotalDurationMS <= 0).OnClick(func() {
						defer s.refresh()
						s.toggleReplayPlay(r)
					})
					s.button("replay-next-stroke", "下一笔", false).
						Disabled(func() bool { s.frameUI.Get(); return disabled || r.timeMS >= r.tl.TotalDurationMS }).OnClick(func() {
						defer s.refresh()
						s.stepReplayStroke(r, 1)
					})
					s.selectControl(&r.speedLabel, replaySpeedLabels(), "倍速", disabled, func() {
						r.applySpeed(time.Now())
					}).Style(style.Width(84))
					ui.Spacer()
					s.liveCaption(func() string {
						stage := r.info.StageLabel
						if stage == "" {
							stage = "准备回放"
						}
						return fmt.Sprintf("%s · %d / %d 笔", stage, r.info.Completed, r.info.Total)
					})
				})

				// Status bar
				ui.Row().Style(style.Height(28), style.Padding(0, 12), style.Gap(8), style.Align(style.Center), s.chrome()).Children(func() {
					s.liveCaption(func() string {
						if r.exportProgress != "" {
							return r.exportProgress
						}
						if r.message != "" {
							return r.message
						}
						if r.rendering {
							return "正在渲染回放帧…"
						}
						w, h := r.engine.CanvasSize()
						return fmt.Sprintf("%d × %d px · 拖动画布可平移", w, h)
					})
				})
			})

			ui.Box().Style(style.Width(1), style.Background(style.Palette.Border))

			// Right sidebar (278px, matching animationView).
			ui.Column().Style(style.Width(278), style.MinHeight(0), style.Align(style.Stretch), style.Padding(12, 10), style.Gap(8), s.chrome()).Children(func() {
				// 1. Mode toggle (always visible)
				caption("回放模式")
				ui.Row().Style(style.Gap(4)).Children(func() {
					for _, m := range []struct {
						id, label string
					}{
						{timeline.ModeComposed, "编排回放"},
						{timeline.ModeHistory, "真实历史"},
						{timeline.ModeRevision, "版本演进"},
					} {
						s.button("replay-mode-"+m.id, m.label, r.mode == m.id && !r.customTL).
							Style(style.Grow(1)).Disabled(disabled).OnClick(func() {
							defer s.refresh()
							s.switchReplayMode(r, m.id)
						})
					}
				})
				summary := fmt.Sprintf("共 %d 个版本 · %d 条历史记录", len(r.proj.Revisions), len(r.proj.History))
				if r.customTL {
					summary = "自定义时间线 · " + r.mode
				}
				caption(summary)

				// Sidebar section tabs so Stages, Layers, and Timeline controls stay above the fold.
				ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))
				ui.Row().Style(style.Gap(4)).Children(func() {
					for _, tab := range []struct {
						id, label string
					}{
						{"stages", "阶段"},
						{"layers", "图层"},
						{"timeline", "时间线"},
					} {
						s.button("replay-tab-"+tab.id, tab.label, r.sidebarTab == tab.id).
							Style(style.Grow(1)).Disabled(disabled).OnClick(func() {
							defer s.refresh()
							r.sidebarTab = tab.id
						})
					}
				})

				s.scroll("replay-sidebar").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.Stretch), style.Gap(8)).Children(func() {
						switch r.sidebarTab {
						case "layers":
							if len(r.layers) == 0 {
								caption("当前版本没有可筛选的图层。")
								return
							}
							ui.Row().Style(style.Align(style.Center)).Children(func() {
								caption(fmt.Sprintf("已选 %d / %d 层", r.enabledLayerCount(), len(r.layers)))
								ui.Spacer()
								s.button("replay-layers-reset", "重置图层", false).Disabled(disabled).OnClick(func() {
									defer s.refresh()
									s.resetReplayLayers(r)
								})
							})
							ui.Column().Style(style.Gap(4), style.Align(style.Stretch), style.Width(style.Percent(100))).Children(func() {
								for i := range r.layers {
									idx := i
									item := &r.layers[idx]
									s.checkbox("replay-layer-"+item.id, &item.enabled, item.name, func() {
										s.applyReplayLayerFilter(r, idx)
									}).Disabled(disabled)
								}
							})
						case "timeline":
							s.checkbox("replay-guides", &r.showGuides, "显示构图辅助线", func() {
								s.applyReplayGuides(r)
							}).Disabled(disabled || !r.hasGuides)
							s.checkbox("replay-variants", &r.includeVariants, "包含差分换图层", func() {
								s.applyReplayVariants(r)
							}).Disabled(disabled)

							ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
								caption("时长(秒)")
								s.textField("replay-duration", &r.durationDraft, "留空=按画面自动推算").
									Style(style.Grow(1), style.MinWidth(0), style.Height(30)).Disabled(disabled)
								if r.mode == timeline.ModeComposed {
									caption("重叠")
									s.textField("replay-overlap", &r.overlapDraft, "重叠比例").
										Style(style.Width(54), style.Height(30)).Disabled(disabled)
								}
							})
							s.button("replay-apply-timing", "应用节奏", false).
								Style(style.Width(style.Percent(100))).Disabled(disabled).OnClick(func() {
								defer s.refresh()
								s.applyReplayTiming(r)
							})

							ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))
							s.checkbox("replay-cursor", &r.cursorEnabled, "显示画笔光标", func() {
								s.applyReplayCursor(r)
							}).Disabled(disabled)
							if r.cursorEnabled {
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									caption("光标")
									s.selectControl(&r.cursorStyleLabel, replayCursorStyleLabels(), "光标风格", disabled, func() {
										s.applyReplayCursorStyle(r)
									}).Style(style.Grow(1))
								})
								s.checkbox("replay-cursor-trail", &r.cursorTrail, "画笔拖尾", func() {
									s.applyReplayCursor(r)
								}).Disabled(disabled)
							}

							ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))
							s.checkbox("replay-explode", &r.explodeEnabled, "画完后拆层爆炸", func() {
								s.applyReplayExplode(r)
							}).Disabled(disabled)
							if r.explodeEnabled {
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									caption("风格")
									s.selectControl(&r.explodeStyleLabel, replayExplodeStyleLabels(), "拆层风格", disabled, func() {
										s.applyReplayExplodeStyle(r)
									}).Style(style.Grow(1))
								})
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									caption("拆层(秒)")
									s.textField("replay-explode-duration", &r.explodeDurDraft, "拆层时长（秒）").
										Style(style.Grow(1), style.MinWidth(0), style.Height(30)).Disabled(disabled)
									s.button("replay-apply-explode", "应用", false).Disabled(disabled).OnClick(func() {
										defer s.refresh()
										s.applyReplayExplode(r)
									})
								})
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									caption("合并层数")
									s.textField("replay-explode-max-layers", &r.explodeMaxDraft, "合并层数（0=全部）").
										Style(style.Grow(1), style.MinWidth(0), style.Height(30)).Disabled(disabled)
									caption("0=原层")
								})
								s.checkbox("replay-explode-reassemble", &r.explodeReassemble, "展示后合拢复原", func() {
									s.applyReplayExplode(r)
								}).Disabled(disabled)
							}

							ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))
							s.checkbox("replay-motion", &r.motionEnabled, "拆层后接 Inochi2D 动态预览", func() {
								r.message = ""
							}).Disabled(disabled)
							if r.motionEnabled {
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									s.textField("replay-motion-model", &r.motionModelDraft, "模型 .inp / .dzpet").
										Style(style.Grow(1), style.MinWidth(0), style.Height(30)).Disabled(disabled)
									s.button("replay-motion-model-pick", "选择", false).Disabled(disabled).OnClick(func() {
										defer s.refresh()
										s.chooseReplayMotionFile(r, false)
									})
								})
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									s.textField("replay-motion-take", &r.motionTakeDraft, "动作时间线 JSON").
										Style(style.Grow(1), style.MinWidth(0), style.Height(30)).Disabled(disabled)
									s.button("replay-motion-take-pick", "选择", false).Disabled(disabled).OnClick(func() {
										defer s.refresh()
										s.chooseReplayMotionFile(r, true)
									})
								})
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									caption("时长(秒)")
									s.textField("replay-motion-duration", &r.motionDurDraft, "留空=按动作播一遍").
										Style(style.Grow(1), style.MinWidth(0), style.Height(30)).Disabled(disabled)
									caption("过渡")
									s.textField("replay-motion-blend", &r.motionBlendDraft, "过渡（秒）").
										Style(style.Width(54), style.Height(30)).Disabled(disabled)
								})
								s.textField("replay-motion-canvas", &r.motionCanvasDraft, "画布 WxH（留空=模型包围盒）").
									Style(style.Width(style.Percent(100)), style.Height(30)).Disabled(disabled)
								s.checkbox("replay-motion-physics", &r.motionPhysics, "启用物理驱动", func() {
									r.message = ""
								}).Disabled(disabled)
								s.button("replay-apply-motion", "应用动态预览", false).
									Style(style.Width(style.Percent(100))).Disabled(disabled).OnClick(func() {
									defer s.refresh()
									s.applyReplayMotion(r)
								})
							}

							ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))
							ui.Row().Style(style.Gap(6)).Children(func() {
								s.button("replay-load-json", "载入时间线", false).
									Style(style.Grow(1)).Disabled(disabled).OnClick(func() {
									defer s.refresh()
									s.chooseLoadReplayTimeline(r)
								})
								s.button("replay-save-json", "保存时间线", false).
									Style(style.Grow(1)).Disabled(disabled).OnClick(func() {
									defer s.refresh()
									s.chooseSaveReplayTimeline(r)
								})
							})
						default:
							if len(r.tl.Stages) == 0 {
								caption("当前时间线无阶段分段。")
								return
							}
							caption("点击阶段可直接跳转")
							ui.Column().Style(style.Gap(4), style.Align(style.Stretch)).Children(func() {
								for i, st := range r.tl.Stages {
									idx, stageID, label := i, st.ID, st.Label
									if label == "" {
										label = stageID
									}
									ui.DynamicOn(func() bool { s.frameUI.Get(); return r.info.StageID == stageID }, func(active bool) {
										s.button(fmt.Sprintf("replay-stage-%d", idx), label, active).
											Style(style.Width(style.Percent(100))).Disabled(disabled).OnClick(func() {
											defer s.refresh()
											s.jumpReplayStage(r, idx)
										})
									})
								}
							})
						}
					})
				})

				// 5. Export Video footer
				ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(style.Palette.Border))
				s.selectControl(&r.exportResolution, replayResolutionLabels(), "导出分辨率", disabled).
					Style(style.Width(style.Percent(100)))
				if r.exporting {
					s.button("replay-export-cancel", "取消导出", false).
						Style(style.Width(style.Percent(100))).OnClick(func() {
						defer s.refresh()
						if r.exportCancel != nil {
							r.exportCancel()
						}
					})
				} else {
					s.button("replay-export-mp4", "导出回放 MP4", true).
						Style(style.Width(style.Percent(100))).Disabled(disabled).OnClick(func() {
						defer s.refresh()
						s.exportReplayVideoDialog(r)
					})
				}
			})
		})
	})
}
