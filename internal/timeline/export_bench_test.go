package timeline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"dezirobroso/internal/pilot"
)

// Benchmarks for the export pipeline. They spawn FFmpeg and take tens of
// seconds, so they only run with DEZIROBROSO_BENCH=1:
//
//	DEZIROBROSO_BENCH=1 go test -count=1 -run 'TestBenchExport' -v ./internal/timeline/
func requireBench(t *testing.T) string {
	t.Helper()
	if os.Getenv("DEZIROBROSO_BENCH") != "1" {
		t.Skip("set DEZIROBROSO_BENCH=1 to run export benchmarks")
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	return ffmpegPath
}

// syntheticFrames pre-builds n distinct painterly RGBA frames (gradients + grain
// with per-frame motion) so encode-only throughput is not polluted by CPU frame
// generation.
func syntheticFrames(w, h, n int) [][]byte {
	rng := rand.New(rand.NewPCG(7, 11))
	tex := make([]byte, (w+n*4)*h*4)
	for y := range h {
		for x := range w + n*4 {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			g := byte(rng.IntN(24))
			o := (y*(w+n*4) + x) * 4
			tex[o] = byte(128+90*math.Sin(fx*9+fy*3)) + g
			tex[o+1] = byte(128+80*math.Cos(fy*7-fx*2)) + g
			tex[o+2] = byte(128 + 100*math.Sin((fx+fy)*5))
			tex[o+3] = 255
		}
	}
	frames := make([][]byte, n)
	for i := range n {
		buf := make([]byte, w*h*4)
		off := i * 4 * 4
		for y := range h {
			copy(buf[y*w*4:(y+1)*w*4], tex[y*(w+n*4)*4+off:])
		}
		frames[i] = buf
	}
	return frames
}

func TestBenchExportEncodeThroughput(t *testing.T) {
	ffmpegPath := requireBench(t)
	frames := 300
	if v, err := strconv.Atoi(os.Getenv("DEZIROBROSO_BENCH_FRAMES")); err == nil && v > 0 {
		frames = v
	}
	resetEncoderProbeCache()
	hw, _ := hwProbe.workingEncoders(t.Context(), ffmpegPath)
	encoders := []videoEncoder{libx264Encoder}
	for _, name := range hw {
		if e, ok := hwEncoderByName(name); ok {
			encoders = append(encoders, e)
		}
	}
	for _, size := range [][2]int{{1920, 1080}, {3840, 2160}} {
		w, h := size[0], size[1]
		ring := syntheticFrames(w, h, 16)
		for _, enc := range encoders {
			out := filepath.Join(t.TempDir(), enc.name+".mp4")
			args := []string{"-hide_banner", "-loglevel", "error", "-f", "rawvideo", "-pixel_format", "rgba",
				"-video_size", sizeKey(w, h), "-framerate", "30", "-i", "pipe:0", "-an", "-vf", "setsar=1"}
			args = append(args, enc.codecArgs(DefaultCRF)...)
			args = append(args, "-movflags", "+faststart", "-y", out)
			cmd := exec.CommandContext(t.Context(), ffmpegPath, args...)
			hideEncoderWindow(cmd)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			for i := range frames {
				if _, err := stdin.Write(ring[i%len(ring)]); err != nil {
					t.Fatalf("%s write: %v %s", enc.name, err, stderr.String())
				}
			}
			stdin.Close()
			if err := cmd.Wait(); err != nil {
				t.Fatalf("%s: %v %s", enc.name, err, stderr.String())
			}
			wall := time.Since(start)
			info, _ := os.Stat(out)
			t.Logf("ENCODE %-10s %4dx%-4d frames=%d wall=%6dms fps=%6.1f size=%.1fMB",
				enc.name, w, h, frames, wall.Milliseconds(), float64(frames)/wall.Seconds(), float64(info.Size())/1e6)
		}
	}
}

// syntheticBenchEngine builds a moderately heavy layered painting (polygons,
// opacity, non-normal blend modes) suitable for end-to-end ExportVideo timing.
func syntheticBenchEngine(t *testing.T, canvas, layers int, durationMS int64, blur bool) *PlaybackEngine {
	t.Helper()
	rng := rand.New(rand.NewPCG(3, 5))
	plan := pilot.Plan{
		Format: pilot.PlanFormat,
		Canvas: [2]int{canvas, canvas},
		Brief:  pilot.Brief{Title: "bench", Prompt: "synthetic export benchmark"},
		Shapes: map[string]pilot.Shape{},
	}
	blends := []string{pilot.BlendNormal, pilot.BlendMultiply, pilot.BlendScreen, pilot.BlendOverlay, pilot.BlendSoftLight}
	for l := range layers {
		layer := pilot.Layer{ID: fmt.Sprintf("l%02d", l), Name: fmt.Sprintf("Layer %d", l), BlendMode: blends[l%len(blends)]}
		if blur && l%4 == 1 {
			layer.BlurRadius = 4
		}
		if l%3 == 0 {
			op := uint16(42000 + rng.IntN(20000))
			layer.Opacity = &op
		}
		for m := range 4 {
			id := fmt.Sprintf("s%02d_%d", l, m)
			cx, cy := rng.Float64()*float64(canvas), rng.Float64()*float64(canvas)
			r := float64(canvas) * (0.1 + rng.Float64()*0.22)
			var sb strings.Builder
			for k := range 7 {
				a := float64(k) / 7 * 2 * math.Pi
				rr := r * (0.7 + 0.3*rng.Float64())
				x := min(max(cx+rr*math.Cos(a), 1), float64(canvas-1))
				y := min(max(cy+rr*math.Sin(a), 1), float64(canvas-1))
				if k == 0 {
					fmt.Fprintf(&sb, "M %.1f %.1f", x, y)
				} else {
					fmt.Fprintf(&sb, " L %.1f %.1f", x, y)
				}
			}
			sb.WriteString(" Z")
			plan.Shapes[id] = pilot.Shape{Path: sb.String()}
			layer.Marks = append(layer.Marks, pilot.Mark{
				ID: "m" + id, Stage: pilot.Base, Source: id,
				Color: fmt.Sprintf("#%02x%02x%02x", rng.IntN(256), rng.IntN(256), rng.IntN(256)),
			})
		}
		plan.Layers = append(plan.Layers, layer)
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := pilot.ReadPlan(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	rev := proj.Revisions[0]
	pd := &ProjectData{Revisions: proj.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	tl, err := Compose(rev, "", ComposeOptions{DurationMS: durationMS, HoldFinalMS: 300})
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	eng, err := NewPlaybackEngine(pd, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	return eng
}

func TestBenchExportVideoPipeline(t *testing.T) {
	ffmpegPath := requireBench(t)
	resetEncoderProbeCache()
	hw, _ := hwProbe.workingEncoders(t.Context(), ffmpegPath)
	canvas := 1024
	if v, err := strconv.Atoi(os.Getenv("DEZIROBROSO_BENCH_CANVAS")); err == nil && v > 0 {
		canvas = v
	}
	eng := syntheticBenchEngine(t, canvas, 12, 3000, false)
	type run struct {
		name  string
		depth int
		hw    string
		res   string
		scale int
	}
	var runs []run
	for _, cfg := range []struct {
		res   string
		scale int
	}{{"1080p", 1}, {"4k", 2}} {
		runs = append(runs,
			run{"sequential+libx264", 0, HardwareEncodeOff, cfg.res, cfg.scale},
			run{"pipelined+libx264", 3, HardwareEncodeOff, cfg.res, cfg.scale},
		)
		if len(hw) > 0 {
			runs = append(runs,
				run{"sequential+" + hw[0], 0, HardwareEncodeOn, cfg.res, cfg.scale},
				run{"pipelined+" + hw[0], 3, HardwareEncodeOn, cfg.res, cfg.scale},
			)
		}
	}
	for _, r := range runs {
		prev := exportPipelineDepth
		exportPipelineDepth = r.depth
		out := filepath.Join(t.TempDir(), "bench.mp4")
		start := time.Now()
		rep, err := ExportVideo(t.Context(), eng, VideoExportOptions{
			Out: out, FPS: 30, Resolution: r.res, Scale: r.scale, HardwareEncode: r.hw,
		})
		wall := time.Since(start)
		exportPipelineDepth = prev
		if err != nil {
			t.Fatalf("%s: %v", r.name, err)
		}
		t.Logf("EXPORT %-24s %-5s scale=%d %4dx%-4d frames=%d wall=%6dms fps=%5.1f encoder=%s",
			r.name, r.res, r.scale, rep.Size[0], rep.Size[1], rep.Frames, wall.Milliseconds(), float64(rep.Frames)/wall.Seconds(), rep.Encoder)
	}
}
