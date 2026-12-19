package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/timeline"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func setupReplayTestProject(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "replay-project")
	store := workspace.Store{Dir: dir}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := store.Preview(t.Context(), workspace.Request{
		ProtocolVersion: "0.1",
		RequestID:       "replay-ui-recolor",
		ProjectID:       head.ProjectID,
		BaseRevision:    1,
		AllowedWriteIDs: []string{"left-eye-iris"},
		Ops: []workspace.EditOperation{
			{Op: "set_material_rgb", PartID: "left-eye-iris", Slot: "base", RGB: []int{42, 118, 168}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStudioPaintingReplayOpenModesScrubStepStagesAndReturn(t *testing.T) {
	projectDir := setupReplayTestProject(t)
	s := newStudio()
	s.open(projectDir, "")
	t.Cleanup(func() {
		s.closeReplay()
		s.cancel()
	})
	runStudioJob(t, s)
	originalFrame := s.frame
	if originalFrame == nil || originalFrame.snapshot.Revision.ID != "r002" {
		t.Fatalf("expected loaded r002 project frame, got %+v", originalFrame)
	}

	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}

	// Open Painting Replay from header button.
	click("绘画回放")
	r := s.replay
	if r == nil || r.engine == nil || r.image == nil || r.bitmap == nil {
		t.Fatalf("expected active replay view with initial frame rendered: %+v", r)
	}
	if r.mode != timeline.ModeComposed {
		t.Fatalf("expected initial composed mode, got %q", r.mode)
	}
	if !tester.HasText("返回画稿") || !tester.HasText("导出回放 MP4") || !tester.HasText("编排回放") ||
		!tester.HasText("真实历史") || !tester.HasText("版本演进") {
		t.Fatal("missing primary Painting Replay UI controls")
	}

	// Stroke-by-stroke stepping forward and backward.
	if r.timeMS != 0 || r.info.Completed != 0 {
		t.Fatalf("expected replay to start at 0ms / 0 completed strokes, got %dms / %d", r.timeMS, r.info.Completed)
	}
	click("下一笔")
	firstStop := r.timeMS
	firstCompleted := r.info.Completed
	if firstStop <= 0 || firstCompleted < 1 {
		t.Fatalf("first stroke step did not advance: time=%dms completed=%d", firstStop, firstCompleted)
	}
	click("下一笔")
	if r.timeMS <= firstStop || r.info.Completed <= firstCompleted {
		t.Fatalf("second stroke step did not advance: time=%dms completed=%d", r.timeMS, r.info.Completed)
	}
	click("上一笔")
	if r.timeMS != firstStop {
		t.Fatalf("previous stroke step expected %dms, got %dms", firstStop, r.timeMS)
	}

	// Stage jumping (mid-stage and final reveal).
	click("底色铺色")
	if r.info.StageID != "base_fills" {
		t.Fatalf("stage jump to 底色铺色 landed on %q (%dms)", r.info.StageID, r.timeMS)
	}
	click("隐藏辅助线与成图展示")
	if r.timeMS != r.tl.TotalDurationMS {
		t.Fatalf("reveal stage jump expected %dms, got %dms", r.tl.TotalDurationMS, r.timeMS)
	}
	if !bytes.Equal(r.image.Pix, originalFrame.image.Pix) {
		t.Fatal("final replay frame at t=1.0 must match the editor's rendered composite pixel-for-pixel")
	}

	// Scrubbing via slider.
	sliderRect, ok := tester.Find("回放进度")
	if !ok {
		t.Fatal("missing replay scrub slider")
	}
	midPoint := ui.Point{X: sliderRect.X + sliderRect.W*0.35, Y: sliderRect.Y + sliderRect.H/2}
	tester.Press(midPoint, 0)
	tester.Release(midPoint)
	if r.timeMS <= 0 || r.timeMS >= r.tl.TotalDurationMS {
		t.Fatalf("scrub slider click did not move time into the middle: %dms / %dms", r.timeMS, r.tl.TotalDurationMS)
	}

	// Play / Pause and speed selector.
	click("播放")
	if !r.playing || !tester.HasText("暂停") {
		t.Fatal("clicking 播放 must enter playing state and switch button label to 暂停")
	}
	click("倍速")
	click("4×")
	if r.speed != 4.0 {
		t.Fatalf("expected 4x playback speed, got %v", r.speed)
	}
	t0 := time.Unix(1000, 0)
	r.timeMS = 0
	r.play(t0)
	if !r.tick(t0.Add(500*time.Millisecond)) || r.timeMS != 2000 {
		t.Fatalf("4x speed over 500ms expected 2000ms, got %dms", r.timeMS)
	}
	if !r.tick(t0.Add(10*time.Second)) || r.playing || !r.finished || r.timeMS != r.tl.TotalDurationMS {
		t.Fatalf("playback past end did not finish cleanly: playing=%v finished=%v time=%d", r.playing, r.finished, r.timeMS)
	}
	s.refresh()
	tester.Frame()
	click("播放")
	if !r.playing {
		t.Fatal("replaying after completion should restart playback")
	}
	click("暂停")
	if r.playing || !tester.HasText("播放") {
		t.Fatal("clicking 暂停 must pause playback")
	}

	// Mode switching: composed -> history -> revision -> composed.
	click("真实历史")
	if r.mode != timeline.ModeHistory || len(r.tl.Events) == 0 || len(r.tl.Stages) == 0 {
		t.Fatalf("history mode switch failed: mode=%q events=%d stages=%d", r.mode, len(r.tl.Events), len(r.tl.Stages))
	}
	s.seekReplayMS(r, r.tl.TotalDurationMS)
	if !bytes.Equal(r.image.Pix, originalFrame.image.Pix) {
		t.Fatal("history mode at t=1.0 must match final composite pixel-for-pixel")
	}

	click("版本演进")
	if r.mode != timeline.ModeRevision || len(r.tl.Events) == 0 {
		t.Fatalf("revision mode switch failed: mode=%q events=%d", r.mode, len(r.tl.Events))
	}
	s.seekReplayMS(r, r.tl.TotalDurationMS)
	if !bytes.Equal(r.image.Pix, originalFrame.image.Pix) {
		t.Fatal("revision mode at t=1.0 must match final composite pixel-for-pixel")
	}

	click("编排回放")
	if r.mode != timeline.ModeComposed {
		t.Fatalf("expected return to composed mode, got %q", r.mode)
	}

	// Return cleanly to the editor without reloading s.frame.
	click("返回画稿")
	if s.replay != nil {
		t.Fatal("返回画稿 did not close replay state")
	}
	if s.frame != originalFrame {
		t.Fatal("returning from replay unexpectedly replaced or cleared s.frame")
	}
	if len(s.jobs) != 0 {
		t.Fatal("returning from replay should not enqueue a reload job")
	}
	if !tester.HasText("绘画回放") || !tester.HasText("导出") {
		t.Fatal("editor header controls not visible after returning from replay")
	}
}

func TestStudioPaintingReplayLayerFilterTimelineControlsAndInitialFlag(t *testing.T) {
	projectDir := setupReplayTestProject(t)
	s := newStudio()
	s.initialReplay = true
	s.open(projectDir, "")
	t.Cleanup(func() {
		s.closeReplay()
		s.cancel()
	})
	runStudioJob(t, s)

	// Verify -replay auto-open hook works on initial project load.
	r := s.replay
	if r == nil || s.frame == nil {
		t.Fatalf("initialReplay did not automatically open Painting Replay: replay=%v frame=%v", s.replay, s.frame)
	}
	fullPix := s.frame.image.Pix

	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}

	// Switch to Layer Filter tab, toggle off one layer, and verify final frame pixels differ from full composite.
	click("图层")
	if len(r.layers) < 2 {
		t.Fatalf("expected multiple layers in pilot.New(), got %d", len(r.layers))
	}
	targetLayer := r.layers[0].name
	click(targetLayer)
	if len(r.selectedLayerFilter()) != len(r.layers)-1 {
		t.Fatalf("expected %d filtered layers after unchecking %q, got %v", len(r.layers)-1, targetLayer, r.selectedLayerFilter())
	}
	s.seekReplayMS(r, r.tl.TotalDurationMS)
	if bytes.Equal(r.image.Pix, fullPix) {
		t.Fatalf("unchecking layer %q did not change rendered replay image", targetLayer)
	}

	// Guard against unchecking the last remaining enabled layer.
	for i := range r.layers {
		r.layers[i].enabled = false
	}
	s.applyReplayLayerFilter(r, 0)
	if !r.layers[0].enabled || r.enabledLayerCount() != 1 {
		t.Fatalf("layer filter allowed disabling all layers: count=%d msg=%q", r.enabledLayerCount(), r.message)
	}

	// Reset layers and confirm exact match returns.
	click("重置图层")
	if r.selectedLayerFilter() != nil {
		t.Fatalf("重置图层 did not restore default filter: %v", r.selectedLayerFilter())
	}
	s.seekReplayMS(r, r.tl.TotalDurationMS)
	if !bytes.Equal(r.image.Pix, fullPix) {
		t.Fatal("resetting layers did not restore full composite pixels")
	}

	// Switch to Timeline Controls tab, toggle guides off, and verify timeline drops guide events.
	click("时间线")
	if !r.hasGuides || !r.showGuides {
		t.Fatalf("expected pilot.New() to have guides enabled initially")
	}
	click("显示构图辅助线")
	if r.showGuides || r.tl.IncludeGuides {
		t.Fatalf("disabling guides checkbox did not update timeline: showGuides=%v tl.IncludeGuides=%v", r.showGuides, r.tl.IncludeGuides)
	}

	// Adjust duration and overlap via timeline controls.
	click("留空=按画面自动推算")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("8")
	click("重叠比例")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("0.20")
	click("应用节奏")
	if r.tl.TotalDurationMS != 8000 {
		t.Fatalf("applying 8s duration produced %dms", r.tl.TotalDurationMS)
	}

	// Save & reload painting-timeline.json round-trip.
	savedPath := filepath.Join(t.TempDir(), "custom-timeline.json")
	s.saveReplayTimelineFile(r, savedPath)
	if r.message != "已保存 custom-timeline.json" {
		t.Fatalf("unexpected save message: %q", r.message)
	}
	s.switchReplayMode(r, timeline.ModeRevision)
	if r.mode != timeline.ModeRevision || r.customTL {
		t.Fatalf("expected revision mode before reload, got mode=%q custom=%v", r.mode, r.customTL)
	}
	s.loadReplayTimelineFile(r, savedPath)
	if !r.customTL || r.mode != timeline.ModeComposed || r.tl.TotalDurationMS != 8000 {
		t.Fatalf("reloading saved timeline did not restore custom composed 8s timeline: custom=%v mode=%q dur=%d msg=%q",
			r.customTL, r.mode, r.tl.TotalDurationMS, r.message)
	}

	// Verify explicit 0 overlap produces strictly sequential (non-overlapping) mark_draw events.
	click("重叠比例")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("0")
	click("应用节奏")
	if r.overlap != 0 {
		t.Fatalf("expected overlap=0 after applying '0', got %v", r.overlap)
	}
	var prevStage string
	var prevEnd int64
	var checkedPairs int
	for _, ev := range r.tl.Events {
		if ev.Kind != timeline.EventMarkDraw {
			continue
		}
		if ev.StageID == prevStage {
			checkedPairs++
			if ev.StartMS < prevEnd {
				t.Fatalf("explicit 0 overlap still overlapped events in stage %q: start=%d < prevEnd=%d", ev.StageID, ev.StartMS, prevEnd)
			}
		}
		prevStage, prevEnd = ev.StageID, ev.EndMS
	}
	if checkedPairs == 0 {
		t.Fatal("expected at least one consecutive mark_draw pair to verify 0 overlap")
	}

	// Verify closing replay mid-export cancels export and clears studio outputBusy/outputCancel.
	exportCtx, exportCancel := context.WithCancel(t.Context())
	r.exporting = true
	r.exportCancel = exportCancel
	r.exportProgress = "正在导出 MP4 · 1 / 10 帧"
	s.outputBusy = true
	s.outputCancel = exportCancel
	s.closeReplay()
	if s.replay != nil || r.exporting || s.outputBusy || s.outputCancel != nil || exportCtx.Err() == nil {
		t.Fatalf("closeReplay mid-export left inconsistent state: replay=%v exporting=%v outputBusy=%v outputCancel=%v ctxErr=%v",
			s.replay, r.exporting, s.outputBusy, s.outputCancel, exportCtx.Err())
	}
}

func TestStudioPaintingReplayExplodeControls(t *testing.T) {
	dir := setupReplayTestProject(t)
	s := newStudio()
	s.initialReplay = true
	s.open(dir, "")
	t.Cleanup(func() {
		s.closeReplay()
		s.cancel()
	})
	runStudioJob(t, s)

	r := s.replay
	if r == nil || s.frame == nil {
		t.Fatalf("expected replay and frame to be initialized: replay=%v frame=%v", r, s.frame)
	}
	fullPix := s.frame.image.Pix
	baseDur := r.tl.TotalDurationMS

	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}

	// Open Timeline tab and enable post-painting 2.5D layer explode.
	click("时间线")
	click("画完后拆层爆炸")
	if !r.explodeEnabled || !r.tl.Explode.Enabled() {
		t.Fatalf("enabling explode checkbox did not activate explode config: enabled=%v tl=%+v", r.explodeEnabled, r.tl.Explode)
	}
	if r.tl.TotalDurationMS <= baseDur {
		t.Fatalf("expected total duration to grow after enabling explode: base=%d got=%d", baseDur, r.tl.TotalDurationMS)
	}
	lastStage := r.tl.Stages[len(r.tl.Stages)-1]
	if lastStage.ID != timeline.StageLayerExplode || lastStage.Label != "拆层爆炸" {
		t.Fatalf("expected final stage to be layer_explode, got %+v", lastStage)
	}

	// Switch to Stages tab and jump to "拆层爆炸" -> renders a distinct exploded 2.5D frame.
	click("阶段")
	click("拆层爆炸")
	if r.info.StageID != timeline.StageLayerExplode {
		t.Fatalf("jumping to 拆层爆炸 resolved stage %q", r.info.StageID)
	}
	if r.image == nil || bytes.Equal(r.image.Pix, fullPix) {
		t.Fatal("exploded stage frame should visually diverge from the flat finished artwork")
	}

	// Seek to t=1.0 with Reassemble=true -> returns exact intact finished artwork.
	s.seekReplayMS(r, r.tl.TotalDurationMS)
	if !bytes.Equal(r.image.Pix, fullPix) {
		t.Fatal("t=1.0 with reassemble enabled did not return pixel-identical finished artwork")
	}

	// Switch explode style (horizontal -> sweep -> shelf) and test MaxLayers coalescing.
	click("时间线")
	click("拆层风格")
	click("水平扇展")
	if r.explodeStyle != timeline.ExplodeStyleHorizontal || r.tl.Explode.ResolvedStyle() != timeline.ExplodeStyleHorizontal {
		t.Fatalf("expected horizontal explode style, got state=%q tl=%q", r.explodeStyle, r.tl.Explode.ResolvedStyle())
	}
	click("拆层风格")
	click("长卷扫视")
	if r.explodeStyle != timeline.ExplodeStyleSweep || r.tl.Explode.ResolvedStyle() != timeline.ExplodeStyleSweep {
		t.Fatalf("expected sweep explode style, got state=%q tl=%q", r.explodeStyle, r.tl.Explode.ResolvedStyle())
	}
	click("拆层风格")
	click("多排展墙")
	if r.explodeStyle != timeline.ExplodeStyleShelf || r.tl.Explode.ResolvedStyle() != timeline.ExplodeStyleShelf {
		t.Fatalf("expected shelf explode style, got state=%q tl=%q", r.explodeStyle, r.tl.Explode.ResolvedStyle())
	}
	click("合并层数（0=全部）")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("2")
	click("应用")
	if r.explodeMaxLayers != 2 || r.tl.Explode.MaxLayers != 2 {
		t.Fatalf("expected explode max_layers=2, got state=%d tl=%d msg=%q", r.explodeMaxLayers, r.tl.Explode.MaxLayers, r.message)
	}
	s.seekReplayMS(r, r.tl.TotalDurationMS)
	if !bytes.Equal(r.image.Pix, fullPix) {
		t.Fatal("t=1.0 with shelf + max_layers=2 and reassemble=true did not preserve pixel identity")
	}

	click("展示后合拢复原")
	if r.explodeReassemble || r.tl.Explode.ShouldReassemble() {
		t.Fatalf("unchecking reassemble did not update explode config")
	}
	s.seekReplayMS(r, r.tl.TotalDurationMS)
	if bytes.Equal(r.image.Pix, fullPix) {
		t.Fatal("t=1.0 with reassemble disabled should remain exploded")
	}

	// Verify explode carries over cleanly to history and revision modes.
	for _, mode := range []string{timeline.ModeHistory, timeline.ModeRevision} {
		s.switchReplayMode(r, mode)
		if !r.tl.Explode.Enabled() || r.tl.Stages[len(r.tl.Stages)-1].ID != timeline.StageLayerExplode {
			t.Fatalf("mode %q did not preserve explode outro: explode=%+v stages=%+v", mode, r.tl.Explode, r.tl.Stages)
		}
	}
}

func TestStudioPaintingReplayCursorAndVariantsControls(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "replay-variants-project")
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{160, 160},
		Brief:  pilot.Brief{Title: "差分测试", Prompt: "Test cursor and variants UI controls"},
		Shapes: map[string]pilot.Shape{
			"body":     {Path: "M 40 40 L 120 40 L 120 120 L 40 120 Z"},
			"hand-def": {Path: "M 18 66 L 38 66 L 38 96 L 18 96 Z"},
			"hand-alt": {Path: "M 14 52 L 38 52 L 38 82 L 14 82 Z"},
		},
		Layers: []pilot.Layer{
			{
				ID: "body", Name: "身体",
				Marks: []pilot.Mark{
					{ID: "body-fill", Stage: pilot.Base, Source: "body", Color: "#f7d9c4"},
					{ID: "body-line", Stage: pilot.Lineart, Source: "body", Color: "#5a3c48", Stroke: 2.0},
				},
			},
			{
				ID: "hand-default", Name: "默认手",
				VariantGroup: "hand", VariantName: "default",
				Marks: []pilot.Mark{
					{ID: "hand-def-fill", Stage: pilot.Base, Source: "hand-def", Color: "#fce0d0"},
					{ID: "hand-def-line", Stage: pilot.Lineart, Source: "hand-def", Color: "#5a3c48", Stroke: 2.0},
				},
			},
			{
				ID: "hand-wave", Name: "挥手差分",
				Alternate: true, VariantGroup: "hand", VariantName: "wave",
				Marks: []pilot.Mark{
					{ID: "hand-alt-fill", Stage: pilot.Base, Source: "hand-alt", Color: "#9ad6ff"},
					{ID: "hand-alt-line", Stage: pilot.Lineart, Source: "hand-alt", Color: "#2b5278", Stroke: 2.0},
				},
			},
		},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := pilot.ReadPlan(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	store := workspace.Store{Dir: dir}
	if _, err := store.Init(proj); err != nil {
		t.Fatal(err)
	}

	s := newStudio()
	s.initialReplay = true
	s.open(dir, "")
	t.Cleanup(func() {
		s.closeReplay()
		s.cancel()
	})
	runStudioJob(t, s)

	r := s.replay
	if r == nil || s.frame == nil {
		t.Fatalf("expected replay and frame to be initialized: replay=%v frame=%v", r, s.frame)
	}
	fullPix := s.frame.image.Pix

	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}

	// Open Timeline tab, enable live cursor, switch styles, toggle trail, and enable variants.
	click("时间线")
	click("显示画笔光标")
	if !r.cursorEnabled || !r.tl.Cursor.Active() || r.tl.Cursor.ResolvedStyle() != timeline.CursorStyleBrush {
		t.Fatalf("enabling cursor did not activate brush cursor: enabled=%v tl=%+v", r.cursorEnabled, r.tl.Cursor)
	}
	click("光标风格")
	click("钢笔")
	if r.cursorStyle != timeline.CursorStylePen || r.tl.Cursor.ResolvedStyle() != timeline.CursorStylePen {
		t.Fatalf("switching cursor style to pen failed: state=%q tl=%q", r.cursorStyle, r.tl.Cursor.ResolvedStyle())
	}
	click("光标风格")
	click("笔刷环")
	if r.cursorStyle != timeline.CursorStyleRing || r.tl.Cursor.ResolvedStyle() != timeline.CursorStyleRing {
		t.Fatalf("switching cursor style to ring failed: state=%q tl=%q", r.cursorStyle, r.tl.Cursor.ResolvedStyle())
	}
	click("画笔拖尾")
	if r.cursorTrail || r.tl.Cursor.ShouldShowTrail() {
		t.Fatalf("unchecking cursor trail did not disable ShowTrail: state=%v tl=%v", r.cursorTrail, r.tl.Cursor.ShouldShowTrail())
	}

	click("包含差分换图层")
	if !r.includeVariants || !r.tl.IncludeVariants {
		t.Fatalf("enabling IncludeVariants did not update timeline: state=%v tl=%v", r.includeVariants, r.tl.IncludeVariants)
	}
	hasVariantsStage := false
	for _, st := range r.tl.Stages {
		if st.ID == timeline.StageVariants {
			hasVariantsStage = true
			break
		}
	}
	if !hasVariantsStage {
		t.Fatalf("expected StageVariants in timeline stages when IncludeVariants=true, got %+v", r.tl.Stages)
	}

	// Verify t=1.0 maintains exact 0-diff pixel identity with both cursor and variants enabled.
	s.seekReplayMS(r, r.tl.TotalDurationMS)
	if !bytes.Equal(r.image.Pix, fullPix) {
		t.Fatal("t=1.0 with cursor and IncludeVariants enabled did not match exact finished artwork")
	}
}
