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

	EasingLinear    = "linear"
	EasingEaseInOut = "ease_in_out"
	EasingEaseOut   = "ease_out"
	EasingEaseIn    = "ease_in"

	DefaultDurationMS   int64   = 15000
	DefaultHoldFinalMS  int64   = 1500
	DefaultGuideOpacity float64 = 0.55
	DefaultGuideColor   string  = "#91a99e"
	DefaultOverlap      float64 = 0.15

	maxTimelineBytes = 16 << 20
)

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
	GuideOpacity    float64         `json:"guide_opacity,omitempty"`
	GuideColor      string          `json:"guide_color,omitempty"`
	HoldFinalMS     int64           `json:"hold_final_ms,omitempty"`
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

// CueSheet exports deterministic stage markers and final reveal cue for audio/promo sync.
func (tl Timeline) CueSheet() CueSheet {
	cues := make([]CueMarker, 0, len(tl.Stages))
	denom := float64(tl.TotalDurationMS)
	for _, st := range tl.Stages {
		norm := 0.0
		if denom > 0 {
			norm = float64(st.StartMS) / denom
		}
		kind := "stage"
		if st.ID == "reveal" {
			kind = "reveal"
		}
		cues = append(cues, CueMarker{
			ID:          st.ID,
			Kind:        kind,
			Label:       st.Label,
			TimeMS:      st.StartMS,
			EndMS:       st.EndMS,
			NormalizedT: norm,
		})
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
	if len(filter) > 0 {
		return filter[layer.ID]
	}
	return !layer.ReferenceOnly && !layer.Alternate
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
