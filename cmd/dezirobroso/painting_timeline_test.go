package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/timeline"
	"dezirobroso/internal/workspace"
)

func runCLIForTest(t *testing.T, args ...string) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	var out []byte
	var readErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		out, readErr = io.ReadAll(r)
	}()
	runErr := run(args)
	_ = w.Close()
	os.Stdout = old
	<-done
	_ = r.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(out), runErr
}

func makeCLIWorkspace(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "proj")
	store := workspace.Store{Dir: dir}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	req := workspace.Request{
		ProtocolVersion: "0.1",
		RequestID:       "cli-test-r002",
		ProjectID:       head.ProjectID,
		BaseRevision:    head.Current.Number,
		AllowedWriteIDs: []string{"coat-fill"},
		Ops: []workspace.EditOperation{{
			Op: "set_material_rgb", PartID: "coat-fill", Slot: "base", RGB: []int{64, 98, 114},
		}},
	}
	prop, err := store.Preview(t.Context(), req)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if _, _, err := store.Commit(t.Context(), prop); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	return dir
}

func TestCapabilitiesIncludesPaintingTimeline(t *testing.T) {
	out, err := runCLIForTest(t, "capabilities")
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	var capDoc struct {
		PaintingTimeline              bool     `json:"painting_timeline"`
		PaintingTimelineFormat        string   `json:"painting_timeline_format"`
		PaintingTimelineModes         []string `json:"painting_timeline_modes"`
		PaintingTimelineExplode       bool     `json:"painting_timeline_explode"`
		PaintingTimelineExplodeStyles []string `json:"painting_timeline_explode_styles"`
		PaintingTimelineCursor        bool     `json:"painting_timeline_cursor"`
		PaintingTimelineCursorStyles  []string `json:"painting_timeline_cursor_styles"`
		PaintingTimelineVariants      bool     `json:"painting_timeline_variants"`
		PaintingReplayHWEncodeModes   []string `json:"painting_replay_hw_encode_modes"`
		PaintingReplayHWEncoders      []string `json:"painting_replay_hw_encoders"`
		PaintingReplayGPUModes        []string `json:"painting_replay_gpu_modes"`
	}
	if err := json.Unmarshal([]byte(out), &capDoc); err != nil {
		t.Fatalf("parse capabilities: %v", err)
	}
	if !capDoc.PaintingTimeline || capDoc.PaintingTimelineFormat != timeline.Format || len(capDoc.PaintingTimelineModes) != 3 ||
		!capDoc.PaintingTimelineExplode || len(capDoc.PaintingTimelineExplodeStyles) != 5 ||
		!capDoc.PaintingTimelineCursor || len(capDoc.PaintingTimelineCursorStyles) != 3 ||
		!capDoc.PaintingTimelineVariants || len(capDoc.PaintingReplayHWEncodeModes) != 3 ||
		len(capDoc.PaintingReplayHWEncoders) != 3 || capDoc.PaintingReplayHWEncoders[0] != "h264_nvenc" ||
		len(capDoc.PaintingReplayGPUModes) != 3 {
		t.Fatalf("unexpected painting timeline capabilities: %+v", capDoc)
	}
}

func TestPaintingTimelineGenerateHistoryAndReplayCLI(t *testing.T) {
	dir := makeCLIWorkspace(t)
	outDir := t.TempDir()

	// 1. painting-timeline generate -> file + cues-out
	tlPath := filepath.Join(outDir, "painting-timeline.json")
	cuesPath := filepath.Join(outDir, "cues.json")
	out, err := runCLIForTest(t, "painting-timeline", "generate",
		"-mode", "composed", "-duration", "6s", "-hold-final", "600ms", "-overlap", "0.1",
		"-out", tlPath, "-cues-out", cuesPath, dir)
	if err != nil {
		t.Fatalf("painting-timeline generate: %v (%s)", err, out)
	}
	loaded, err := timeline.LoadTimeline(tlPath)
	if err != nil {
		t.Fatalf("LoadTimeline: %v", err)
	}
	if loaded.Mode != timeline.ModeComposed || loaded.SourceRevision != "r002" || loaded.TotalDurationMS != 6000 {
		t.Fatalf("unexpected generated timeline: %+v", loaded)
	}
	if _, err := os.Stat(cuesPath); err != nil {
		t.Fatalf("expected cues file: %v", err)
	}

	// 2. painting-timeline history (compiled + -raw)
	histOut, err := runCLIForTest(t, "painting-timeline", "history", "-duration", "5s", dir)
	if err != nil {
		t.Fatalf("painting-timeline history: %v", err)
	}
	var histTL timeline.Timeline
	if err := json.Unmarshal([]byte(histOut), &histTL); err != nil {
		t.Fatalf("decode history timeline: %v", err)
	}
	if histTL.Mode != timeline.ModeHistory || histTL.SourceRevision != "r002" {
		t.Fatalf("unexpected history timeline: %+v", histTL)
	}

	rawOut, err := runCLIForTest(t, "painting-timeline", "history", "-raw", dir)
	if err != nil {
		t.Fatalf("painting-timeline history -raw: %v", err)
	}
	var rawDoc struct {
		RevisionCount int                       `json:"revision_count"`
		HasJournal    bool                      `json:"has_journal"`
		History       []workspace.HistoryRecord `json:"history_records"`
	}
	if err := json.Unmarshal([]byte(rawOut), &rawDoc); err != nil {
		t.Fatalf("decode raw history: %v", err)
	}
	if rawDoc.RevisionCount != 2 || !rawDoc.HasJournal || len(rawDoc.History) != 2 {
		t.Fatalf("unexpected raw history: %+v", rawDoc)
	}

	// 3. painting-replay -progress 1.0 -out final.png MUST match export -format png pixel-for-pixel!
	replayFinalPNG := filepath.Join(outDir, "replay-final.png")
	exportFinalPNG := filepath.Join(outDir, "export-final.png")
	if _, err := runCLIForTest(t, "painting-replay", "-timeline", tlPath, "-progress", "1.0", "-out", replayFinalPNG, dir); err != nil {
		t.Fatalf("painting-replay -progress 1.0: %v", err)
	}
	if _, err := runCLIForTest(t, "export", "-format", "png", "-out", exportFinalPNG, dir); err != nil {
		t.Fatalf("export -format png: %v", err)
	}
	gotBytes, err := os.ReadFile(replayFinalPNG)
	if err != nil {
		t.Fatal(err)
	}
	wantBytes, err := os.ReadFile(exportFinalPNG)
	if err != nil {
		t.Fatal(err)
	}
	gotImg, err := png.Decode(bytes.NewReader(gotBytes))
	if err != nil {
		t.Fatal(err)
	}
	wantImg, err := png.Decode(bytes.NewReader(wantBytes))
	if err != nil {
		t.Fatal(err)
	}
	if gotImg.Bounds() != wantImg.Bounds() {
		t.Fatalf("bounds mismatch %v vs %v", gotImg.Bounds(), wantImg.Bounds())
	}
	for y := wantImg.Bounds().Min.Y; y < wantImg.Bounds().Max.Y; y++ {
		for x := wantImg.Bounds().Min.X; x < wantImg.Bounds().Max.X; x++ {
			r1, g1, b1, a1 := gotImg.At(x, y).RGBA()
			r2, g2, b2, a2 := wantImg.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				t.Fatalf("pixel mismatch at (%d,%d): got (%d,%d,%d,%d) want (%d,%d,%d,%d)",
					x, y, r1, g1, b1, a1, r2, g2, b2, a2)
			}
		}
	}

	// 4. painting-replay -at 2s -matte #ffffff -> PNG
	midPNG := filepath.Join(outDir, "mid.png")
	if _, err := runCLIForTest(t, "painting-replay", "-mode", "history", "-at", "2s", "-matte", "#ffffff", "-out", midPNG, dir); err != nil {
		t.Fatalf("painting-replay -at 2s: %v", err)
	}

	// 5. painting-replay -> MP4 (if ffmpeg present)
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		mp4Path := filepath.Join(outDir, "replay.mp4")
		mp4Out, err := runCLIForTest(t, "painting-replay",
			"-timeline", tlPath, "-duration", "1s", "-fps", "12", "-resolution", "320x240",
			"-out", mp4Path, dir)
		if err != nil {
			t.Fatalf("painting-replay mp4: %v (%s)", err, mp4Out)
		}
		var rep timeline.VideoExportReport
		if err := json.Unmarshal([]byte(mp4Out), &rep); err != nil {
			t.Fatalf("decode mp4 report: %v", err)
		}
		if rep.Status != "ok" || rep.Frames != 12 || rep.Size != [2]int{320, 240} || rep.Encoder == "" {
			t.Fatalf("unexpected mp4 report: %+v", rep)
		}

		// -hw-encode off pins libx264; -gpu is forwarded to the render accelerator.
		t.Setenv("DEZIROBROSO_GPU", "")
		swOut, err := runCLIForTest(t, "painting-replay",
			"-timeline", tlPath, "-duration", "1s", "-fps", "12", "-resolution", "320x240",
			"-hw-encode", "off", "-gpu", "off", "-overwrite", "-out", mp4Path, dir)
		if err != nil {
			t.Fatalf("painting-replay -hw-encode off: %v (%s)", err, swOut)
		}
		var swRep timeline.VideoExportReport
		if err := json.Unmarshal([]byte(swOut), &swRep); err != nil || swRep.Encoder != timeline.EncoderLibx264 || swRep.Frames != 12 {
			t.Fatalf("unexpected -hw-encode off report: %+v (%v)", swRep, err)
		}
		if got := os.Getenv("DEZIROBROSO_GPU"); got != "off" {
			t.Fatalf("-gpu off not applied, DEZIROBROSO_GPU=%q", got)
		}
	}
	if _, err := runCLIForTest(t, "painting-replay", "-hw-encode", "nvenc", "-out", filepath.Join(outDir, "x.mp4"), dir); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for bad -hw-encode, got %v", err)
	}
	if _, err := runCLIForTest(t, "painting-replay", "-gpu", "cuda", "-out", filepath.Join(outDir, "x.mp4"), dir); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for bad -gpu, got %v", err)
	}

	// 6. Exploded-layer CLI flags: generate with -explode, single-frame widescreen viewport PNG, and MP4!
	expTLPath := filepath.Join(outDir, "explode-timeline.json")
	if _, err := runCLIForTest(t, "painting-timeline", "generate",
		"-duration", "2s", "-explode", "2s", "-explode-style", "isometric",
		"-out", expTLPath, dir); err != nil {
		t.Fatalf("painting-timeline generate -explode: %v", err)
	}
	expTL, err := timeline.LoadTimeline(expTLPath)
	if err != nil {
		t.Fatalf("LoadTimeline(explode): %v", err)
	}
	if !expTL.Explode.Enabled() || expTL.TotalDurationMS != 4000 {
		t.Fatalf("unexpected explode timeline: %+v", expTL)
	}
	expPNG := filepath.Join(outDir, "explode-peak-720p.png")
	if _, err := runCLIForTest(t, "painting-replay", "-timeline", expTLPath,
		"-at", "3s", "-resolution", "720p", "-matte", "#f7f2e6", "-out", expPNG, dir); err != nil {
		t.Fatalf("painting-replay explode PNG: %v", err)
	}
	expRaw, err := os.ReadFile(expPNG)
	if err != nil {
		t.Fatal(err)
	}
	expImg, err := png.Decode(bytes.NewReader(expRaw))
	if err != nil {
		t.Fatal(err)
	}
	if expImg.Bounds().Dx() != 1280 || expImg.Bounds().Dy() != 720 {
		t.Fatalf("expected 1280x720 explode preview PNG, got %v", expImg.Bounds())
	}
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		expMP4 := filepath.Join(outDir, "explode-replay.mp4")
		expOut, err := runCLIForTest(t, "painting-replay",
			"-duration", "1s", "-explode", "1s", "-explode-style", "horizontal",
			"-fps", "10", "-resolution", "720p", "-scale", "1", "-out", expMP4, dir)
		if err != nil {
			t.Fatalf("painting-replay -explode mp4: %v (%s)", err, expOut)
		}
		var rep timeline.VideoExportReport
		if err := json.Unmarshal([]byte(expOut), &rep); err != nil {
			t.Fatalf("decode explode mp4 report: %v", err)
		}
		if rep.Status != "ok" || rep.Size != [2]int{1280, 720} || rep.DurationMS != 2000 {
			t.Fatalf("unexpected explode mp4 report: %+v", rep)
		}
	}

	// 6b. Large-layer explode CLI flags: sweep, shelf, and -explode-max-layers!
	sweepTLPath := filepath.Join(outDir, "sweep-timeline.json")
	if _, err := runCLIForTest(t, "painting-timeline", "generate",
		"-duration", "2s", "-explode", "3s", "-explode-style", "sweep", "-explode-max-layers", "2",
		"-out", sweepTLPath, dir); err != nil {
		t.Fatalf("painting-timeline generate -explode-style sweep: %v", err)
	}
	sweepTL, err := timeline.LoadTimeline(sweepTLPath)
	if err != nil {
		t.Fatalf("LoadTimeline(sweep): %v", err)
	}
	if sweepTL.Explode == nil || sweepTL.Explode.Style != timeline.ExplodeStyleSweep || sweepTL.Explode.MaxLayers != 2 {
		t.Fatalf("unexpected sweep timeline explode config: %+v", sweepTL.Explode)
	}
	shelfPNG := filepath.Join(outDir, "shelf-peak-720p.png")
	if _, err := runCLIForTest(t, "painting-replay", "-timeline", sweepTLPath,
		"-explode-style", "shelf", "-explode-max-layers", "2",
		"-at", "3500ms", "-resolution", "720p", "-matte", "#f7f2e6", "-out", shelfPNG, dir); err != nil {
		t.Fatalf("painting-replay shelf override PNG: %v", err)
	}
	if _, err := os.Stat(shelfPNG); err != nil {
		t.Fatalf("expected shelf PNG: %v", err)
	}

	// 6c. Live cursor & include-variants CLI flags!
	curTLPath := filepath.Join(outDir, "cursor-timeline.json")
	if _, err := runCLIForTest(t, "painting-timeline", "generate",
		"-duration", "3s", "-cursor", "-cursor-style", "pen", "-cursor-scale", "1.2", "-include-variants",
		"-out", curTLPath, dir); err != nil {
		t.Fatalf("painting-timeline generate -cursor -include-variants: %v", err)
	}
	curTL, err := timeline.LoadTimeline(curTLPath)
	if err != nil {
		t.Fatalf("LoadTimeline(cursor): %v", err)
	}
	if !curTL.Cursor.Active() || curTL.Cursor.Style != timeline.CursorStylePen || curTL.Cursor.Scale != 1.2 || !curTL.IncludeVariants {
		t.Fatalf("unexpected cursor/variants timeline config: cursor=%+v variants=%v", curTL.Cursor, curTL.IncludeVariants)
	}
	curMidPNG := filepath.Join(outDir, "cursor-mid.png")
	if _, err := runCLIForTest(t, "painting-replay", "-timeline", curTLPath,
		"-cursor-style", "ring", "-at", "1s", "-resolution", "720p", "-matte", "#faf4f6", "-out", curMidPNG, dir); err != nil {
		t.Fatalf("painting-replay -cursor-style ring override: %v", err)
	}
	if _, err := os.Stat(curMidPNG); err != nil {
		t.Fatalf("expected cursor mid PNG: %v", err)
	}

	// 7. Error handling checks
	if _, err := runCLIForTest(t, "painting-timeline", "generate", "-cursor", "-cursor-style", "bogus", dir); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for bogus -cursor-style, got %v", err)
	}
	if _, err := runCLIForTest(t, "painting-timeline", "generate", "-explode", "2s", "-explode-max-layers", "-1", dir); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for negative -explode-max-layers, got %v", err)
	}
	if _, err := runCLIForTest(t, "painting-replay", "-at", "1s", "-progress", "0.5", "-out", filepath.Join(outDir, "bad.png"), dir); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for -at + -progress conflict, got %v", err)
	}
	if _, err := runCLIForTest(t, "painting-replay", dir); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for missing -out, got %v", err)
	}
	if _, err := runCLIForTest(t, "painting-timeline", "bogus", dir); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for unknown subcommand, got %v", err)
	}
}
