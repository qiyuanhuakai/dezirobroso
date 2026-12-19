package timeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func mustEqualImages(t *testing.T, label string, got, want *image.NRGBA) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("%s: bounds mismatch got=%v want=%v", label, got.Bounds(), want.Bounds())
	}
	if !bytes.Equal(got.Pix, want.Pix) {
		_, diff := pilot.CompareImages(want, got)
		t.Fatalf("%s: pixels differ from RenderAtScale (changed=%d, bounds=%v)",
			label, diff.Changed, diff.Bounds)
	}
}

func loadPlanAsProject(t *testing.T, relPath string) (*ProjectData, pilot.Revision) {
	t.Helper()
	planPath := filepath.Join("..", "..", relPath)
	f, err := os.Open(planPath)
	if err != nil {
		t.Fatalf("open %s: %v", planPath, err)
	}
	defer f.Close()
	proj, err := pilot.ReadPlan(f)
	if err != nil {
		t.Fatalf("ReadPlan %s: %v", planPath, err)
	}
	dir := filepath.Join(t.TempDir(), "ws")
	if _, err := (workspace.Store{Dir: dir}).Init(proj); err != nil {
		t.Fatalf("Store.Init %s: %v", relPath, err)
	}
	data, err := LoadProject(t.Context(), dir)
	if err != nil {
		t.Fatalf("LoadProject %s: %v", relPath, err)
	}
	return data, proj.Revisions[len(proj.Revisions)-1]
}

func commitWorkspaceOps(t *testing.T, store workspace.Store, reqID string, allowed []string, ops ...workspace.EditOperation) workspace.Receipt {
	t.Helper()
	head, _, err := store.Read()
	if err != nil {
		t.Fatalf("store.Read: %v", err)
	}
	req := workspace.Request{
		ProtocolVersion: "0.1",
		RequestID:       reqID,
		ProjectID:       head.ProjectID,
		BaseRevision:    head.Current.Number,
		AllowedWriteIDs: allowed,
		Ops:             ops,
	}
	proposal, err := store.Preview(t.Context(), req)
	if err != nil {
		t.Fatalf("store.Preview(%s): %v", reqID, err)
	}
	receipt, replayed, err := store.Commit(t.Context(), proposal)
	if err != nil || replayed {
		t.Fatalf("store.Commit(%s): replayed=%v err=%v", reqID, replayed, err)
	}
	return receipt
}

func buildRichMultiRevisionWorkspace(t *testing.T) (string, *ProjectData) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "rich-ws")
	store := workspace.Store{Dir: dir}
	if _, err := store.Init(pilot.New()); err != nil {
		t.Fatalf("init: %v", err)
	}

	// r002: add_shape + add_layer with PressureStroke (polyline + cubic), Hatch (guide + bowed band), DryBrush (circle + angled fiber), and a temporary rough sketch mark.
	bandClip := "M 180 180 C 220 170 290 170 330 180 L 325 220 C 285 212 225 212 185 220 Z"
	angle := 35.0
	halfAlpha := uint16(36000)
	commitWorkspaceOps(t, store, "req-02",
		[]string{"band-clip", "fx-layer", "rough-sketch", "p-poly", "p-cubic", "h-guide", "h-band", "d-circle", "d-angled", "soft-glow"},
		workspace.EditOperation{
			Op: "add_shape", PartID: "band-clip",
			Path: &workspace.PathEdit{Target: "shape", Value: bandClip},
		},
		workspace.EditOperation{
			Op: "add_layer", PartID: "fx-layer",
			Layer: &workspace.LayerAddition{
				Name:         "特效与质感",
				AfterLayerID: "face",
				Marks: []pilot.Mark{
					{
						ID: "rough-sketch", Stage: pilot.Lineart,
						Path: "M 140 160 Q 255 120 370 165", Color: "#667788", Stroke: 2.0,
					},
					{
						ID: "p-poly", Stage: pilot.Lineart, Color: "#233837",
						Pressure: &pilot.PressureStroke{
							Brush: pilot.PressureBrush, CoordinateSpace: "document",
							PressureMode: "explicit", Sampling: pilot.PressureSampling, MaxWidth: 5.0,
							Samples: []pilot.PressureSample{{190, 210, 0.2}, {250, 195, 0.9}, {315, 212, 0.3}},
						},
					},
					{
						ID: "p-cubic", Stage: pilot.Lineart, Color: "#2b4240",
						Pressure: &pilot.PressureStroke{
							Brush: pilot.PressureBrush, CoordinateSpace: "document",
							PressureMode: "explicit", Sampling: pilot.PressureCubic, MaxWidth: 6.0,
							Samples: []pilot.PressureSample{
								{170, 250, 0.25}, {210, 220, 0.85}, {290, 220, 0.9}, {340, 255, 0.2},
							},
						},
					},
					{
						ID: "h-guide", Stage: pilot.Shade, Clip: "face", Color: "#8e5d57",
						Hatch: &pilot.Hatch{
							Generator: pilot.HatchGenerator, CoordinateSpace: "document",
							Guide:       []pilot.GuidePoint{{190, 310}, {260, 325}, {320, 310}},
							BaseSpacing: 8, Subdivisions: 2, Angle: 55, LineLength: 16, LineWidth: 1.4,
						},
					},
					{
						ID: "h-band", Stage: pilot.Shade, Clip: "band-clip", Color: "#46635b",
						Hatch: &pilot.Hatch{
							Generator: pilot.HatchBandGenerator, CoordinateSpace: "document",
							Subdivisions: 2, LineWidth: 1.5,
							Band: &pilot.HatchBand{Count: 6, Bow: 4.5},
						},
					},
					{
						ID: "d-circle", Stage: pilot.Shade, Clip: "face", Color: "#d89078",
						Dry: &pilot.DryBrush{
							Generator: pilot.DryGenerator, Random: pilot.DryRandom, CoordinateSpace: "document",
							Seed: 42, Epoch: 1, GrainsPerStamp: 12, Diameter: 2.2, Opacity: 26000,
							Centers: []pilot.DryCenter{
								{ID: "c1", X: 205, Y: 290, Spread: 14},
								{ID: "c2", X: 315, Y: 290, Spread: 14},
							},
						},
					},
					{
						ID: "d-angled", Stage: pilot.Shade, Color: "#ffe4a8",
						Dry: &pilot.DryBrush{
							Generator: pilot.DryAngledFiberGenerator, Random: pilot.DryRandom, CoordinateSpace: "document",
							Seed: 77, Epoch: 1, GrainsPerStamp: 10, Diameter: 2.0, Opacity: 30000,
							FiberAspect: 2.2, FiberAngle: &angle,
							Centers: []pilot.DryCenter{{ID: "g1", X: 255, Y: 140, Spread: 20}},
						},
					},
					{
						ID: "soft-glow", Stage: pilot.Shade, Color: "#fff3c9", Opacity: &halfAlpha,
						Path: "M 225 145 C 225 125 285 125 285 145 C 285 165 225 165 225 145 Z",
					},
				},
			},
		},
	)

	// r003: modify material color, translate a mark, erase temporary rough-sketch, and add a highlight mark in one commit.
	commitWorkspaceOps(t, store, "req-03",
		[]string{"coat-fill", "brow-right", "fx-layer", "rough-sketch", "rim-spark"},
		workspace.EditOperation{
			Op: "set_material_rgb", PartID: "coat-fill", Slot: "base", RGB: []int{70, 108, 122},
		},
		workspace.EditOperation{
			Op: "translate_path", PartID: "brow-right",
			Translation: &workspace.PathTranslation{Target: "paint", DX: 2, DY: -1.5},
		},
		workspace.EditOperation{
			Op: "remove_mark", PartID: "rough-sketch",
		},
		workspace.EditOperation{
			Op: "add_marks", PartID: "fx-layer",
			Marks: []pilot.Mark{{
				ID: "rim-spark", Stage: pilot.Shade, Color: "#fff9e0",
				Path: "M 355 150 L 361 162 L 373 166 L 361 170 L 355 182 L 349 170 L 337 166 L 349 162 Z",
			}},
		},
	)

	// r004: restore back to r002
	head, snapshots, err := store.ReadAllSnapshots(t.Context())
	if err != nil {
		t.Fatalf("ReadAllSnapshots: %v", err)
	}
	if _, replayed, err := store.Restore(t.Context(), workspace.RestoreRequest{
		ProtocolVersion: "0.1",
		RequestID:       "req-04-restore",
		ProjectID:       head.ProjectID,
		Base:            head.Current,
		Source:          snapshots[1].Ref, // r002
	}); err != nil || replayed {
		t.Fatalf("Restore: replayed=%v err=%v", replayed, err)
	}

	// r005: erase rough-sketch again, re-color coat, adjust stroke width, and add final highlight
	newStroke := float32(3.4)
	commitWorkspaceOps(t, store, "req-05",
		[]string{"coat-fill", "face-line", "fx-layer", "rough-sketch", "final-highlight"},
		workspace.EditOperation{
			Op: "remove_mark", PartID: "rough-sketch",
		},
		workspace.EditOperation{
			Op: "set_material_rgb", PartID: "coat-fill", Slot: "base", RGB: []int{58, 92, 108},
		},
		workspace.EditOperation{
			Op: "set_stroke_width", PartID: "face-line", StrokeWidth: &newStroke,
		},
		workspace.EditOperation{
			Op: "add_marks", PartID: "fx-layer",
			Marks: []pilot.Mark{{
				ID: "final-highlight", Stage: pilot.Shade, Color: "#fffbe8",
				Path: "M 250 118 L 265 124 L 250 130 L 235 124 Z",
			}},
		},
	)

	proj, err := LoadProject(t.Context(), dir)
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}
	if len(proj.Revisions) != 5 {
		t.Fatalf("expected 5 revisions, got %d", len(proj.Revisions))
	}
	if len(proj.History) < 5 {
		t.Fatalf("expected >=5 history records, got %d", len(proj.History))
	}
	return dir, proj
}

func TestTimelineSchemaSaveLoadValidateAndCues(t *testing.T) {
	rev := pilot.New().Revisions[0]
	tl, err := Compose(rev, "proj-test", ComposeOptions{DurationMS: 12000})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if tl.Format != Format || tl.Mode != ModeComposed || tl.TotalDurationMS != 12000 {
		t.Fatalf("unexpected timeline header: %+v", tl)
	}

	outPath := filepath.Join(t.TempDir(), "painting-timeline.json")
	if err := SaveTimeline(outPath, tl, false); err != nil {
		t.Fatalf("SaveTimeline: %v", err)
	}
	if err := SaveTimeline(outPath, tl, false); err == nil {
		t.Fatalf("expected error when overwrite=false on existing file")
	}
	if err := SaveTimeline(outPath, tl, true); err != nil {
		t.Fatalf("SaveTimeline overwrite=true: %v", err)
	}
	loaded, err := LoadTimeline(outPath)
	if err != nil {
		t.Fatalf("LoadTimeline: %v", err)
	}
	if len(loaded.Events) != len(tl.Events) || len(loaded.Stages) != len(tl.Stages) {
		t.Fatalf("roundtrip mismatch: events %d vs %d, stages %d vs %d",
			len(loaded.Events), len(tl.Events), len(loaded.Stages), len(tl.Stages))
	}

	cues := loaded.CueSheet()
	if len(cues.Cues) != len(loaded.Stages) || cues.Cues[len(cues.Cues)-1].Kind != "reveal" {
		t.Fatalf("unexpected cue sheet: %+v", cues)
	}

	bad := loaded
	bad.Format = "wrong"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected Validate error for bad format")
	}
	bad = loaded
	bad.Mode = "unknown"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected Validate error for bad mode")
	}
	bad = loaded
	bad.GuideOpacity = math.NaN()
	if err := bad.Validate(); err == nil {
		t.Fatal("expected Validate error for NaN guide_opacity")
	}

	// NewPlaybackEngine must reject mismatched canvas or unknown base_revision.
	proj := &ProjectData{Revisions: []pilot.Revision{rev}, ByID: map[string]pilot.Revision{rev.ID: rev}}
	badCanvas := loaded
	badCanvas.Canvas = [2]int{64, 64}
	if _, err := NewPlaybackEngine(proj, badCanvas, PlaybackOptions{}); err == nil {
		t.Fatal("expected NewPlaybackEngine error for mismatched canvas")
	}
	badBase := loaded
	badBase.BaseRevision = "r999"
	if _, err := NewPlaybackEngine(proj, badBase, PlaybackOptions{}); err == nil {
		t.Fatal("expected NewPlaybackEngine error for missing base_revision")
	}
}

func TestComposedDecoupledPaintingOrderAndPixelIdentity(t *testing.T) {
	p := pilot.New()
	rev := p.Revisions[0]
	proj := &ProjectData{
		Revisions: p.Revisions,
		ByID:      map[string]pilot.Revision{rev.ID: rev},
	}

	tl, err := Compose(rev, "", ComposeOptions{DurationMS: 10000})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}

	// Verify artistic phase ordering: guides -> structure -> lineart -> base_fills -> shadows -> highlights -> reveal.
	var stageOrder []string
	for _, st := range tl.Stages {
		stageOrder = append(stageOrder, st.ID)
	}
	if stageOrder[0] != "guides" || stageOrder[len(stageOrder)-1] != "reveal" {
		t.Fatalf("unexpected stage order: %v", stageOrder)
	}
	if slices.Index(stageOrder, "structure") >= slices.Index(stageOrder, "base_fills") {
		t.Fatalf("structure must precede base_fills: %v", stageOrder)
	}
	if slices.Index(stageOrder, "base_fills") >= slices.Index(stageOrder, "shadows") {
		t.Fatalf("base_fills must precede shadows: %v", stageOrder)
	}

	// Verify decoupled painting vs compositing order:
	// In portrait.go, face-line (Lineart) is AFTER face-fill (Base) in layer "face",
	// so face-line must be drawn BEFORE face-fill on the timeline, yet composite ON TOP of face-fill!
	var faceLineEv, faceFillEv TimelineEvent
	for _, ev := range tl.Events {
		if ev.MarkID == "face-line" {
			faceLineEv = ev
		}
		if ev.MarkID == "face-fill" {
			faceFillEv = ev
		}
	}
	if faceLineEv.ID == "" || faceFillEv.ID == "" {
		t.Fatal("missing face-line or face-fill events")
	}
	if faceLineEv.EndMS > faceFillEv.StartMS {
		t.Fatalf("expected face-line (%d..%d) to finish before face-fill (%d..%d)",
			faceLineEv.StartMS, faceLineEv.EndMS, faceFillEv.StartMS, faceFillEv.EndMS)
	}

	engine, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	midFillMS := (faceFillEv.StartMS + faceFillEv.EndMS) / 2
	frame, _, err := engine.Evaluate(midFillMS)
	if err != nil {
		t.Fatalf("Evaluate(midFill): %v", err)
	}
	fillPos, linePos := -1, -1
	for i, ent := range frame.Entries {
		if ent.Mark.ID == "face-fill" {
			fillPos = i
		}
		if ent.Mark.ID == "face-line" {
			linePos = i
		}
	}
	if fillPos < 0 || linePos < 0 || fillPos >= linePos {
		t.Fatalf("expected face-fill (%d) to composite underneath face-line (%d)", fillPos, linePos)
	}

	// Verify pixel-for-pixel identity at t=1.0 across scales 1 and 2 and single-layer filter.
	for _, scale := range []int{1, 2} {
		for _, layerID := range []string{"", "face"} {
			var filter []string
			if layerID != "" {
				filter = []string{layerID}
			}
			eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: scale, LayerFilter: filter})
			if err != nil {
				t.Fatalf("NewPlaybackEngine(scale=%d, layer=%q): %v", scale, layerID, err)
			}
			got, info, err := eng.RenderNormalized(t.Context(), 1.0)
			if err != nil {
				t.Fatalf("RenderNormalized(1.0): %v", err)
			}
			if info.NormalizedT != 1.0 {
				t.Fatalf("expected NormalizedT=1.0, got %v", info.NormalizedT)
			}
			want, err := pilot.RenderAtScale(t.Context(), rev, "full", layerID, scale)
			if err != nil {
				t.Fatalf("RenderAtScale: %v", err)
			}
			mustEqualImages(t, "portrait composed", got, want)
		}
	}
}

func TestAllModesPixelIdentityAndHistoryReplay(t *testing.T) {
	dir, proj := buildRichMultiRevisionWorkspace(t)
	finalRev := proj.Revisions[len(proj.Revisions)-1]

	// 1. Composed mode (scales 1 & 2)
	tlComposed, err := Compose(finalRev, proj.ProjectID, ComposeOptions{DurationMS: 12000})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	// Verify textures phase exists (Hatch + DryBrush)
	hasTextures := slices.ContainsFunc(tlComposed.Stages, func(s TimelineStage) bool { return s.ID == "textures" })
	if !hasTextures {
		t.Fatalf("expected textures stage in rich artwork composed timeline: %+v", tlComposed.Stages)
	}

	// 2. Revision mode
	tlRevision, err := BuildFromRevisions(proj, HistoryOptions{DurationMS: 12000})
	if err != nil {
		t.Fatalf("BuildFromRevisions: %v", err)
	}

	// 3. History mode (using recorded timeline/history.jsonl)
	tlHistory, err := BuildFromHistory(proj, HistoryOptions{DurationMS: 12000})
	if err != nil {
		t.Fatalf("BuildFromHistory: %v", err)
	}

	// Verify r003 intra-commit recorded order in ModeHistory:
	// req-03 ran: set_material_rgb(coat-fill) -> translate_path(brow-right) -> remove_mark(rough-sketch) -> add_marks(rim-spark)
	var r3Marks []string
	var r3Kinds []string
	var r3EraseEv TimelineEvent
	var r3ColorEv TimelineEvent
	for _, ev := range tlHistory.Events {
		if ev.StageID == "r003" {
			r3Marks = append(r3Marks, ev.MarkID)
			r3Kinds = append(r3Kinds, ev.Kind)
			if ev.MarkID == "rough-sketch" && ev.Kind == EventMarkErase {
				r3EraseEv = ev
			}
			if ev.MarkID == "coat-fill" && ev.Kind == EventMarkModify {
				r3ColorEv = ev
			}
		}
	}
	wantOrder := []string{"coat-fill", "brow-right", "rough-sketch", "rim-spark"}
	if !slices.Equal(r3Marks, wantOrder) {
		t.Fatalf("ModeHistory r003 order mismatch: got %v (kinds %v), want %v", r3Marks, r3Kinds, wantOrder)
	}

	// Verify mid-erase and mid-modify evaluation in ModeHistory
	histEngine, err := NewPlaybackEngine(proj, tlHistory, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine(history): %v", err)
	}
	midEraseFrame, _, err := histEngine.Evaluate((r3EraseEv.StartMS + r3EraseEv.EndMS) / 2)
	if err != nil {
		t.Fatalf("Evaluate(midErase): %v", err)
	}
	foundErasing := false
	for _, ent := range midEraseFrame.Entries {
		if ent.Mark.ID == "rough-sketch" && ent.Reverse && ent.Progress > 0 && ent.Progress < 1 {
			foundErasing = true
		}
	}
	if !foundErasing {
		t.Fatal("expected rough-sketch to be actively erasing with Reverse=true at mid-erase")
	}
	midColorFrame, _, err := histEngine.Evaluate((r3ColorEv.StartMS + r3ColorEv.EndMS) / 2)
	if err != nil {
		t.Fatalf("Evaluate(midColor): %v", err)
	}
	foundColorLerp := false
	for _, ent := range midColorFrame.Entries {
		if ent.Mark.ID == "coat-fill" && ent.Op.Color != "#56776e" && ent.Op.Color != "#466c7a" {
			foundColorLerp = true
		}
	}
	if !foundColorLerp {
		t.Fatal("expected coat-fill to interpolate color smoothly mid-modify")
	}

	// Verify pixel-for-pixel identity at t=1.0 across all 3 modes and scales 1 & 2!
	timelines := map[string]Timeline{
		"composed": tlComposed,
		"revision": tlRevision,
		"history":  tlHistory,
	}
	for mode, tl := range timelines {
		for _, scale := range []int{1, 2} {
			eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: scale})
			if err != nil {
				t.Fatalf("%s scale=%d NewPlaybackEngine: %v", mode, scale, err)
			}
			// Scrub through intermediate points first to exercise two-level cache before t=1.0!
			for _, tVal := range []float64{0.0, 0.25, 0.6, 0.85, 1.0} {
				if _, _, err := eng.RenderNormalized(t.Context(), tVal); err != nil {
					t.Fatalf("%s scale=%d RenderNormalized(%v): %v", mode, scale, tVal, err)
				}
			}
			got, _, err := eng.RenderNormalized(t.Context(), 1.0)
			if err != nil {
				t.Fatalf("%s scale=%d RenderNormalized(1.0): %v", mode, scale, err)
			}
			want, err := pilot.RenderAtScale(t.Context(), finalRev, "full", "", scale)
			if err != nil {
				t.Fatalf("RenderAtScale: %v", err)
			}
			mustEqualImages(t, mode+"@"+string(rune('0'+scale))+"x", got, want)
		}
	}

	// Verify partial revision range (r002..r005) starts from r002 and ends pixel-identical to r005!
	tlPartial, err := BuildFromHistory(proj, HistoryOptions{FromRevision: "r002", ToRevision: "r005", DurationMS: 6000})
	if err != nil {
		t.Fatalf("BuildFromHistory(r002..r005): %v", err)
	}
	partialEng, err := NewPlaybackEngine(proj, tlPartial, PlaybackOptions{Scale: 1, ShowGuides: boolPtr(false)})
	if err != nil {
		t.Fatalf("NewPlaybackEngine(partial): %v", err)
	}
	at0, _, err := partialEng.RenderNormalized(t.Context(), 0.0)
	if err != nil {
		t.Fatalf("partial RenderNormalized(0): %v", err)
	}
	wantR2, err := pilot.RenderAtScale(t.Context(), proj.ByID["r002"], "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale(r002): %v", err)
	}
	mustEqualImages(t, "partial range t=0 == r002", at0, wantR2)

	at1, _, err := partialEng.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatalf("partial RenderNormalized(1): %v", err)
	}
	wantR5, err := pilot.RenderAtScale(t.Context(), finalRev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale(r005): %v", err)
	}
	mustEqualImages(t, "partial range t=1 == r005", at1, wantR5)

	// Verify graceful fallback when history.jsonl is deleted (pre-recorder workspace).
	if err := os.Remove(filepath.Join(dir, "timeline", "history.jsonl")); err != nil {
		t.Fatalf("remove history.jsonl: %v", err)
	}
	projNoLog, err := LoadProject(t.Context(), dir)
	if err != nil {
		t.Fatalf("LoadProject without history.jsonl: %v", err)
	}
	tlFallback, err := BuildFromHistory(projNoLog, HistoryOptions{DurationMS: 8000})
	if err != nil {
		t.Fatalf("BuildFromHistory fallback: %v", err)
	}
	fbEng, err := NewPlaybackEngine(projNoLog, tlFallback, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine fallback: %v", err)
	}
	fbFinal, _, err := fbEng.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatalf("fallback RenderNormalized(1.0): %v", err)
	}
	mustEqualImages(t, "history fallback t=1", fbFinal, wantR5)
}

func TestExamplesTideLightAndShellNotesPixelIdentity(t *testing.T) {
	// 1. examples/tide-light (tests alternate layers exclusion + smoke)
	tideProj, tideRev := loadPlanAsProject(t, filepath.Join("examples", "tide-light", "plan.json"))
	tlTide, err := Compose(tideRev, tideProj.ProjectID, ComposeOptions{DurationMS: 8000})
	if err != nil {
		t.Fatalf("Compose(tide-light): %v", err)
	}
	tideEng, err := NewPlaybackEngine(tideProj, tlTide, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine(tide-light): %v", err)
	}
	gotTide, _, err := tideEng.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatalf("RenderNormalized(tide-light): %v", err)
	}
	wantTide, err := pilot.RenderAtScale(t.Context(), tideRev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale(tide-light): %v", err)
	}
	mustEqualImages(t, "examples/tide-light t=1.0", gotTide, wantTide)

	// 2. examples/shell-notes (450 marks, 55 layers, clips/strokes/opacity stress test)
	shellProj, shellRev := loadPlanAsProject(t, filepath.Join("examples", "shell-notes", "plan.json"))
	tlShell, err := Compose(shellRev, shellProj.ProjectID, ComposeOptions{DurationMS: 12000})
	if err != nil {
		t.Fatalf("Compose(shell-notes): %v", err)
	}
	shellEng, err := NewPlaybackEngine(shellProj, tlShell, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine(shell-notes): %v", err)
	}
	// Exercise scrubbing cache + exact final frame
	for _, tv := range []float64{0.2, 0.5, 0.8, 1.0} {
		if _, _, err := shellEng.RenderNormalized(t.Context(), tv); err != nil {
			t.Fatalf("RenderNormalized(shell-notes, %v): %v", tv, err)
		}
	}
	gotShell, _, err := shellEng.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatalf("RenderNormalized(shell-notes, 1.0): %v", err)
	}
	wantShell, err := pilot.RenderAtScale(t.Context(), shellRev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale(shell-notes): %v", err)
	}
	mustEqualImages(t, "examples/shell-notes t=1.0", gotShell, wantShell)
}

func TestRandomScrubbingCacheEquivalence(t *testing.T) {
	p := pilot.New()
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl, err := Compose(rev, "", ComposeOptions{DurationMS: 10000})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	cachedEng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	for _, tv := range []float64{0.73, 0.14, 0.91, 0.0, 1.0, 0.42, 0.88} {
		got, _, err := cachedEng.RenderNormalized(context.Background(), tv)
		if err != nil {
			t.Fatalf("cached RenderNormalized(%v): %v", tv, err)
		}
		freshEng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
		if err != nil {
			t.Fatalf("fresh NewPlaybackEngine: %v", err)
		}
		want, _, err := freshEng.RenderNormalized(context.Background(), tv)
		if err != nil {
			t.Fatalf("fresh RenderNormalized(%v): %v", tv, err)
		}
		mustEqualImages(t, "scrub cache equivalence", got, want)
	}
}

func boolPtr(v bool) *bool { return &v }

func TestComposerFocalFirstPenFlowOrdering(t *testing.T) {
	// Build a multi-layer illustration where background & props sit at both bottom and top
	// of the compositing stack, verifying Composer draws face/eyes lineart FIRST while
	// keeping bottom-to-top compositing and t=1.0 pixel identity intact!
	planJSON := `{
	  "format": "dezirobroso-plan-p0b-v1",
	  "canvas": [512, 512],
	  "brief": {
	    "title": "focal-order-test",
	    "prompt": "Verify focal-first lineart, sky-first base fills, catchlight-first highlights, and pen-flow chaining"
	  },
	  "shapes": {
	    "sky": {"path": "M 20 20 L 492 20 L 492 492 L 20 492 Z"},
	    "branch": {"path": "M 30 60 L 440 75 L 435 92 L 35 80 Z"},
	    "face": {"path": "M 180 140 L 330 140 L 330 320 L 180 320 Z"},
	    "lantern": {"path": "M 360 320 L 450 320 L 450 450 L 360 450 Z"}
	  },
	  "layers": [
	    {
	      "id": "bg-branch", "name": "背景梅枝",
	      "marks": [
	        {"id": "bg-sky-fill", "stage": "base", "source": "sky", "color": "#1c2238"},
	        {"id": "branch-line", "stage": "lineart", "source": "branch", "color": "#202430", "stroke": 3}
	      ]
	    },
	    {
	      "id": "face", "name": "脸部",
	      "marks": [
	        {"id": "face-fill", "stage": "base", "source": "face", "color": "#f4d6c4"},
	        {"id": "face-line", "stage": "lineart", "color": "#262028", "pressure_stroke": {
	          "brush": "pressure-round.v1", "coordinate_space": "document", "pressure_mode": "explicit",
	          "sampling": "polyline-linear.v1", "max_width_px": 3.0,
	          "samples": [[185, 160, 0.4], [255, 315, 0.8], [325, 160, 0.4]]
	        }}
	      ]
	    },
	    {
	      "id": "eyes", "name": "眼睛",
	      "marks": [
	        {"id": "eye-left-lash", "stage": "lineart", "color": "#1c1820", "pressure_stroke": {
	          "brush": "pressure-round.v1", "coordinate_space": "document", "pressure_mode": "explicit",
	          "sampling": "polyline-linear.v1", "max_width_px": 3.5,
	          "samples": [[205, 210, 0.3], [225, 200, 0.9], [242, 212, 0.4]]
	        }},
	        {"id": "eye-right-lash", "stage": "lineart", "path": "M 270 212 Q 288 200 308 210", "color": "#1c1820", "stroke": 2.5},
	        {"id": "eye-catchlight", "stage": "shade", "path": "M 220 215 L 228 215 L 228 223 L 220 223 Z", "color": "#ffffff"}
	      ]
	    },
	    {
	      "id": "left-arm", "name": "左臂与左手",
	      "marks": [
	        {"id": "left-arm-sleeve-fill", "stage": "base", "path": "M 130 340 L 210 340 L 210 430 L 130 430 Z", "color": "#2b3e68"},
	        {"id": "left-hand-fill", "stage": "base", "path": "M 205 385 L 235 385 L 235 415 L 205 415 Z", "color": "#f4d6c4"},
	        {"id": "left-arm-cuff-line", "stage": "lineart", "path": "M 190 360 Q 202 385 198 415", "color": "#151f42", "stroke": 2.0}
	      ]
	    },
	    {
	      "id": "right-arm", "name": "右臂与提灯手",
	      "marks": [
	        {"id": "right-hand-line", "stage": "lineart", "path": "M 325 350 Q 345 362 356 380", "color": "#42252d", "stroke": 1.8}
	      ]
	    },
	    {
	      "id": "lantern", "name": "灯笼",
	      "marks": [
	        {"id": "lantern-fill", "stage": "base", "source": "lantern", "color": "#f6c46a"},
	        {"id": "lantern-line", "stage": "lineart", "source": "lantern", "color": "#503420", "stroke": 2.4}
	      ]
	    },
	    {
	      "id": "atmosphere", "name": "氛围星点",
	      "marks": [
	        {"id": "spark-1", "stage": "shade", "path": "M 420 120 L 428 120 L 428 128 L 420 128 Z", "color": "#fff5d0"}
	      ]
	    }
	  ]
	}`
	p, err := pilot.ReadPlan(bytes.NewReader([]byte(planJSON)))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl, err := Compose(rev, "", ComposeOptions{DurationMS: 10000})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}

	evStart := make(map[string]int64, len(tl.Events))
	evStage := make(map[string]string, len(tl.Events))
	for _, ev := range tl.Events {
		if ev.MarkID != "" {
			evStart[ev.MarkID] = ev.StartMS
			evStage[ev.MarkID] = ev.StageID
		}
	}

	// 1. Focal-first structure: face & eyes PressureStrokes (Source=="") MUST be in "structure"
	//    and draw strictly before bg-branch & lantern Source contours (which belong in "lineart")!
	if evStage["face-line"] != "structure" || evStage["eye-left-lash"] != "structure" {
		t.Fatalf("expected face-line (%q) and eye-left-lash (%q) in structure phase",
			evStage["face-line"], evStage["eye-left-lash"])
	}
	if evStage["branch-line"] != "lineart" || evStage["lantern-line"] != "lineart" {
		t.Fatalf("expected branch-line (%q) and lantern-line (%q) in lineart phase",
			evStage["branch-line"], evStage["lantern-line"])
	}
	if evStart["face-line"] >= evStart["lantern-line"] || evStart["eye-left-lash"] >= evStart["branch-line"] {
		t.Fatalf("expected face/eyes (%d/%d) strictly before lantern/branch (%d/%d)",
			evStart["face-line"], evStart["eye-left-lash"], evStart["lantern-line"], evStart["branch-line"])
	}
	// 1b. Arm/hand lineart schedules with character garment strictly before lantern/branch props!
	if evStart["left-arm-cuff-line"] >= evStart["lantern-line"] || evStart["right-hand-line"] >= evStart["branch-line"] {
		t.Fatalf("expected arm/hand lineart (%d/%d) before lantern/branch (%d/%d)",
			evStart["left-arm-cuff-line"], evStart["right-hand-line"], evStart["lantern-line"], evStart["branch-line"])
	}
	// 1c. Hand skin fill schedules with skin before arm sleeve fill!
	if evStart["left-hand-fill"] >= evStart["left-arm-sleeve-fill"] {
		t.Fatalf("expected left-hand-fill (%d) with skin before left-arm-sleeve-fill (%d)",
			evStart["left-hand-fill"], evStart["left-arm-sleeve-fill"])
	}
	// 2. Eyes lineart before background branch detail / base fills
	if evStart["eye-left-lash"] >= evStart["face-fill"] {
		t.Fatalf("expected eye-left-lash (%d) before face-fill (%d)", evStart["eye-left-lash"], evStart["face-fill"])
	}
	// 3. Base fills: sky wash first -> skin -> lantern prop
	if !(evStart["bg-sky-fill"] <= evStart["face-fill"] && evStart["face-fill"] <= evStart["lantern-fill"]) {
		t.Fatalf("expected base fill order bg-sky (%d) <= face (%d) <= lantern (%d)",
			evStart["bg-sky-fill"], evStart["face-fill"], evStart["lantern-fill"])
	}
	// 4. Highlights: eye catchlight before floating atmosphere sparks, and small ornaments
	//    never use RevealPop or sub-frame blink durations!
	if evStart["eye-catchlight"] >= evStart["spark-1"] {
		t.Fatalf("expected eye-catchlight (%d) before spark-1 (%d)", evStart["eye-catchlight"], evStart["spark-1"])
	}
	for _, ev := range tl.Events {
		if ev.RevealStyle == pilot.RevealPop {
			t.Fatalf("composed event %q unexpectedly used RevealPop", ev.ID)
		}
		if ev.MarkID == "spark-1" {
			if ev.RevealStyle != pilot.RevealRadial && ev.RevealStyle != pilot.RevealContour {
				t.Fatalf("expected spark-1 to use RevealRadial or RevealContour, got %q", ev.RevealStyle)
			}
			if ev.EndMS-ev.StartMS < 140 {
				t.Fatalf("expected spark-1 duration >= 140ms, got %dms", ev.EndMS-ev.StartMS)
			}
		}
	}

	// 5. Pixel-for-pixel identity at t=1.0
	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	got, _, err := eng.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatalf("RenderNormalized(1.0): %v", err)
	}
	want, err := pilot.RenderAtScale(t.Context(), rev, "full", "", 1)
	if err != nil {
		t.Fatalf("RenderAtScale: %v", err)
	}
	mustEqualImages(t, "focal-order t=1.0", got, want)
}

func TestComposerAdaptivePhaseBudgetAndStrokeRhythm(t *testing.T) {
	// Construct a dense multi-stage plan: 8 guides, 100 lineart strokes (mixing 15px flicks and 650px sweeps),
	// 10 texture hatches, plus base fills, shadows, and highlights.
	guides := make([]pilot.Guide, 8)
	for i := range guides {
		y := 80 + i*80
		guides[i] = pilot.Guide{Path: fmt.Sprintf("M 60 %d L 700 %d", y, y), Stroke: 1.0}
	}
	var lineMarks []pilot.Mark
	for i := range 90 {
		// Tiny 16px flicks on background branch/blossom
		x := 60 + (i%15)*42
		y := 80 + (i/15)*42
		lineMarks = append(lineMarks, pilot.Mark{
			ID: fmt.Sprintf("petal-flick-%02d", i), Stage: pilot.Lineart,
			Path: fmt.Sprintf("M %d %d L %d %d", x, y, x+16, y+4), Color: "#2b2028", Stroke: 1.5,
		})
	}
	for i := range 10 {
		// Long 640px sweeping branch contours
		y := 120 + i*50
		lineMarks = append(lineMarks, pilot.Mark{
			ID: fmt.Sprintf("branch-sweep-%02d", i), Stage: pilot.Lineart,
			Path: fmt.Sprintf("M 50 %d Q 380 %d 710 %d", y, y-40, y+20), Color: "#2b2028", Stroke: 2.2,
		})
	}

	var texMarks []pilot.Mark
	for i := range 10 {
		y := 160 + i*35
		texMarks = append(texMarks, pilot.Mark{
			ID: fmt.Sprintf("hatch-%02d", i), Stage: pilot.Shade, Clip: "body", Color: "#354a5c",
			Hatch: &pilot.Hatch{
				Generator: pilot.HatchGenerator, CoordinateSpace: "document",
				Guide:       []pilot.GuidePoint{{220, float64(y)}, {380, float64(y)}},
				BaseSpacing: 16, Subdivisions: 1, Angle: 45, LineLength: 20, LineWidth: 1.2,
			},
		})
	}

	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{768, 960},
		Brief:  pilot.Brief{Title: "pacing-test", Prompt: "adaptive pacing test", Guides: guides},
		Shapes: map[string]pilot.Shape{
			"body": {Path: "M 180 120 L 580 120 L 580 840 L 180 840 Z"},
		},
		Layers: []pilot.Layer{
			{
				ID: "garment", Name: "衣身",
				Marks: append([]pilot.Mark{
					{ID: "body-fill", Stage: pilot.Base, Source: "body", Color: "#3a5678"},
					{ID: "body-shadow", Stage: pilot.Shade, Clip: "body", Path: "M 180 420 L 580 420 L 580 840 L 180 840 Z", Color: "#22344a"},
					{ID: "rim-highlight", Stage: pilot.Shade, Path: "M 520 160 L 560 160 L 560 400 L 520 400 Z", Color: "#ffe8a8"},
				}, texMarks...),
			},
			{
				ID: "bg-branch", Name: "背景梅枝",
				Marks: lineMarks,
			},
		},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pilot.ReadPlan(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl, err := Compose(rev, "", ComposeOptions{DurationMS: 36000, HoldFinalMS: 1800, Overlap: 0.18})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}

	stageDur := make(map[string]int64, len(tl.Stages))
	for _, st := range tl.Stages {
		stageDur[st.ID] = st.EndMS - st.StartMS
	}
	if stageDur["lineart"] <= 2*stageDur["textures"] {
		t.Fatalf("expected dense lineart (%dms) > 2x sparse textures (%dms)", stageDur["lineart"], stageDur["textures"])
	}
	if stageDur["guides"] > 3200 {
		t.Fatalf("expected brisk guides stage <= 3200ms, got %dms", stageDur["guides"])
	}

	var guideHideDur int64 = -1
	var minLineDur int64 = 1 << 60
	var maxLineDur int64
	for _, ev := range tl.Events {
		dur := ev.EndMS - ev.StartMS
		if ev.Kind == EventGuideHide {
			guideHideDur = dur
		}
		if ev.StageID == "lineart" {
			if dur < minLineDur {
				minLineDur = dur
			}
			if dur > maxLineDur {
				maxLineDur = dur
			}
		}
	}
	if guideHideDur < 0 || guideHideDur > 750 {
		t.Fatalf("expected crisp guide_hide <= 750ms, got %dms", guideHideDur)
	}
	if minLineDur < 140 {
		t.Fatalf("expected even tiny flicks >= 140ms (smooth multi-frame), got %dms", minLineDur)
	}
	if float64(maxLineDur) <= 1.8*float64(minLineDur) {
		t.Fatalf("expected sweeping contours (%dms) > 1.8x tiny flicks (%dms)", maxLineDur, minLineDur)
	}

	// Verify t=1.0 pixel identity remains exact.
	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := eng.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatal(err)
	}
	want, err := pilot.RenderAtScale(t.Context(), rev, "full", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	mustEqualImages(t, "adaptive pacing t=1.0", got, want)
}

func TestComposerFullBodyLive2DOrderingAndReadableGlide(t *testing.T) {
	// Realistic bottom-to-top Live2D / Inochi2D full-body layer stack (like Shen Hongxue / petal)
	// where back hair, outsoles, legs, and skirts sit at the bottom of the layer tree while face,
	// eyes, fringe, and petal shoes sit near the top.
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{512, 768},
		Brief:  pilot.Brief{Title: "full-body-live2d-order", Prompt: "Verify full-body focal order and readable stroke glide"},
		Shapes: map[string]pilot.Shape{
			"rear-left-shape":    {Path: "M 120 120 L 220 120 L 220 520 L 120 520 Z"},
			"outsole-left-shape": {Path: "M 200 690 L 245 690 L 245 735 L 200 735 Z"},
			"leg-left-shape":     {Path: "M 205 420 L 245 420 L 245 690 L 205 690 Z"},
			"skirt-shape":        {Path: "M 150 320 L 360 320 L 390 560 L 120 560 Z"},
			"bodice-shape":       {Path: "M 200 220 L 312 220 L 312 340 L 200 340 Z"},
			"corsage-shape":      {Path: "M 235 315 L 275 315 L 275 350 L 235 350 Z"},
			"face-shape":         {Path: "M 205 90 L 307 90 L 307 195 L 205 195 Z"},
			"eye-shape":          {Path: "M 222 135 L 248 135 L 248 152 L 222 152 Z"},
			"fringe-shape":       {Path: "M 200 80 L 312 80 L 312 138 L 200 138 Z"},
			"shoe-shape":         {Path: "M 202 665 L 248 665 L 248 730 L 202 730 Z"},
		},
		Layers: []pilot.Layer{
			{
				ID: "rear-left", Name: "后发左",
				Marks: []pilot.Mark{
					{ID: "rear-left-base", Stage: pilot.Base, Source: "rear-left-shape", Color: "#6d4c41"},
					{ID: "rear-left-shade", Stage: pilot.Shade, Clip: "rear-left-shape", Path: "M 120 260 L 220 260 L 220 520 L 120 520 Z", Color: "#4e342e"},
					{ID: "rear-left-line", Stage: pilot.Lineart, Source: "rear-left-shape", Color: "#3e2723", Stroke: 2.5},
				},
			},
			{
				ID: "outsole-left", Name: "鞋底左",
				Marks: []pilot.Mark{
					{ID: "outsole-left-base", Stage: pilot.Base, Source: "outsole-left-shape", Color: "#8d6e63"},
					{ID: "outsole-left-line", Stage: pilot.Lineart, Source: "outsole-left-shape", Color: "#4e342e", Stroke: 2.0},
				},
			},
			{
				ID: "petal-leg-left", Name: "左腿",
				Marks: []pilot.Mark{
					{ID: "petal-leg-left-base", Stage: pilot.Base, Source: "leg-left-shape", Color: "#fae0d0"},
					{ID: "petal-leg-left-shade", Stage: pilot.Shade, Clip: "leg-left-shape", Path: "M 205 540 L 245 540 L 245 690 L 205 690 Z", Color: "#e5bba4"},
					{ID: "petal-leg-left-line", Stage: pilot.Lineart, Path: "M 206 420 Q 204 560 212 690", Color: "#5a3c35", Stroke: 2.0},
				},
			},
			{
				ID: "skirt", Name: "长裙",
				Marks: []pilot.Mark{
					{ID: "skirt-base", Stage: pilot.Base, Source: "skirt-shape", Color: "#f2b8cb"},
					{ID: "skirt-shade", Stage: pilot.Shade, Clip: "skirt-shape", Path: "M 150 440 L 380 440 L 390 560 L 120 560 Z", Color: "#d892aa"},
					{ID: "skirt-line", Stage: pilot.Lineart, Source: "skirt-shape", Color: "#6a4252", Stroke: 2.4},
				},
			},
			{
				ID: "bodice", Name: "上身胸衣",
				Marks: []pilot.Mark{
					{ID: "bodice-base", Stage: pilot.Base, Source: "bodice-shape", Color: "#f5c2d2"},
					{ID: "bodice-shade", Stage: pilot.Shade, Clip: "bodice-shape", Path: "M 200 280 L 312 280 L 312 340 L 200 340 Z", Color: "#d48da4"},
					{ID: "bodice-line", Stage: pilot.Lineart, Source: "bodice-shape", Color: "#6a4252", Stroke: 2.2},
				},
			},
			{
				ID: "ball-waist-corsage", Name: "腰间花饰",
				Marks: []pilot.Mark{
					{ID: "corsage-base", Stage: pilot.Base, Source: "corsage-shape", Color: "#ffccd8"},
					{ID: "corsage-shade", Stage: pilot.Shade, Clip: "corsage-shape", Path: "M 235 332 L 275 332 L 275 350 L 235 350 Z", Color: "#e090a4"},
					{ID: "corsage-line", Stage: pilot.Lineart, Source: "corsage-shape", Color: "#7c4758", Stroke: 1.8},
				},
			},
			{
				ID: "face-base", Name: "面部底色",
				Marks: []pilot.Mark{
					{ID: "face-base-fill", Stage: pilot.Base, Source: "face-shape", Color: "#fce4d6"},
					{ID: "face-base-shade", Stage: pilot.Shade, Clip: "face-shape", Path: "M 205 160 L 307 160 L 307 195 L 205 195 Z", Color: "#e8bca6"},
					{ID: "face-base-line", Stage: pilot.Lineart, Source: "face-shape", Color: "#5a3c35", Stroke: 2.2},
				},
			},
			{
				ID: "eye-left", Name: "左眼",
				Marks: []pilot.Mark{
					{ID: "eye-left-base", Stage: pilot.Base, Source: "eye-shape", Color: "#7e57c2"},
					{ID: "eye-left-shade", Stage: pilot.Shade, Clip: "eye-shape", Path: "M 222 135 L 248 135 L 248 144 L 222 144 Z", Color: "#4527a0"},
					{ID: "eye-left-line", Stage: pilot.Lineart, Path: "M 220 142 Q 235 130 250 142", Color: "#2b1d28", Stroke: 2.2},
				},
			},
			{
				ID: "fringe-center", Name: "中刘海",
				Marks: []pilot.Mark{
					{ID: "fringe-center-base", Stage: pilot.Base, Source: "fringe-shape", Color: "#795548"},
					{ID: "fringe-center-shade", Stage: pilot.Shade, Clip: "fringe-shape", Path: "M 200 110 L 312 110 L 312 138 L 200 138 Z", Color: "#5d4037"},
					{ID: "fringe-center-line", Stage: pilot.Lineart, Source: "fringe-shape", Color: "#3e2723", Stroke: 2.0},
				},
			},
			{
				ID: "petal-shoe-left", Name: "左花瓣鞋",
				Marks: []pilot.Mark{
					{ID: "petal-shoe-left-base", Stage: pilot.Base, Source: "shoe-shape", Color: "#f4b8c8"},
					{ID: "petal-shoe-left-shade", Stage: pilot.Shade, Clip: "shoe-shape", Path: "M 202 700 L 248 700 L 248 730 L 202 730 Z", Color: "#c97e95"},
					{ID: "petal-shoe-left-line", Stage: pilot.Lineart, Source: "shoe-shape", Color: "#6a4252", Stroke: 2.0},
				},
			},
		},
	}

	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pilot.ReadPlan(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl, err := Compose(rev, "proj-live2d", ComposeOptions{
		DurationMS: 40000,
		Overlap:    0.18,
		PhaseTiming: PhaseTiming{
			Durations: map[string]int64{
				"structure": 10000,
				"lineart":   10000,
			},
		},
	})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}

	evStart := make(map[string]int64, len(tl.Events))
	evDur := make(map[string]int64, len(tl.Events))
	evStage := make(map[string]string, len(tl.Events))
	for _, ev := range tl.Events {
		evStart[ev.MarkID] = ev.StartMS
		evDur[ev.MarkID] = ev.EndMS - ev.StartMS
		evStage[ev.MarkID] = ev.StageID
	}

	// 1. Phase split: face/eye/fringe/bodice/leg in structure; rear-hair/skirt/corsage/outsole/shoe in lineart!
	for _, id := range []string{"face-base-line", "eye-left-line", "fringe-center-line", "bodice-line", "petal-leg-left-line"} {
		if evStage[id] != "structure" {
			t.Fatalf("expected %q in structure, got %q", id, evStage[id])
		}
	}
	for _, id := range []string{"rear-left-line", "skirt-line", "corsage-line", "outsole-left-line", "petal-shoe-left-line"} {
		if evStage[id] != "lineart" {
			t.Fatalf("expected %q in lineart, got %q", id, evStage[id])
		}
	}

	// 2. Strict focal top-to-bottom order in structure, lineart, base_fills, and shadows!
	mustOrder := func(label string, ids ...string) {
		t.Helper()
		for i := 1; i < len(ids); i++ {
			a, b := ids[i-1], ids[i]
			if evStart[a] >= evStart[b] {
				t.Fatalf("%s: expected %q (%dms) strictly before %q (%dms)", label, a, evStart[a], b, evStart[b])
			}
		}
	}
	mustOrder("structure", "face-base-line", "eye-left-line", "fringe-center-line", "bodice-line", "petal-leg-left-line")
	mustOrder("lineart", "rear-left-line", "skirt-line", "corsage-line", "outsole-left-line")
	mustOrder("base_fills", "face-base-fill", "petal-leg-left-base", "eye-left-base", "fringe-center-base", "rear-left-base", "bodice-base", "skirt-base", "corsage-base", "petal-shoe-left-base")
	mustOrder("shadows", "face-base-shade", "petal-leg-left-shade", "eye-left-shade", "fringe-center-shade", "rear-left-shade", "bodice-shade", "skirt-shade", "corsage-shade", "petal-shoe-left-shade")

	// 3. Long sweeping contours must have clearly visible stroke durations (>= 350ms) when budget allows.
	if evDur["rear-left-line"] < 350 || evDur["skirt-line"] < 350 {
		t.Fatalf("expected long sweeping contours >= 350ms, got rear-left=%dms skirt=%dms",
			evDur["rear-left-line"], evDur["skirt-line"])
	}

	// 4. Exact t=1.0 pixel-for-pixel identity!
	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := eng.RenderNormalized(t.Context(), 1.0)
	if err != nil {
		t.Fatal(err)
	}
	want, err := pilot.RenderAtScale(t.Context(), rev, "full", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	mustEqualImages(t, "full-body live2d t=1.0", got, want)
}

func TestComposerKeepsLayersCohesiveWithoutPingPong(t *testing.T) {
	// A multi-subject illustration where one hero layer ("whale") contains marks matching
	// different semantic keywords ("eye", "body", "rim", "star") alongside other layers.
	// Each layer must be visited as ONE cohesive run per phase rather than ping-ponging.
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{512, 512},
		Brief:  pilot.Brief{Title: "layer-cohesion", Prompt: "Verify each layer stays cohesive within a phase"},
		Layers: []pilot.Layer{
			{
				ID: "whale", Name: "鲸",
				Marks: []pilot.Mark{
					{ID: "whale-eye-catch-light", Stage: pilot.Shade, Path: "M 180 200 L 190 200 L 190 210 L 180 210 Z", Color: "#ffffff"},
					{ID: "whale-rim-light", Stage: pilot.Shade, Path: "M 160 170 L 320 170 L 320 182 L 160 182 Z", Color: "#e8f6ff"},
					{ID: "whale-star-speckle", Stage: pilot.Shade, Path: "M 240 200 L 250 200 L 250 210 L 240 210 Z", Color: "#fff3c4"},
				},
			},
			{
				ID: "lighthouse", Name: "灯塔",
				Marks: []pilot.Mark{
					{ID: "lighthouse-lamp-light", Stage: pilot.Shade, Path: "M 400 260 L 425 260 L 425 290 L 400 290 Z", Color: "#ffdc8a"},
					{ID: "lighthouse-rim-light", Stage: pilot.Shade, Path: "M 395 290 L 405 290 L 405 380 L 395 380 Z", Color: "#f5f0e0"},
				},
			},
			{
				ID: "atmosphere", Name: "氛围",
				Marks: []pilot.Mark{
					{ID: "spark-a", Stage: pilot.Shade, Path: "M 60 60 L 70 60 L 70 70 L 60 70 Z", Color: "#fff5d0"},
					{ID: "spark-b", Stage: pilot.Shade, Path: "M 450 80 L 460 80 L 460 90 L 450 90 Z", Color: "#fff5d0"},
				},
			},
		},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pilot.ReadPlan(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := Compose(p.Revisions[0], "", ComposeOptions{DurationMS: 9000})
	if err != nil {
		t.Fatal(err)
	}
	seenFinished := map[string]bool{}
	var lastStage, lastLayer string
	for _, ev := range tl.Events {
		if ev.LayerID == "" {
			continue
		}
		if ev.StageID != lastStage {
			seenFinished = map[string]bool{}
			lastStage = ev.StageID
			lastLayer = ""
		}
		if ev.LayerID != lastLayer {
			if seenFinished[ev.LayerID] {
				t.Fatalf("stage %q ping-ponged back to layer %q after leaving it", ev.StageID, ev.LayerID)
			}
			if lastLayer != "" {
				seenFinished[lastLayer] = true
			}
			lastLayer = ev.LayerID
		}
	}
}
