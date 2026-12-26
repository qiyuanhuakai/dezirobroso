package inochi

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// VideoOptions configures direct zero-intermediate-PNG video rendering via FFmpeg.
type VideoOptions struct {
	OutputPath    string
	Background    color.NRGBA
	HasBackground bool
	Crop          image.Rectangle
	Codec         string // "auto" | "nvenc" | "libx264" | "vp9"
	CRF           int
	FFmpegPath    string
}

// VideoRecording reports the output metadata and throughput of a CaptureVideo run.
type VideoRecording struct {
	ControlsHash string  `json:"desktop_controls_sha256,omitempty"`
	ModelHash    string  `json:"model_sha256"`
	CompareHash  string  `json:"compare_sha256,omitempty"`
	TimelineHash string  `json:"timeline_sha256,omitempty"`
	Runtime      string  `json:"runtime"`
	VideoPath    string  `json:"video"`
	Codec        string  `json:"codec"`
	PixelFormat  string  `json:"pixel_format"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	FPS          float32 `json:"fps"`
	Frames       int     `json:"frames"`
	ElapsedMs    int64   `json:"elapsed_ms"`
	EffectiveFPS float64 `json:"effective_fps"`
	Bytes        int64   `json:"bytes"`
}

// ParseBackground parses a background color specification for video export.
// Supported values: "" (solid white), "white", "black", "transparent" / "none",
// "#RRGGBB", and "#RRGGBBAA".
func ParseBackground(spec string) (color.NRGBA, bool, error) {
	s := strings.ToLower(strings.TrimSpace(spec))
	switch s {
	case "", "white":
		return color.NRGBA{R: 255, G: 255, B: 255, A: 255}, true, nil
	case "black":
		return color.NRGBA{R: 0, G: 0, B: 0, A: 255}, true, nil
	case "transparent", "none":
		return color.NRGBA{}, false, nil
	}
	if strings.HasPrefix(s, "#") {
		hex := s[1:]
		if len(hex) != 6 && len(hex) != 8 {
			return color.NRGBA{}, false, fmt.Errorf("invalid background hex %q (expected #RRGGBB or #RRGGBBAA)", spec)
		}
		var vals [4]byte
		vals[3] = 255
		pairs := len(hex) / 2
		for i := 0; i < pairs; i++ {
			v, err := strconv.ParseUint(hex[2*i:2*i+2], 16, 8)
			if err != nil {
				return color.NRGBA{}, false, fmt.Errorf("invalid background hex %q: %w", spec, err)
			}
			vals[i] = byte(v)
		}
		if vals[3] == 0 {
			return color.NRGBA{}, false, nil
		}
		return color.NRGBA{R: vals[0], G: vals[1], B: vals[2], A: vals[3]}, true, nil
	}
	return color.NRGBA{}, false, fmt.Errorf("unsupported background %q (expected white|black|transparent|#RRGGBB|#RRGGBBAA)", spec)
}

// CompositePremulToRGB24 composites premultiplied-alpha RGBA pixels over a solid
// background color into a tightly packed RGB24 byte slice for the crop region.
// Uses exact integer Porter-Duff over arithmetic to avoid dark premul fringes.
func CompositePremulToRGB24(src *image.RGBA, crop image.Rectangle, bg color.NRGBA, dst []byte) {
	cw := crop.Dx()
	ch := crop.Dy()
	bgR := int(bg.R)
	bgG := int(bg.G)
	bgB := int(bg.B)
	outOff := 0
	for y := 0; y < ch; y++ {
		row := (crop.Min.Y+y-src.Rect.Min.Y)*src.Stride + (crop.Min.X-src.Rect.Min.X)*4
		for x := 0; x < cw; x++ {
			si := row + x*4
			a := int(src.Pix[si+3])
			if a == 255 {
				dst[outOff] = src.Pix[si]
				dst[outOff+1] = src.Pix[si+1]
				dst[outOff+2] = src.Pix[si+2]
			} else if a == 0 {
				dst[outOff] = bg.R
				dst[outOff+1] = bg.G
				dst[outOff+2] = bg.B
			} else {
				invA := 255 - a
				r := int(src.Pix[si]) + (bgR*invA+127)/255
				g := int(src.Pix[si+1]) + (bgG*invA+127)/255
				b := int(src.Pix[si+2]) + (bgB*invA+127)/255
				if r > 255 {
					r = 255
				}
				if g > 255 {
					g = 255
				}
				if b > 255 {
					b = 255
				}
				dst[outOff] = byte(r)
				dst[outOff+1] = byte(g)
				dst[outOff+2] = byte(b)
			}
			outOff += 3
		}
	}
}

// UnpremulToRGBA converts premultiplied-alpha RGBA pixels in crop into straight
// (unpremultiplied) RGBA8 for transparent video formats such as WebM VP9.
func UnpremulToRGBA(src *image.RGBA, crop image.Rectangle, dst []byte) {
	cw := crop.Dx()
	ch := crop.Dy()
	outOff := 0
	for y := 0; y < ch; y++ {
		row := (crop.Min.Y+y-src.Rect.Min.Y)*src.Stride + (crop.Min.X-src.Rect.Min.X)*4
		for x := 0; x < cw; x++ {
			si := row + x*4
			a := int(src.Pix[si+3])
			if a == 255 {
				dst[outOff] = src.Pix[si]
				dst[outOff+1] = src.Pix[si+1]
				dst[outOff+2] = src.Pix[si+2]
				dst[outOff+3] = 255
			} else if a == 0 {
				dst[outOff] = 0
				dst[outOff+1] = 0
				dst[outOff+2] = 0
				dst[outOff+3] = 0
			} else {
				half := a / 2
				r := (int(src.Pix[si])*255 + half) / a
				g := (int(src.Pix[si+1])*255 + half) / a
				b := (int(src.Pix[si+2])*255 + half) / a
				if r > 255 {
					r = 255
				}
				if g > 255 {
					g = 255
				}
				if b > 255 {
					b = 255
				}
				dst[outOff] = byte(r)
				dst[outOff+1] = byte(g)
				dst[outOff+2] = byte(b)
				dst[outOff+3] = byte(a)
			}
			outOff += 4
		}
	}
}

var (
	nvencProbeMu    sync.Mutex
	nvencProbeCache = map[string]bool{}
)

func probeNVENC(ffmpegPath string) bool {
	nvencProbeMu.Lock()
	if ok, seen := nvencProbeCache[ffmpegPath]; seen {
		nvencProbeMu.Unlock()
		return ok
	}
	nvencProbeMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegPath,
		"-v", "error", "-nostdin",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:d=0.1",
		"-frames:v", "1",
		"-c:v", "h264_nvenc", "-pix_fmt", "yuv420p",
		"-f", "null", "-",
	)
	ok := cmd.Run() == nil

	nvencProbeMu.Lock()
	nvencProbeCache[ffmpegPath] = ok
	nvencProbeMu.Unlock()
	return ok
}

func resolveVideoEncoder(ffmpegPath, codec, outPath string, hasBG bool, crf int) (encoderName, inPixFmt, outPixFmt string, encArgs []string, err error) {
	if crf <= 0 {
		crf = 18
	}
	if crf > 51 {
		return "", "", "", nil, fmt.Errorf("invalid crf %d (expected 1..51)", crf)
	}
	ext := strings.ToLower(filepath.Ext(outPath))
	c := strings.ToLower(strings.TrimSpace(codec))
	if c == "" {
		c = "auto"
	}
	isWebM := ext == ".webm" || c == "vp9" || c == "libvpx-vp9"
	if isWebM {
		inPixFmt = "rgb24"
		outPixFmt = "yuv420p"
		if !hasBG {
			inPixFmt = "rgba"
			outPixFmt = "yuva420p"
		}
		encArgs = []string{"-c:v", "libvpx-vp9", "-crf", strconv.Itoa(crf), "-b:v", "0", "-pix_fmt", outPixFmt, "-auto-alt-ref", "0"}
		return "libvpx-vp9", inPixFmt, outPixFmt, encArgs, nil
	}
	if !hasBG {
		return "", "", "", nil, fmt.Errorf("transparent background requires .webm / vp9 output (got %q with codec %q)", outPath, c)
	}
	inPixFmt = "rgb24"
	outPixFmt = "yuv420p"
	switch c {
	case "auto":
		if probeNVENC(ffmpegPath) {
			encoderName = "h264_nvenc"
			encArgs = []string{"-c:v", "h264_nvenc", "-preset", "p4", "-rc", "vbr", "-cq", strconv.Itoa(crf), "-b:v", "0", "-pix_fmt", outPixFmt}
		} else {
			encoderName = "libx264"
			encArgs = []string{"-c:v", "libx264", "-preset", "fast", "-crf", strconv.Itoa(crf), "-pix_fmt", outPixFmt}
		}
	case "nvenc", "h264_nvenc":
		encoderName = "h264_nvenc"
		encArgs = []string{"-c:v", "h264_nvenc", "-preset", "p4", "-rc", "vbr", "-cq", strconv.Itoa(crf), "-b:v", "0", "-pix_fmt", outPixFmt}
	case "libx264", "x264", "h264":
		encoderName = "libx264"
		encArgs = []string{"-c:v", "libx264", "-preset", "fast", "-crf", strconv.Itoa(crf), "-pix_fmt", outPixFmt}
	default:
		return "", "", "", nil, fmt.Errorf("unsupported video codec %q (expected auto|nvenc|libx264|vp9)", codec)
	}
	if ext == ".mp4" || ext == ".mov" {
		encArgs = append(encArgs, "-movflags", "+faststart")
	}
	return encoderName, inPixFmt, outPixFmt, encArgs, nil
}

// CaptureVideo renders every sample directly through a 3-stage concurrent
// pipeline (native GPU render -> background composite/crop -> FFmpeg rawvideo
// stdin) without writing intermediate PNG files to disk.
func CaptureVideo(ctx context.Context, m, other *Model, t Timeline, f Frame, opts VideoOptions) (VideoRecording, error) {
	rec := VideoRecording{
		ControlsHash: m.ControlsHash,
		ModelHash:    m.Hash,
		TimelineHash: t.Hash,
		Runtime:      "Inochi2D 0.8.7 · direct-video",
		VideoPath:    opts.OutputPath,
		FPS:          t.FPS,
	}
	if len(t.Frames) == 0 || t.FPS < 4 || t.FPS > 240 {
		return rec, fmt.Errorf("invalid replay")
	}
	if strings.TrimSpace(opts.OutputPath) == "" {
		return rec, fmt.Errorf("video output path required")
	}
	models := []*Model{m}
	frameWidth := f.Width
	if other != nil {
		models = append(models, other)
		rec.CompareHash = other.Hash
		frameWidth *= 2
	}
	var renderers []*Renderer
	var tracks [][]Pose
	for _, model := range models {
		poses, err := model.Poses(t)
		if err != nil {
			return rec, err
		}
		tracks = append(tracks, poses)
		r, err := Start(ctx, model)
		if err != nil {
			return rec, err
		}
		defer r.Close()
		renderers = append(renderers, r)
	}
	return captureVideoWithRenderers(ctx, renderers, tracks, rec, f, frameWidth, other != nil, opts)
}

func captureVideoWithRenderers(ctx context.Context, renderers []*Renderer, tracks [][]Pose, rec VideoRecording, f Frame, fullWidth int, isCompare bool, opts VideoOptions) (VideoRecording, error) {
	fullRect := image.Rect(0, 0, fullWidth, f.Height)
	crop := opts.Crop
	if crop.Empty() {
		crop = fullRect
	}
	if !crop.In(fullRect) {
		return rec, fmt.Errorf("crop %v outside %dx%d viewport", crop, fullWidth, f.Height)
	}
	// Ensure even dimensions for yuv420p / yuva420p.
	if crop.Dx()%2 != 0 {
		if crop.Dx() < 2 {
			return rec, fmt.Errorf("crop width %d must be >= 2 for yuv420p", crop.Dx())
		}
		crop.Max.X--
	}
	if crop.Dy()%2 != 0 {
		if crop.Dy() < 2 {
			return rec, fmt.Errorf("crop height %d must be >= 2 for yuv420p", crop.Dy())
		}
		crop.Max.Y--
	}
	rec.Width = crop.Dx()
	rec.Height = crop.Dy()

	ffPath := opts.FFmpegPath
	if ffPath == "" {
		var err error
		ffPath, err = exec.LookPath("ffmpeg")
		if err != nil {
			return rec, fmt.Errorf("ffmpeg not found in PATH: %w", err)
		}
	}
	encName, inPixFmt, outPixFmt, encArgs, err := resolveVideoEncoder(ffPath, opts.Codec, opts.OutputPath, opts.HasBackground, opts.CRF)
	if err != nil {
		return rec, err
	}
	rec.Codec = encName
	rec.PixelFormat = outPixFmt

	if dir := filepath.Dir(opts.OutputPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return rec, err
		}
	}

	ffArgs := []string{
		"-y", "-v", "error", "-nostdin",
		"-f", "rawvideo",
		"-pix_fmt", inPixFmt,
		"-s", fmt.Sprintf("%dx%d", crop.Dx(), crop.Dy()),
		"-r", strconv.FormatFloat(float64(rec.FPS), 'f', -1, 32),
		"-i", "-",
	}
	ffArgs = append(ffArgs, encArgs...)
	ffArgs = append(ffArgs, opts.OutputPath)

	pctx, pcancel := context.WithCancel(ctx)
	defer pcancel()

	ffCmd := exec.CommandContext(pctx, ffPath, ffArgs...)
	var ffErrBuf bytes.Buffer
	ffCmd.Stderr = &ffErrBuf
	ffStdin, err := ffCmd.StdinPipe()
	if err != nil {
		return rec, err
	}
	if err := ffCmd.Start(); err != nil {
		_ = ffStdin.Close()
		return rec, fmt.Errorf("start ffmpeg: %w", err)
	}

	start := time.Now()
	const poolSize = 6
	freeBufs := make(chan *image.RGBA, poolSize)
	for i := 0; i < poolSize; i++ {
		freeBufs <- image.NewRGBA(fullRect)
	}
	var subBuf *image.RGBA
	if isCompare {
		subBuf = image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	}

	frameCh := make(chan *image.RGBA, 4)
	var firstErr error
	var errOnce sync.Once
	setErr := func(e error) {
		if e == nil {
			return
		}
		errOnce.Do(func() {
			firstErr = e
			pcancel()
		})
	}

	// Stage 2: composite/crop + buffered write to FFmpeg stdin concurrently with Stage 1 (render) & Stage 3 (encode).
	var feederWG sync.WaitGroup
	feederWG.Add(1)
	go func() {
		defer feederWG.Done()
		bw := bufio.NewWriterSize(ffStdin, 1<<20)
		bpp := 3
		if inPixFmt == "rgba" {
			bpp = 4
		}
		rawFrame := make([]byte, crop.Dx()*crop.Dy()*bpp)
		for img := range frameCh {
			if pctx.Err() == nil {
				if inPixFmt == "rgba" {
					UnpremulToRGBA(img, crop, rawFrame)
				} else {
					CompositePremulToRGB24(img, crop, opts.Background, rawFrame)
				}
				if _, werr := bw.Write(rawFrame); werr != nil {
					setErr(fmt.Errorf("write frame to ffmpeg: %w", werr))
				}
			}
			freeBufs <- img
		}
		if ferr := bw.Flush(); ferr != nil {
			setErr(fmt.Errorf("flush ffmpeg stdin: %w", ferr))
		}
		_ = ffStdin.Close()
	}()

	// Stage 1: render directly into recycled RGBA buffers.
	nFrames := len(tracks[0])
	f.Delta = 1 / rec.FPS
	for j := 0; j < nFrames; j++ {
		if err := pctx.Err(); err != nil {
			setErr(err)
			break
		}
		var img *image.RGBA
		select {
		case img = <-freeBufs:
		case <-pctx.Done():
			setErr(pctx.Err())
		}
		if img == nil {
			break
		}
		ok := true
		for i, r := range renderers {
			f.Pose = tracks[i][j]
			f.Reset = j == 0
			if !isCompare {
				if _, rerr := r.renderFrameInto(pctx, f, img); rerr != nil {
					setErr(rerr)
					ok = false
					break
				}
			} else {
				next, rerr := r.renderFrameInto(pctx, f, subBuf)
				if rerr != nil {
					setErr(rerr)
					ok = false
					break
				}
				draw.Draw(img, next.Bounds().Add(image.Pt(i*f.Width, 0)), next, image.Point{}, draw.Src)
			}
		}
		if !ok {
			freeBufs <- img
			break
		}
		select {
		case frameCh <- img:
			rec.Frames++
		case <-pctx.Done():
			freeBufs <- img
			setErr(pctx.Err())
		}
	}
	close(frameCh)
	feederWG.Wait()

	waitErr := ffCmd.Wait()
	if firstErr != nil {
		_ = os.Remove(opts.OutputPath)
		if msg := strings.TrimSpace(ffErrBuf.String()); msg != "" {
			return rec, fmt.Errorf("%w (ffmpeg: %s)", firstErr, msg)
		}
		return rec, firstErr
	}
	if waitErr != nil {
		_ = os.Remove(opts.OutputPath)
		return rec, fmt.Errorf("ffmpeg failed: %w: %s", waitErr, strings.TrimSpace(ffErrBuf.String()))
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(opts.OutputPath)
		return rec, err
	}
	elapsed := time.Since(start)
	rec.ElapsedMs = elapsed.Milliseconds()
	if elapsed > 0 {
		rec.EffectiveFPS = float64(rec.Frames) / elapsed.Seconds()
	}
	if st, serr := os.Stat(opts.OutputPath); serr == nil {
		rec.Bytes = st.Size()
	}
	return rec, nil
}
