package timeline

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"dezirobroso/internal/pilot"
)

func TestParseResolution(t *testing.T) {
	cases := []struct {
		spec    string
		cw, ch  int
		wantW   int
		wantH   int
		wantErr bool
	}{
		{"", 512, 560, 512, 560, false},
		{"native", 511, 559, 512, 560, false},
		{"720p", 512, 560, 1280, 720, false},
		{"1080p", 512, 560, 1920, 1080, false},
		{"4k", 512, 560, 3840, 2160, false},
		{"1080x1080", 512, 560, 1080, 1080, false},
		{"1080X1920", 512, 560, 1080, 1920, false},
		{"101x102", 512, 560, 0, 0, true},   // odd width rejected for explicit WxH
		{"5000x5000", 512, 560, 0, 0, true}, // exceeds MaxCanvasDimension
		{"bogus", 512, 560, 0, 0, true},
	}
	for _, tc := range cases {
		w, h, err := ParseResolution(tc.spec, tc.cw, tc.ch)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseResolution(%q) expected error, got %dx%d", tc.spec, w, h)
			}
			continue
		}
		if err != nil || w != tc.wantW || h != tc.wantH {
			t.Errorf("ParseResolution(%q, %dx%d) = (%d, %d, %v), want (%d, %d, nil)",
				tc.spec, tc.cw, tc.ch, w, h, err, tc.wantW, tc.wantH)
		}
	}
}

func TestCompositeOverMatte(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	src.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 0})
	src.SetNRGBA(1, 0, color.NRGBA{R: 100, G: 150, B: 200, A: 255})
	src.SetNRGBA(2, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 128})
	dst := make([]byte, 3*4)
	compositeOverMatte(dst, src, [3]uint8{255, 252, 243})

	// Transparent pixel -> exact matte
	if dst[0] != 255 || dst[1] != 252 || dst[2] != 243 || dst[3] != 255 {
		t.Fatalf("transparent pixel got %v", dst[0:4])
	}
	// Opaque pixel -> exact source
	if dst[4] != 100 || dst[5] != 150 || dst[6] != 200 || dst[7] != 255 {
		t.Fatalf("opaque pixel got %v", dst[4:8])
	}
	// Semi-transparent pixel -> blended with A=255
	if dst[11] != 255 || dst[8] != 255 || dst[9] < 120 || dst[9] > 130 {
		t.Fatalf("semi-transparent pixel got %v", dst[8:12])
	}
}

func TestExportVideoStreamingFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found in PATH; skipping MP4 encoding test")
	}

	p := pilot.New()
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl, err := Compose(rev, "", ComposeOptions{DurationMS: 4000, HoldFinalMS: 500})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	engine, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}

	outMP4 := filepath.Join(t.TempDir(), "portrait-replay.mp4")
	progressCalls := 0
	report, err := ExportVideo(t.Context(), engine, VideoExportOptions{
		Out:        outMP4,
		Duration:   1500 * time.Millisecond,
		FPS:        12,
		Resolution: "320x240",
		Scale:      1,
		OnProgress: func(frame, total int) {
			progressCalls++
		},
	})
	if err != nil {
		t.Fatalf("ExportVideo: %v", err)
	}
	if report.Status != "ok" || report.Size != [2]int{320, 240} || report.FPS != 12 || report.Frames != 18 || report.SHA256 == "" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if progressCalls != 18 {
		t.Fatalf("expected 18 progress callbacks, got %d", progressCalls)
	}
	info, err := os.Stat(outMP4)
	if err != nil || info.Size() < 1000 {
		t.Fatalf("unexpected MP4 file stats: info=%v err=%v", info, err)
	}

	// Verify negative scale is rejected upfront even with explicit resolution.
	if _, err := ExportVideo(t.Context(), engine, VideoExportOptions{
		Out: filepath.Join(t.TempDir(), "neg.mp4"), Resolution: "320x240", Scale: -1,
	}); err == nil {
		t.Fatal("expected error for negative Scale")
	}

	// Verify O_EXCL safety when Overwrite is false.
	if _, err := ExportVideo(t.Context(), engine, VideoExportOptions{Out: outMP4, Duration: time.Second, FPS: 10}); err == nil {
		t.Fatal("expected error when Overwrite=false and file exists")
	}

	// Validate stream metadata with ffprobe if available.
	if ffprobe, err := exec.LookPath("ffprobe"); err == nil {
		out, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v:0",
			"-show_entries", "stream=codec_name,pix_fmt,width,height", "-of", "json", outMP4).Output()
		if err != nil {
			t.Fatalf("ffprobe failed: %v", err)
		}
		var probe struct {
			Streams []struct {
				CodecName string `json:"codec_name"`
				PixFmt    string `json:"pix_fmt"`
				Width     int    `json:"width"`
				Height    int    `json:"height"`
			} `json:"streams"`
		}
		if err := json.Unmarshal(out, &probe); err != nil || len(probe.Streams) != 1 {
			t.Fatalf("ffprobe parse failed: %v (%s)", err, string(out))
		}
		s := probe.Streams[0]
		if s.CodecName != "h264" || s.PixFmt != "yuv420p" || s.Width != 320 || s.Height != 240 {
			t.Fatalf("unexpected MP4 stream metadata: %+v", s)
		}
	}

	// Verify odd-dimension canvas pads cleanly to even native dimensions for yuv420p.
	oddPlan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{101, 103},
		Brief:  pilot.Brief{Title: "odd", Prompt: "odd canvas test"},
		Shapes: map[string]pilot.Shape{"box": {Path: "M 10 10 L 90 10 L 90 90 L 10 90 Z"}},
		Layers: []pilot.Layer{{
			ID: "base", Name: "Base",
			Marks: []pilot.Mark{{ID: "m1", Stage: pilot.Base, Source: "box", Color: "#446688"}},
		}},
	}
	oddBytes, _ := json.Marshal(oddPlan)
	oddProj, err := pilot.ReadPlan(bytes.NewReader(oddBytes))
	if err != nil {
		t.Fatalf("ReadPlan(odd): %v", err)
	}
	oddRev := oddProj.Revisions[0]
	oddData := &ProjectData{Revisions: oddProj.Revisions, ByID: map[string]pilot.Revision{oddRev.ID: oddRev}}
	oddTL, err := Compose(oddRev, "", ComposeOptions{DurationMS: 1000})
	if err != nil {
		t.Fatalf("Compose(odd): %v", err)
	}
	oddEng, err := NewPlaybackEngine(oddData, oddTL, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine(odd): %v", err)
	}
	oddMP4 := filepath.Join(t.TempDir(), "odd.mp4")
	oddRep, err := ExportVideo(t.Context(), oddEng, VideoExportOptions{
		Out: oddMP4, Duration: 500 * time.Millisecond, FPS: 10, Resolution: "native",
	})
	if err != nil {
		t.Fatalf("ExportVideo(odd): %v", err)
	}
	if oddRep.Size != [2]int{102, 104} {
		t.Fatalf("expected odd native canvas 101x103 padded to 102x104, got %v", oddRep.Size)
	}
}
