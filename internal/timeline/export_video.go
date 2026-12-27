package timeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dezirobroso/internal/pilot"
)

const (
	DefaultFPS        = 30
	DefaultMatteColor = "#fffcf3"
	DefaultCRF        = 15
)

// PostSegment appends extra frames after the painting (and explode) frames of
// the same export, encoded into the same stream. It is how a motion preview is
// spliced onto the end of a painting replay without a second encode and a
// concat step that could disagree on SPS/PPS.
type PostSegment struct {
	// Frames is how many frames to append after the timeline frames.
	Frames int
	// Prepare runs once with the final pipe size before the first frame is
	// requested. It may start a renderer process.
	Prepare func(ctx context.Context, width, height int) error
	// Render fills dst (width*height*4 RGBA bytes) with post-frame i.
	Render func(ctx context.Context, i int, dst []byte) error
	// Close releases resources. It is always called, including on failure.
	Close func()
	// Transition crossfades the first Transition post frames from the last
	// timeline frame. The painting and the post segment are rasterized by
	// different engines, so without it the splice shows as a one-frame pop.
	Transition int
}

// VideoExportOptions configures streaming RGBA-to-FFmpeg MP4 export.
type VideoExportOptions struct {
	Out        string
	Duration   time.Duration
	FPS        int
	Resolution string
	Scale      int
	MatteColor string
	CRF        int
	Overwrite  bool
	// Post appends a segment after the timeline frames (e.g. a motion preview).
	Post *PostSegment
	// HardwareEncode selects the H.264 encoder: "off" uses libx264 exactly as
	// before; "auto" uses the first working hardware encoder (h264_nvenc,
	// h264_qsv, h264_amf; probed once per process) and falls back to libx264;
	// "on" requires a hardware encoder. Empty consults DEZIROBROSO_HW_ENCODE,
	// then defaults to "off".
	HardwareEncode string
	// OnProgress is called after each frame is handed to FFmpeg. It runs on the
	// export's writer goroutine, never concurrently with itself.
	OnProgress func(frame, total int)
}

// VideoExportReport summarizes a completed MP4 export.
type VideoExportReport struct {
	Status      string `json:"status"`
	File        string `json:"file"`
	SHA256      string `json:"blob_sha256"`
	Mode        string `json:"mode"`
	RevisionID  string `json:"revision_id"`
	Size        [2]int `json:"size"`
	RasterScale int    `json:"raster_scale"`
	FPS         int    `json:"fps"`
	Frames      int    `json:"frames"`
	PostFrames  int    `json:"post_frames,omitempty"`
	DurationMS  int64  `json:"duration_ms"`
	MatteColor  string `json:"matte_color"`
	// Encoder is the FFmpeg H.264 encoder that produced the file (libx264,
	// h264_nvenc, h264_qsv or h264_amf).
	Encoder string `json:"encoder"`
}

// ParseResolution resolves a resolution preset ("native", "720p", "1080p", "4k")
// or explicit "WxH" string into even pixel dimensions suitable for yuv420p H.264.
func ParseResolution(spec string, canvasW, canvasH int) (width, height int, err error) {
	if canvasW <= 0 || canvasH <= 0 {
		return 0, 0, errors.New("E_SCHEMA: canvas dimensions must be positive")
	}
	norm := strings.ToLower(strings.TrimSpace(spec))
	switch norm {
	case "", "native":
		w, h := evenUp(canvasW), evenUp(canvasH)
		if w > pilot.MaxCanvasDimension || h > pilot.MaxCanvasDimension {
			return 0, 0, fmt.Errorf("E_RESOURCE_LIMIT: native output %dx%d exceeds maximum dimension %d", w, h, pilot.MaxCanvasDimension)
		}
		return w, h, nil
	case "720p":
		return 1280, 720, nil
	case "1080p":
		return 1920, 1080, nil
	case "4k", "2160p":
		return 3840, 2160, nil
	}

	wStr, hStr, ok := strings.Cut(norm, "x")
	if !ok {
		return 0, 0, fmt.Errorf("E_SCHEMA: unsupported resolution %q (use native, 720p, 1080p, 4k, or WxH)", spec)
	}
	w, errW := strconv.Atoi(strings.TrimSpace(wStr))
	h, errH := strconv.Atoi(strings.TrimSpace(hStr))
	if errW != nil || errH != nil || w < 2 || h < 2 || w > pilot.MaxCanvasDimension || h > pilot.MaxCanvasDimension {
		return 0, 0, fmt.Errorf("E_SCHEMA: resolution %q must be WxH within [2, %d]", spec, pilot.MaxCanvasDimension)
	}
	if w%2 != 0 || h%2 != 0 {
		return 0, 0, fmt.Errorf("E_SCHEMA: resolution %q must have even width and height for H.264 yuv420p", spec)
	}
	return w, h, nil
}

// ParseMatteRGB resolves a "#RRGGBB" matte colour. An empty spec returns the
// default MP4 matte, so callers that post-process export frames can stay
// consistent with ExportVideo's own default without duplicating it.
func ParseMatteRGB(spec string) ([3]uint8, error) {
	if strings.TrimSpace(spec) == "" {
		spec = DefaultMatteColor
	}
	return parseHexRGB(spec)
}

// crossfadeInto blends dst (already rendered) towards from by t in [0, 1].
// Both buffers are opaque RGBA of the same size.
func crossfadeInto(dst, from []byte, t float64) {
	if len(from) < len(dst) {
		return
	}
	for k := 0; k+3 < len(dst); k += 4 {
		dst[k] = blendByte(from[k], dst[k], t)
		dst[k+1] = blendByte(from[k+1], dst[k+1], t)
		dst[k+2] = blendByte(from[k+2], dst[k+2], t)
		dst[k+3] = 255
	}
}

func blendByte(from, to uint8, t float64) uint8 {
	return uint8(float64(from)*(1-t) + float64(to)*t + 0.5)
}

func evenUp(n int) int {
	if n%2 != 0 {
		return n + 1
	}
	return n
}

// ExportVideo streams rendered progressive RGBA frames directly into FFmpeg to encode an H.264 MP4.
func ExportVideo(ctx context.Context, engine *PlaybackEngine, opts VideoExportOptions) (VideoExportReport, error) {
	var empty VideoExportReport
	if engine == nil {
		return empty, errors.New("E_SCHEMA: playback engine is required")
	}
	if opts.Out == "" {
		return empty, errors.New("E_SCHEMA: video export requires -out")
	}
	if !strings.EqualFold(filepath.Ext(opts.Out), ".mp4") {
		return empty, errors.New("E_SCHEMA: video export output must have .mp4 extension")
	}
	if !opts.Overwrite {
		if _, err := os.Lstat(opts.Out); err == nil {
			return empty, &os.PathError{Op: "create", Path: opts.Out, Err: os.ErrExist}
		} else if !errors.Is(err, os.ErrNotExist) {
			return empty, err
		}
	}

	fps := opts.FPS
	if fps == 0 {
		fps = DefaultFPS
	}
	if fps < 1 || fps > 120 {
		return empty, fmt.Errorf("E_SCHEMA: fps must be in [1, 120], got %d", fps)
	}

	crf := opts.CRF
	if crf == 0 {
		crf = DefaultCRF
	}
	if crf < 0 || crf > 51 {
		return empty, fmt.Errorf("E_SCHEMA: crf must be in [0, 51], got %d", crf)
	}

	matteColor := opts.MatteColor
	if matteColor == "" {
		matteColor = DefaultMatteColor
	}
	matteRGB, err := parseHexRGB(matteColor)
	if err != nil {
		return empty, fmt.Errorf("E_SCHEMA: matte color: %w", err)
	}

	hwMode, err := normalizeHardwareEncode(opts.HardwareEncode)
	if err != nil {
		return empty, err
	}

	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return empty, errors.New("E_DEPENDENCY: ffmpeg not found in PATH; install FFmpeg to export MP4 videos")
	}

	if opts.Scale < 0 {
		return empty, fmt.Errorf("E_RESOURCE_LIMIT: raster scale must be 1 to %d", pilot.MaxRasterExportScale)
	}

	baseW, baseH := engine.finalRev.Width, engine.finalRev.Height
	resSpec := strings.ToLower(strings.TrimSpace(opts.Resolution))
	isNative := resSpec == "" || resSpec == "native"

	var targetW, targetH int
	var scale int
	if isNative {
		scale = opts.Scale
		if scale == 0 {
			scale = engine.scale
		}
		if err := validateScale(baseW, baseH, scale); err != nil {
			return empty, err
		}
		targetW, targetH, err = ParseResolution("native", baseW*scale, baseH*scale)
		if err != nil {
			return empty, err
		}
	} else {
		targetW, targetH, err = ParseResolution(opts.Resolution, baseW, baseH)
		if err != nil {
			return empty, err
		}
		if opts.Scale > 0 {
			scale = opts.Scale
			if err := validateScale(baseW, baseH, scale); err != nil {
				return empty, err
			}
		} else {
			scale = chooseRasterScale(baseW, baseH, targetW, targetH)
		}
	}

	// Always instantiate an isolated PlaybackEngine so async video export never races
	// with live scrubbing on the caller's ProgressiveSession.
	newOpts := engine.opts
	newOpts.Scale = scale
	exportEngine, err := NewPlaybackEngine(engine.proj, engine.tl, newOpts)
	if err != nil {
		return empty, err
	}

	renderW, renderH := exportEngine.CanvasSize()
	tl := exportEngine.Timeline()

	durationMS := opts.Duration.Milliseconds()
	if opts.Duration < 0 {
		return empty, errors.New("E_SCHEMA: duration must be positive")
	}
	if durationMS == 0 {
		durationMS = tl.TotalDurationMS
		if durationMS <= 0 {
			durationMS = DefaultDurationMS
		}
	}
	totalFrames := max(1, int(math.Round(float64(durationMS)*float64(fps)/1000.0)))

	// Find the last timestamp where any painting event, variant pose swap, or cursor fade-out
	// changes state, so hold frames reuse the rendered buffer only once the frame is truly static.
	var lastEventEndMS int64
	for _, ev := range tl.Events {
		if ev.EndMS > lastEventEndMS {
			lastEventEndMS = ev.EndMS
		}
	}
	for _, st := range tl.Stages {
		if st.ID == StageVariants && st.EndMS > lastEventEndMS {
			lastEventEndMS = st.EndMS
		}
	}
	if tl.Cursor.Active() {
		if fadeEnd := cursorFadeOutEndMS(tl); fadeEnd > lastEventEndMS {
			lastEventEndMS = fadeEnd
		}
	}

	useExplodeViewport := tl.Explode.Enabled() || tl.LayerPanel.Active()
	paintEndMS := tl.PaintEndMS()
	pipeW, pipeH := renderW, renderH
	vf := "setsar=1"
	if useExplodeViewport {
		// Render both painting and exploded layers directly into the full targetW x targetH
		// viewport so layers can fan out across the entire widescreen frame with zero jump.
		pipeW, pipeH = targetW, targetH
	} else if renderW != targetW || renderH != targetH {
		vf = fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:flags=lanczos,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=0x%s,setsar=1",
			targetW, targetH, targetW, targetH, strings.TrimPrefix(strings.ToUpper(matteColor), "#"))
	}

	timelineFrames := totalFrames
	postFrames, postTransition := 0, 0
	var lastTimelineFrame []byte
	if opts.Post != nil && opts.Post.Frames > 0 {
		postFrames = opts.Post.Frames
		if opts.Post.Prepare != nil {
			if err := opts.Post.Prepare(ctx, pipeW, pipeH); err != nil {
				return empty, err
			}
		}
		if opts.Post.Close != nil {
			defer opts.Post.Close()
		}
		postTransition = min(opts.Post.Transition, postFrames)
		if postTransition > 0 {
			lastTimelineFrame = make([]byte, pipeW*pipeH*4)
		}
		totalFrames += postFrames
	}

	tmpDir, err := os.MkdirTemp("", "dezirobroso-painting-replay-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(tmpDir)
	tmpMP4 := filepath.Join(tmpDir, "replay.mp4")

	enc, err := selectVideoEncoder(ctx, ffmpegPath, hwMode, targetW, targetH)
	if err != nil {
		return empty, err
	}
	// NOTE: Do NOT pass -nostdin because raw RGBA frames are streamed over pipe:0!
	ffmpegArgs := func(enc videoEncoder) []string {
		args := []string{
			"-hide_banner", "-loglevel", "error",
			"-f", "rawvideo", "-pixel_format", "rgba",
			"-video_size", fmt.Sprintf("%dx%d", pipeW, pipeH),
			"-framerate", strconv.Itoa(fps),
			"-i", "pipe:0",
			"-an",
			"-vf", vf,
		}
		args = append(args, enc.codecArgs(crf)...)
		return append(args, "-movflags", "+faststart", "-y", tmpMP4)
	}

	matteNRGBA := color.NRGBA{R: matteRGB[0], G: matteRGB[1], B: matteRGB[2], A: 255}
	var explodeHoldStartMS int64 = tl.TotalDurationMS + 1
	if useExplodeViewport && tl.Explode.ShouldReassemble() {
		hold := tl.Explode.ResolvedHoldFinalMS()
		if hold > 0 {
			explodeHoldStartMS = tl.TotalDurationMS - hold
		}
	}
	sampleAt := func(i int) int64 {
		if i >= timelineFrames-1 {
			return tl.TotalDurationMS
		}
		t := 1.0
		if timelineFrames > 1 {
			t = float64(i) / float64(timelineFrames-1)
		}
		return int64(math.Round(t * float64(tl.TotalDurationMS)))
	}
	// newJob builds the frame source over an isolated engine. Both closures run on
	// the renderer goroutine only, so prevSampleMS needs no synchronization.
	newJob := func(eng *PlaybackEngine) frameJob {
		var prevSampleMS int64 = -1
		return frameJob{
			total:     totalFrames,
			frameSize: pipeW * pipeH * 4,
			// Reuse the identical rendered buffer during intact holds (painting
			// reveal hold or post-reassemble hold).
			reuse: func(i int) bool {
				if i >= timelineFrames || tl.LayerPanel.Active() {
					return false
				}
				sampleMS := sampleAt(i)
				if !useExplodeViewport {
					return sampleMS >= lastEventEndMS && prevSampleMS >= lastEventEndMS
				}
				inPaintHold := sampleMS >= lastEventEndMS && sampleMS <= paintEndMS && prevSampleMS >= lastEventEndMS && prevSampleMS <= paintEndMS
				inExplodeHold := sampleMS >= explodeHoldStartMS && prevSampleMS >= explodeHoldStartMS
				return inPaintHold || inExplodeHold
			},
			render: func(ctx context.Context, i int, dst []byte) error {
				if i >= timelineFrames {
					j := i - timelineFrames
					if err := opts.Post.Render(ctx, j, dst); err != nil {
						return err
					}
					if j < postTransition {
						crossfadeInto(dst, lastTimelineFrame, float64(j+1)/float64(postTransition+1))
					}
					return nil
				}
				sampleMS := sampleAt(i)
				if useExplodeViewport {
					img, _, err := eng.RenderViewportAt(ctx, sampleMS, targetW, targetH, matteNRGBA)
					if err != nil {
						return err
					}
					copy(dst, img.Pix)
				} else {
					img, _, err := eng.RenderAt(ctx, sampleMS)
					if err != nil {
						return err
					}
					compositeOverMatteParallel(dst, img, matteRGB)
				}
				prevSampleMS = sampleMS
				if postTransition > 0 {
					copy(lastTimelineFrame, dst)
				}
				return nil
			},
		}
	}

	pass := runEncodePass(ctx, ffmpegPath, ffmpegArgs(enc), newJob(exportEngine), opts.OnProgress)
	if enc.hardware() && hwMode == HardwareEncodeAuto && ctx.Err() == nil && pass.encoderFailed() {
		// The hardware encoder accepted the probe but rejected this stream (size,
		// driver state, session limits...). Remember that and redo it on libx264.
		hwProbe.markFailed(enc.name, targetW, targetH)
		retryEngine, err := NewPlaybackEngine(engine.proj, engine.tl, newOpts)
		if err != nil {
			return empty, err
		}
		enc = libx264Encoder
		pass = runEncodePass(ctx, ffmpegPath, ffmpegArgs(enc), newJob(retryEngine), opts.OnProgress)
	}

	if pass.streamErr != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		if pass.stderr != "" {
			return empty, fmt.Errorf("%w (ffmpeg: %s)", pass.streamErr, pass.stderr)
		}
		return empty, pass.streamErr
	}
	if pass.closeErr != nil {
		return empty, pass.closeErr
	}
	if pass.waitErr != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		return empty, fmt.Errorf("E_IO: ffmpeg encode failed: %w %s", pass.waitErr, pass.stderr)
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}

	hashHex, err := copyFileWithSHA256(tmpMP4, opts.Out, opts.Overwrite)
	if err != nil {
		return empty, err
	}

	return VideoExportReport{
		Status:      "ok",
		File:        opts.Out,
		SHA256:      hashHex,
		Mode:        tl.Mode,
		RevisionID:  tl.SourceRevision,
		Size:        [2]int{targetW, targetH},
		RasterScale: scale,
		FPS:         fps,
		Frames:      totalFrames,
		PostFrames:  postFrames,
		DurationMS:  durationMS + int64(math.Round(float64(postFrames)*1000/float64(fps))),
		MatteColor:  matteColor,
		Encoder:     enc.name,
	}, nil
}

// encodePassResult carries the outcome of one FFmpeg encode attempt.
type encodePassResult struct {
	streamErr error
	closeErr  error
	waitErr   error
	stderr    string
	started   bool
}

// encoderFailed reports whether FFmpeg (not rendering) broke the attempt.
func (r encodePassResult) encoderFailed() bool {
	if !r.started {
		return false
	}
	if r.streamErr != nil {
		return isEncoderFailure(r.streamErr)
	}
	return r.closeErr != nil || r.waitErr != nil
}

// runEncodePass starts FFmpeg with args and streams job's frames into its stdin.
// stdin is closed exactly once, after the frame pipeline (and its writer
// goroutine) has fully stopped.
func runEncodePass(ctx context.Context, ffmpegPath string, args []string, job frameJob, onProgress func(frame, total int)) encodePassResult {
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	hideEncoderWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return encodePassResult{streamErr: err}
	}
	if err := cmd.Start(); err != nil {
		return encodePassResult{streamErr: fmt.Errorf("E_IO: start ffmpeg: %w", err)}
	}
	res := encodePassResult{started: true}
	res.streamErr = pipeFrames(ctx, job, stdin, exportPipelineDepth, onProgress)
	res.closeErr = stdin.Close()
	res.waitErr = cmd.Wait()
	res.stderr = strings.TrimSpace(stderr.String())
	return res
}

func validateScale(baseW, baseH, scale int) error {
	if scale < 1 || scale > pilot.MaxRasterExportScale ||
		baseW*scale > pilot.MaxCanvasDimension || baseH*scale > pilot.MaxCanvasDimension {
		return fmt.Errorf("E_RESOURCE_LIMIT: raster scale must be 1 to %d and scaled canvas at most %d px",
			pilot.MaxRasterExportScale, pilot.MaxCanvasDimension)
	}
	return nil
}

func chooseRasterScale(baseW, baseH, targetW, targetH int) int {
	best := 1
	for s := 1; s <= pilot.MaxRasterExportScale; s++ {
		if baseW*s > pilot.MaxCanvasDimension || baseH*s > pilot.MaxCanvasDimension {
			break
		}
		best = s
		if baseW*s >= targetW || baseH*s >= targetH {
			break
		}
	}
	return best
}

// compositeOverMatte blends straight-alpha NRGBA pixels over an opaque RGB matte into packed RGBA dst.
func compositeOverMatte(dst []byte, src *image.NRGBA, matte [3]uint8) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	mR, mG, mB := uint32(matte[0]), uint32(matte[1]), uint32(matte[2])
	for y := range h {
		srcRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
		dstRow := dst[y*w*4 : (y+1)*w*4]
		for x := 0; x < w*4; x += 4 {
			a := uint32(srcRow[x+3])
			switch a {
			case 0:
				dstRow[x] = matte[0]
				dstRow[x+1] = matte[1]
				dstRow[x+2] = matte[2]
				dstRow[x+3] = 255
			case 255:
				dstRow[x] = srcRow[x]
				dstRow[x+1] = srcRow[x+1]
				dstRow[x+2] = srcRow[x+2]
				dstRow[x+3] = 255
			default:
				inv := 255 - a
				dstRow[x] = uint8((uint32(srcRow[x])*a + mR*inv + 127) / 255)
				dstRow[x+1] = uint8((uint32(srcRow[x+1])*a + mG*inv + 127) / 255)
				dstRow[x+2] = uint8((uint32(srcRow[x+2])*a + mB*inv + 127) / 255)
				dstRow[x+3] = 255
			}
		}
	}
}

func copyFileWithSHA256(srcPath, dstPath string, overwrite bool) (string, error) {
	in, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
		return "", err
	}
	flags := os.O_WRONLY | os.O_CREATE
	if overwrite {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}
	out, err := os.OpenFile(dstPath, flags, 0644)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(out, hasher), in)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		if !overwrite {
			_ = os.Remove(dstPath)
		}
		return "", err
	}
	return fmt.Sprintf("%x", hasher.Sum(nil)), nil
}
