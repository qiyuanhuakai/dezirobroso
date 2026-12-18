package timeline

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Hardware encode modes accepted by VideoExportOptions.HardwareEncode and the
// painting-replay -hw-encode flag.
const (
	HardwareEncodeAuto = "auto"
	HardwareEncodeOn   = "on"
	HardwareEncodeOff  = "off"

	// HardwareEncodeEnv overrides the default hardware encode mode when
	// VideoExportOptions.HardwareEncode is empty.
	HardwareEncodeEnv = "DEZIROBROSO_HW_ENCODE"

	// EncoderLibx264 is the software H.264 encoder used when hardware encoding is
	// off, unavailable, or unsupported for the output size.
	EncoderLibx264 = "libx264"
)

// HardwareEncodeModes lists the accepted hardware encode modes.
func HardwareEncodeModes() []string {
	return []string{HardwareEncodeAuto, HardwareEncodeOn, HardwareEncodeOff}
}

// HardwareH264Encoders lists the FFmpeg hardware H.264 encoders probed by
// "auto"/"on", in priority order.
func HardwareH264Encoders() []string {
	out := make([]string, len(hwEncoders))
	for i, e := range hwEncoders {
		out[i] = e.name
	}
	return out
}

// videoEncoder describes how to drive one FFmpeg H.264 encoder.
type videoEncoder struct {
	name string
	// Inclusive output-size limits; zero means unbounded. Measured on NVENC
	// (RTX 50xx: 146x50 .. 4096x4096) and QSV (fails below ~64 px); AMF is
	// given the same conservative floor. Sizes outside these limits fall back
	// before spawning FFmpeg; anything else is caught by the runtime fallback.
	minW, minH, maxW, maxH int
	pixFmt                 string
	quality                func(crf int) []string
}

var libx264Encoder = videoEncoder{
	name:   EncoderLibx264,
	pixFmt: "yuv420p",
	quality: func(crf int) []string {
		return []string{"-preset", "fast", "-crf", strconv.Itoa(crf)}
	},
}

var hwEncoders = []videoEncoder{
	{
		name: "h264_nvenc", minW: 146, minH: 50, maxW: 4096, maxH: 4096, pixFmt: "yuv420p",
		quality: func(crf int) []string {
			return []string{"-preset", "p5", "-tune", "hq", "-rc", "vbr", "-cq", strconv.Itoa(crf), "-b:v", "0"}
		},
	},
	{
		// QSV has no yuv420p input; nv12 is the same 4:2:0 layout and FFmpeg would
		// auto-select it anyway (with a warning). Decoders report yuv420p.
		name: "h264_qsv", minW: 128, minH: 128, maxW: 4096, maxH: 4096, pixFmt: "nv12",
		quality: func(crf int) []string {
			return []string{"-global_quality", strconv.Itoa(crf)}
		},
	},
	{
		name: "h264_amf", minW: 128, minH: 128, maxW: 4096, maxH: 4096, pixFmt: "yuv420p",
		quality: func(crf int) []string {
			q := strconv.Itoa(crf)
			return []string{"-quality", "quality", "-rc", "cqp", "-qp_i", q, "-qp_p", q, "-qp_b", q}
		},
	},
}

func (e videoEncoder) hardware() bool { return e.name != EncoderLibx264 }

func (e videoEncoder) supportsSize(w, h int) bool {
	return w >= e.minW && h >= e.minH && (e.maxW == 0 || w <= e.maxW) && (e.maxH == 0 || h <= e.maxH)
}

// codecArgs returns the FFmpeg video codec + rate control + pixel format arguments.
func (e videoEncoder) codecArgs(crf int) []string {
	args := append([]string{"-c:v", e.name}, e.quality(crf)...)
	return append(args, "-pix_fmt", e.pixFmt)
}

func hwEncoderByName(name string) (videoEncoder, bool) {
	for _, e := range hwEncoders {
		if e.name == name {
			return e, true
		}
	}
	return videoEncoder{}, false
}

// normalizeHardwareEncode resolves an option value into auto|on|off. An empty
// value consults DEZIROBROSO_HW_ENCODE and otherwise defaults to off, which keeps
// library callers byte-identical to the pre-v0.4.2 libx264 pipeline.
func normalizeHardwareEncode(mode string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		m = strings.ToLower(strings.TrimSpace(os.Getenv(HardwareEncodeEnv)))
		if m == "" {
			return HardwareEncodeOff, nil
		}
	}
	switch m {
	case HardwareEncodeAuto, HardwareEncodeOn, HardwareEncodeOff:
		return m, nil
	case "true", "1", "yes":
		return HardwareEncodeOn, nil
	case "false", "0", "no":
		return HardwareEncodeOff, nil
	}
	return "", fmt.Errorf("E_SCHEMA: hardware encode must be auto, on or off, got %q", mode)
}

// encoderProbe caches which hardware encoders actually initialize, per FFmpeg
// binary, plus output sizes at which an encoder failed at runtime.
type encoderProbe struct {
	mu      sync.Mutex
	working map[string][]string        // ffmpeg path -> working encoder names in priority order
	failed  map[string]map[string]bool // encoder name -> "WxH" -> failed at runtime
}

var hwProbe = &encoderProbe{}

// probeHardwareEncodersFunc is swapped in tests to simulate machines with or
// without hardware encoders.
var probeHardwareEncodersFunc = probeHardwareEncoders

func resetEncoderProbeCache() {
	hwProbe.mu.Lock()
	hwProbe.working = nil
	hwProbe.failed = nil
	hwProbe.mu.Unlock()
}

func (p *encoderProbe) workingEncoders(ctx context.Context, ffmpegPath string) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if names, ok := p.working[ffmpegPath]; ok {
		return names, nil
	}
	names, err := probeHardwareEncodersFunc(ctx, ffmpegPath)
	if err != nil {
		return nil, err // not cached: cancellation or a broken ffmpeg should be re-probed next time
	}
	if p.working == nil {
		p.working = map[string][]string{}
	}
	p.working[ffmpegPath] = names
	return names, nil
}

func sizeKey(w, h int) string { return fmt.Sprintf("%dx%d", w, h) }

func (p *encoderProbe) markFailed(name string, w, h int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failed == nil {
		p.failed = map[string]map[string]bool{}
	}
	if p.failed[name] == nil {
		p.failed[name] = map[string]bool{}
	}
	p.failed[name][sizeKey(w, h)] = true
}

func (p *encoderProbe) hasFailed(name string, w, h int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failed[name][sizeKey(w, h)]
}

// selectVideoEncoder picks the H.264 encoder for an output of w x h pixels.
func selectVideoEncoder(ctx context.Context, ffmpegPath, mode string, w, h int) (videoEncoder, error) {
	if mode == HardwareEncodeOff {
		return libx264Encoder, nil
	}
	names, err := hwProbe.workingEncoders(ctx, ffmpegPath)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return videoEncoder{}, ctxErr
		}
		if mode == HardwareEncodeOn {
			return videoEncoder{}, fmt.Errorf("E_DEPENDENCY: hardware encoder probe failed: %w", err)
		}
		return libx264Encoder, nil
	}
	for _, name := range names {
		enc, ok := hwEncoderByName(name)
		if !ok || !enc.supportsSize(w, h) || hwProbe.hasFailed(name, w, h) {
			continue
		}
		return enc, nil
	}
	if mode == HardwareEncodeOn {
		if len(names) == 0 {
			return videoEncoder{}, fmt.Errorf("E_DEPENDENCY: no working hardware H.264 encoder (tried %s)", strings.Join(HardwareH264Encoders(), ", "))
		}
		return videoEncoder{}, fmt.Errorf("E_DEPENDENCY: no hardware H.264 encoder supports %dx%d output (working: %s)", w, h, strings.Join(names, ", "))
	}
	return libx264Encoder, nil
}

// probeHardwareEncoders lists hardware H.264 encoders compiled into ffmpeg and
// verifies each with a one-frame test encode (driver/device presence is only
// known once the encoder initializes; e.g. h264_amf is listed on NVIDIA boxes).
func probeHardwareEncoders(ctx context.Context, ffmpegPath string) ([]string, error) {
	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(listCtx, ffmpegPath, "-hide_banner", "-encoders")
	hideEncoderWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("ffmpeg -encoders: %w", err)
	}
	listed := parseFFmpegEncoders(out)
	var candidates []videoEncoder
	for _, e := range hwEncoders {
		if listed[e.name] {
			candidates = append(candidates, e)
		}
	}
	ok := make([]bool, len(candidates))
	var wg sync.WaitGroup
	for i, e := range candidates {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok[i] = testEncode(ctx, ffmpegPath, e) == nil
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var names []string
	for i, e := range candidates {
		if ok[i] {
			names = append(names, e.name)
		}
	}
	return names, nil
}

// parseFFmpegEncoders extracts encoder names from `ffmpeg -encoders` output.
func parseFFmpegEncoders(out []byte) map[string]bool {
	names := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	pastHeader := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !pastHeader {
			if strings.HasPrefix(line, "------") {
				pastHeader = true
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && len(fields[0]) == 6 {
			names[fields[1]] = true
		}
	}
	if !pastHeader { // unexpected format: fall back to scanning every line
		for line := range strings.SplitSeq(string(out), "\n") {
			if fields := strings.Fields(line); len(fields) >= 2 {
				names[fields[1]] = true
			}
		}
	}
	return names
}

const probeFrameW, probeFrameH = 256, 256

// testEncode pushes one raw RGBA frame through the exact codec arguments used for export.
func testEncode(ctx context.Context, ffmpegPath string, enc videoEncoder) error {
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "rawvideo", "-pixel_format", "rgba",
		"-video_size", sizeKey(probeFrameW, probeFrameH),
		"-framerate", "30",
		"-i", "pipe:0",
		"-an", "-frames:v", "1",
	}
	args = append(args, enc.codecArgs(DefaultCRF)...)
	args = append(args, "-f", "null", "-")
	cmd := exec.CommandContext(probeCtx, ffmpegPath, args...)
	hideEncoderWindow(cmd)
	cmd.Stdin = bytes.NewReader(make([]byte, probeFrameW*probeFrameH*4))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w %s", enc.name, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
