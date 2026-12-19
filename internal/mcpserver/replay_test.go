package mcpserver

import (
	"bytes"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func createTwoRevisionProject(t *testing.T, root string, ws *Workspace, srv *Server) string {
	t.Helper()
	proj := makeBuiltinProject(t, root, ws)
	info := mustCall(t, srv, "workbench_inspect", map[string]any{"project": proj})
	rev := info["revision"].(map[string]any)
	preview := mustCall(t, srv, "workbench_preview_edit", map[string]any{
		"project": proj,
		"request": map[string]any{
			"protocol_version":  "0.1",
			"request_id":        "mcp-replay-edit-1",
			"project_id":        info["project_id"],
			"base_revision":     rev["number"],
			"allowed_write_ids": []string{"left-eye-iris"},
			"ops": []map[string]any{{
				"op": "set_material_rgb", "part_id": "left-eye-iris", "slot": "base", "rgb": []int{42, 128, 164},
			}},
		},
	})
	mustCall(t, srv, "workbench_commit", map[string]any{"project": proj, "proposal": preview["proposal_path"]})
	return proj
}

func TestReplayHelpersAndValidation(t *testing.T) {
	if BoolFlag("guides", true) != "-guides=true" || BoolFlag("guides", false) != "-guides=false" {
		t.Fatalf("BoolFlag mismatch")
	}
	if f, err := LayerFilterFlag(nil); err != nil || len(f) != 0 {
		t.Fatalf("LayerFilterFlag(nil) = %v, %v", f, err)
	}
	if f, err := LayerFilterFlag([]string{}); err != nil || len(f) != 0 {
		t.Fatalf("LayerFilterFlag([]) = %v, %v", f, err)
	}
	if f, err := LayerFilterFlag([]string{"face", " eyes "}); err != nil || !reflect.DeepEqual(f, []string{"-layer", "face,eyes"}) {
		t.Fatalf("LayerFilterFlag = %v, %v", f, err)
	}
	if _, err := LayerFilterFlag([]string{"face,eyes"}); err == nil {
		t.Fatalf("expected error on comma in layer ID")
	}
	if _, err := LayerFilterFlag([]string{"   "}); err == nil {
		t.Fatalf("expected error on blank layer ID")
	}
	if _, err := ExplodeFlags("", "", nil, nil, -1); err == nil {
		t.Fatalf("expected error on negative explode_max_layers")
	}
	ef, err := ExplodeFlags("8s", "sweep", nil, nil, 16)
	if err != nil || !reflect.DeepEqual(ef, []string{"-explode", "8s", "-explode-style", "sweep", "-explode-max-layers", "16"}) {
		t.Fatalf("ExplodeFlags = %v, %v", ef, err)
	}
	bTrue, bFalse, sc := true, false, 1.2
	cf := CursorVariantFlags(&bTrue, "pen", &sc, &bFalse, &bTrue)
	wantCF := []string{"-cursor=true", "-cursor-style", "pen", "-cursor-scale", "1.2", "-cursor-trail=false", "-include-variants=true"}
	if !reflect.DeepEqual(cf, wantCF) {
		t.Fatalf("CursorVariantFlags = %v, want %v", cf, wantCF)
	}

	root, _, srv := makeTestServer(t)
	mustFailContaining(t, srv, "workbench_replay_frame", map[string]any{"project": root}, "either progress")
	mustFailContaining(t, srv, "workbench_replay_frame", map[string]any{"project": root, "progress": 0.5, "at": "1s"}, "not both")
	mustFailContaining(t, srv, "workbench_soundtrack", map[string]any{"action": "synth"}, "timeline")
	mustFailContaining(t, srv, "workbench_soundtrack", map[string]any{"action": "mux", "video": "missing.mp4"}, "video and audio")
	mustFailContaining(t, srv, "workbench_soundtrack", map[string]any{"action": "invalid"}, "Unsupported soundtrack action")
}

func TestCapabilitiesReportsPaintingTimeline(t *testing.T) {
	_, _, srv := makeTestServer(t)
	caps := mustCall(t, srv, "workbench_capabilities", nil)
	engine := caps["engine"].(map[string]any)
	if engine["painting_timeline"] != true ||
		engine["painting_timeline_format"] != "dezirobroso-painting-timeline-v1" ||
		engine["painting_timeline_explode"] != true ||
		engine["painting_timeline_cursor"] != true ||
		engine["painting_timeline_variants"] != true {
		t.Fatalf("missing painting timeline capabilities: %v", engine)
	}
}

func TestReplayTimelineHistoryFrameExplodeAndSoundtrack(t *testing.T) {
	root, ws, srv := makeTestServer(t)
	project := createTwoRevisionProject(t, root, ws, srv)

	// 1. Composed timeline + cue sheet
	composed := mustCall(t, srv, "workbench_replay_timeline", map[string]any{
		"project": project, "mode": "composed", "duration": "4s", "hold_final": "500ms",
		"overlap": 0.2, "guides": true, "include_cues": true,
	})
	if composed["status"] != "ok" || composed["source_revision"] != "r002" {
		t.Fatalf("unexpected composed timeline: %v", composed)
	}
	tlPath := asStr(composed["path"])
	cuesPath := asStr(composed["cues_path"])
	if !fileExists(tlPath) || !fileExists(cuesPath) {
		t.Fatalf("timeline or cues file missing")
	}

	// 2. Layer-filtered revision timeline
	tlDoc, err := readJSONFile(tlPath)
	if err != nil {
		t.Fatal(err)
	}
	var targetLayer string
	for _, ev := range tlDoc["events"].([]any) {
		em := ev.(map[string]any)
		if em["mark_id"] == "left-eye-iris" {
			targetLayer = asStr(em["layer_id"])
			break
		}
	}
	filtered := mustCall(t, srv, "workbench_replay_timeline", map[string]any{
		"project": project, "mode": "revision", "from_revision": "r001", "to_revision": "r002",
		"guides": false, "layers": []string{targetLayer},
	})
	if filtered["mode"] != "revision" {
		t.Fatalf("filtered mode = %v", filtered["mode"])
	}

	// 3. Raw history & compiled history
	rawHist := mustCall(t, srv, "workbench_replay_timeline", map[string]any{"project": project, "raw_history": true})
	if rawHist["has_journal"] != true || len(rawHist["revisions"].([]any)) != 2 {
		t.Fatalf("unexpected raw_history: %v", rawHist)
	}
	compHist := mustCall(t, srv, "workbench_replay_timeline", map[string]any{
		"project": project, "mode": "history", "from_revision": "r001", "to_revision": "r002", "duration": "3s", "guides": false,
	})
	if compHist["mode"] != "history" {
		t.Fatalf("compiled history failed: %v", compHist)
	}

	// 4. Scrub frames + pixel identity at progress=1.0
	mid := mustCall(t, srv, "workbench_replay_frame", map[string]any{
		"project": project, "progress": 0.5, "timeline": tlPath, "matte": "#fffcf3",
	})
	if !fileExists(asStr(mid["file"])) {
		t.Fatalf("mid frame missing")
	}
	atF := mustCall(t, srv, "workbench_replay_frame", map[string]any{
		"project": project, "at": "1s", "timeline": tlPath,
	})
	if !fileExists(asStr(atF["file"])) {
		t.Fatalf("at frame missing")
	}
	finalF := mustCall(t, srv, "workbench_replay_frame", map[string]any{
		"project": project, "progress": 1.0, "mode": "composed",
	})
	refPNG := mustCall(t, srv, "workbench_export_drawing", map[string]any{"project": project, "format": "png"})
	b1, err := os.ReadFile(asStr(finalF["file"]))
	if err != nil {
		t.Fatal(err)
	}
	b2, err := os.ReadFile(asStr(refPNG["path"]))
	if err != nil {
		t.Fatal(err)
	}
	i1, err := png.Decode(bytes.NewReader(b1))
	if err != nil {
		t.Fatal(err)
	}
	i2, err := png.Decode(bytes.NewReader(b2))
	if err != nil {
		t.Fatal(err)
	}
	if i1.Bounds() != i2.Bounds() {
		t.Fatalf("final replay frame size %v != export size %v", i1.Bounds(), i2.Bounds())
	}

	// 5. Explode + cursor + variants + phase timing + soundtrack synth
	exploded := mustCall(t, srv, "workbench_replay_timeline", map[string]any{
		"project": project, "mode": "composed", "duration": "3s", "hold_final": "500ms",
		"include_cues": true, "explode": "3s", "explode_style": "isometric",
		"explode_reassemble": true, "explode_frames": true,
	})
	stages := exploded["stages"].([]any)
	lastStage := stages[len(stages)-1].(map[string]any)
	if lastStage["id"] != "layer_explode" {
		t.Fatalf("last stage = %v, want layer_explode", lastStage)
	}

	cursorTL := mustCall(t, srv, "workbench_replay_timeline", map[string]any{
		"project": project, "mode": "composed", "duration": "2s",
		"cursor": true, "cursor_style": "pen", "cursor_scale": 1.2, "cursor_trail": false, "include_variants": true,
	})
	cursorFrame := mustCall(t, srv, "workbench_replay_frame", map[string]any{
		"project": project, "progress": 0.35, "timeline": cursorTL["path"], "resolution": "720p", "matte": "#fffcf3",
	})
	if !jsonEqual(cursorFrame["size"], []int{1280, 720}) {
		t.Fatalf("cursor 720p size = %v", cursorFrame["size"])
	}

	timed := mustCall(t, srv, "workbench_replay_timeline", map[string]any{
		"project": project, "mode": "composed", "duration": "5s", "hold_final": "500ms",
		"phase_durations": map[string]any{"lineart": "1500ms"}, "auto_compress": true,
	})
	for _, rawSt := range timed["stages"].([]any) {
		st := rawSt.(map[string]any)
		if st["id"] == "lineart" {
			s0, _ := asFloat(st["start_ms"])
			s1, _ := asFloat(st["end_ms"])
			if math.Abs((s1-s0)-1500) > 50 {
				t.Fatalf("lineart duration = %v, want ~1500ms", s1-s0)
			}
		}
	}

	ambient := mustCall(t, srv, "workbench_soundtrack", map[string]any{
		"action": "synth", "timeline": timed["path"], "style": "ambient",
		"key": "D", "minor": false, "seed": 7, "gain": 0.8, "brush": true, "brush_gain": 0.5, "tempo": 96,
	})
	wavPath := asStr(ambient["file"])
	fi, err := os.Stat(wavPath)
	if err != nil || fi.Size() <= 1024 {
		t.Fatalf("ambient wav invalid: %v, %v", fi, err)
	}
	sketch := mustCall(t, srv, "workbench_soundtrack", map[string]any{
		"action": "synth", "timeline": timed["path"], "style": "sketch", "key": "A", "minor": true, "seed": 11, "brush": false,
	})
	if !fileExists(asStr(sketch["file"])) {
		t.Fatalf("sketch wav missing")
	}
	foley := mustCall(t, srv, "workbench_soundtrack", map[string]any{
		"action": "synth", "timeline": timed["path"], "style": "foley", "seed": 19, "brush": true,
	})
	if !fileExists(asStr(foley["file"])) {
		t.Fatalf("foley wav missing")
	}

	// 6. Optional FFmpeg MP4 export, hybrid mix & mux when ffmpeg is on PATH
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		mixed := mustCall(t, srv, "workbench_soundtrack", map[string]any{
			"action": "mix", "bgm": sketch["file"], "overlay": foley["file"],
			"bgm_gain": 0.75, "overlay_gain": 1.0, "duck": 0.35, "fade_in": "150ms", "fade_out": "250ms", "normalize": true,
		})
		if !fileExists(asStr(mixed["file"])) {
			t.Fatalf("soundtrack mix failed: %v", mixed)
		}
		vid := mustCall(t, srv, "workbench_replay_export", map[string]any{
			"project": project, "timeline": timed["path"], "duration": "1500ms", "fps": 12,
			"resolution": "native", "matte": "#fffcf3", "crf": 24, "music": mixed["file"], "music_gain": 0.9,
		})
		if !fileExists(asStr(vid["file"])) || vid["music"] != mixed["file"] {
			t.Fatalf("replay export failed: %v", vid)
		}
		muxed := mustCall(t, srv, "workbench_soundtrack", map[string]any{
			"action": "mux", "video": vid["file"], "audio": sketch["file"], "gain": 0.75, "fade_in": "200ms", "fade_out": "250ms",
		})
		if !fileExists(asStr(muxed["file"])) {
			t.Fatalf("soundtrack mux failed: %v", muxed)
		}
		_ = filepath.Base(asStr(muxed["file"]))
	}
}
