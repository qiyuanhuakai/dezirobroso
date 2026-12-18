package timeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dezirobroso/internal/pilot"
)

// syntheticJob produces deterministic frames whose content depends on the
// index of the last rendered frame; reusePattern decides hold frames.
func syntheticJob(total, size int, reusePattern func(i int) bool, renders *atomic.Int32, buffers *sync.Map) frameJob {
	return frameJob{
		total:     total,
		frameSize: size,
		reuse:     reusePattern,
		render: func(ctx context.Context, i int, dst []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if renders != nil {
				renders.Add(1)
			}
			if buffers != nil {
				buffers.Store(&dst[0], true)
			}
			for k := range dst {
				dst[k] = byte(i*31 + k*7)
			}
			return nil
		},
	}
}

type recordingWriter struct {
	frames [][]byte
	failAt int // fail on this write index (0-based); -1 never
	err    error
}

func (w *recordingWriter) Write(p []byte) (int, error) {
	if w.failAt >= 0 && len(w.frames) == w.failAt {
		return 0, w.err
	}
	w.frames = append(w.frames, bytes.Clone(p))
	return len(p), nil
}

func waitGoroutines(t *testing.T, base int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > base {
		if time.Now().After(deadline) {
			t.Fatalf("goroutine leak: %d running, baseline %d", runtime.NumGoroutine(), base)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPipeFramesMatchesSynchronousLoop(t *testing.T) {
	const total, size = 40, 4096
	// Holds at 5..9 and from 25 on, like a painting reveal hold + final hold.
	reuse := func(i int) bool { return (i >= 5 && i < 10) || i >= 25 }

	want := &recordingWriter{failAt: -1}
	var wantProgress []int
	if err := pipeFrames(t.Context(), syntheticJob(total, size, reuse, nil, nil), want, 0, func(f, n int) {
		wantProgress = append(wantProgress, f)
	}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if len(want.frames) != total {
		t.Fatalf("sync wrote %d frames", len(want.frames))
	}
	for _, depth := range []int{1, 2, 3, 4} {
		base := runtime.NumGoroutine()
		got := &recordingWriter{failAt: -1}
		var renders atomic.Int32
		var buffers sync.Map
		var gotProgress []int
		err := pipeFrames(t.Context(), syntheticJob(total, size, reuse, &renders, &buffers), got, depth, func(f, n int) {
			if n != total {
				t.Errorf("progress total %d", n)
			}
			gotProgress = append(gotProgress, f)
		})
		if err != nil {
			t.Fatalf("depth %d: %v", depth, err)
		}
		if len(got.frames) != total {
			t.Fatalf("depth %d wrote %d frames", depth, len(got.frames))
		}
		for i := range total {
			if !bytes.Equal(got.frames[i], want.frames[i]) {
				t.Fatalf("depth %d: frame %d differs from synchronous output", depth, i)
			}
		}
		if !slices.Equal(gotProgress, wantProgress) {
			t.Fatalf("depth %d: progress %v, want %v", depth, gotProgress, wantProgress)
		}
		// 5 rendered (0..4) + 15 (10..24) = 20 renders; holds reuse.
		if renders.Load() != 20 {
			t.Fatalf("depth %d: %d renders, want 20 (hold frames must not re-render)", depth, renders.Load())
		}
		nbuf := 0
		buffers.Range(func(any, any) bool { nbuf++; return true })
		if nbuf > depth+2 {
			t.Fatalf("depth %d: %d distinct frame buffers, want <= %d (pool must recycle)", depth, nbuf, depth+2)
		}
		waitGoroutines(t, base)
	}
}

func TestPipeFramesWriteErrorCancelsRendering(t *testing.T) {
	base := runtime.NumGoroutine()
	boom := errors.New("broken pipe")
	w := &recordingWriter{failAt: 5, err: boom}
	var renders atomic.Int32
	err := pipeFrames(t.Context(), syntheticJob(1000, 1024, func(int) bool { return false }, &renders, nil), w, 3, nil)
	var we *frameWriteError
	if !errors.As(err, &we) || !errors.Is(err, boom) || we.frame != 5 || !isEncoderFailure(err) {
		t.Fatalf("expected frameWriteError for frame 5 wrapping %v, got %v", boom, err)
	}
	if !strings.Contains(err.Error(), "E_IO: write frame 5 to ffmpeg") {
		t.Fatalf("unexpected message %q", err.Error())
	}
	if n := renders.Load(); n > 5+3+2 {
		t.Fatalf("rendering continued after writer failure: %d renders", n)
	}
	waitGoroutines(t, base)
}

func TestPipeFramesRenderErrorStopsWriter(t *testing.T) {
	base := runtime.NumGoroutine()
	renderBoom := errors.New("render failed")
	job := syntheticJob(50, 512, func(int) bool { return false }, nil, nil)
	inner := job.render
	job.render = func(ctx context.Context, i int, dst []byte) error {
		if i == 7 {
			return renderBoom
		}
		return inner(ctx, i, dst)
	}
	w := &recordingWriter{failAt: -1}
	err := pipeFrames(t.Context(), job, w, 3, nil)
	if !errors.Is(err, renderBoom) || isEncoderFailure(err) {
		t.Fatalf("expected render error, got %v", err)
	}
	if len(w.frames) != 7 {
		t.Fatalf("writer should flush the 7 frames rendered before the failure, wrote %d", len(w.frames))
	}
	waitGoroutines(t, base)
}

// blockingWriter blocks every write until released, like an FFmpeg that stopped reading.
type blockingWriter struct {
	release chan struct{}
	writes  atomic.Int32
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	w.writes.Add(1)
	<-w.release
	return 0, errors.New("pipe closed")
}

func TestPipeFramesContextCancel(t *testing.T) {
	base := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(t.Context())
	w := &blockingWriter{release: make(chan struct{})}
	var renders atomic.Int32
	done := make(chan error, 1)
	go func() {
		done <- pipeFrames(ctx, syntheticJob(1000, 1024, func(int) bool { return false }, &renders, nil), w, 2, nil)
	}()
	// Renderer fills the queue + pool and then must block (bounded memory).
	deadline := time.Now().Add(2 * time.Second)
	for renders.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	if n := renders.Load(); n > 2+2 {
		t.Fatalf("renderer ran %d frames ahead of a stalled writer; queue must be bounded", n)
	}
	cancel()
	close(w.release) // exec.CommandContext kills ffmpeg, which unblocks the pipe write
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pipeFrames did not return after cancellation")
	}
	waitGoroutines(t, base)
}

func TestCompositeOverMatteParallelMatchesSerial(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	src := image.NewNRGBA(image.Rect(0, 0, 1023, 777))
	for i := range src.Pix {
		src.Pix[i] = byte(rng.IntN(256))
	}
	for i := 3; i < len(src.Pix); i += 4 * 5 { // sprinkle exact 0/255 alphas
		src.Pix[i] = 0
		if i+8 < len(src.Pix) {
			src.Pix[i+8] = 255
		}
	}
	matte := [3]uint8{255, 252, 243}
	want := make([]byte, len(src.Pix))
	got := make([]byte, len(src.Pix))
	compositeOverMatte(want, src, matte)
	compositeOverMatteParallel(got, src, matte)
	if !bytes.Equal(got, want) {
		t.Fatal("parallel matte composite differs from serial")
	}
}

func TestNormalizeHardwareEncode(t *testing.T) {
	t.Setenv(HardwareEncodeEnv, "")
	for in, want := range map[string]string{"": "off", "AUTO": "auto", " on ": "on", "off": "off", "true": "on", "0": "off"} {
		if got, err := normalizeHardwareEncode(in); err != nil || got != want {
			t.Errorf("normalizeHardwareEncode(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := normalizeHardwareEncode("nvenc"); err == nil || !strings.Contains(err.Error(), "E_SCHEMA") {
		t.Fatalf("expected E_SCHEMA for bogus mode, got %v", err)
	}
	t.Setenv(HardwareEncodeEnv, "auto")
	if got, _ := normalizeHardwareEncode(""); got != "auto" {
		t.Fatalf("empty mode should honor %s, got %q", HardwareEncodeEnv, got)
	}
}

func TestEncoderCodecArgs(t *testing.T) {
	cases := map[string]string{
		EncoderLibx264: "-c:v libx264 -preset fast -crf 15 -pix_fmt yuv420p",
		"h264_nvenc":   "-c:v h264_nvenc -preset p5 -tune hq -rc vbr -cq 15 -b:v 0 -pix_fmt yuv420p",
		"h264_qsv":     "-c:v h264_qsv -global_quality 15 -pix_fmt nv12",
		"h264_amf":     "-c:v h264_amf -quality quality -rc cqp -qp_i 15 -qp_p 15 -qp_b 15 -pix_fmt yuv420p",
	}
	for name, want := range cases {
		enc := libx264Encoder
		if name != EncoderLibx264 {
			var ok bool
			if enc, ok = hwEncoderByName(name); !ok {
				t.Fatalf("missing encoder %s", name)
			}
		}
		if got := strings.Join(enc.codecArgs(15), " "); got != want {
			t.Errorf("%s args = %q, want %q", name, got, want)
		}
	}
	if got := HardwareH264Encoders(); !slices.Equal(got, []string{"h264_nvenc", "h264_qsv", "h264_amf"}) {
		t.Fatalf("unexpected probe order %v", got)
	}
}

func TestParseFFmpegEncoders(t *testing.T) {
	out := []byte("Encoders:\n V..... = Video\n A..... = Audio\n ------\n V....D libx264              libx264 H.264\n V....D h264_amf             AMD AMF H.264 Encoder (codec h264)\n V....D h264_nvenc           NVIDIA NVENC H.264 encoder (codec h264)\n A....D aac                  AAC\n")
	got := parseFFmpegEncoders(out)
	if !got["h264_nvenc"] || !got["h264_amf"] || !got["libx264"] || got["h264_qsv"] || got["Video"] {
		t.Fatalf("unexpected parse %v", got)
	}
}

// fakeProbe installs a probe result for the duration of a test.
func fakeProbe(t *testing.T, names []string, err error) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	prev := probeHardwareEncodersFunc
	resetEncoderProbeCache()
	probeHardwareEncodersFunc = func(context.Context, string) ([]string, error) {
		calls.Add(1)
		return names, err
	}
	t.Cleanup(func() {
		probeHardwareEncodersFunc = prev
		resetEncoderProbeCache()
	})
	return &calls
}

func TestSelectVideoEncoder(t *testing.T) {
	ctx := t.Context()
	// Machine without hardware encoders (CI): auto falls back, on errors.
	fakeProbe(t, nil, nil)
	if enc, err := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeAuto, 1920, 1080); err != nil || enc.name != EncoderLibx264 {
		t.Fatalf("auto without hw = %s, %v", enc.name, err)
	}
	if _, err := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeOn, 1920, 1080); err == nil || !strings.Contains(err.Error(), "E_DEPENDENCY") {
		t.Fatalf("on without hw should fail, got %v", err)
	}
	if enc, _ := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeOff, 1920, 1080); enc.name != EncoderLibx264 {
		t.Fatalf("off = %s", enc.name)
	}

	// Probe failure is not cached and degrades like "no hardware".
	fakeProbe(t, nil, errors.New("ffmpeg exploded"))
	if enc, err := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeAuto, 1920, 1080); err != nil || enc.name != EncoderLibx264 {
		t.Fatalf("auto with probe failure = %s, %v", enc.name, err)
	}
	if _, err := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeOn, 1920, 1080); err == nil {
		t.Fatal("on with probe failure should fail")
	}

	// NVENC + QSV machine.
	calls := fakeProbe(t, []string{"h264_nvenc", "h264_qsv"}, nil)
	if enc, err := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeAuto, 1920, 1080); err != nil || enc.name != "h264_nvenc" {
		t.Fatalf("auto 1080p = %s, %v", enc.name, err)
	}
	// 136x136 is below NVENC's minimum but fine for QSV.
	if enc, _ := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeAuto, 136, 136); enc.name != "h264_qsv" {
		t.Fatalf("auto 136x136 = %s, want h264_qsv", enc.name)
	}
	// Tiny output: no hardware encoder supports it.
	if enc, _ := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeAuto, 102, 104); enc.name != EncoderLibx264 {
		t.Fatalf("auto 102x104 = %s, want libx264", enc.name)
	}
	if _, err := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeOn, 102, 104); err == nil {
		t.Fatal("on 102x104 should fail")
	}
	// Runtime failures demote an encoder for that size only.
	hwProbe.markFailed("h264_nvenc", 1920, 1080)
	if enc, _ := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeAuto, 1920, 1080); enc.name != "h264_qsv" {
		t.Fatalf("after nvenc failure = %s, want h264_qsv", enc.name)
	}
	if enc, _ := selectVideoEncoder(ctx, "ffmpeg", HardwareEncodeAuto, 1280, 720); enc.name != "h264_nvenc" {
		t.Fatalf("other sizes should keep nvenc, got %s", enc.name)
	}
	if calls.Load() != 1 {
		t.Fatalf("probe should run once and be cached, ran %d times", calls.Load())
	}
}

func portraitEngine(t *testing.T, explode bool) *PlaybackEngine {
	t.Helper()
	p := pilot.New()
	rev := p.Revisions[0]
	proj := &ProjectData{Revisions: p.Revisions, ByID: map[string]pilot.Revision{rev.ID: rev}}
	opts := ComposeOptions{DurationMS: 1500, HoldFinalMS: 400}
	if explode {
		opts.Explode = &ExplodeConfig{DurationMS: 1500, Style: ExplodeStyleIsometric}
	}
	tl, err := Compose(rev, "", opts)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	eng, err := NewPlaybackEngine(proj, tl, PlaybackOptions{Scale: 1})
	if err != nil {
		t.Fatalf("NewPlaybackEngine: %v", err)
	}
	return eng
}

func withPipelineDepth(t *testing.T, depth int) {
	t.Helper()
	prev := exportPipelineDepth
	exportPipelineDepth = depth
	t.Cleanup(func() { exportPipelineDepth = prev })
}

// TestExportVideoPipelinedMatchesSequential checks end to end that the pipelined
// writer streams byte-identical frames in identical order: libx264 is
// deterministic, so identical input yields an identical MP4.
func TestExportVideoPipelinedMatchesSequential(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	for _, explode := range []bool{false, true} {
		t.Run(fmt.Sprintf("explode=%v", explode), func(t *testing.T) {
			eng := portraitEngine(t, explode)
			hashes := map[int]string{}
			for _, depth := range []int{0, 3} {
				withPipelineDepth(t, depth)
				out := filepath.Join(t.TempDir(), fmt.Sprintf("d%d.mp4", depth))
				rep, err := ExportVideo(t.Context(), eng, VideoExportOptions{
					Out: out, FPS: 12, Resolution: "320x240", Scale: 1, HardwareEncode: HardwareEncodeOff,
				})
				if err != nil {
					t.Fatalf("depth %d: %v", depth, err)
				}
				if rep.Encoder != EncoderLibx264 {
					t.Fatalf("encoder %q", rep.Encoder)
				}
				hashes[depth] = rep.SHA256
			}
			if hashes[0] != hashes[3] {
				t.Fatalf("pipelined MP4 %s differs from sequential %s", hashes[3], hashes[0])
			}
		})
	}
}

func TestExportVideoCancel(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	base := runtime.NumGoroutine()
	eng := portraitEngine(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	out := filepath.Join(t.TempDir(), "cancel.mp4")
	_, err := ExportVideo(ctx, eng, VideoExportOptions{
		Out: out, FPS: 30, Duration: 4 * time.Second, Resolution: "320x240", Scale: 1,
		OnProgress: func(frame, total int) {
			if frame == 5 {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if _, statErr := os.Stat(out); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("canceled export must not leave output, stat err=%v", statErr)
	}
	waitGoroutines(t, base)
}

// TestExportVideoHardwareFallback simulates a hardware encoder that passes the
// probe but fails on the real stream: "auto" must transparently re-encode with
// libx264, "on" must surface the failure.
func TestExportVideoHardwareFallback(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	prev := hwEncoders
	hwEncoders = append(slices.Clone(hwEncoders), videoEncoder{
		name: "h264_dezirobroso_missing", pixFmt: "yuv420p",
		quality: func(int) []string { return nil },
	})
	t.Cleanup(func() { hwEncoders = prev })
	fakeProbe(t, []string{"h264_dezirobroso_missing"}, nil)

	eng := portraitEngine(t, false)
	out := filepath.Join(t.TempDir(), "fallback.mp4")
	rep, err := ExportVideo(t.Context(), eng, VideoExportOptions{
		Out: out, FPS: 12, Resolution: "320x240", Scale: 1, HardwareEncode: HardwareEncodeAuto,
	})
	if err != nil {
		t.Fatalf("auto fallback: %v", err)
	}
	if rep.Encoder != EncoderLibx264 || rep.Frames != 18 {
		t.Fatalf("unexpected fallback report %+v", rep)
	}
	if !hwProbe.hasFailed("h264_dezirobroso_missing", 320, 240) {
		t.Fatal("runtime failure should be remembered")
	}

	resetEncoderProbeCache()
	_, err = ExportVideo(t.Context(), eng, VideoExportOptions{
		Out: filepath.Join(t.TempDir(), "on.mp4"), FPS: 12, Resolution: "320x240", Scale: 1, HardwareEncode: HardwareEncodeOn,
	})
	if err == nil || !strings.Contains(err.Error(), "ffmpeg") {
		t.Fatalf("on with a broken hardware encoder should fail, got %v", err)
	}
}

// TestExportVideoRealHardwareEncoder runs only where a hardware encoder works.
func TestExportVideoRealHardwareEncoder(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	resetEncoderProbeCache()
	t.Cleanup(resetEncoderProbeCache)
	names, err := hwProbe.workingEncoders(t.Context(), ffmpegPath)
	if err != nil || len(names) == 0 {
		t.Skipf("no working hardware H.264 encoder (%v)", err)
	}
	eng := portraitEngine(t, false)
	out := filepath.Join(t.TempDir(), "hw.mp4")
	rep, err := ExportVideo(t.Context(), eng, VideoExportOptions{
		Out: out, FPS: 12, Resolution: "640x480", Scale: 1, HardwareEncode: HardwareEncodeOn,
	})
	if err != nil {
		t.Fatalf("hardware export: %v", err)
	}
	if rep.Encoder != names[0] {
		t.Fatalf("encoder %q, want %q", rep.Encoder, names[0])
	}
	if ffprobe, err := exec.LookPath("ffprobe"); err == nil {
		got, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v:0",
			"-show_entries", "stream=codec_name,pix_fmt,width,height", "-of", "csv=p=0", out).Output()
		if err != nil {
			t.Fatalf("ffprobe: %v", err)
		}
		if s := strings.TrimSpace(string(got)); s != "h264,640,480,yuv420p" {
			t.Fatalf("unexpected hardware stream %q", s)
		}
	}
	t.Logf("hardware encoders: %v, used %s", names, rep.Encoder)
}
