package timeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

const (
	Format = "dezirobroso-painting-timeline-v1"

	ModeComposed = "composed"
	ModeRevision = "revision"
	ModeHistory  = "history"

	EventGuideDraw       = "guide_draw"
	EventGuideHide       = "guide_hide"
	EventMarkDraw        = "mark_draw"
	EventMarkErase       = "mark_erase"
	EventMarkModify      = "mark_modify"
	EventRevisionRestore = "revision_restore"

	StageVariants     = "variants"
	StageLayerExplode = "layer_explode"

	ExplodeStyleIsometric  = "isometric"
	ExplodeStyleHorizontal = "horizontal"
	ExplodeStyleCascade    = "cascade"
	ExplodeStyleSweep      = "sweep"
	ExplodeStyleShelf      = "shelf"

	CursorStyleBrush = "brush"
	CursorStylePen   = "pen"
	CursorStyleRing  = "ring"

	EasingLinear    = "linear"
	EasingEaseInOut = "ease_in_out"
	EasingEaseOut   = "ease_out"
	EasingEaseIn    = "ease_in"

	DefaultDurationMS         int64   = 15000
	DefaultHoldFinalMS        int64   = 1500
	DefaultGuideOpacity       float64 = 0.55
	DefaultGuideColor         string  = "#91a99e"
	DefaultOverlap            float64 = 0.15
	DefaultExplodeTiltDeg     float64 = 26.0
	DefaultExplodeSpread      float64 = 1.0
	DefaultExplodeHoldFinalMS int64   = 1000
	DefaultCursorScale        float64 = 1.0

	maxTimelineBytes = 16 << 20
)

// ExplodeConfig configures an optional post-painting 2.5D exploded-layer breakdown outro.
type ExplodeConfig struct {
	DurationMS  int64   `json:"duration_ms"`
	Style       string  `json:"style,omitempty"`
	TiltDeg     float64 `json:"tilt_deg,omitempty"`
	Spread      float64 `json:"spread,omitempty"`
	CardFrame   *bool   `json:"card_frame,omitempty"`
	Reassemble  *bool   `json:"reassemble,omitempty"`
	HoldFinalMS int64   `json:"hold_final_ms,omitempty"`
	MaxLayers   int     `json:"max_layers,omitempty"`
}

func (c *ExplodeConfig) Enabled() bool {
	return c != nil && c.DurationMS > 0
}

func (c *ExplodeConfig) ResolvedStyle() string {
	if c == nil || c.Style == "" {
		return ExplodeStyleIsometric
	}
	return c.Style
}

func (c *ExplodeConfig) ResolvedTiltDeg() float64 {
	if c == nil || c.TiltDeg <= 0 {
		return DefaultExplodeTiltDeg
	}
	return c.TiltDeg
}

func (c *ExplodeConfig) ResolvedSpread() float64 {
	if c == nil || c.Spread <= 0 {
		return DefaultExplodeSpread
	}
	return c.Spread
}

func (c *ExplodeConfig) ShowCardFrame() bool {
	if c == nil || c.CardFrame == nil {
		return true
	}
	return *c.CardFrame
}

func (c *ExplodeConfig) ShouldReassemble() bool {
	if c == nil || c.Reassemble == nil {
		return true
	}
	return *c.Reassemble
}

func (c *ExplodeConfig) ResolvedHoldFinalMS() int64 {
	if !c.Enabled() || !c.ShouldReassemble() {
		return 0
	}
	if c.HoldFinalMS < 0 {
		return 0
	}
	if c.HoldFinalMS == 0 {
		return min(DefaultExplodeHoldFinalMS, c.DurationMS/8)
	}
	return min(c.HoldFinalMS, c.DurationMS/2)
}

func (c *ExplodeConfig) phaseRatios() (expandRatio, holdEndRatio float64) {
	if c.ResolvedStyle() == ExplodeStyleSweep {
		if c.ShouldReassemble() {
			return 0.14, 0.84
		}
		return 0.16, 0.96
	}
	if c.ShouldReassemble() {
		return 0.31, 0.78
	}
	return 0.30, 0.96
}

func (c *ExplodeConfig) Validate() error {
	if c == nil {
		return nil
	}
	if c.DurationMS < 0 {
		return errors.New("E_SCHEMA: explode.duration_ms must be non-negative")
	}
	switch c.Style {
	case "", ExplodeStyleIsometric, ExplodeStyleHorizontal, ExplodeStyleCascade, ExplodeStyleSweep, ExplodeStyleShelf:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported explode style %q (use isometric, horizontal, cascade, sweep, or shelf)", c.Style)
	}
	if !(c.TiltDeg >= 0 && c.TiltDeg <= 60) {
		return errors.New("E_SCHEMA: explode.tilt_deg must be in [0, 60]")
	}
	if !(c.Spread >= 0 && c.Spread <= 3) {
		return errors.New("E_SCHEMA: explode.spread must be in [0, 3]")
	}
	if c.HoldFinalMS < 0 || (c.DurationMS > 0 && c.HoldFinalMS > c.DurationMS) {
		return errors.New("E_SCHEMA: explode.hold_final_ms must be within [0, explode.duration_ms]")
	}
	if c.MaxLayers < 0 {
		return errors.New("E_SCHEMA: explode.max_layers must be non-negative")
	}
	return nil
}

func cloneExplodeConfig(c *ExplodeConfig) *ExplodeConfig {
	if c == nil {
		return nil
	}
	cp := *c
	if c.CardFrame != nil {
		v := *c.CardFrame
		cp.CardFrame = &v
	}
	if c.Reassemble != nil {
		v := *c.Reassemble
		cp.Reassemble = &v
	}
	return &cp
}

// CursorConfig configures an optional live artist brush/pen/reticle cursor overlay
// that tracks the active stroke tip during painting and fades cleanly to zero before reveal.
type CursorConfig struct {
	Enabled   bool    `json:"enabled"`
	Style     string  `json:"style,omitempty"`      // "brush" (default) | "pen" | "ring"
	Scale     float64 `json:"scale,omitempty"`      // default 1.0, range [0.4, 3.0]
	ShowTrail *bool   `json:"show_trail,omitempty"` // default true
}

func (c *CursorConfig) Active() bool {
	return c != nil && c.Enabled
}

func (c *CursorConfig) ResolvedStyle() string {
	if c == nil || c.Style == "" {
		return CursorStyleBrush
	}
	return c.Style
}

func (c *CursorConfig) ResolvedScale() float64 {
	if c == nil || c.Scale <= 0 {
		return DefaultCursorScale
	}
	return c.Scale
}

func (c *CursorConfig) ShouldShowTrail() bool {
	if c == nil || c.ShowTrail == nil {
		return true
	}
	return *c.ShowTrail
}

func (c *CursorConfig) Validate() error {
	if c == nil {
		return nil
	}
	switch c.Style {
	case "", CursorStyleBrush, CursorStylePen, CursorStyleRing:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported cursor style %q (use brush, pen, or ring)", c.Style)
	}
	if c.Scale != 0 && !(c.Scale >= 0.4 && c.Scale <= 3.0) {
		return errors.New("E_SCHEMA: cursor.scale must be in [0.4, 3.0]")
	}
	return nil
}

func cloneCursorConfig(c *CursorConfig) *CursorConfig {
	if c == nil {
		return nil
	}
	cp := *c
	if c.ShowTrail != nil {
		v := *c.ShowTrail
		cp.ShowTrail = &v
	}
	return &cp
}

// ApplyCursor attaches, updates, or disables the live painting cursor overlay on tl.
func ApplyCursor(tl *Timeline, cfg *CursorConfig) error {
	if tl == nil {
		return errors.New("E_SCHEMA: timeline is required")
	}
	if cfg != nil {
		if err := cfg.Validate(); err != nil {
			return err
		}
	}
	if cfg == nil || !cfg.Enabled {
		tl.Cursor = nil
		return tl.Validate()
	}
	cp := cloneCursorConfig(cfg)
	if cp.Style == "" {
		cp.Style = CursorStyleBrush
	}
	if cp.Scale == 0 {
		cp.Scale = DefaultCursorScale
	}
	tl.Cursor = cp
	return tl.Validate()
}

// Timeline describes a replayable painting choreography or recorded history
// without duplicating vector paths or frozen raster assets.
type Timeline struct {
	Format          string          `json:"format"`
	Mode            string          `json:"mode"`
	ProjectID       string          `json:"project_id,omitempty"`
	SourceRevision  string          `json:"source_revision"`
	BaseRevision    string          `json:"base_revision,omitempty"`
	RevisionRange   *[2]string      `json:"revision_range,omitempty"`
	Canvas          [2]int          `json:"canvas"`
	TotalDurationMS int64           `json:"total_duration_ms"`
	IncludeGuides   bool            `json:"include_guides"`
	IncludeVariants bool            `json:"include_variants,omitempty"`
	GuideOpacity    float64         `json:"guide_opacity,omitempty"`
	GuideColor      string          `json:"guide_color,omitempty"`
	HoldFinalMS     int64           `json:"hold_final_ms,omitempty"`
	Cursor          *CursorConfig   `json:"cursor,omitempty"`
	Explode         *ExplodeConfig  `json:"explode,omitempty"`
	Stages          []TimelineStage `json:"stages"`
	Events          []TimelineEvent `json:"events"`
}

// TimelineStage marks a semantic painting phase or revision boundary for UI scrubbing and audio cues.
type TimelineStage struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
}

// TimelineEvent schedules one guide, mark, or revision transition on the timeline.
type TimelineEvent struct {
	ID           string            `json:"id"`
	Kind         string            `json:"kind"`
	StageID      string            `json:"stage_id"`
	RevisionID   string            `json:"revision_id,omitempty"`
	FromRevision string            `json:"from_revision,omitempty"`
	LayerID      string            `json:"layer_id,omitempty"`
	VariantGroup string            `json:"variant_group,omitempty"`
	VariantName  string            `json:"variant_name,omitempty"`
	MarkID       string            `json:"mark_id,omitempty"`
	GuideIndex   *int              `json:"guide_index,omitempty"`
	StartMS      int64             `json:"start_ms"`
	EndMS        int64             `json:"end_ms"`
	Easing       string            `json:"easing,omitempty"`
	RevealStyle  pilot.RevealStyle `json:"reveal_style,omitempty"`
	WipeAngleDeg *float64          `json:"wipe_angle_deg,omitempty"`
	Action       string            `json:"action,omitempty"`
	RequestID    string            `json:"request_id,omitempty"`
	Timestamp    string            `json:"timestamp,omitempty"`
}

// ProjectData holds all loaded revisions and optional recorded workspace history
// for either a directory workspace or a legacy single-file pilot project.
type ProjectData struct {
	ProjectID string
	IsDir     bool
	Revisions []pilot.Revision
	ByID      map[string]pilot.Revision
	History   []workspace.HistoryRecord
}

// CueMarker describes a deterministic stage or reveal timestamp for promo/audio sync.
type CueMarker struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Label       string  `json:"label"`
	TimeMS      int64   `json:"time_ms"`
	EndMS       int64   `json:"end_ms"`
	NormalizedT float64 `json:"normalized_t"`
}

// CueSheet summarizes timeline transitions for external renderers or audio sync.
type CueSheet struct {
	Format          string      `json:"format"`
	Mode            string      `json:"mode"`
	SourceRevision  string      `json:"source_revision"`
	TotalDurationMS int64       `json:"total_duration_ms"`
	Cues            []CueMarker `json:"cues"`
}

// LoadProject loads a Dezirobroso workspace directory or legacy pilot JSON file.
func LoadProject(ctx context.Context, projectPath string) (*ProjectData, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Stat(projectPath)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		store := workspace.Store{Dir: projectPath}
		head, snapshots, err := store.ReadAllSnapshots(ctx)
		if err != nil {
			return nil, err
		}
		history, histErr := store.ReadHistory(ctx)
		if histErr != nil {
			// History journal is advisory; revision chain remains authoritative.
			history = nil
		}
		revs := make([]pilot.Revision, len(snapshots))
		byID := make(map[string]pilot.Revision, len(snapshots))
		for i, snap := range snapshots {
			revs[i] = snap.Revision
			byID[snap.Revision.ID] = snap.Revision
		}
		return &ProjectData{
			ProjectID: head.ProjectID,
			IsDir:     true,
			Revisions: revs,
			ByID:      byID,
			History:   history,
		}, nil
	}

	proj, err := pilot.Load(projectPath)
	if err != nil {
		return nil, err
	}
	if proj.Format != pilot.Format || len(proj.Revisions) == 0 {
		return nil, errors.New("E_SCHEMA: invalid or empty pilot project")
	}
	byID := make(map[string]pilot.Revision, len(proj.Revisions))
	for _, rev := range proj.Revisions {
		byID[rev.ID] = rev
	}
	return &ProjectData{
		IsDir:     false,
		Revisions: proj.Revisions,
		ByID:      byID,
	}, nil
}

// FindRevision returns the named revision, or the latest revision if id is empty.
func (p *ProjectData) FindRevision(id string) (pilot.Revision, error) {
	if p == nil || len(p.Revisions) == 0 {
		return pilot.Revision{}, errors.New("E_REVISION: project has no revisions")
	}
	if id == "" {
		return p.Revisions[len(p.Revisions)-1], nil
	}
	rev, ok := p.ByID[id]
	if !ok {
		return pilot.Revision{}, fmt.Errorf("E_REVISION: revision %q not found", id)
	}
	return rev, nil
}

// LoadTimeline reads and validates a painting-timeline.json file.
func LoadTimeline(path string) (Timeline, error) {
	file, err := os.Open(path)
	if err != nil {
		return Timeline{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxTimelineBytes+1))
	if err != nil {
		return Timeline{}, err
	}
	if len(data) > maxTimelineBytes {
		return Timeline{}, errors.New("E_RESOURCE_LIMIT: timeline file exceeds maximum size")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var tl Timeline
	if err := dec.Decode(&tl); err != nil {
		return Timeline{}, fmt.Errorf("E_SCHEMA: invalid timeline JSON: %w", err)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return Timeline{}, errors.New("E_SCHEMA: timeline JSON must contain a single object")
	}
	if err := tl.Validate(); err != nil {
		return Timeline{}, err
	}
	return tl, nil
}

// SaveTimeline validates and writes a Timeline as formatted JSON.
func SaveTimeline(path string, tl Timeline, overwrite bool) error {
	if err := tl.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(tl, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE
	if overwrite {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}
	file, err := os.OpenFile(path, flags, 0644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		if !overwrite {
			_ = os.Remove(path)
		}
		return err
	}
	return nil
}

// Validate checks timeline schema invariants, modes, timing bounds, and event fields.
func (tl Timeline) Validate() error {
	if tl.Format != Format {
		return fmt.Errorf("E_SCHEMA: unsupported timeline format %q (want %q)", tl.Format, Format)
	}
	switch tl.Mode {
	case ModeComposed, ModeRevision, ModeHistory:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported timeline mode %q", tl.Mode)
	}
	if tl.SourceRevision == "" {
		return errors.New("E_SCHEMA: timeline requires source_revision")
	}
	if tl.Canvas[0] <= 0 || tl.Canvas[1] <= 0 ||
		tl.Canvas[0] > pilot.MaxCanvasDimension || tl.Canvas[1] > pilot.MaxCanvasDimension {
		return fmt.Errorf("E_SCHEMA: invalid timeline canvas dimensions %v", tl.Canvas)
	}
	if tl.TotalDurationMS < 0 {
		return errors.New("E_SCHEMA: total_duration_ms must be non-negative")
	}
	if tl.HoldFinalMS < 0 || tl.HoldFinalMS > tl.TotalDurationMS {
		return errors.New("E_SCHEMA: hold_final_ms must be within [0, total_duration_ms]")
	}
	if !(tl.GuideOpacity >= 0 && tl.GuideOpacity <= 1) {
		return errors.New("E_SCHEMA: guide_opacity must be in [0, 1]")
	}
	if tl.GuideColor != "" {
		if _, err := parseHexRGB(tl.GuideColor); err != nil {
			return fmt.Errorf("E_SCHEMA: guide_color: %w", err)
		}
	}
	if err := tl.Cursor.Validate(); err != nil {
		return err
	}
	if err := tl.Explode.Validate(); err != nil {
		return err
	}
	if tl.Explode.Enabled() && tl.Explode.DurationMS > tl.TotalDurationMS {
		return errors.New("E_SCHEMA: explode.duration_ms exceeds total_duration_ms")
	}
	for i, st := range tl.Stages {
		if st.ID == "" {
			return fmt.Errorf("E_SCHEMA: stage %d requires id", i)
		}
		if st.StartMS < 0 || st.EndMS < st.StartMS || st.EndMS > tl.TotalDurationMS {
			return fmt.Errorf("E_SCHEMA: stage %q has invalid time range [%d, %d]", st.ID, st.StartMS, st.EndMS)
		}
	}
	seen := make(map[string]bool, len(tl.Events))
	for i, ev := range tl.Events {
		if ev.ID == "" {
			return fmt.Errorf("E_SCHEMA: event %d requires id", i)
		}
		if seen[ev.ID] {
			return fmt.Errorf("E_SCHEMA: duplicate event id %q", ev.ID)
		}
		seen[ev.ID] = true
		if ev.StartMS < 0 || ev.EndMS < ev.StartMS || ev.EndMS > tl.TotalDurationMS {
			return fmt.Errorf("E_SCHEMA: event %q has invalid time range [%d, %d]", ev.ID, ev.StartMS, ev.EndMS)
		}
		switch ev.Easing {
		case "", EasingLinear, EasingEaseInOut, EasingEaseOut, EasingEaseIn:
		default:
			return fmt.Errorf("E_SCHEMA: event %q has unsupported easing %q", ev.ID, ev.Easing)
		}
		switch ev.RevealStyle {
		case pilot.RevealAuto, pilot.RevealStroke, pilot.RevealWipe, pilot.RevealContour,
			pilot.RevealRadial, pilot.RevealFade, pilot.RevealPop:
		default:
			return fmt.Errorf("E_SCHEMA: event %q has unsupported reveal_style %q", ev.ID, ev.RevealStyle)
		}
		switch ev.Kind {
		case EventGuideDraw:
			if ev.GuideIndex == nil || *ev.GuideIndex < 0 {
				return fmt.Errorf("E_SCHEMA: guide_draw event %q requires non-negative guide_index", ev.ID)
			}
		case EventGuideHide:
		case EventMarkDraw:
			if ev.MarkID == "" {
				return fmt.Errorf("E_SCHEMA: mark_draw event %q requires mark_id", ev.ID)
			}
		case EventMarkErase:
			if ev.MarkID == "" {
				return fmt.Errorf("E_SCHEMA: mark_erase event %q requires mark_id", ev.ID)
			}
		case EventMarkModify:
			if ev.MarkID == "" {
				return fmt.Errorf("E_SCHEMA: mark_modify event %q requires mark_id", ev.ID)
			}
		case EventRevisionRestore:
		default:
			return fmt.Errorf("E_SCHEMA: event %q has unsupported kind %q", ev.ID, ev.Kind)
		}
	}
	return nil
}

// PaintEndMS returns the timestamp where painting finishes (and the optional layer explode begins).
func (tl Timeline) PaintEndMS() int64 {
	if !tl.Explode.Enabled() {
		return tl.TotalDurationMS
	}
	for _, st := range tl.Stages {
		if st.ID == StageLayerExplode {
			return st.StartMS
		}
	}
	if tl.TotalDurationMS > tl.Explode.DurationMS {
		return tl.TotalDurationMS - tl.Explode.DurationMS
	}
	return 0
}

// ApplyExplode attaches, updates, or disables the post-painting 2.5D exploded-layer outro on tl.
func ApplyExplode(tl *Timeline, cfg *ExplodeConfig) error {
	if tl == nil {
		return errors.New("E_SCHEMA: timeline is required")
	}
	if cfg != nil {
		if err := cfg.Validate(); err != nil {
			return err
		}
	}
	// Strip any prior layer_explode stage so ApplyExplode is idempotent.
	paintEnd := tl.PaintEndMS()
	filtered := tl.Stages[:0]
	for _, st := range tl.Stages {
		if st.ID != StageLayerExplode {
			filtered = append(filtered, st)
		}
	}
	tl.Stages = filtered
	tl.TotalDurationMS = paintEnd
	tl.Explode = nil

	if cfg == nil || cfg.DurationMS <= 0 {
		return tl.Validate()
	}
	cp := cloneExplodeConfig(cfg)
	if cp.Style == "" {
		cp.Style = ExplodeStyleIsometric
	}
	if cp.TiltDeg == 0 {
		cp.TiltDeg = DefaultExplodeTiltDeg
	}
	if cp.Spread == 0 {
		cp.Spread = DefaultExplodeSpread
	}
	tl.Explode = cp
	explodeEnd := paintEnd + cp.DurationMS
	tl.TotalDurationMS = explodeEnd
	tl.Stages = append(tl.Stages, TimelineStage{
		ID:      StageLayerExplode,
		Label:   "拆层爆炸",
		StartMS: paintEnd,
		EndMS:   explodeEnd,
	})
	return tl.Validate()
}

// CueSheet exports deterministic stage markers and final reveal / explode cues for audio/promo sync.
func (tl Timeline) CueSheet() CueSheet {
	cues := make([]CueMarker, 0, len(tl.Stages)+3)
	denom := float64(tl.TotalDurationMS)
	normAt := func(ms int64) float64 {
		if denom <= 0 {
			return 0
		}
		return float64(ms) / denom
	}
	for _, st := range tl.Stages {
		kind := "stage"
		switch st.ID {
		case "reveal":
			kind = "reveal"
		case StageLayerExplode:
			kind = "explode"
		}
		cues = append(cues, CueMarker{
			ID:          st.ID,
			Kind:        kind,
			Label:       st.Label,
			TimeMS:      st.StartMS,
			EndMS:       st.EndMS,
			NormalizedT: normAt(st.StartMS),
		})
	}
	if tl.Explode.Enabled() {
		startMS := tl.PaintEndMS()
		dur := tl.Explode.DurationMS
		hold := tl.Explode.ResolvedHoldFinalMS()
		active := max(dur-hold, 1)
		expandRatio, holdEndRatio := tl.Explode.phaseRatios()
		peakMS := startMS + int64(float64(active)*expandRatio)
		reassembleMS := startMS + int64(float64(active)*holdEndRatio)
		cues = append(cues,
			CueMarker{
				ID:          "explode_start",
				Kind:        "explode_subcue",
				Label:       "开始拆层",
				TimeMS:      startMS,
				EndMS:       peakMS,
				NormalizedT: normAt(startMS),
			},
			CueMarker{
				ID:          "explode_peak",
				Kind:        "explode_subcue",
				Label:       "拆层展开峰值",
				TimeMS:      peakMS,
				EndMS:       reassembleMS,
				NormalizedT: normAt(peakMS),
			},
		)
		if tl.Explode.ShouldReassemble() {
			cues = append(cues, CueMarker{
				ID:          "explode_reassemble",
				Kind:        "explode_subcue",
				Label:       "合层归位",
				TimeMS:      reassembleMS,
				EndMS:       startMS + active,
				NormalizedT: normAt(reassembleMS),
			})
		}
	}
	return CueSheet{
		Format:          "dezirobroso-painting-cues-v1",
		Mode:            tl.Mode,
		SourceRevision:  tl.SourceRevision,
		TotalDurationMS: tl.TotalDurationMS,
		Cues:            cues,
	}
}

func parseHexRGB(hex string) ([3]uint8, error) {
	if len(hex) != 7 || hex[0] != '#' {
		return [3]uint8{}, fmt.Errorf("expected #RRGGBB color, got %q", hex)
	}
	v, err := strconv.ParseUint(hex[1:], 16, 24)
	if err != nil {
		return [3]uint8{}, fmt.Errorf("invalid hex color %q", hex)
	}
	return [3]uint8{uint8(v >> 16), uint8((v >> 8) & 0xff), uint8(v & 0xff)}, nil
}

func relativeLuminance(hex string) float64 {
	rgb, err := parseHexRGB(hex)
	if err != nil {
		return 0.5
	}
	return (0.2126*float64(rgb[0]) + 0.7152*float64(rgb[1]) + 0.0722*float64(rgb[2])) / 255.0
}

func layerAllowed(layer pilot.Layer, filter map[string]bool) bool {
	return layerAllowedWithVariants(layer, filter, false)
}

func layerAllowedWithVariants(layer pilot.Layer, filter map[string]bool, includeVariants bool) bool {
	if len(filter) > 0 {
		return filter[layer.ID]
	}
	if layer.ReferenceOnly || layer.Hidden {
		return false
	}
	if layer.Alternate {
		return includeVariants
	}
	return true
}

func makeLayerFilter(ids []string) map[string]bool {
	if len(ids) == 0 {
		return nil
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			out[id] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func validateRevisionLayers(rev pilot.Revision, layerFilter []string) error {
	if len(layerFilter) == 0 {
		return rev.CheckRender("full", "")
	}
	for _, id := range layerFilter {
		if id == "" {
			continue
		}
		if err := rev.CheckRender("full", id); err != nil {
			return err
		}
	}
	return nil
}
